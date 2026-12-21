package config

import (
	"encoding/json"
	"fmt"

	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/dyn/convert"
	"github.com/databricks/cli/libs/dyn/dynloc"
	"github.com/databricks/cli/libs/dyn/dynref"
	"github.com/databricks/cli/libs/dyn/dynvar"
	"github.com/databricks/cli/libs/dyn/jsonloader"
	"github.com/databricks/cli/libs/structs/structpath"
)

// This file is what the code after load and initialize may ask about the configuration
// besides its typed fields: where a value was written ([Root.GetLocationOf],
// [Root.GetLocationsOf]), and what the typed fields cannot hold. The callers do not see
// how it is stored.

// ReferenceAt returns the text written at path when it still holds a ${...} reference.
// A field that is not a string cannot hold that text (it is zero in the typed
// configuration until the reference is resolved), so this is the only place to read it.
func (r Root) ReferenceAt(path *structpath.PathNode) (string, bool) {
	v, ok := r.valueOf(path)
	if !ok {
		return "", false
	}
	s, ok := v.AsString()
	if !ok || !structpath.ContainsReference(s) {
		return "", false
	}
	return s, true
}

// ResourceKeyParts splits a key of the plan and the state, "resources.<group>.<name>",
// into its group and name. It reports false for any other key, such as the one of the
// permissions or the grants of a resource.
func ResourceKeyParts(key string) (group, name string, ok bool) {
	p, err := dyn.NewPathFromString(key)
	if err != nil || len(p) != 3 || p[0].Key() != "resources" || p[1].Key() == "" || p[2].Key() == "" {
		return "", "", false
	}
	return p[1].Key(), p[2].Key(), true
}

// OutputTree returns the configuration as "bundle validate -o json" and "bundle summary
// -o json" print it, ready for encoding/json: the values of typed, which is this
// configuration or a redacted copy of it, with what the typed fields cannot hold taken
// from this configuration (a zero or an empty block a file wrote, the text of a pending
// reference in a field that is not a string).
func (r Root) OutputTree(typed *Root) (any, error) {
	v, err := convert.FromTyped(typed, r.value)
	if err != nil {
		return nil, err
	}
	return v.AsAny(), nil
}

// LocationFileIndex returns the index of file in the files of [Root.Locations], which
// must be set. The file is given as locations of the configuration have it and is listed
// relative to bundleRootPath; one that is not listed yet is added at the end, so the
// indexes in use stay valid.
func (r *Root) LocationFileIndex(bundleRootPath, file string) (int, error) {
	rel, err := dynloc.RelativePath(bundleRootPath, file)
	if err != nil {
		return 0, err
	}
	for i, f := range r.Locations.Files {
		if f == rel {
			return i, nil
		}
	}
	r.Locations.Files = append(r.Locations.Files, rel)
	return len(r.Locations.Files) - 1, nil
}

// ReferenceSnapshot is what [Root.SnapshotReferences] keeps of the configuration for the
// __references output.
type ReferenceSnapshot = dynref.Snapshot

// SnapshotReferences notes which values are written with a ${...} reference. Take it
// before the initialize phase, which resolves them.
func (r Root) SnapshotReferences() ReferenceSnapshot {
	return dynref.NewSnapshot(r.value)
}

// ResourceNodes returns the keys of the nodes of the deployment graph that the
// configuration defines, in no particular order: "resources.<group>.<name>" for every
// resource and, where the resource has them, "resources.<group>.<name>.permissions" and
// "resources.<group>.<name>.grants".
func (r Root) ResourceNodes() []string {
	var nodes []string
	for _, sub := range []string{"", "permissions", "grants"} {
		pattern := dyn.NewPattern(dyn.Key("resources"), dyn.AnyKey(), dyn.AnyKey())
		if sub != "" {
			pattern = append(pattern, dyn.Key(sub))
		}
		// The callback returns no error, and a pattern that matches nothing is not one.
		_, _ = dyn.MapByPattern(r.value, pattern, func(p dyn.Path, v dyn.Value) (dyn.Value, error) {
			nodes = append(nodes, p.String())
			return dyn.InvalidValue, nil
		})
	}
	return nodes
}

// ResourceNodeOf returns the key of the node (see [Root.ResourceNodes]) that the path
// of a reference points into: "resources.jobs.foo" for "resources.jobs.foo.name". It
// is empty for a path outside the resources.
func ResourceNodeOf(path string) (string, error) {
	p, err := dyn.NewPathFromString(path)
	if err != nil {
		return "", err
	}
	node, _ := GetNodeAndType(p)
	return node.String(), nil
}

// WalkNodeReferences calls fn for every value of a node (see [Root.ResourceNodes])
// that holds a ${...} reference: field is the path of the value inside the node and text
// the string as written. This is also how to find a reference in a field that is not a
// string. The permissions and the grants of a resource are nodes of their own and are
// not visited with the resource.
func (r Root) WalkNodeReferences(node string, fn func(field *structpath.PathNode, text string)) error {
	path, err := dyn.NewPathFromString(node)
	if err != nil {
		return fmt.Errorf("internal error: bad node key: %q: %w", node, err)
	}
	_, nodeType := GetNodeAndType(path)

	val, err := dyn.GetByPath(r.value, path)
	if err != nil {
		return err
	}

	return dyn.WalkReadOnly(val, func(p dyn.Path, v dyn.Value) error {
		if _, t := GetNodeAndType(append(path, p...)); t != nodeType {
			return nil
		}
		s, ok := v.AsString()
		if !ok || !structpath.ContainsReference(s) {
			return nil
		}
		// A structpath keeps a key with a dot apart from two keys, which the text of a
		// dyn.Path does not.
		fn(dyn.ToStructPath(p), s)
		return nil
	})
}

// ResolveResourceReferencesAt resolves the ${resources.*} references in the values under
// target. The value of a reference is the JSON that lookup returns for its path; a path
// lookup does not know is read from this configuration, where a field that is not set
// has its zero value. Other references, and those found in neither, stay as written.
func (r *Root) ResolveResourceReferencesAt(target *structpath.PathNode, lookup func(reference *structpath.PathNode) (json.RawMessage, bool)) error {
	targetPath, ok := dyn.FromStructPath(target)
	if !ok {
		return fmt.Errorf("not a path of keys and indices: %s", target)
	}
	resourcesPrefix := dyn.NewPath(dyn.Key("resources"))
	return r.Mutate(func(root dyn.Value) (dyn.Value, error) {
		normalized, _ := convert.Normalize(r, root, convert.IncludeMissingFields)

		return dyn.MapByPath(root, targetPath, func(_ dyn.Path, v dyn.Value) (dyn.Value, error) {
			return dynvar.Resolve(v, func(path dyn.Path) (dyn.Value, error) {
				if !path.HasPrefix(resourcesPrefix) {
					return dyn.InvalidValue, dynvar.ErrSkipResolution
				}
				if raw, ok := lookup(dyn.ToStructPath(path)); ok {
					if v, err := jsonloader.LoadJSON(raw, path.String()); err == nil && v.IsValid() {
						return v, nil
					}
				}
				v, err := dyn.GetByPath(normalized, path)
				if err != nil {
					return dyn.InvalidValue, dynvar.ErrSkipResolution
				}
				return v, nil
			})
		})
	})
}
