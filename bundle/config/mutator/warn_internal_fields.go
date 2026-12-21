package mutator

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"sync"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/cli/libs/structs/structtag"
	"github.com/databricks/cli/libs/structs/structwalk"
)

type warnInternalFields struct{}

// WarnInternalFields warns about, and removes, every field tagged `bundle:"internal"` that the
// user's configuration sets, and rejects every resource field tagged `bundle:"readonly"` (a
// resource's id).
// The CLI fills these fields in itself, so a value written by hand is either overwritten or reaches
// the state and the API without the checks the CLI applies when it sets them; a user-set id is
// taken for the deployed resource's id by commands that run before the first deploy, such as
// bundle run and bundle summary. Internal fields are treated like unknown fields: a warning, and
// the value is ignored.
// It runs in ProcessStaticResources, after resources' variables are resolved and before the
// Python mutators, whose models don't declare internal fields.
func WarnInternalFields() bundle.Mutator {
	return &warnInternalFields{}
}

func (m *warnInternalFields) Name() string {
	return "WarnInternalFields"
}

// internalField is a field tagged `bundle:"internal"`, or a resource field tagged
// `bundle:"readonly"`: the key under every map whose path matches parent, where "*" matches any key.
type internalField struct {
	parent   []string
	key      string
	hint     string
	readOnly bool
}

// readOnlyFieldsSkipped are read-only resource fields that have their own check:
// InitializeVolumePaths rejects a user-set volume_path with an error.
var readOnlyFieldsSkipped = map[string]bool{
	"resources.volumes.*.volume_path": true,
}

// internalFieldHints names what to set instead, for internal fields the CLI fills in from a
// configuration field.
var internalFieldHints = map[string]string{
	"resources.apps.*.thumbnail": "Set thumbnail_path to a PNG or JPEG file instead.",
}

var internalFields = sync.OnceValues(func() ([]internalField, error) {
	var fields []internalField
	seen := map[string]bool{}
	var walkErr error
	err := structwalk.WalkType(reflect.TypeFor[config.Root](), func(path *structpath.PatternNode, _ reflect.Type, field *reflect.StructField) bool {
		if path == nil || field == nil {
			return true
		}
		p := path.String()
		if skipInternalFieldWalk(p) {
			return false
		}
		tag := structtag.BundleTag(field.Tag.Get("bundle"))
		// Read-only fields outside resources, such as bundle.target, are set from flags and targets.
		readOnly := tag.ReadOnly() && strings.HasPrefix(p, "resources.") && !readOnlyFieldsSkipped[p]
		if !tag.Internal() && !readOnly {
			return true
		}
		// A field can be reached twice: directly and through an embedded struct it shadows.
		if seen[p] {
			return false
		}
		seen[p] = true
		if strings.Contains(p, "[") {
			walkErr = fmt.Errorf("internal field %s is inside a list, which WarnInternalFields does not support", p)
			return false
		}
		components := strings.Split(p, ".")
		fields = append(fields, internalField{
			parent:   components[:len(components)-1],
			key:      components[len(components)-1],
			hint:     internalFieldHints[p],
			readOnly: readOnly && !tag.Internal(),
		})
		return false
	})
	if err == nil {
		err = walkErr
	}
	return fields, err
})

// skipInternalFieldWalk reports whether the walk skips p and everything under it: a top-level YAML
// anchors block, the CLI's own __ metadata, per-target copies (merged away before this runs), the
// internal resources that RejectInternalResources already rejects, and workspace.metadata_service_url,
// which users set for auth and which is internal only to keep it out of the JSON schema.
func skipInternalFieldWalk(p string) bool {
	top, _, _ := strings.Cut(p, ".")
	switch {
	case top == "definitions" || top == "targets" || top == "environments":
		return true
	case strings.HasPrefix(top, "__"):
		return true
	case p == "resources.internal_immutable_snapshots" || p == "workspace.metadata_service_url":
		return true
	}
	return false
}

// matchesParent reports whether path, the path of a map in the configuration, is parent.
func matchesParent(path dyn.Path, parent []string) bool {
	if len(path) != len(parent) {
		return false
	}
	for i, c := range path {
		if parent[i] != "*" && parent[i] != c.Key() {
			return false
		}
	}
	return true
}

// bindHint tells how to deploy to an existing resource, which is what a user-set id usually means.
func bindHint(target, key string, id dyn.Value) string {
	s, ok := id.AsString()
	if !ok || s == "" {
		s = "RESOURCE_ID"
	}
	return fmt.Sprintf(" To deploy to an existing resource instead of creating a new one, remove id and bind the resource: databricks bundle deployment bind -t %s %s %s", target, key, s)
}

func (m *warnInternalFields) Apply(_ context.Context, b *bundle.Bundle) diag.Diagnostics {
	fields, err := internalFields()
	if err != nil {
		return diag.FromErr(err)
	}
	target := b.Config.Bundle.Target

	var diags diag.Diagnostics
	err = b.Config.Mutate(func(root dyn.Value) (dyn.Value, error) {
		// Walk the configuration rather than look the patterns up: a value can still be a
		// ${var...} string where a map belongs, and then it holds no fields to check.
		return dyn.Walk(root, func(p dyn.Path, v dyn.Value) (dyn.Value, error) {
			if len(p) == 1 && skipInternalFieldWalk(p[0].Key()) {
				return v, dyn.ErrSkip
			}
			m, ok := v.AsMap()
			if !ok {
				return v, nil
			}
			drop := map[string]bool{}
			for _, f := range fields {
				if !matchesParent(p, f.parent) {
					continue
				}
				pair, ok := m.GetPairByString(f.key)
				if !ok {
					continue
				}
				severity := diag.Warning
				detail := "The CLI sets this field. The value in the configuration is ignored."
				if f.hint != "" {
					detail += " " + f.hint
				}
				summary := "internal field: " + f.key
				if f.readOnly {
					severity = diag.Error
					summary = "read-only field: " + f.key
					detail = "The CLI sets this field."
					if f.key == "id" {
						detail += bindHint(target, p[1].Key()+"."+p[2].Key(), pair.Value)
					}
				}
				diags = diags.Append(diag.Diagnostic{
					Severity:  severity,
					Summary:   summary,
					Detail:    detail,
					Locations: pair.Key.Locations(),
					Paths:     dyn.ToStructPaths(p.Append(dyn.Key(f.key))),
				})
				drop[f.key] = true
			}
			if len(drop) == 0 {
				return v, nil
			}
			out := dyn.NewMapping()
			for _, kv := range m.Pairs() {
				if !drop[kv.Key.MustString()] {
					out.SetLoc(kv.Key.MustString(), kv.Key.Locations(), kv.Value)
				}
			}
			return dyn.NewValue(out, v.Locations()), nil
		})
	})
	return diags.Extend(diag.FromErr(err))
}
