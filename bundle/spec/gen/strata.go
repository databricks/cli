package main

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/databricks/cli/bundle/spec/dspec"
)

// strata.go places the rounds of reference resolution among the post nodes, so that a rule reads
// resolved values (spec §0: reading a field is reading its final value, and
// final(F) = rewrite(resolve(default(input(F))))).
//
// A reference names a value of bundle, workspace or the variables (ref_policy). The nodes of those
// values, and every node they read, are the early stratum: they run before the rounds, because the
// rounds read what they make. All other nodes are the late stratum: they run after the rounds, on a
// config whose references are resolved, and no reference can name what they write.
//
// An early node cannot wait for the rounds, and the values it reads are the ones references name,
// in any order the user chose. So the early stratum is evaluated on demand:
//   - an early node resolves the strings it reads that no node owns when it starts, and the string
//     it owns too unless a rewrite rewrites it (see withPrelude);
//   - a lookup of a reference runs the node of the value it names first (ensureRef);
//   - an early node without a key runs once (state.ran) and runs the nodes it reads first, so a
//     node that a lookup starts early still finds its inputs final.
// A node with a key (one run per map entry) is not started on demand: it keeps its place in the
// order of the stratum.

// refSource reports whether a node pattern is a value a reference can name, or holds one.
func refSource(pattern string) bool {
	for _, root := range append([]string{"variables"}, refRoots...) {
		if pattern == root || strings.HasPrefix(pattern, root+".") {
			return true
		}
	}
	return false
}

// strata splits the ordered post nodes into the early and the late stratum, each in its order. deps
// are the nodes each node runs after (orderNodes).
func (c *compiler) strata(post []*nodeRules, deps map[string][]string) (early, late []*nodeRules) {
	in := map[string]bool{}
	var mark func(pattern string)
	mark = func(pattern string) {
		if in[pattern] {
			return
		}
		in[pattern] = true
		for _, d := range deps[pattern] {
			mark(d)
		}
	}
	for _, n := range post {
		// a step that writes a value a reference can name runs before the rounds too
		if refSource(n.pattern) || n.step != nil && slices.ContainsFunc(n.writes, refSource) {
			mark(n.pattern)
		}
	}
	c.once = map[string]int{}
	for _, n := range post {
		if !in[n.pattern] {
			late = append(late, n)
			continue
		}
		early = append(early, n)
		if _, slots, _ := c.nodePath(n.pattern); len(slots) == 0 {
			c.once[n.pattern] = len(c.once)
		}
	}
	return early, late
}

// withPrelude adds to the function of an early node the statements that make it safe to run on
// demand (see the file comment). body is the node's function as compileNode wrote it.
func (c *compiler) withPrelude(n *nodeRules, body string, early []*nodeRules, deps map[string][]string) string {
	if n.phase != phasePost || !slices.Contains(early, n) {
		return body
	}
	// A step has no path of its own: it only runs once, after the nodes it reads.
	path := &ppath{}
	if n.step == nil {
		var err error
		if path, _, err = c.nodePath(n.pattern); err != nil {
			panic(err)
		}
	}
	curAnchors = c.anchorsOf(path)
	defer func() { curAnchors = nil }()
	var pre strings.Builder
	if i, once := c.once[n.pattern]; once {
		fmt.Fprintf(&pre, "\tif s.ran[%d] {\n\t\treturn\n\t}\n\ts.ran[%d] = true\n", i, i)
		for _, d := range slices.Sorted(slices.Values(deps[n.pattern])) {
			if _, ok := c.once[d]; ok {
				fmt.Fprintf(&pre, "\ts.%s()\n", fnName(&nodeRules{pattern: d, phase: phasePost}))
			}
		}
	}
	for _, shape := range slices.Sorted(maps.Keys(n.strReads)) {
		p := n.strReads[shape]
		// a string in a map or a list is not resolved here: the node has no key for it at its start
		if len(p.keyArgs()) > 0 || shape == path.shape() || slices.ContainsFunc(early, func(o *nodeRules) bool { return o.pattern == shape }) {
			continue
		}
		fmt.Fprintf(&pre, "\t%s()\n", c.resolveFunc(p))
	}
	// The node's own string is resolved at the start only when no rewrite rewrites it. A rewrite of an
	// early node runs on the text as written and the result is resolved after it, as the mutators
	// that Go runs before its resolution do (prepend_workspace_prefix.go leaves a path that starts
	// with a reference without the prefix, and the spec's ws_prefix has that clause).
	hasRewrite := slices.ContainsFunc(n.rules, func(r dspec.Result) bool { return r.Rule.Kind == "rewrite" })
	if path.leaf != nil && path.leaf.Kind == KString && !hasRewrite {
		fmt.Fprintf(&pre, "\t%s(%s)\n", c.resolveFunc(path), argList(path.keyArgs()...))
	}
	if pre.Len() == 0 {
		return body
	}
	head := "func (s *state) " + fnName(n) + "("
	at := strings.Index(body, head)
	open := strings.Index(body[at:], "{\n")
	if at < 0 || open < 0 {
		panic("no function header in the body of node " + n.pattern)
	}
	cut := at + open + 2
	return body[:cut] + pre.String() + body[cut:]
}

// ensureFunc writes ensureRef: the node that makes the value at a bundle or workspace path runs
// before a reference reads the value. Only a node that runs once is started this way.
func (c *compiler) ensureFunc(early []*nodeRules) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "// onceNodes is the number of nodes that run once (state.ran).\nconst onceNodes = %d\n\n", len(c.once))
	fmt.Fprintf(&sb, "// keyCaches is the number of maps whose sorted keys the state keeps (state.keys).\nconst keyCaches = %d\n\n", c.keyCaches)
	sb.WriteString("// ensureRef runs the node of the value a reference names, when it has not run yet, so the\n")
	sb.WriteString("// reference reads the final value whatever the order of the nodes.\n")
	sb.WriteString("func (s *state) ensureRef(path string) {\n\tswitch path {\n")
	for _, n := range early {
		if _, once := c.once[n.pattern]; !once || n.pattern == "variables" || !refSource(n.pattern) {
			continue
		}
		fmt.Fprintf(&sb, "\tcase %q:\n\t\ts.%s()\n", n.pattern, fnName(n))
	}
	sb.WriteString("\t}\n}\n\n")
	return sb.String()
}
