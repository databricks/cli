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
// one: the decoder does not read its value, and Init warns about it once the references of the
// resources are resolved, at the place of its key.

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

// internalField records that the decoder skipped the internal field name at the key k.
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
// written as one reference brings in is one too. The decoder left their values out: the managed
// value is absent. The thumbnail of an app and the triggers state of a job run are internal fields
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
			// no rule of the spec has it yet: like the decoder's unknown-field warning, it has no line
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
