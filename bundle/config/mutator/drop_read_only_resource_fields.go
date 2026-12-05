package mutator

import (
	"cmp"
	"context"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/dyn/dynvar"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/cli/libs/structs/structtag"
	"github.com/databricks/cli/libs/structs/structwalk"
)

type dropReadOnlyResourceFields struct{}

// DropReadOnlyResourceFields warns about resource fields that the CLI sets
// itself (bundle:"readonly" or bundle:"internal", such as id and url) and
// removes them. Loading accepts them because the Go structs have them; left in
// place, a user-set id is taken for the deployed resource's id by commands that
// run before the first deploy, such as bundle run and bundle summary.
func DropReadOnlyResourceFields() bundle.Mutator {
	return &dropReadOnlyResourceFields{}
}

func (m *dropReadOnlyResourceFields) Name() string {
	return "DropReadOnlyResourceFields"
}

// readOnlyFieldsSkipped are tagged fields that have their own handling.
var readOnlyFieldsSkipped = map[string]bool{
	// InitializeVolumePaths rejects a user-set volume_path with an error.
	"resources.volumes.*.volume_path": true,
	// Deploy uploads a user-set thumbnail_content; ConfigureAppThumbnail sets it from thumbnail_path.
	"resources.apps.*.thumbnail_content": true,
}

// readOnlyResourceFields maps each resource group (jobs, pipelines, ...) to the
// paths of its read-only and internal fields relative to a resource, such as id
// and lifecycle.triggers_state. Fields below a listed field are not listed.
var readOnlyResourceFields = sync.OnceValue(func() map[string][]dyn.Path {
	fields := map[string][]dyn.Path{}
	seen := map[string]bool{}
	_ = structwalk.WalkType(reflect.TypeFor[config.Root](), func(path *structpath.PatternNode, _ reflect.Type, field *reflect.StructField) bool {
		if path == nil || field == nil {
			return true
		}
		s := path.String()
		if s != "resources" && !strings.HasPrefix(s, "resources.") {
			return false
		}
		tag := structtag.BundleTag(field.Tag.Get("bundle"))
		if !tag.ReadOnly() && !tag.Internal() {
			return true
		}
		p, err := dyn.NewPathFromString(strings.ReplaceAll(s, ".*.", ".x."))
		// Whole internal sections such as resources.internal_immutable_snapshots
		// are rejected by RejectInternalResources.
		if err != nil || len(p) < 4 || readOnlyFieldsSkipped[s] || seen[s] {
			return false
		}
		// A resource can declare a field that its embedded BaseResource also has (apps' url).
		seen[s] = true
		group := p[1].Key()
		fields[group] = append(fields[group], p[3:])
		return false
	})
	return fields
})

func (m *dropReadOnlyResourceFields) Apply(ctx context.Context, b *bundle.Bundle) diag.Diagnostics {
	var diags diag.Diagnostics
	err := b.Config.Mutate(func(root dyn.Value) (dyn.Value, error) {
		for group, fieldPaths := range readOnlyResourceFields() {
			groupPath := dyn.NewPath(dyn.Key("resources"), dyn.Key(group))
			groupValue := dyn.GetValue(root, groupPath.String())
			resources, ok := groupValue.AsMap()
			if !ok {
				continue
			}
			resources = resources.Clone()
			changed := false
			for _, pair := range resources.Pairs() {
				resource := pair.Value
				if _, ok := resource.AsMap(); !ok {
					continue
				}
				resourcePath := groupPath.Append(dyn.Key(pair.Key.MustString()))
				dropped := false
				for _, fieldPath := range fieldPaths {
					fv, err := dyn.GetByPath(resource, fieldPath)
					if err != nil || !fv.IsValid() {
						continue
					}
					diags = diags.Append(readOnlyFieldDiagnostic(b.Config.Bundle.Target, resourcePath.Append(fieldPath...), fv))
					resource, err = dropPath(resource, fieldPath)
					if err != nil {
						return dyn.InvalidValue, err
					}
					dropped = true
				}
				if dropped {
					changed = true
					resources.SetLoc(pair.Key.MustString(), pair.Key.Locations(), resource)
				}
			}
			if changed {
				var err error
				root, err = dyn.SetByPath(root, groupPath, dyn.NewValue(resources, groupValue.Locations()))
				if err != nil {
					return dyn.InvalidValue, err
				}
			}
		}
		return root, nil
	})
	if err != nil {
		diags = diags.Extend(diag.FromErr(err))
	}
	return sortByLocation(diags)
}

// dropPath removes the value at path from v.
func dropPath(v dyn.Value, path dyn.Path) (dyn.Value, error) {
	return dyn.Walk(v, func(p dyn.Path, v dyn.Value) (dyn.Value, error) {
		if p.Equal(path) {
			return dyn.InvalidValue, dyn.ErrDrop
		}
		if path.HasPrefix(p) {
			return v, nil
		}
		return v, dyn.ErrSkip
	})
}

func readOnlyFieldDiagnostic(target string, p dyn.Path, v dyn.Value) diag.Diagnostic {
	field := p[len(p)-1].Key()
	detail := "This field is set by the CLI. A future release will reject it in bundle configuration."
	// p is resources.<group>.<key>.id for a resource's own id.
	if field == "id" && len(p) == 4 {
		id := "RESOURCE_ID"
		if s, ok := v.AsString(); ok && s != "" && !dynvar.ContainsVariableReference(s) {
			id = s
		}
		detail = fmt.Sprintf("To deploy to an existing resource instead of creating a new one, remove id and bind the resource: databricks bundle deployment bind -t %s %s %s\n%s", target, p[2].Key(), id, detail)
	}
	return diag.Diagnostic{
		Severity:  diag.Warning,
		Summary:   field + " cannot be set in bundle configuration; the value is ignored",
		Detail:    detail,
		Locations: v.Locations(),
		Paths:     dyn.ToStructPaths(p),
	}
}

// sortByLocation orders diags by file position: the field map is iterated in random order.
func sortByLocation(diags diag.Diagnostics) diag.Diagnostics {
	first := func(d diag.Diagnostic) diag.Location {
		if len(d.Locations) == 0 {
			return diag.Location{}
		}
		return d.Locations[0]
	}
	slices.SortFunc(diags, func(a, b diag.Diagnostic) int {
		la, lb := first(a), first(b)
		return cmp.Or(cmp.Compare(la.File, lb.File), cmp.Compare(la.Line, lb.Line), cmp.Compare(la.Column, lb.Column))
	})
	return diags
}
