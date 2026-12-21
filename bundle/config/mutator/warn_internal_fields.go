package mutator

import (
	"context"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"sync"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/cli/libs/structs/structtag"
	"github.com/databricks/cli/libs/structs/structvar"
	"github.com/databricks/cli/libs/structs/structwalk"
)

type warnInternalFields struct{}

// WarnInternalFields warns about, and removes, every field tagged `bundle:"internal"` that the
// user's configuration sets. The CLI fills these fields in itself, so a value written by hand is
// either overwritten or reaches the state and the API without the checks the CLI applies when it
// sets them. They are treated like unknown fields: a warning, and the value is ignored.
// It runs in ProcessStaticResources, after resources' variables are resolved and before the
// Python mutators, whose models don't declare internal fields.
func WarnInternalFields() bundle.Mutator {
	return &warnInternalFields{}
}

func (m *warnInternalFields) Name() string {
	return "WarnInternalFields"
}

// internalField is a field tagged `bundle:"internal"`: the key under every map whose path matches
// parent, where "*" matches any key.
type internalField struct {
	parent []string
	key    string
	hint   string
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
		if !structtag.BundleTag(field.Tag.Get("bundle")).Internal() {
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
			parent: components[:len(components)-1],
			key:    components[len(components)-1],
			hint:   internalFieldHints[p],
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

// matchingPaths returns the paths in view, in key order, that match parent, where "*" matches any
// map key, with the views at them.
func matchingPaths(view structvar.View, parent []string) ([]*structpath.PathNode, []structvar.View) {
	paths := []*structpath.PathNode{nil}
	views := []structvar.View{view}
	for _, c := range parent {
		var nextPaths []*structpath.PathNode
		var nextViews []structvar.View
		for i, v := range views {
			if c != "*" {
				if child := v.Get(c); child.IsValid() {
					nextPaths = append(nextPaths, structpath.NewStringKey(paths[i], c))
					nextViews = append(nextViews, child)
				}
				continue
			}
			items := map[string]structvar.View{}
			for k, child := range v.MapItems() {
				items[k] = child
			}
			for _, k := range slices.Sorted(maps.Keys(items)) {
				nextPaths = append(nextPaths, structpath.NewStringKey(paths[i], k))
				nextViews = append(nextViews, items[k])
			}
		}
		paths, views = nextPaths, nextViews
	}
	return paths, views
}

func (m *warnInternalFields) Apply(_ context.Context, b *bundle.Bundle) diag.Diagnostics {
	fields, err := internalFields()
	if err != nil {
		return diag.FromErr(err)
	}

	// Read the fields as written: a ${var...} string where a map belongs holds no fields
	// to check, and a field written as a zero value is warned about too.
	view := b.Config.View().WrittenAll()
	var diags diag.Diagnostics
	var drop []*structpath.PathNode
	for _, f := range fields {
		parents, views := matchingPaths(view, f.parent)
		for i, parent := range parents {
			v := views[i].Get(f.key)
			if !v.IsValid() {
				continue
			}
			detail := "The CLI sets this field. The value in the configuration is ignored."
			if f.hint != "" {
				detail += " " + f.hint
			}
			p := structpath.NewStringKey(parent, f.key)
			diags = diags.Append(diag.Diagnostic{
				Severity:  diag.Warning,
				Summary:   "internal field: " + f.key,
				Detail:    detail,
				Locations: v.Locations(),
				Paths:     []*structpath.PathNode{p},
			})
			drop = append(drop, p)
		}
	}
	for _, p := range drop {
		if err := b.Config.Delete(p); err != nil {
			diags = diags.Extend(diag.FromErr(err))
		}
	}
	return diags
}
