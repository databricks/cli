package configsync

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/tailscale/hujson"
	"go.yaml.in/yaml/v4"
)

// encodeJSON writes a patched .json configuration file as JSON. The patcher edits the
// file as YAML, whose encoder would write block YAML into it. Converting the node tree
// keeps keys in source order and untouched numbers exactly as written.
func encodeJSON(doc *yaml.Node) ([]byte, error) {
	root, err := jsonFromYAMLNode(doc)
	if err != nil {
		return nil, err
	}
	var out bytes.Buffer
	if err := json.Indent(&out, root.Pack(), "", "  "); err != nil {
		return nil, err
	}
	out.WriteByte('\n')
	return out.Bytes(), nil
}

func jsonFromYAMLNode(n *yaml.Node) (hujson.Value, error) {
	switch n.Kind {
	case yaml.DocumentNode:
		if len(n.Content) != 1 {
			return hujson.Value{}, fmt.Errorf("expected one document, found %d", len(n.Content))
		}
		return jsonFromYAMLNode(n.Content[0])
	case yaml.SequenceNode:
		array := &hujson.Array{}
		for _, child := range n.Content {
			value, err := jsonFromYAMLNode(child)
			if err != nil {
				return hujson.Value{}, err
			}
			array.Elements = append(array.Elements, value)
		}
		return hujson.Value{Value: array}, nil
	case yaml.MappingNode:
		object := &hujson.Object{}
		for i := 0; i+1 < len(n.Content); i += 2 {
			value, err := jsonFromYAMLNode(n.Content[i+1])
			if err != nil {
				return hujson.Value{}, err
			}
			// JSON object keys are strings, whatever type YAML resolves the key to.
			name := hujson.Value{Value: hujson.String(n.Content[i].Value)}
			object.Members = append(object.Members, hujson.ObjectMember{Name: name, Value: value})
		}
		return hujson.Value{Value: object}, nil
	case yaml.ScalarNode:
		switch n.ShortTag() {
		case "!!str", "!!timestamp":
			return hujson.Value{Value: hujson.String(n.Value)}, nil
		case "!!null":
			return hujson.Value{Value: hujson.Literal("null")}, nil
		case "!!bool":
			return hujson.Value{Value: hujson.Bool(strings.EqualFold(n.Value, "true"))}, nil
		case "!!int", "!!float":
			if json.Valid([]byte(n.Value)) {
				return hujson.Value{Value: hujson.Literal(n.Value)}, nil
			}
		}
		return hujson.Value{}, fmt.Errorf("cannot write the YAML value %q with tag %s as JSON", n.Value, n.ShortTag())
	case yaml.AliasNode, yaml.StreamNode:
	}
	return hujson.Value{}, fmt.Errorf("cannot write a YAML node of kind %v as JSON", n.Kind)
}
