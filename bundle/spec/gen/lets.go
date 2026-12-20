package main

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/databricks/cli/bundle/spec/dspec"
)

// A let is inlined where it is named, so a rule that names sync.root five times computed it five
// times, for every entry of its node. A let whose value is a scalar or a list of strings and whose
// expression names nothing of the rule that uses it (no ".", key, res, task or macro variable) is
// compiled once instead, as a method that keeps its value.
//
// The value is kept as long as nothing it reads may have changed. The state counts the writes under
// each field of the root (state.ver), and the writes it cannot place (state.epoch: a step, a round
// of reference resolution, the start of a phase). A let reads fields of some roots; its value is
// kept with the sum of their counts, and computed again when the sum has moved. The effects (the
// environment, the file system, the user, git) do not change during a load.

// closedLet is a let compiled as a method.
type closedLet struct {
	ok     bool
	fn, ty string
	// the reads of the let's expression, which each node that names the let reads too
	reads, preReads, refReads map[string]bool
	strReads                  map[string]*ppath
}

// memoTypes are the value types a let method keeps.
var memoTypes = []string{"string", "bool", "int64", "float64", "[]string", "any"}

// letVal is the value of a let named in scope sc: the call of its method when it is closed, else
// its expression compiled in the scope.
func (c *compiler) letVal(name string, d dspec.Def, sc *scope) (val, error) {
	body, err := dspec.ParseExpr(d.Expr, c.known)
	if err != nil {
		return val{}, fmt.Errorf("let %s: %w", name, err)
	}
	l := c.closedLetOf(name, body)
	if !l.ok {
		return c.eval(body, sc)
	}
	// reads may be nil outside a node (a test compiles an expression alone)
	if c.reads != nil {
		maps.Copy(c.reads, l.reads)
		maps.Copy(c.preReads, l.preReads)
		maps.Copy(c.refReads, l.refReads)
	}
	if c.strReads != nil {
		maps.Copy(c.strReads, l.strReads)
	}
	return val{opt: "s." + l.fn + "()", ty: l.ty}, nil
}

// closedLetOf compiles a let in a scope with nothing of a rule in it. When that fails, or the value
// is not one a method keeps (a path, the keys of a map, an effect), the let is not closed and
// everything the attempt emitted is taken back.
func (c *compiler) closedLetOf(name string, body dspec.Expr) *closedLet {
	if l, ok := c.closedLets[name]; ok {
		return l
	}
	// a let that names itself, directly or not, finds this entry and is inlined
	l := &closedLet{}
	c.closedLets[name] = l

	saved := *c
	savedAnchors := curAnchors
	var v val
	closed := c.attempt(func() bool {
		c.reads, c.preReads, c.refReads, c.strReads = map[string]bool{}, map[string]bool{}, map[string]bool{}, map[string]*ppath{}
		c.defaultSet = false
		curAnchors = nil
		var err error
		v, err = c.eval(body, &scope{vars: map[string]val{}})
		curAnchors = savedAnchors
		return err == nil && plainValue(v)
	})
	if !closed {
		return l
	}
	l.reads, l.preReads, l.refReads, l.strReads = c.reads, c.preReads, c.refReads, c.strReads
	c.reads, c.preReads, c.refReads, c.strReads, c.defaultSet = saved.reads, saved.preReads, saved.refReads, saved.strReads, saved.defaultSet

	// the roots the value reads: the first name of every path
	roots := map[string]bool{}
	for _, set := range []map[string]bool{l.reads, l.preReads} {
		for shape := range set {
			first, _, _ := strings.Cut(shape, ".")
			roots[first] = true
		}
	}
	stamp := "s.epoch"
	root := c.schema.Units["config.Root"]
	var stampSb98 strings.Builder
	for _, r := range slices.Sorted(maps.Keys(roots)) {
		fmt.Fprintf(&stampSb98, " + uint64(s.ver[%s])", c.emitterConst(root, fieldByJSON(root, r)))
	}
	stamp += stampSb98.String()
	l.ok, l.ty = true, v.ty
	field := "let_" + strings.ReplaceAll(name, ".", "_")
	l.fn = field
	c.letFields = append(c.letFields, fmt.Sprintf("%s letMemo[%s]", field, v.ty))
	c.methods = append(c.methods, fmt.Sprintf("// %s is the let %s (spec line %d).\nfunc (s *state) %s() rt.Opt[%s] {\n\tstamp := %s\n\tm := &s.lets.%s\n\tif m.ok && m.stamp == stamp {\n\t\treturn m.v\n\t}\n\tv := %s\n\t*m = letMemo[%s]{ok: true, stamp: stamp, v: v}\n\treturn v\n}\n\n",
		field, name, c.lets[name].Line, field, v.ty, stamp, field, c.opt(v), v.ty))
	return l
}

// plainValue reports whether a compiled value is a Go expression of a scalar or of a list of strings:
// not a path, the keys of a map, an effect or an absent literal.
func plainValue(v val) bool {
	return v.path == nil && !v.keys && !v.null && v.effect == "" && v.elemMeta == "" && v.opt != "" && slices.Contains(memoTypes, v.ty)
}

