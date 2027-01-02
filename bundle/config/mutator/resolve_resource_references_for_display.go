package mutator

import (
	"context"
	"reflect"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/walk"
	"github.com/databricks/cli/bundle/direct/dresources"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/cli/libs/structs/structvar"
)

type resolveResourceReferencesForDisplay struct{}

// ResolveResourceReferencesForDisplay resolves ${resources.*} references in every
// resource from the config, for read-only commands that display resources (summary,
// open), so names and URLs show values instead of references. Run it after
// statemgmt.Load, which sets the ids of deployed resources.
//
// Display is best effort, so a reference stays as it is when its value is not known
// or not safe to show:
//   - a field that is not set in the config, for example the id of a resource that
//     was never deployed (an implied empty value would turn an id into "");
//   - a sensitive field, such as a secret's value. Sensitive variables can only be
//     used in sensitive fields (validate.SensitiveVariableReferences), so other fields
//     hold no secrets;
//   - a resource that fails to resolve (a reference cycle) or whose resolved values
//     don't fit its type, such as a name in an int field.
func ResolveResourceReferencesForDisplay() bundle.Mutator {
	return &resolveResourceReferencesForDisplay{}
}

func (m *resolveResourceReferencesForDisplay) Name() string {
	return "ResolveResourceReferencesForDisplay"
}

var resourcesPath = structpath.NewPath(nil, "resources")

func (m *resolveResourceReferencesForDisplay) Apply(ctx context.Context, b *bundle.Bundle) diag.Diagnostics {
	view := b.Config.View()
	lookup := func(path *structpath.PathNode) (structvar.View, error) {
		// A pure reference to a whole resource (len 3) could include its sensitive fields.
		if path.Len() < 4 || !path.HasPrefix(resourcesPath) || dresources.IsSensitiveResourceField(path) {
			return structvar.View{}, structvar.ErrSkipResolution
		}
		v := view.Lookup(path)
		if !v.IsValid() || v.Kind() == structvar.KindNil {
			return structvar.View{}, structvar.ErrSkipResolution
		}
		return v, nil
	}

	// Resolve all resources against the configuration before changing it.
	type update struct {
		path  *structpath.PathNode
		value any
	}
	var updates []update
	b.Config.Resources.IterateAllResources(func(group, name string, _ config.ConfigResource) bool {
		resourcePath := structpath.NewPath(nil, "resources", group, name)
		templates := map[string]structvar.Template{}
		paths := map[string]*structpath.PathNode{}
		add := func(p *structpath.PathNode, s string) {
			if _, ok := structvar.NewRef(s); ok {
				key := p.SkipPrefix(3).String()
				templates[key] = structvar.Template{Value: s}
				paths[key] = p
			}
		}
		walk.ResourceStringsOf(&b.Config, group, name, walk.WithReferences, func(n *walk.Node, s string) (string, bool) {
			add(n.Path(), s)
			return "", false
		})
		for p, ref := range b.Config.ReferencesUnder(resourcePath) {
			add(p, ref)
		}
		if len(templates) == 0 {
			return true
		}

		resolved, err := structvar.Resolve(templates, lookup)
		if err != nil {
			log.Debugf(ctx, "Not resolving references in %s for display: %s", resourcePath.KeyString(), err)
			return true
		}
		values := map[string]any{}
		for key, v := range resolved {
			values[key] = v.AsAny()
		}
		if !fitsResourceType(view.Lookup(resourcePath), group, values) {
			log.Debugf(ctx, "Not resolving references in %s for display: resolved values do not match the resource type", resourcePath.KeyString())
			return true
		}
		for key, value := range values {
			updates = append(updates, update{paths[key], value})
		}
		return true
	})

	// In one batch, so that the locations of all jobs are copied once, not once per value.
	b.Config.Update(func(sv *structvar.StructVar) {
		for _, u := range updates {
			if _, err := sv.Assign(u.path, structvar.NewView(&u.value, nil, nil)); err != nil {
				log.Debugf(ctx, "Not resolving %s for display: %s", u.path, err)
			}
		}
	})
	return nil
}

// fitsResourceType reports whether the resource (its view) of the given group still
// converts to the resource's Go type without diagnostics after the values (keyed by
// path within the resource) are set.
func fitsResourceType(resource structvar.View, group string, values map[string]any) bool {
	typ, ok := config.ResourcesTypes()[group]
	if !ok {
		return false
	}
	scratch := &structvar.StructVar{Value: reflect.New(typ).Interface()}
	if diags, err := scratch.Assign(nil, resource); err != nil || len(diags) > 0 {
		return false
	}
	for key, value := range values {
		// The keys are path strings, like the keys of Refs.
		path, ok := structvar.ParseRefKey(key)
		if !ok {
			return false
		}
		if diags, err := scratch.Assign(path, structvar.NewView(&value, nil, nil)); err != nil || len(diags) > 0 {
			return false
		}
	}
	return true
}
