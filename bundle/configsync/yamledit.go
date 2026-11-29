package configsync

import (
	"fmt"
	"slices"
	"strings"

	"github.com/databricks/cli/libs/structs/structpath"
	"go.yaml.in/yaml/v4"
)

// yamlStop says where a walk along a path ended.
type yamlStop int

const (
	// yamlFound: the path leads to a node.
	yamlFound yamlStop = iota
	// yamlMissing: the container at depth has nothing at the next part of the path.
	yamlMissing
	// yamlNull: the node at depth is null where the path needs a container.
	yamlNull
	// yamlScalar: the node at depth is another scalar where the path needs a container.
	yamlScalar
)

// yamlWalk is how far a path leads into a document. A walk follows aliases into their
// anchors, so an edit through an alias changes every place that shares the anchor.
type yamlWalk struct {
	stop yamlStop
	// depth is the number of path parts followed.
	depth int
	// node is the node at the path if found, else the node depth parts lead to, with
	// its alias followed.
	node *yaml.Node
	// parent is the container holding node and key its mapping key, if any.
	parent, key *yaml.Node
	// shared reports an alias or an anchored node among the containers the walk went
	// through, or at node if it stopped there: content other places reuse.
	shared bool
}

func walkYAMLPath(root *yaml.Node, path *structpath.PatternNode) yamlWalk {
	w := yamlWalk{node: root}
	for _, part := range path.AsSlice() {
		if w.node.Kind == yaml.AliasNode {
			w.node = w.node.Alias
			w.shared = true
		}
		if w.node.Anchor != "" {
			w.shared = true
		}
		if w.node.Kind == yaml.ScalarNode {
			w.stop = yamlScalar
			if w.node.ShortTag() == "!!null" {
				w.stop = yamlNull
			}
			return w
		}
		child, key := yamlChild(w.node, (*structpath.PathNode)(part))
		if child == nil {
			w.stop = yamlMissing
			return w
		}
		w.parent, w.key, w.node = w.node, key, child
		w.depth++
	}
	return w
}

// yamlPathError is an edit that the document does not allow at a path.
type yamlPathError struct {
	op     OperationType
	path   string
	reason string
	// notFound marks a path that leads to nothing in the document.
	notFound bool
}

func (e *yamlPathError) Error() string {
	return fmt.Sprintf("op %s %s: %s", e.op, e.path, e.reason)
}

// walkError explains why a walk that did not reach the last part's container stopped.
func walkError(op OperationType, path *structpath.PatternNode, w yamlWalk) error {
	if w.stop == yamlMissing {
		return &yamlPathError{op, path.String(), fmt.Sprintf("parent path %s does not exist", path.Prefix(w.depth+1)), true}
	}
	return &yamlPathError{op, path.String(), "unexpected yaml node: scalar can not be a container", false}
}

// leafError explains why container has nothing at the last part of path.
func leafError(op OperationType, path *structpath.PatternNode, container *yaml.Node) error {
	verb, prefix := "replaced", "set"
	if op == OperationRemove {
		verb, prefix = "removed", "remove"
	}
	key, isKey := path.StringKey()
	index, isIndex := path.Index()
	switch {
	case container.Kind == yaml.MappingNode && isKey:
		return &yamlPathError{op, path.String(), fmt.Sprintf("key %s does not exist and can not be %s", key, verb), true}
	case container.Kind == yaml.SequenceNode && isIndex:
		return &yamlPathError{op, path.String(), fmt.Sprintf("%s index key out of bounds (idx %d, len %d)", prefix, index, len(container.Content)), false}
	}
	return &yamlPathError{op, path.String(), fmt.Sprintf("can not address %s in a %s", path, yamlKindName(container)), false}
}

func yamlKindName(node *yaml.Node) string {
	if node.Kind == yaml.SequenceNode {
		return "sequence"
	}
	return "mapping"
}

// yamlValue encodes value as a node with no style of its own, so the encoder writes it
// as it writes any new value.
func yamlValue(value any) (*yaml.Node, error) {
	var node yaml.Node
	if err := node.Encode(value); err != nil {
		return nil, err
	}
	clearYAMLStyle(&node)
	quoteWhitespaceOnlyLines(&node)
	return &node, nil
}

func clearYAMLStyle(node *yaml.Node) {
	node.Style = 0
	for _, child := range node.Content {
		clearYAMLStyle(child)
	}
}

// addYAML adds value at path as an RFC 6902 add does: it replaces a key the mapping
// writes, inserts at a sequence index and appends for [*]. It creates no ancestors.
func addYAML(doc *yaml.Node, path *structpath.PatternNode, value any) error {
	w := walkYAMLPath(doc.Content[0], path)
	container := w.node
	switch {
	case w.stop == yamlFound && w.key != nil:
		// A key the file writes as null is absent from the merged config, so its change
		// arrives as an add. Replacing a value that is or holds an anchor would leave its
		// aliases dangling.
		if hasAnchor(w.node) {
			key, _ := path.StringKey()
			return &yamlPathError{OperationAdd, path.String(), fmt.Sprintf("key %s already exists and can not be added", key), false}
		}
		return setYAMLChild(w.parent, w.node, value)
	case w.stop == yamlFound:
		container = w.parent
	case w.stop != yamlMissing || w.depth < path.Len()-1:
		return walkError(OperationAdd, path, w)
	}
	node, err := yamlValue(value)
	if err != nil {
		return err
	}
	if reason := addYAMLChild(container, path, node); reason != "" {
		return &yamlPathError{OperationAdd, path.String(), reason, false}
	}
	return nil
}

