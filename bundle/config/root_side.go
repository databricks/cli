package config

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"reflect"
	"slices"

	"github.com/databricks/cli/libs/diag"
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
// into its group and name. It reports false for any other well-formed key, such as the
// one of the permissions or the grants of a resource, and an error for text that is not
// a key at all.
func ResourceKeyParts(key string) (group, name string, ok bool, err error) {
	p, err := dyn.NewPathFromString(key)
	if err != nil {
		return "", "", false, fmt.Errorf("failed to parse %q", key)
	}
	if len(p) != 3 || p[0].Key() != "resources" || p[1].Key() == "" || p[2].Key() == "" {
		return "", "", false, nil
	}
	return p[1].Key(), p[2].Key(), true, nil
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

// PopulateLocations sets [Root.Locations] for the configuration as it is now, with the
// files relative to bundleRootPath. It lists the top-level fields, the resource groups,
// the resources, the tasks of the jobs, and the variables with their values.
func (r *Root) PopulateLocations(bundleRootPath string) error {
	locs, err := dynloc.Build(r.value, bundleRootPath)
	if err != nil {
		return err
	}
	r.Locations = &locs
	return nil
}

// LocationFileIndex returns the index of file in the files of [Root.Locations], which
// must be set. The file is given as locations of the configuration have it and is listed
// relative to bundleRootPath; one that is not listed yet is added at the end, so the
// indexes in use stay valid.
func (r *Root) LocationFileIndex(bundleRootPath, file string) (int, error) {
	rel, err := filepath.Rel(bundleRootPath, file)
	if err != nil {
		return 0, err
	}
	// Forward slashes, to compare the output across platforms.
	rel = filepath.ToSlash(rel)
	for i, f := range r.Locations.Files {
		if f == rel {
			return i, nil
		}
	}
	r.Locations.Files = append(r.Locations.Files, rel)
	return len(r.Locations.Files) - 1, nil
}

// ReferenceSnapshot is what [Root.SnapshotReferences] keeps of the configuration for
// [Root.PopulateReferences].
type ReferenceSnapshot struct {
	expressions dynref.Snapshot
}

// SnapshotReferences notes which values are written with a ${...} reference. Take it
// before the initialize phase, which resolves them.
func (r Root) SnapshotReferences() ReferenceSnapshot {
	return ReferenceSnapshot{expressions: dynref.NewSnapshot(r.value)}
}

// PopulateReferences sets [Root.References] from a snapshot taken before the references
// were resolved. The expression of a field for which sensitive returns true is left
// out, because it may hold literal text.
func (r *Root) PopulateReferences(snapshot ReferenceSnapshot, sensitive func(path *structpath.PathNode) bool) {
	refs := dynref.Build(r.value, snapshot.expressions, func(p dyn.Path) bool {
		return sensitive(dyn.ToStructPath(p))
	})
	r.References = &refs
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

// ResolveResourceReferencesFromConfig resolves the ${resources.*} references in every
// resource to the values the configuration has for them. A reference stays as written
// when skip returns true for its path, and when the field it names is not set: no
// zero value is implied. A resource in which a reference fails to resolve, or whose
// resolved values do not fit its type, is left as it was and reported to skipped with
// its key and the reason.
func (r *Root) ResolveResourceReferencesFromConfig(skip func(reference *structpath.PathNode) bool, skipped func(resource, reason string)) error {
	resourcesPrefix := dyn.NewPath(dyn.Key("resources"))
	return r.Mutate(func(root dyn.Value) (dyn.Value, error) {
		lookup := func(path dyn.Path) (dyn.Value, error) {
			if !path.HasPrefix(resourcesPrefix) || skip(dyn.ToStructPath(path)) {
				return dyn.InvalidValue, dynvar.ErrSkipResolution
			}
			v, err := dyn.GetByPath(root, path)
			if err != nil || !v.IsValid() || v.Kind() == dyn.KindNil {
				return dyn.InvalidValue, dynvar.ErrSkipResolution
			}
			return v, nil
		}

		pattern := dyn.NewPattern(dyn.Key("resources"), dyn.AnyKey(), dyn.AnyKey())
		resolved, err := dyn.MapByPattern(root, pattern, func(p dyn.Path, resource dyn.Value) (dyn.Value, error) {
			// A resolved id is a string; normalize so it gets the field's type (e.g. int job_id).
			v, err := dynvar.Resolve(resource, lookup)
			if err != nil {
				skipped(p.String(), err.Error())
				return resource, nil
			}
			normalized, ok := normalizeResource(p[1].Key(), v)
			if !ok {
				skipped(p.String(), "resolved values do not match the resource type")
				return resource, nil
			}
			return normalized, nil
		})
		if err != nil {
			return dyn.InvalidValue, err
		}

		// Mutate leaves the typed config half-written if conversion fails, so check first.
		var check Root
		if err := convert.ToTyped(&check, resolved); err != nil {
			return dyn.InvalidValue, err
		}
		return resolved, nil
	})
}

// normalizeResource normalizes v, a resource of the given group, to the resource's Go type
// and reports whether it converts to that type without errors.
func normalizeResource(group string, v dyn.Value) (dyn.Value, bool) {
	typ, ok := ResourcesTypes()[group]
	if !ok {
		return dyn.InvalidValue, false
	}
	typed := reflect.New(typ).Interface()
	normalized, diags := convert.Normalize(typed, v)
	if len(diags) > 0 {
		return dyn.InvalidValue, false
	}
	if err := convert.ToTyped(typed, normalized); err != nil {
		return dyn.InvalidValue, false
	}
	return normalized, true
}

// WithReferencesRewritten returns a copy of the configuration in which every ${...}
// reference that rewrite knows is replaced by the text rewrite returns for its path,
// which may be another reference. A reference in a field that is not a string is
// rewritten too. This configuration is not changed.
func (r *Root) WithReferencesRewritten(rewrite func(path string) (string, bool)) (*Root, error) {
	if err := r.initializeDynamicValue(); err != nil {
		return nil, err
	}
	nv, err := dynvar.Resolve(r.value, func(path dyn.Path) (dyn.Value, error) {
		text, ok := rewrite(path.String())
		if !ok {
			return dyn.InvalidValue, dynvar.ErrSkipResolution
		}
		return dyn.V(text), nil
	})
	if err != nil {
		return nil, err
	}
	var out Root
	if err := out.updateWithDynamicValue(nv); err != nil {
		return nil, err
	}
	return &out, nil
}

// MoveListElements tells the configuration that the list at path was replaced in the
// typed configuration: element i of the new list was made from element from[i] of the
// old one, or from none of them when from[i] is -1. What the configuration keeps about
// an element besides its typed value, such as where it was written, moves with it;
// without this call it would stay with the position in the list.
func (r *Root) MoveListElements(path *structpath.PathNode, from []int) error {
	p, ok := dyn.FromStructPath(path)
	if !ok {
		return fmt.Errorf("not a path of keys and indices: %s", path)
	}
	// Nothing is kept about a list that was not there.
	list, _ := dyn.GetByPath(r.value, p)
	old, ok := list.AsSequence()
	if !ok {
		return nil
	}
	moved := make([]dyn.Value, len(from))
	for i, f := range from {
		if f >= 0 && f < len(old) {
			moved[i] = old[f]
		} else {
			moved[i] = dyn.NilValue
		}
	}
	nv, err := dyn.SetByPath(r.value, p, dyn.NewValue(moved, list.Locations()))
	if err != nil {
		return err
	}
	return r.setReference(nv)
}

// LocatedPath is a path of the configuration and where its value was written.
type LocatedPath struct {
	Path      *structpath.PathNode
	Locations []diag.Location
}

// SetLocations records that the value at path, which must be set in the typed
// configuration, was written at locations. It is for a value that the code made from
// one the user wrote, so that a diagnostic about it points at that one.
func (r *Root) SetLocations(path *structpath.PathNode, locations []diag.Location) error {
	return r.SetLocationsBatch([]LocatedPath{{Path: path, Locations: locations}})
}

// SetLocationsBatch is [Root.SetLocations] for several values. The cost of a call does
// not depend on their number, so code that makes many values calls it once.
func (r *Root) SetLocationsBatch(values []LocatedPath) error {
	if len(values) == 0 {
		return nil
	}
	// A value may be new in the typed configuration.
	nv, err := r.syncedValue()
	if err != nil {
		return err
	}
	for _, value := range values {
		p, ok := dyn.FromStructPath(value.Path)
		if !ok {
			return fmt.Errorf("not a path of keys and indices: %s", value.Path)
		}
		v, err := dyn.GetByPath(nv, p)
		if err != nil {
			return err
		}
		nv, err = dyn.SetByPath(nv, p, v.WithLocations(value.Locations))
		if err != nil {
			return err
		}
	}
	return r.storeValue(nv)
}

// WalkStrings calls fn for every string under path as the configuration was last
// converted (on entry to the running mutator, or by the last call that changed it
// outside of one): the string fields that are set, and the text of a pending ${...}
// reference in a field of another type. field is the path from the root.
func (r Root) WalkStrings(path *structpath.PathNode, fn func(field *structpath.PathNode, text string)) {
	v, ok := r.valueOf(path)
	if !ok {
		return
	}
	prefix, _ := dyn.FromStructPath(path)
	// The callback returns no error.
	_ = dyn.WalkReadOnly(v, func(p dyn.Path, v dyn.Value) error {
		if s, ok := v.AsString(); ok {
			fn(dyn.ToStructPath(append(slices.Clone(prefix), p...)), s)
		}
		return nil
	})
}

// ListLength returns the length of the list at path as the configuration was last
// converted (see [Root.WalkStrings]). It reports false when there is no list at path;
// a list written without items is one, of length 0, which the typed configuration
// does not tell from a list that is not there.
func (r Root) ListLength(path *structpath.PathNode) (int, bool) {
	v, ok := r.valueOf(path)
	if !ok {
		return 0, false
	}
	items, ok := v.AsSequence()
	return len(items), ok
}

// IsSet reports whether the configuration as it was last converted (see [Root.WalkStrings])
// has a value at path, also one the typed configuration does not tell from no value (a list
// written without items, a null).
func (r Root) IsSet(path *structpath.PathNode) bool {
	v, ok := r.valueOf(path)
	return ok && v.IsValid()
}

// Checkpoint is a state of the configuration that [Root.Restore] returns to.
type Checkpoint struct {
	value dyn.Value
}

// Checkpoint returns the configuration as it was last converted (see
// [Root.WalkStrings]), to return to with [Root.Restore].
func (r Root) Checkpoint() Checkpoint {
	return Checkpoint{value: r.value}
}

// Restore makes the configuration what it was when the checkpoint was taken.
func (r *Root) Restore(c Checkpoint) error {
	return r.updateWithDynamicValue(c.value)
}

// MarkWritten records that the block at path is part of the configuration even when
// nothing in it is set, as an empty block written in a file is; the JSON output shows
// such a block.
func (r *Root) MarkWritten(path *structpath.PathNode) error {
	p, ok := dyn.FromStructPath(path)
	if !ok {
		return fmt.Errorf("not a path of keys and indices: %s", path)
	}
	nv, err := r.syncedValue()
	if err != nil {
		return err
	}
	if v, _ := dyn.GetByPath(nv, p); v.IsValid() {
		return nil
	}
	nv, err = dyn.SetByPath(nv, p, dyn.V(dyn.NewMapping()))
	if err != nil {
		return err
	}
	return r.storeValue(nv)
}

// syncedValue returns the dynamic value with the changes made to the typed
// configuration since the two were last in sync, which happens inside a mutator and in
// code that sets typed fields outside of one.
func (r *Root) syncedValue() (dyn.Value, error) {
	if err := r.initializeDynamicValue(); err != nil {
		return dyn.InvalidValue, err
	}
	return convert.FromTyped(r, r.value)
}

// storeValue replaces the dynamic value by one made from [Root.syncedValue].
func (r *Root) storeValue(nv dyn.Value) error {
	if r.depth > 0 {
		// The typed configuration is converted again when the mutator returns.
		r.value = nv
		return nil
	}
	return r.updateWithDynamicValue(nv)
}

// setReference replaces the dynamic value by one that differs from it in what it keeps
// besides the typed values. The typed configuration stays the source of the values.
func (r *Root) setReference(nv dyn.Value) error {
	if r.depth > 0 {
		// Inside a mutator: the dynamic value is rebuilt from the typed configuration
		// when the mutator returns, with this one as the reference.
		r.value = nv
		return nil
	}
	nv, err := convert.FromTyped(r, nv)
	if err != nil {
		return err
	}
	return r.updateWithDynamicValue(nv)
}
