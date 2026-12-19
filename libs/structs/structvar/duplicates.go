package structvar

import (
	"fmt"

	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/structs/structpath"
	"go.yaml.in/yaml/v4"
)

// duplicateKey is a key that repeats an earlier key of the same mapping.
type duplicateKey struct {
	key, first *yaml.Node

	// path is the configuration path of the key's value; nil when unknown (an
	// empty key is on the way).
	path *structpath.PathNode
}

func (d duplicateKey) summary() string {
	return fmt.Sprintf("duplicate key %q (first defined at line %d, column %d)", d.key.Value, d.first.Line, d.first.Column)
}

func (d duplicateKey) location(file string) diag.Location {
	return diag.Location{File: file, Line: d.key.Line, Column: d.key.Column}
}

// DuplicateKeyWarnings returns a warning for every duplicate key in the parsed YAML
// document node (nil if it is empty). YAML requires keys to be unique; duplicates are
// warnings, not errors, because earlier releases accepted them silently (the last
// value is used).
func DuplicateKeyWarnings(file string, node *yaml.Node) diag.Diagnostics {
	if node == nil {
		return nil
	}
	var diags diag.Diagnostics
	for _, d := range findDuplicateKeys(node, nil, true, nil) {
		w := diag.Diagnostic{
			Severity:  diag.Warning,
			ID:        diag.YAMLDuplicateKey,
			Summary:   d.summary() + "; the last value is used",
			Detail:    "YAML requires keys to be unique. A future release will reject duplicate keys.",
			Locations: []diag.Location{d.location(file)},
		}
		if d.path != nil {
			w.Paths = []*structpath.PathNode{d.path}
		}
		diags = append(diags, w)
	}
	return diags
}

// findDuplicateKeys appends the duplicate keys of every mapping under node, whose
// value is at path (known reports whether it is).
//
// Only string and null keys are compared: the others are rejected when the mapping is
// loaded, and repeated merge keys ('<<') have their own error. The walk does not
// follow aliases, so a mapping reused through aliases is reported once, at its
// definition.
func findDuplicateKeys(node *yaml.Node, path *structpath.PathNode, known bool, dups []duplicateKey) []duplicateKey {
	switch node.Kind {
	case yaml.DocumentNode:
		for _, child := range node.Content {
			dups = findDuplicateKeys(child, path, known, dups)
		}
	case yaml.SequenceNode:
		for i, child := range node.Content {
			dups = findDuplicateKeys(child, structpath.NewIndex(path, i), known, dups)
		}
	case yaml.MappingNode:
		firstKeys := make(map[string]*yaml.Node)
		for i := 0; i+1 < len(node.Content); i += 2 {
			key, value := node.Content[i], node.Content[i+1]
			if key.Kind != yaml.ScalarNode {
				continue
			}
			switch key.ShortTag() {
			case "!!str", "!!null":
			case "!!merge":
				// The merged mappings become part of this one.
				merged := []*yaml.Node{value}
				if value.Kind == yaml.SequenceNode {
					merged = value.Content
				}
				for _, m := range merged {
					dups = findDuplicateKeys(m, path, known, dups)
				}
				continue
			default:
				continue
			}
			// An empty key has no path.
			childKnown := known && key.Value != ""
			childPath := structpath.NewStringKey(path, key.Value)
			if first, ok := firstKeys[key.Value]; ok {
				d := duplicateKey{key: key, first: first}
				if childKnown {
					d.path = childPath
				}
				dups = append(dups, d)
			} else {
				firstKeys[key.Value] = key
			}
			dups = findDuplicateKeys(value, childPath, childKnown, dups)
		}
	case yaml.ScalarNode, yaml.AliasNode, yaml.StreamNode:
		// Scalars have no keys, aliases are not followed, and the decoder returns a
		// document, not a stream.
	}
	return dups
}