// addYAMLChild adds node to container at the last part of path, returning why it cannot.
func addYAMLChild(container *yaml.Node, path *structpath.PatternNode, node *yaml.Node) string {
	key, isKey := path.StringKey()
	index, isIndex := path.Index()
	switch {
	case container.Kind == yaml.MappingNode && isKey:
		container.Content = append(container.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key}, node)
	case container.Kind == yaml.SequenceNode && path.BracketStar():
		container.Content = append(container.Content, node)
	case container.Kind == yaml.SequenceNode && isIndex && index <= len(container.Content):
		container.Content = slices.Insert(container.Content, index, node)
	case container.Kind == yaml.SequenceNode && isIndex:
		return fmt.Sprintf("add index key out of bounds (idx %d, len %d)", index, len(container.Content))
	default:
		return fmt.Sprintf("can not add %s to a %s", path, yamlKindName(container))
	}
	return ""
}

func setYAMLChild(container, child *yaml.Node, value any) error {
	node, err := yamlValue(value)
	if err != nil {
		return err
	}
	container.Content[slices.Index(container.Content, child)] = node
	return nil
}

// replaceYAML replaces the node at path with value.
func replaceYAML(doc *yaml.Node, path *structpath.PatternNode, value any) error {
	w := walkYAMLPath(doc.Content[0], path)
	switch {
	case w.stop == yamlFound:
	case w.stop == yamlMissing && w.depth == path.Len()-1:
		return leafError(OperationReplace, path, w.node)
	default:
		return walkError(OperationReplace, path, w)
	}
	moveDroppedAnchors(doc, w.node, nil)
	return setYAMLChild(w.parent, w.node, value)
}

// removeYAML removes the node at path, with its key in a mapping.
func removeYAML(doc *yaml.Node, path *structpath.PatternNode) error {
	w := walkYAMLPath(doc.Content[0], path)
	switch {
	case w.stop == yamlFound:
	case w.stop == yamlMissing && w.depth == path.Len()-1:
		return leafError(OperationRemove, path, w.node)
	default:
		return walkError(OperationRemove, path, w)
	}
	moveDroppedAnchors(doc, w.node, w.key)
	end := slices.Index(w.parent.Content, w.node) + 1
	start := end - 1
	if w.key != nil {
		start--
	}
	w.parent.Content = slices.Delete(w.parent.Content, start, end)
	return nil
}

// addThroughNullAncestor adds value at path by replacing its null ancestor with the
// containers the path needs. It reports false when no null ancestor can be replaced
// safely, such as one shared through an anchor.
func addThroughNullAncestor(doc *yaml.Node, path *structpath.PatternNode, value any) (bool, error) {
	w := walkYAMLPath(doc.Content[0], path)
	if w.stop != yamlNull || w.shared {
		return false, nil
	}
	nested, ok := nestYAMLValue(path, w.depth, value)
	if !ok {
		return false, nil
	}
	replacement, err := yamlValue(nested)
	if err != nil {
		return false, err
	}
	current := w.node
	replacement.HeadComment = current.HeadComment
	replacement.FootComment = current.FootComment
	// Block containers cannot carry the scalar's inline comment themselves.
	if current.LineComment != "" {
		if w.key != nil {
			w.key.LineComment = strings.TrimSpace(w.key.LineComment + "\n" + current.LineComment)
		} else {
			replacement.HeadComment = strings.TrimSpace(replacement.HeadComment + "\n" + current.LineComment)
		}
	}
	*current = *replacement
	return true, nil
}

// addMissingAncestors adds value at path by creating the ancestors the path lacks.
func addMissingAncestors(doc *yaml.Node, path *structpath.PatternNode, value any) (bool, error) {
	w := walkYAMLPath(doc.Content[0], path)
	if w.stop != yamlMissing || w.depth >= path.Len()-1 {
		return false, nil
	}
	nested, ok := nestYAMLValue(path, w.depth+1, value)
	if !ok {
		return false, nil
	}
	node, err := yamlValue(nested)
	if err != nil {
		return false, err
	}
	return addYAMLChild(w.node, path.Prefix(w.depth+1), node) == "", nil
}

// nestYAMLValue wraps value in the containers that the parts of path from depth on
// address. Only the first element of a new sequence can be addressed.
func nestYAMLValue(path *structpath.PatternNode, depth int, value any) (any, bool) {
	for node := path; node.Len() > depth; node = node.Parent() {
		key, isKey := node.StringKey()
		index, isIndex := node.Index()
		switch {
		case isKey:
			value = map[string]any{key: value}
		case node.BracketStar(), isIndex && index == 0:
			value = []any{value}
		default:
			return nil, false
		}
	}
	return value, true
}
