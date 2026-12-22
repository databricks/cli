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
	var root Root
	// The engine reported what the files got wrong.
	sv, _, err := structvar.DecodeYAMLNode("", node, &root, func(path *structpath.PathNode, _ []diag.Location) []diag.Location {
		return locate(path)
	})
	if err != nil {
		return err
	}
	root.variableProvenance = r.variableProvenance
	root.targetOverrides = r.targetOverrides
	root.inlinedReferences = r.inlinedReferences
	*r = root
	r.store(sv)

	var zeros []*structpath.PathNode
	zeroScalars(node, nil, &zeros)
	view := r.View()
	for _, path := range zeros {
		if view.Lookup(path).IsValid() {
			continue
		}
		var locs []diag.Location
		for p := path.Parent(); p != nil && len(locs) == 0; p = p.Parent() {
			locs = locate(p)
		}
		r.SetLocations(path, locs)
	}
	return nil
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
