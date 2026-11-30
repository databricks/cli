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
	// containers are the containers the walk went through, root first.
	containers []*yaml.Node
	// shared reports an alias or an anchored node among the containers the walk went
	// through, or at node if it stopped there: content other places reuse.
	shared bool
	// aliased reports an alias among them. Flow style is cleared along a path only up
	// to its first alias, so the containers past one keep their style.
	aliased bool
}

func walkYAMLPath(root *yaml.Node, path *structpath.PatternNode) yamlWalk {
	w := yamlWalk{node: root}
	for _, part := range path.AsSlice() {
		if w.node.Kind == yaml.AliasNode {
			w.node = w.node.Alias
			w.shared = true
			w.aliased = true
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
		w.containers = append(w.containers, w.node)
		w.parent, w.key, w.node = w.node, key, child
		w.depth++
	}
	return w
}

// yamlPathError is an edit that the document does not allow at a path.
type yamlPathError struct {
	msg string
	// notFound marks a path that leads to nothing in the document.
	notFound bool
}

func (e *yamlPathError) Error() string {
	return e.msg
}

func pathError(op OperationType, path *structpath.PatternNode, notFound bool, format string, args ...any) error {
	return &yamlPathError{fmt.Sprintf("op %s %s: ", op, path) + fmt.Sprintf(format, args...), notFound}
}

// walkError explains why a walk that did not reach the last part's container stopped.
func walkError(op OperationType, path *structpath.PatternNode, w yamlWalk) error {
	if w.stop == yamlMissing {
		return pathError(op, path, true, "parent path %s does not exist", path.Prefix(w.depth+1))
	}
	return pathError(op, path, false, "unexpected yaml node: scalar can not be a container")
}

func yamlKindName(node *yaml.Node) string {
	if node.Kind == yaml.SequenceNode {
		return "sequence"
	}
	return "mapping"
}

// yamlValue encodes value as a node. With plain, the node has no style of its own, so the
// encoder picks one where it lands; otherwise it keeps the styles go-yaml encoded it with.
func yamlValue(value any, plain bool) (*yaml.Node, error) {
	var node yaml.Node
	if err := node.Encode(value); err != nil {
		return nil, err
	}
	if plain {
		walkYAML(&node, func(n *yaml.Node) { n.Style = 0 })
	}
	quoteWhitespaceOnlyLines(&node)
	return &node, nil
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
			return pathError(OperationAdd, path, false, "key %s already exists and can not be added", key)
		}
		return setYAMLChild(w, value)
	case w.stop == yamlFound:
		container = w.parent
	case w.stop != yamlMissing || w.depth < path.Len()-1:
		return walkError(OperationAdd, path, w)
	}
	node, err := yamlValue(value, true)
	if err != nil {
		return err
	}
	return addYAMLChild(container, path, node)
}

// addYAMLChild adds node to container at the last part of path.
func addYAMLChild(container *yaml.Node, path *structpath.PatternNode, node *yaml.Node) error {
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
		return pathError(OperationAdd, path, false, "add index key out of bounds (idx %d, len %d)", index, len(container.Content))
	default:
		return pathError(OperationAdd, path, false, "can not add %s to a %s", path, yamlKindName(container))
	}
	return nil
}

func setYAMLChild(w yamlWalk, value any) error {
	node, err := yamlValue(value, true)
	if err != nil {
		return err
	}
	keepYAMLComments(w, node)
	w.parent.Content[slices.Index(w.parent.Content, w.node)] = node
	return nil
}

// keepYAMLComments gives replacement the comments of the node w found. A scalar or an
// empty container, which go-yaml writes in flow style, stays on its key's line and
// carries that line's comments. A block container starts on the next line, so the old
// inline comment moves to its key, or above it in a sequence. A container in a flow
// container makes the walk's containers block style first, as clearFlowStyleAlongPath
// does after all changes, at indices that removing an earlier element can shift. Past
// an alias, where that stops and the flow style stays, it drops the inline comment:
// go-yaml writes it before the comma after the container, which breaks a nested flow
// mapping.
func keepYAMLComments(w yamlWalk, replacement *yaml.Node) {
	old, key := w.node, w.key
	replacement.HeadComment = old.HeadComment
	replacement.FootComment = old.FootComment
	if w.parent != nil && w.parent.Style&yaml.FlowStyle != 0 && replacement.Kind != yaml.ScalarNode {
		if w.aliased {
			return
		}
		for _, container := range w.containers {
			container.Style &^= yaml.FlowStyle
		}
	}
	switch {
	case len(replacement.Content) == 0 && key != nil:
		replacement.LineComment = strings.TrimSpace(key.LineComment + "\n" + old.LineComment)
		key.LineComment = ""
	case len(replacement.Content) == 0:
		replacement.LineComment = old.LineComment
	case old.LineComment == "":
	case key != nil:
		key.LineComment = strings.TrimSpace(key.LineComment + "\n" + old.LineComment)
	default:
		replacement.HeadComment = strings.TrimSpace(replacement.HeadComment + "\n" + old.LineComment)
	}
}

// findYAMLNode walks to the node at path that a replace or remove drops.
func findYAMLNode(doc *yaml.Node, path *structpath.PatternNode, op OperationType) (yamlWalk, error) {
	w := walkYAMLPath(doc.Content[0], path)
	if w.stop == yamlFound {
		return w, nil
	}
	if w.stop != yamlMissing || w.depth < path.Len()-1 {
		return w, walkError(op, path, w)
	}
	verb, prefix := "replaced", "set"
	if op == OperationRemove {
		verb, prefix = "removed", "remove"
	}
	key, isKey := path.StringKey()
	index, isIndex := path.Index()
	switch {
	case w.node.Kind == yaml.MappingNode && isKey:
		return w, pathError(op, path, true, "key %s does not exist and can not be %s", key, verb)
	case w.node.Kind == yaml.SequenceNode && isIndex:
		return w, pathError(op, path, false, "%s index key out of bounds (idx %d, len %d)", prefix, index, len(w.node.Content))
	}
	return w, pathError(op, path, false, "can not address %s in a %s", path, yamlKindName(w.node))
}

// replaceYAML replaces the node at path with value.
func replaceYAML(doc *yaml.Node, path *structpath.PatternNode, value any) error {
	w, err := findYAMLNode(doc, path, OperationReplace)
	if err != nil {
		return err
	}
	moveDroppedAnchors(doc, w.node, nil)
	return setYAMLChild(w, value)
}

// removeYAML removes the node at path, with its key in a mapping.
func removeYAML(doc *yaml.Node, path *structpath.PatternNode) error {
	w, err := findYAMLNode(doc, path, OperationRemove)
	if err != nil {
		return err
	}
	moveDroppedAnchors(doc, w.node, w.key)
	i := slices.Index(w.parent.Content, w.node)
	start := i
	if w.key != nil {
		start--
	}
	w.parent.Content = slices.Delete(w.parent.Content, start, i+1)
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
	replacement, err := yamlValue(nested, false)
	if err != nil {
		return false, err
	}
	keepYAMLComments(w, replacement)
	*w.node = *replacement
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
	node, err := yamlValue(nested, true)
	if err != nil {
		return false, err
	}
	return addYAMLChild(w.node, path.Prefix(w.depth+1), node) == nil, nil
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
