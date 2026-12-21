package engine

import (
	"reflect"
	"slices"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/structs/structtag"
)

// The fields tagged bundle:"internal" are the CLI's own: a value a file writes for one is either
// overwritten or would reach the API without the checks the CLI applies when it sets it. As Go's
// mutator.WarnInternalFields (warn_internal_fields.go), such a field is treated like an unknown
// one at initialize: the decoder notes the place of its key, and Init warns about it and drops its
// value once the references of the resources are resolved. The load keeps it, as Go's does.

// internalFieldsRule is the rule of the step. The thumbnail of an app and the triggers state of a
// job run have the same warning on rules of their own, which are not the engine's yet.
const internalFieldsRule = "{resources.*.*.{url, modified_status}, apps.*.source_code_digest, postgres_projects.*.uid, job_runs.*.resolved_job_id}#managed#1"

// internalFieldDetail is the detail of the warning.
const internalFieldDetail = "The CLI sets this field. The value in the configuration is ignored."

// isInternalField reports whether the field sf of the struct t is an internal field a file must not
// write. Go's walk leaves out the top-level blocks the loader handles itself (definitions and the
// __ metadata), the internal resources that their own rule rejects, and
// workspace.metadata_service_url, which users set for auth and which is internal only to keep it out
// of the JSON schema.
func isInternalField(t reflect.Type, sf reflect.StructField) bool {
	if !structtag.BundleTag(sf.Tag.Get("bundle")).Internal() {
		return false
	}
	switch {
	case t == reflect.TypeFor[config.Root]():
		return false
	case t == reflect.TypeFor[config.Resources]() && sf.Name == "Snapshots":
		return false
	case t == reflect.TypeFor[config.Workspace]() && sf.Name == "MetadataServiceURL":
		return false
	}
	return true
}

// internalHit is an internal field a file wrote: its path from the root of the merged tree and the
// place of its key.
type internalHit struct {
	path []pathPart
	pos  Pos
}

// internalField records that the decoder met the internal field name at the key k.
func (d *sdec) internalField(k int32, name string) {
	path := append(slices.Clone(d.path), pathPart{key: name})
	// the resources of the selected target are decoded into the target; the warning names the
	// path they are merged to, as Go's walk of the merged tree does
	if len(path) > 2 && (path[0].text() == "targets" || path[0].text() == "environments") {
		path = path[2:]
	}
	d.meta.internal = append(d.meta.internal, internalHit{path: path, pos: d.spos(k)})
}

// stepInternalFields warns about the internal fields the files wrote, each path once, after the
// references of the resources are resolved (Go ProcessStaticResources), so a field that a resource
// written as one reference brings in is one too. The managed value is absent: the step drops it. The thumbnail of an app and the triggers state of a job run are internal fields
// as well, with the same warning on their own rules, whose values are not the engine's yet.
//
//spec:claims {resources.*.*.{url, modified_status}, apps.*.source_code_digest, postgres_projects.*.uid, job_runs.*.resolved_job_id}#managed#1
//spec:writes resources.*.*.url resources.*.*.modified_status resources.apps.*.source_code_digest resources.postgres_projects.*.uid resources.job_runs.*.resolved_job_id
func (s *state) stepInternalFields() {
	seen := map[string]bool{}
	for _, h := range s.meta.internal {
		paths := structPaths(h.path)
		key := paths[0].String()
		if seen[key] {
			continue
		}
		seen[key] = true
		if !s.dropField(h.path) {
			// a value a rule or a merge removed since the decoder met it
			continue
		}
		detail := internalFieldDetail
		if hint := internalFieldHint(h.path); hint != "" {
			detail += " " + hint
		}
		s.diags = append(s.diags, Diagnostic{
			Diagnostic: diag.Diagnostic{
				Severity:  diag.Warning,
				Summary:   "internal field: " + h.path[len(h.path)-1].text(),
				Detail:    detail,
				Locations: []diag.Location{s.meta.location(h.pos)},
				Paths:     paths,
			},
			Rule: stepRule(internalFieldsRule),
		})
	}
	s.meta.internal = nil
}

// internalFieldHint names what to set instead of the internal field at path (Go
// internalFieldHints).
func internalFieldHint(path []pathPart) string {
	if len(path) == 4 && path[0].text() == "resources" && path[1].text() == "apps" && path[3].text() == "thumbnail" {
		return "Set thumbnail_path to a PNG or JPEG file instead."
	}
	return ""
}

// dropField clears the field at path, a path of struct fields and map keys from the root, and its
// meta, and reports whether it was there to clear.
func (s *state) dropField(path []pathPart) bool {
	v, m := reflect.ValueOf(s.cfg).Elem(), reflect.ValueOf(s.root).Elem()
	for i, p := range path {
		if p.isIndex {
			return false
		}
		switch v.Kind() {
		case reflect.Struct:
			st := reflStructOf(v.Type(), m.Type())
			num, ok := st.byName[p.text()]
			if !ok {
				return false
			}
			f := &st.fields[num]
			if i == len(path)-1 {
				fv := reflAt(v, f.index)
				if fv.IsZero() {
					return false
				}
				fv.SetZero()
				*reflMeta(m.Field(1).Index(int(num))) = FieldMeta{}
				if f.meta >= 0 {
					m.Field(f.meta).SetZero()
				}
				return true
			}
			v = reflAt(v, f.index)
			if f.meta < 0 {
				return false
			}
			m = m.Field(f.meta)
		case reflect.Map:
			if m.Kind() != reflect.Map || v.Type().Elem().Kind() != reflect.Pointer {
				// an entry held by value cannot be written in place
				return false
			}
			key := reflect.ValueOf(p.text()).Convert(v.Type().Key())
			v, m = v.MapIndex(key), m.MapIndex(key)
		default:
			return false
		}
		if v.Kind() == reflect.Pointer {
			if v.IsNil() {
				return false
			}
			v = v.Elem()
		}
		if !m.IsValid() || m.Kind() == reflect.Pointer && m.IsNil() {
			return false
		}
		if m.Kind() == reflect.Pointer {
			m = m.Elem()
		}
	}
	return false
}

// reflStructOf is the table of the struct type t whose meta struct is mt.
func reflStructOf(t, mt reflect.Type) *reflStruct {
	v, ok := reflStructs.Load(t)
	if !ok {
		v, _ = reflStructs.LoadOrStore(t, buildReflStruct(t, mt, -1))
	}
	return v.(*reflStruct)
}
