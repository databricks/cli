package yamlutil

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"

	"go.yaml.in/yaml/v4"
)

// Saver writes a tree built with the constructors of this package as a YAML file.
type Saver struct {
	// Styles maps a mapping key to the style of its value and everything below it.
	Styles map[string]yaml.Style
}

// Save writes root to filename, creating the directories on the way. It refuses
// to overwrite an existing file unless force is set.
func (s Saver) Save(root *yaml.Node, filename string, force bool) error {
	err := os.MkdirAll(filepath.Dir(filename), 0o755)
	if err != nil {
		return err
	}

	info, err := os.Stat(filename)
	if err == nil {
		if info.IsDir() {
			return fmt.Errorf("%s is a directory", filename)
		}
		if !force {
			return fmt.Errorf("%s already exists. Use --force to overwrite", filename)
		}
	}

	file, err := os.Create(filename)
	if err != nil {
		return err
	}
	defer file.Close()

	return s.Encode(file, root)
}

// Encode writes root to w.
func (s Saver) Encode(w io.Writer, root *yaml.Node) error {
	return Encode(w, s.styled(root, 0))
}

// styled returns a copy of n to hand to the encoder: without tags, so that the
// encoder does not print them, and with the style of each node set.
func (s Saver) styled(n *yaml.Node, style yaml.Style) *yaml.Node {
	switch n.Kind {
	case yaml.MappingNode:
		out := &yaml.Node{Kind: yaml.MappingNode, Style: style}
		for i := 0; i+1 < len(n.Content); i += 2 {
			key := n.Content[i].Value
			valueStyle := style
			if custom, ok := s.Styles[key]; ok {
				valueStyle = custom
			}
			out.Content = append(out.Content,
				&yaml.Node{Kind: yaml.ScalarNode, Value: key, Style: style},
				s.styled(n.Content[i+1], valueStyle),
			)
		}
		return out
	case yaml.SequenceNode:
		out := &yaml.Node{Kind: yaml.SequenceNode, Style: style}
		for _, item := range n.Content {
			out.Content = append(out.Content, s.styled(item, style))
		}
		return out
	case yaml.ScalarNode:
		// A string that reads as another scalar type is quoted to stay a string.
		if n.Tag == tagStr && looksLikeOtherScalar(n.Value) {
			style = yaml.DoubleQuotedStyle
		}
		return &yaml.Node{Kind: yaml.ScalarNode, Value: n.Value, Style: style}
	default:
		// Only the constructors of this package build the tree.
		panic(fmt.Sprintf("invalid node kind: %d", n.Kind))
	}
}

func looksLikeOtherScalar(s string) bool {
	switch s {
	case "true", "false", "":
		return true
	}
	if _, err := strconv.ParseInt(s, 0, 64); err == nil {
		return true
	}
	_, err := strconv.ParseFloat(s, 64)
	return err == nil
}
