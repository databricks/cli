package yamlloader

import (
	"errors"
	"io"

	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/dyn"
	"go.yaml.in/yaml/v4"
)

// LoadYAML loads a YAML document that the CLI ships, where a duplicate key is
// a bug: it is an error. For documents that users write or generate, use
// LoadYAMLWithDiagnostics.
func LoadYAML(path string, r io.Reader) (dyn.Value, error) {
	node, err := decode(r)
	if err != nil {
		return dyn.InvalidValue, err
	}
	if node == nil {
		return dyn.NilValue, nil
	}
	if dups := findDuplicateKeys(node, dyn.EmptyPath, nil); len(dups) > 0 {
		return dyn.InvalidValue, &LocationError{Loc: dups[0].location(path), Summary: dups[0].summary()}
	}
	return newLoader(path).load(node)
}

// LoadYAMLWithDiagnostics loads a YAML document that a user wrote or generated.
// Duplicate keys are returned as warnings, also when the parsed document fails
// to load; a document that fails to parse has none.
func LoadYAMLWithDiagnostics(path string, r io.Reader) (dyn.Value, diag.Diagnostics, error) {
	node, err := decode(r)
	if err != nil {
		return dyn.InvalidValue, nil, err
	}
	if node == nil {
		return dyn.NilValue, nil, nil
	}
	diags := duplicateKeyWarnings(path, findDuplicateKeys(node, dyn.EmptyPath, nil))
	v, err := newLoader(path).load(node)
	return v, diags, err
}

// decode parses the first YAML document; it returns nil for empty input.
func decode(r io.Reader) (*yaml.Node, error) {
	var node yaml.Node
	err := yaml.NewDecoder(r).Decode(&node)
	if errors.Is(err, io.EOF) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &node, nil
}
