package direct

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/walk"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/cli/libs/structs/structvar"
)

var resourcesPrefix = structpath.NewPath(nil, "resources")

// ResolveConfigAgainstState resolves ${resources.*} references within the resource at
// target so its runner ("bundle run") sees concrete values rather than references. For a
// reference resources.<group>.<name>.<field>, the value is taken from that resource's
// persisted state (the source of truth after deploy) when available, falling back to
// the config for anything not in state. Non-resource references are left untouched, and
// references that resolve to neither are left as-is rather than failing the command.
//
// Only the target resource is resolved: its runner is the sole consumer of resolved
// config, so resolving other resources is unnecessary work. It is also unsafe — an
// unrelated resource may reference a resource that was never deployed, whose ${...}.id
// falls back to an empty config string and then fails int type-checking.
//
// The state DB holds fields like the immutable snapshot's full_path that never reach the
// config, so it must be open.
func (b *DeploymentBundle) ResolveConfigAgainstState(cfg *config.Root, target *structpath.PathNode) error {
	isResource := target.Len() == 3 && target.HasPrefix(resourcesPrefix)
	typ, name := target.KeyAt(1), target.KeyAt(2)
	if _, ok := cfg.Resources.GetResource(typ, name); isResource && !ok {
		return fmt.Errorf("resource %s not found in configuration", target)
	}
	view := cfg.View()

	// Collect every reference string first: resolving them in one call shares the
	// lookups, and writing back changes the view.
	templates := map[string]structvar.Template{}
	paths := map[string]*structpath.PathNode{}

	lookup := func(path *structpath.PathNode) (structvar.View, error) {
		if !path.HasPrefix(resourcesPrefix) {
			return structvar.View{}, structvar.ErrSkipResolution
		}
		if v, ok := b.lookupStateField(path); ok {
			return v, nil
		}
		// Fall back to the config. A field that is declared but not set resolves to its
		// zero value, like ${...} references in the configuration do.
		if v, err := view.LookupWithDefaults(path); err == nil && v.IsValid() {
			return v, nil
		}
		return structvar.View{}, structvar.ErrSkipResolution
	}

	if isResource {
		walk.ResourceStringsOf(cfg, typ, name, walk.WithReferences, func(n *walk.Node, s string) (string, bool) {
			addTemplate(templates, paths, target, n.Path(), s)
			return "", false
		})
	} else if s, ok := view.Lookup(target).AsString(); ok {
		// Any other target (e.g. workspace.file_path) is a single string value.
		addTemplate(templates, paths, target, target, s)
	}
	for p, ref := range cfg.ReferencesUnder(target) {
		addTemplate(templates, paths, target, p, ref)
	}

	resolved, err := structvar.Resolve(templates, lookup)
	if err != nil {
		return err
	}

	// Snapshot all values before writing: a resolved view may point into the configuration.
	values := map[string]any{}
	for key, v := range resolved {
		values[key] = v.AsAny()
	}
	for _, key := range slices.Sorted(maps.Keys(values)) {
		value := values[key]
		// Decode converts like loading did, e.g. a string id into an int job_id.
		diags, err := cfg.Decode(paths[key], structvar.NewView(&value, nil, nil))
		if err != nil {
			return err
		}
		// A value that doesn't fit its field is dropped with a warning; running with the
		// field missing would deploy something else than configured, so fail as main did.
		// Unknown fields in a value taken from the state stay warnings.
		for _, d := range diags {
			if !strings.HasPrefix(d.Summary, "unknown field: ") {
				return fmt.Errorf("%s: %s", paths[key], d.Summary)
			}
		}
	}
	return nil
}

// addTemplate adds the string s at path to templates if it has references, keyed by its
// path relative to target.
func addTemplate(templates map[string]structvar.Template, paths map[string]*structpath.PathNode, target, path *structpath.PathNode, s string) {
	if _, ok := structvar.NewRef(s); !ok {
		return
	}
	key := path.SkipPrefix(target.Len()).String()
	templates[key] = structvar.Template{Value: s}
	paths[key] = path
}

// lookupStateField returns the value at resources.<group>.<name>.<field...> from the
// resource's persisted state, if that resource is in state and holds the field.
func (b *DeploymentBundle) lookupStateField(path *structpath.PathNode) (structvar.View, bool) {
	if path.Len() < 4 || path.KeyAt(0) != "resources" {
		return structvar.View{}, false
	}
	resourceKey := path.Prefix(3).KeyString()
	entry, ok := b.StateDB.GetResourceEntry(resourceKey)
	if !ok || len(entry.State) == 0 {
		return structvar.View{}, false
	}
	// ParseJSON keeps large ids exact.
	node, err := structvar.ParseJSON(resourceKey, entry.State)
	if err != nil {
		return structvar.View{}, false
	}
	var state any
	if _, _, err := structvar.DecodeYAMLNode(resourceKey, node, &state, nil); err != nil {
		return structvar.View{}, false
	}
	v := structvar.NewView(&state, nil, nil).Lookup(path.SkipPrefix(3))
	if !v.IsValid() {
		return structvar.View{}, false
	}
	return v, true
}
