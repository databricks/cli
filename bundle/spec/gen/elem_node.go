package main

import (
	"fmt"
	"strconv"
	"strings"
)

// compileElemNode compiles the checks of the elements of a list of strings, for a header "x[*]": each
// rule runs once per element, with "." the element and its location (file_of reads it). Only checks
// are compiled here; a rule that writes an element is not in the slice.
func (c *compiler) compileElemNode(n *nodeRules) (out string, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("%v", r)
		}
	}()
	field := strings.TrimSuffix(n.pattern, "[*]")
	p, keys, err := c.nodePath(field)
	if err != nil {
		return "", err
	}
	if len(keys) > 0 || p.leaf == nil || !listWithMetas(p) {
		return "", fmt.Errorf("%s: element checks need a list of strings with locations", n.pattern)
	}
	for _, r := range n.rules {
		if r.Rule.Kind != "check" {
			return "", fmt.Errorf("spec line %d: element rules are checks", r.Rule.Line)
		}
	}
	get, metas := c.listGetterCalls(p)
	// The element is named e0 in the generated code, not kv: a macro in a rule loops over kv, and the
	// macro gets e0 and its meta as parameters (scope.elem), so the element stays the outer one.
	elem := val{opt: "e0", ty: "string", elemMeta: "e0Meta"}
	sc := &scope{this: &elem, elem: &elem, vars: map[string]val{}, fieldName: p.segs[len(p.segs)-1].field.JSON, elemPath: strconv.Quote(p.segs[len(p.segs)-1].field.JSON)}

	var body strings.Builder
	fmt.Fprintf(&body, "// %s runs the checks of each element of %s (spec lines", fnName(n), n.pattern)
	for _, r := range n.rules {
		fmt.Fprintf(&body, " %d", r.Rule.Line)
	}
	body.WriteString(").\n")
	fmt.Fprintf(&body, "func (s *state) %s() {\n\txs := %s\n\tms := %s\n", fnName(n), get, metas)
	body.WriteString("\tfor i, e0s := range xs.V {\n\t\te0 := rt.Some(e0s)\n\t\t_ = e0\n\t\te0Meta := metaAt(ms, i)\n\t\t_ = e0Meta\n")
	for _, r := range n.rules {
		code, err := c.compileRule(sc, r)
		if err != nil {
			return "", fmt.Errorf("spec line %d: %w", r.Rule.Line, err)
		}
		body.WriteString(indent(code))
	}
	body.WriteString("\t}\n}\n\n")
	return body.String(), nil
}
