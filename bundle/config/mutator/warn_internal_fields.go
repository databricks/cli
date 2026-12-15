package mutator

import (
	"context"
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
// user's configuration sets. The CLI fills these fields in itself, so a value written by hand is
// either overwritten or reaches the state and the API without the checks the CLI applies when it
// sets them. They are treated like unknown fields: a warning, and the value is ignored.
// It runs before the Python mutators, whose models don't declare internal fields.
func WarnInternalFields() bundle.Mutator {
	return &warnInternalFields{}
}

func (m *warnInternalFields) Name() string {
	return "WarnInternalFields"
}

// internalField is a field tagged `bundle:"internal"`: the key under every value matching parent.
type internalField struct {
	parent dyn.Pattern
	key    string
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
		if isUserInternalField(p) {
			return false
		}
		if !structtag.BundleTag(field.Tag.Get("bundle")).Internal() {
			return true
		}
		// A field can be reached twice: directly and through an embedded struct it shadows.
		if seen[p] {
			return false
		}
		seen[p] = true
		parent, key, ok := strings.CutLast(p, ".")
		if !ok {
			parent, key = "", p
		}
		pattern, err := dyn.NewPatternFromString(parent)
		if err != nil {
			walkErr = err
			return false
		}
		fields = append(fields, internalField{parent: pattern, key: key})
		return false
	})
	if err == nil {
		err = walkErr
	}
	return fields, err
})

// isUserInternalField reports whether p is an internal field that is not reported here: a
// top-level YAML anchors block, the CLI's own __ metadata, a per-target copy (merged away before
// this runs), one that RejectInternalResources already rejects, or workspace.metadata_service_url,
// which users set for auth and which is internal only to keep it out of the JSON schema.
func isUserInternalField(p string) bool {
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

func (m *warnInternalFields) Apply(_ context.Context, b *bundle.Bundle) diag.Diagnostics {
	fields, err := internalFields()
	if err != nil {
		return diag.FromErr(err)
	}

	var diags diag.Diagnostics
	err = b.Config.Mutate(func(root dyn.Value) (dyn.Value, error) {
		for _, f := range fields {
			var err error
			root, err = dyn.MapByPattern(root, f.parent, func(p dyn.Path, v dyn.Value) (dyn.Value, error) {
				m, ok := v.AsMap()
				if !ok {
					return v, nil
				}
				pair, ok := m.GetPairByString(f.key)
				if !ok {
					return v, nil
				}
				diags = diags.Append(diag.Diagnostic{
					Severity:  diag.Warning,
					Summary:   "internal field: " + f.key,
					Detail:    "The CLI sets this field. The value in the configuration is ignored.",
					Locations: pair.Key.Locations(),
					Paths:     dyn.ToStructPaths(p.Append(dyn.Key(f.key))),
				})
				out := dyn.NewMapping()
				for _, kv := range m.Pairs() {
					if kv.Key.MustString() != f.key {
						out.SetLoc(kv.Key.MustString(), kv.Key.Locations(), kv.Value)
					}
				}
				return dyn.NewValue(out, v.Locations()), nil
			})
			if err != nil {
				return dyn.InvalidValue, err
			}
		}
		return root, nil
	})
	return diags.Extend(diag.FromErr(err))
}
