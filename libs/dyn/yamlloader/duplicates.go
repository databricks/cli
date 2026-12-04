package yamlloader

import (
	"fmt"

	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/dyn"
	"go.yaml.in/yaml/v4"
)

// duplicateKey is a key that repeats an earlier key of the same mapping.
type duplicateKey struct {
	key, first *yaml.Node

	// path is the configuration path of the key's value; nil when an empty
	// key is on the way, since dyn.Path cannot express it.
	path dyn.Path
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
		w := diag.Warningf("%s; the last value is used", d.summary())
		w[0].ID = diag.YAMLDuplicateKey
		w[0].Detail = "YAML requires keys to be unique. A future release will reject duplicate keys."
		w[0].Locations = []diag.Location{d.location(path)}
		if d.path != nil {
			w[0].Paths = dyn.ToStructPaths(d.path)
		}
		diags = diags.Extend(w)
	}
	return diags
}

// findDuplicateKeys appends the duplicate keys of every mapping under node,
// whose value is at path (nil when unknown).
//
// Only string and null keys are compared: the others are rejected when the
// mapping is loaded, and repeated merge keys ('<<') have their own error.
// The walk does not follow aliases, so a mapping reused through aliases is
// reported once, at its definition.
func findDuplicateKeys(node *yaml.Node, path dyn.Path, dups []duplicateKey) []duplicateKey {
	switch node.Kind {
	case yaml.DocumentNode:
		for _, child := range node.Content {
			dups = findDuplicateKeys(child, path, dups)
		}
	case yaml.SequenceNode:
		for i, child := range node.Content {
			var childPath dyn.Path
			if path != nil {
				childPath = path.Append(dyn.Index(i))
			}
			dups = findDuplicateKeys(child, childPath, dups)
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
					dups = findDuplicateKeys(m, path, dups)
				}
				continue
			default:
				continue
			}
			// dyn.Key("") is an index component, so an empty key has no path.
			var valuePath dyn.Path
			if path != nil && key.Value != "" {
				valuePath = path.Append(dyn.Key(key.Value))
			}
			if first, ok := firstKeys[key.Value]; ok {
				dups = append(dups, duplicateKey{key: key, first: first, path: valuePath})
			} else {
				firstKeys[key.Value] = key
			}
			dups = findDuplicateKeys(value, valuePath, dups)
		}
	case yaml.ScalarNode, yaml.AliasNode, yaml.StreamNode:
		// Scalars have no keys, aliases are not followed, and the decoder
		// returns a document, not a stream.
	}
	return dups
}