// attempt runs f, and when f reports false takes back what the compiler emitted in it: the methods,
// their names, and the lets compiled as methods on the way (they are compiled again where they are
// named next).
func (c *compiler) attempt(f func() bool) bool {
	before := maps.Clone(c.closedLets)
	saved := *c
	c.getters, c.emitted, c.usedNames = maps.Clone(c.getters), maps.Clone(c.emitted), maps.Clone(c.usedNames)
	c.regexps, c.helpers, c.preLists = maps.Clone(c.regexps), maps.Clone(c.helpers), maps.Clone(c.preLists)
	if f() {
		return true
	}
	*c = saved
	c.closedLets = before
	return false
}

// A function is inlined where it is called, with each argument written where the body names its
// parameter. An argument that the body names twice was computed twice, and a call inside it four
// times. boundCall compiles the call as a helper method instead, when an argument is not trivial and
// its parameter is named more than once: the method takes that argument as a Go parameter, so it is
// computed once. The other arguments are inlined as before, which keeps a path a path and leaves an
// argument that only one branch reads to that branch.
func (c *compiler) boundCall(name string, d dspec.Def, body dspec.Expr, args []val, sc *scope) (val, bool) {
	vars := map[string]val{}
	maps.Copy(vars, sc.vars)
	inner := *sc
	inner.vars = vars
	inner.locals = slices.Clone(sc.locals)
	var params, passed []string
	for i, p := range d.Params {
		a := args[i]
		vars[p] = a
		trivial := strings.Count(a.opt, "(") <= 3 && !textHasAny(a.opt, costly) && !strings.Contains(a.opt, "s.fn")
		if !plainValue(a) || trivial || namedTimes(d.Expr, p) < 2 {
			continue
		}
		// named by its depth, so the same call in another rule is the same method
		arg := fmt.Sprintf("arg%d", len(inner.locals))
		vars[p] = val{opt: arg, ty: a.ty}
		decl := fmt.Sprintf("%s rt.Opt[%s]", arg, a.ty)
		inner.locals = append(inner.locals, decl)
		params = append(params, decl)
		passed = append(passed, a.opt)
	}
	if len(params) == 0 {
		return val{}, false
	}
	var out val
	ok := c.attempt(func() bool {
		v, err := c.eval(body, &inner)
		if err != nil || !plainValue(v) {
			return false
		}
		call := c.helper("fn"+camel(name), sc, params, passed, fmt.Sprintf("rt.Opt[%s] {\n\treturn %s\n}\n\n", v.ty, c.opt(v)))
		out = val{opt: call, ty: v.ty}
		return true
	})
	return out, ok
}

var (
	stringLit = regexp.MustCompile(`"[^"]*"`)
	nameToken = regexp.MustCompile(`\.?[A-Za-z_][A-Za-z0-9_]*`)
)

// namedTimes counts how often an expression names a variable: the name as a word of its own, not a
// field after a dot and not text inside a string.
func namedTimes(expr, name string) int {
	n := 0
	for _, tok := range nameToken.FindAllString(stringLit.ReplaceAllString(expr, `""`), -1) {
		if tok == name {
			n++
		}
	}
	return n
}

// stepFuncs writes the functions of the spec that the steps call (//spec:calls) as methods, so a step
// uses the definition of the spec and not a copy of it. Every parameter is a string.
func (c *compiler) stepFuncs() (string, error) {
	var names []string
	for _, st := range stepDecls {
		for _, n := range st.calls {
			if !slices.Contains(names, n) {
				names = append(names, n)
			}
		}
	}
	slices.Sort(names)
	var sb strings.Builder
	for _, name := range names {
		d, ok := c.funcs[name]
		if !ok {
			return "", fmt.Errorf("a step calls %s, which is not a function of the spec", name)
		}
		body, err := dspec.ParseExpr(d.Expr, c.known)
		if err != nil {
			return "", fmt.Errorf("function %s: %w", name, err)
		}
		sc := &scope{vars: map[string]val{}}
		var params []string
		for i, p := range d.Params {
			arg := fmt.Sprintf("arg%d", i)
			sc.vars[p] = val{opt: arg, ty: "string"}
			sc.locals = append(sc.locals, arg+" rt.Opt[string]")
			params = append(params, arg)
		}
		v, err := c.eval(body, sc)
		if err != nil || !plainValue(v) {
			return "", fmt.Errorf("function %s is not compiled for a step: %w", name, err)
		}
		fmt.Fprintf(&sb, "// fn_%s is the function %s of the spec (line %d), for the steps.\nfunc (s *state) fn_%s(%s rt.Opt[string]) rt.Opt[%s] {\n\treturn %s\n}\n\n",
			name, name, d.Line, name, strings.Join(params, ", "), v.ty, c.opt(v))
	}
	return sb.String(), nil
}

// letTypes is the generated type of state.lets: the kept value of every closed let.
func (c *compiler) letTypes() string {
	var sb strings.Builder
	sb.WriteString("// letValues are the kept values of the lets that are compiled as methods (gen/lets.go).\ntype letValues struct {\n")
	for _, f := range c.letFields {
		sb.WriteString("\t" + f + "\n")
	}
	sb.WriteString("}\n\n")
	return sb.String()
}

// touch is the statement that counts a write under the root of p (see the file comment).
func (c *compiler) touch(p *ppath) string {
	return fmt.Sprintf("s.ver[%s]++", c.emitterConst(c.schema.Units["config.Root"], p.segs[0].field))
}
