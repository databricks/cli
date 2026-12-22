package config

import (
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/cli/libs/structs/structvar"
)

// SetSpecEngineResult replaces the configuration by a tree of the spec engine (bundle/spec/engine).
//
// encoded is the engine's own JSON encoding of its typed tree, which keeps a zero a file wrote, a
// null, and the text of a reference that is pending in a field that is not a string. It is decoded
// as a file of the bundle is, so the typed configuration, its references and its written zeros are
// the ones the loader gives; locate gives the places each value was written, in place of the
// positions in the JSON text. The provenance of the variables is kept.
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
	return nil
}
