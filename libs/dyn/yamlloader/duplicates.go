package yamlloader

import (
	"fmt"

	"github.com/databricks/cli/libs/diag"
	"go.yaml.in/yaml/v4"
)

// duplicateKey is a key that repeats an earlier key of the same mapping.
type duplicateKey struct {
	key, first *yaml.Node
}

func (d duplicateKey) summary() string {
	return fmt.Sprintf("duplicate key %q (first defined at line %d, column %d)", d.key.Value, d.first.Line, d.first.Column)
}

func (d duplicateKey) location(path string) diag.Location {
	return diag.Location{File: path, Line: d.key.Line, Column: d.key.Column}
}

// duplicateKeyWarnings returns a warning for every duplicate key. YAML requires
// keys to be unique; duplicates are warnings, not errors, because earlier
// releases accepted them silently (the last value is used).
func duplicateKeyWarnings(path string, dups []duplicateKey) diag.Diagnostics {
	var diags diag.Diagnostics
	for _, d := range dups {
		// A literal: Warningf cannot set the ID, detail and location.
		diags = append(diags, diag.Diagnostic{
			ID:        diag.YAMLDuplicateKey,
			Severity:  diag.Warning,
			Summary:   d.summary() + "; the last value is used",
			Detail:    "YAML requires keys to be unique. A future release will reject duplicate keys.",
			Locations: []diag.Location{d.location(path)},
		})
	}
	return diags
}

// findDuplicateKeys appends the duplicate keys of every mapping under node.
//
// Only string and null keys are compared: the others are rejected when the
// mapping is loaded, and repeated merge keys ('<<') have their own error.
// Aliases are not followed, so a mapping reused through aliases is reported
// once, at its definition.
func findDuplicateKeys(node *yaml.Node, dups []duplicateKey) []duplicateKey {
	if node.Kind == yaml.AliasNode {
		return dups
	}
	if node.Kind == yaml.MappingNode {
		firstKeys := make(map[string]*yaml.Node)
		for i := 0; i < len(node.Content); i += 2 {
			key := node.Content[i]
			if key.Kind != yaml.ScalarNode || (key.ShortTag() != "!!str" && key.ShortTag() != "!!null") {
				continue
			}
			if first, ok := firstKeys[key.Value]; ok {
				dups = append(dups, duplicateKey{key: key, first: first})
			} else {
				firstKeys[key.Value] = key
			}
		}
	}
	for _, child := range node.Content {
		dups = findDuplicateKeys(child, dups)
	}
	return dups
}
