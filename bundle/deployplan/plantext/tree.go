package plantext

import (
	"fmt"
	"slices"
	"strings"

	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/libs/structs/structpath"
)

// node is a level of the tree of changed fields. A node with a change is a field;
// a node without one groups the fields below it. The root carries the change of
// a resource whose whole value changed at once: grants and permissions keep
// their list at the root path.
type node struct {
	label    string
	path     string
	change   *deployplan.ChangeDesc
	children []*node
}

// buildTree arranges the changes that deploy acts on, and with withSkipped also
// the ones it skips, by their path, so that the path they share (a task, a
// cluster) is printed once instead of on every line.
func buildTree(changes deployplan.Changes, withSkipped bool) (*node, error) {
	type field struct {
		path     string
		segments []string
	}
	var fields []field
	for path, change := range changes {
		if change.Action == deployplan.Skip && !withSkipped {
			continue
		}
		segments, err := splitPath(path, func(prefix string) bool {
			// A change to the whole list or map ("tasks") nests the changes to
			// its elements ("tasks[task_key='a'].x") under it.
			c, ok := changes[prefix]
			return ok && (c.Action != deployplan.Skip || withSkipped)
		})
		if err != nil {
			return nil, err
		}
		fields = append(fields, field{path, segments})
	}
	slices.SortFunc(fields, func(a, b field) int {
		return compareSegments(a.segments, b.segments)
	})

	root := &node{}
	for _, f := range fields {
		current := root
		for _, label := range f.segments {
			current = current.child(label)
		}
		current.path = f.path
		current.change = changes[f.path]
	}
	root.collapse()
	return root, nil
}

func (n *node) child(label string) *node {
	for _, c := range n.children {
		if c.label == label {
			return c
		}
	}
	c := &node{label: label}
	n.children = append(n.children, c)
	return c
}

// collapse folds every group that has a single child into that child, so a level
// of indentation appears only where paths branch.
func (n *node) collapse() {
	for _, c := range n.children {
		c.collapse()
		for c.change == nil && len(c.children) == 1 {
			only := c.children[0]
			c.label += "." + only.label
			c.path = only.path
			c.change = only.change
			c.children = only.children
		}
	}
}

// pathSegments splits a change path into the levels of the tree: a field name
// together with the selectors that follow it, so that "tasks[task_key='a'].x[0]"
// becomes "tasks[task_key='a']" and "x[0]". The root path has no segments.
func pathSegments(path string) ([]string, error) {
	return splitPath(path, func(string) bool { return false })
}

// splitPath is pathSegments that also starts a new level at a selector when
// isField says the path before the selector is a field of its own.
func splitPath(path string, isField func(prefix string) bool) ([]string, error) {
	parsed, err := structpath.ParsePath(path)
	if err != nil {
		return nil, fmt.Errorf("parsing change path %q: %w", path, err)
	}
	var segments []string
	prefix := ""
	for _, n := range parsed.AsSlice() {
		before, full := prefix, n.String()
		part := strings.TrimPrefix(full[len(before):], ".")
		prefix = full
		if len(segments) == 0 || !strings.HasPrefix(part, "[") || isField(before) {
			segments = append(segments, part)
		} else {
			segments[len(segments)-1] += part
		}
	}
	return segments, nil
}

func compareSegments(a, b []string) int {
	return slices.CompareFunc(a, b, compareNatural)
}

// compareNatural orders strings like strings.Compare, except that a run of digits
// compares as a number, so that "libraries[2]" comes before "libraries[10]".
// Strings that differ only in leading zeros ("1" and "01") are ordered by
// strings.Compare, so that the order never depends on the input order.
func compareNatural(a, b string) int {
	if c := compareNumbersFirst(a, b); c != 0 {
		return c
	}
	return strings.Compare(a, b)
}

func compareNumbersFirst(a, b string) int {
	for a != "" && b != "" {
		aDigits, bDigits := digitPrefix(a), digitPrefix(b)
		if aDigits > 0 && bDigits > 0 {
			aNumber, bNumber := strings.TrimLeft(a[:aDigits], "0"), strings.TrimLeft(b[:bDigits], "0")
			if len(aNumber) != len(bNumber) {
				return len(aNumber) - len(bNumber)
			}
			if c := strings.Compare(aNumber, bNumber); c != 0 {
				return c
			}
			a, b = a[aDigits:], b[bDigits:]
			continue
		}
		if a[0] != b[0] {
			return int(a[0]) - int(b[0])
		}
		a, b = a[1:], b[1:]
	}
	return len(a) - len(b)
}

func digitPrefix(s string) int {
	n := 0
	for n < len(s) && s[n] >= '0' && s[n] <= '9' {
		n++
	}
	return n
}
