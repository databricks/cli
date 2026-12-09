package plantext

import (
	"slices"
	"strings"

	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/libs/structs/structpath"
)

// node is a level of the tree of changed fields. A node with a change is a field;
// a node without one groups the fields below it.
type node struct {
	label    string
	change   *deployplan.ChangeDesc
	children []*node
}

// buildTree arranges the changes that deploy acts on by their path, so that the
// path they share (a task, a cluster) is printed once instead of on every line.
func buildTree(changes deployplan.Changes) *node {
	var paths [][]string
	byPath := map[string]*deployplan.ChangeDesc{}
	for path, change := range changes {
		if change.Action == deployplan.Skip {
			continue
		}
		segments := pathSegments(path)
		paths = append(paths, segments)
		byPath[strings.Join(segments, "\x00")] = change
	}
	slices.SortFunc(paths, compareSegments)

	root := &node{}
	for _, segments := range paths {
		current := root
		for _, label := range segments {
			current = current.child(label)
		}
		current.change = byPath[strings.Join(segments, "\x00")]
	}
	root.collapse()
	return root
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
			c.change = only.change
			c.children = only.children
		}
	}
}

// pathSegments splits a change path into the levels of the tree: a field name
// together with the selectors that follow it, so that "tasks[task_key='a'].x[0]"
// becomes "tasks[task_key='a']" and "x[0]".
func pathSegments(path string) []string {
	parsed, err := structpath.ParsePath(path)
	if err != nil {
		// The planner writes every path with structpath; a path it cannot read
		// back is still shown, as one level.
		return []string{path}
	}
	var segments []string
	prefix := ""
	for _, n := range parsed.AsSlice() {
		full := n.String()
		part := strings.TrimPrefix(full[len(prefix):], ".")
		prefix = full
		if len(segments) == 0 || !strings.HasPrefix(part, "[") {
			segments = append(segments, part)
		} else {
			segments[len(segments)-1] += part
		}
	}
	return segments
}

func compareSegments(a, b []string) int {
	return slices.CompareFunc(a, b, compareNatural)
}

// compareNatural orders strings like strings.Compare, except that a run of digits
// compares as a number, so that "libraries[2]" comes before "libraries[10]".
func compareNatural(a, b string) int {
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
