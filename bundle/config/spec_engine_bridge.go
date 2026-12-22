package config

import (
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/cli/libs/structs/structvar"
	"go.yaml.in/yaml/v4"
)

// SetSpecEngineResult replaces the configuration by a tree of the spec engine (bundle/spec/engine).
//
// encoded is the engine's own JSON encoding of its typed tree, which keeps a zero a file wrote, a
// null, and the text of a reference that is pending in a field that is not a string. It is decoded
// as a file of the bundle is, so the typed configuration, its references and its written zeros are
// the ones the loader gives; locate gives the places each value was written, in place of the
// positions in the JSON text. The provenance of the variables is kept.
//
// A zero the engine keeps but no file wrote, such as the key of an element a keyed merge made,
// would be absent once decoded: the typed configuration counts a zero of a field without
// omitempty as written only where it has a location. Such a zero gets the location of the
// nearest value above it that has one, as the merges of the loader give it.
//
// It lives here because the engine imports this package.
func (r *Root) SetSpecEngineResult(encoded []byte, locate func(*structpath.PathNode) []diag.Location) error {
	node, err := structvar.ParseJSON("", encoded)
	if err != nil {
		return err
	}
	root, sv, err := decodeSpecEngineResult(node, locate, nil)
	if err != nil {
		return err
	}

	var zeros []*structpath.PathNode
	zeroScalars(node, nil, &zeros)
	view := structvar.NewView(root, sv.Refs, sv.Locations).Written()
	absent := map[string]bool{}
	for _, path := range zeros {
		if !presentIn(view, path) {
			absent[path.String()] = true
		}
	}
	if len(absent) > 0 {
		root, sv, err = decodeSpecEngineResult(node, locate, absent)
		if err != nil {
			return err
		}
	}

	root.variableProvenance = r.variableProvenance
	root.targetOverrides = r.targetOverrides
	root.inlinedReferences = r.inlinedReferences
	*r = *root
	r.store(sv)
	return nil
}

// decodeSpecEngineResult decodes the engine's JSON document node with the locations locate gives.
// A path in absent has none of its own and gets the locations of the nearest value above it.
func decodeSpecEngineResult(node *yaml.Node, locate func(*structpath.PathNode) []diag.Location, absent map[string]bool) (*Root, *structvar.StructVar, error) {
	var root Root
	// The engine reported what the files got wrong.
	sv, _, err := structvar.DecodeYAMLNode("", node, &root, func(path *structpath.PathNode, _ []diag.Location) []diag.Location {
		locs := locate(path)
		if len(locs) > 0 || !absent[path.String()] {
			return locs
		}
		for p := path.Parent(); p != nil && len(locs) == 0; p = p.Parent() {
			locs = locate(p)
		}
		return locs
	})
	return &root, sv, err
}

// zeroScalars appends the paths of the zero scalars (false, 0, "") in the JSON document node to out.
func zeroScalars(node *yaml.Node, path *structpath.PathNode, out *[]*structpath.PathNode) {
	switch node.Kind {
	case yaml.MappingNode:
		for i := 0; i+1 < len(node.Content); i += 2 {
			zeroScalars(node.Content[i+1], structpath.NewStringKey(path, node.Content[i].Value), out)
		}
	case yaml.SequenceNode:
		for i, e := range node.Content {
			zeroScalars(e, structpath.NewIndex(path, i), out)
		}
	case yaml.ScalarNode:
		switch node.Value {
		case "", "0", "false", "0.0":
			if path != nil {
				*out = append(*out, path)
			}
		}
	default:
	}
}

// presentIn reports whether the value at path is an entry of its parent in view: a zero that the
// view does not show is still found by a lookup.
func presentIn(view structvar.View, path *structpath.PathNode) bool {
	key, ok := path.StringKey()
	if !ok {
		return true
	}
	for k := range view.Lookup(path.Parent()).MapItems() {
		if k == key {
			return true
		}
	}
	return false
}
