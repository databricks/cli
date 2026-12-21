package config

import (
	"github.com/databricks/cli/libs/dyn"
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
