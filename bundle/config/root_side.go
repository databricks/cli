package config

import (
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/dyn/convert"
	"github.com/databricks/cli/libs/dyn/dynloc"
	"github.com/databricks/cli/libs/dyn/dynref"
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
