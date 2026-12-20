package interp

import (
	"maps"
	"math"
	"regexp"
	"strconv"
	"strings"

	"github.com/databricks/cli/bundle/spec/dspec"
)

// maxDepth bounds nested lets and function calls. A rule that recurses without a path cycle is a
// spec error; the bound turns it into a failure instead of a stack overflow.
const maxDepth = 200

// ctx is the environment an expression is evaluated in.
type ctx struct {
	in *Interp
	// field is the concrete path the rule belongs to; hasField is false in a let or a function.
	field    path
	hasField bool
	// dot is the value of "." (absent when there is none).
	dot *Value
	// bind holds the names that are not paths: function parameters, macro variables and the context
	// names key, type and field.
	bind map[string]*Value
	// named holds the context names that are paths: res (the enclosing resource) and task (the
	// enclosing task). res.git_source reads that field of the resource.
	named map[string]path
	// input is true in an input rule: a path read is as written (no default, resolve or xform).
	input bool
	// phase is the phase of the rule being evaluated (input rules only read it).
	phase phase
	depth int
}

// with returns a copy of c with more bindings. A child shares the field, dot and mode of c.
func (c *ctx) with(bind map[string]*Value) *ctx {
	n := *c
	n.bind = make(map[string]*Value, len(c.bind)+len(bind))
	maps.Copy(n.bind, c.bind)
	maps.Copy(n.bind, bind)
	return &n
}

// eval evaluates e. Absent is the missing value; a failure is a value (LANG "Effects and failure").
func (c *ctx) eval(e dspec.Expr) *Value {
	switch e := e.(type) {
	case *dspec.Lit:
		return litValue(e)
	case *dspec.Name:
		return c.name(e.Name)
	case dspec.This:
		if c.dot == nil {
			return Abs
		}
		return c.dot
	case *dspec.ThisField:
		return c.dot.Get(e.Name)
	case *dspec.Sibling:
		if !c.hasField || len(c.field) == 0 {
			return Abs
		}
		return c.pathValue(c.field[:len(c.field)-1].with(seg{Key: e.Name}))
	case *dspec.Select:
		if hasWild(e.X) {
			return mapWild(c.eval(e.X), func(x *Value) *Value { return x.Get(e.Name) })
		}
		return c.selectValue(e)
	case *dspec.Index:
		if hasWild(e.X) {
			key := c.eval(e.I)
			s, isIdx, ok := segOf(key)
			if !ok {
				return Fail("index is not a key or an element number: " + key.String())
			}
			return mapWild(c.eval(e.X), func(x *Value) *Value { return indexValue(x, s, isIdx) })
		}
		return c.selectValue(e)
	case *dspec.Wild:
		if hasWild(e.X) {
			// X is itself the list of the values a * matched: the children of each one, in order.
			xs := c.eval(e.X)
			if xs.IsFail() {
				return xs
			}
			out := &Value{K: list}
			for _, x := range xs.Elems {
				out.Elems = append(out.Elems, children(x)...)
			}
			return out
		}
		return c.wildValue(e.X)
	case *dspec.Accessor:
		return c.accessor(e)
	case *dspec.Macro:
		return c.macro(e)
	case *dspec.Call:
		return c.call(e)
	case *dspec.Unary:
		return unary(e.Op, c.eval(e.X))
	case *dspec.Binary:
		return c.binary(e)
	case *dspec.Ternary:
		cond := c.eval(e.C)
		if cond.IsFail() {
			return cond
		}
		b, ok := cond.V.(bool)
		if !ok || cond.K != scalar {
			return Fail("condition of ?: is not a bool: " + cond.String())
		}
		if b {
			return c.eval(e.T)
		}
		return c.eval(e.F)
	case *dspec.ListLit:
		out := &Value{K: list}
		for _, x := range e.Elems {
			out.Elems = append(out.Elems, c.eval(x))
		}
		return out
	case *dspec.MapLit:
		out := NewMap()
		for i, k := range e.Keys {
			out.Set(k, c.eval(e.Vals[i]))
		}
		return out
	}
	return Fail("unsupported expression")
}

// litValue is a literal. A string literal is raw: its text is taken as written between the quotes
// (LANG: "\\" is the regex \\, one backslash).
func litValue(l *dspec.Lit) *Value {
	switch l.Kind {
	case dspec.LitStr:
		return Str(strings.Trim(l.Text, `"`))
	case dspec.LitBool:
		return Bool(l.Text == "true")
	case dspec.LitAbsent:
		return Abs
	default:
	}
	if n, err := strconv.ParseInt(l.Text, 10, 64); err == nil {
		return Int(n)
	}
	f, err := strconv.ParseFloat(l.Text, 64)
	if err != nil {
		return Fail("bad number " + l.Text)
	}
	return Float(f)
}

// name resolves a bare name: a binding, a let, an effect, or else the root of a path.
func (c *ctx) name(n string) *Value {
	if v, ok := c.bind[n]; ok {
		return v
	}
	if p, ok := c.named[n]; ok {
		return c.pathValue(p)
	}
	if d, ok := c.in.lets[n]; ok {
		return c.in.evalDef(c, d)
	}
	if v, ok := c.in.effectValue(n); ok {
		return v
	}
	// An upper-case word is an enum literal (LANG literals: ENUM_NAME), not a root of the config.
	if enumName.MatchString(n) {
		return Str(n)
	}
	return c.pathValue(path{{Key: n}})
}

// enumName is an enum literal: an upper-case word with digits and underscores.
var enumName = regexp.MustCompile(`^[A-Z][A-Z0-9_]*$`)

// isPathRoot reports whether a bare name starts a path, not a binding, let or effect.
func (c *ctx) isPathRoot(n string) bool {
	if _, ok := c.bind[n]; ok {
		return false
	}
	if _, ok := c.in.lets[n]; ok {
		return false
	}
	return !c.in.isEffect(n)
}

// pathValue is the value of a concrete path: its as-written value in an input rule, else its final
// value (LANG "Reading a path in an expression = reading its FINAL value").
func (c *ctx) pathValue(p path) *Value {
	if d, ok := c.in.lets[p.String()]; ok {
		return c.in.evalDef(c, d)
	}
	// A managed field has no written value (the CLI sets it, a user value is rejected), so an input
	// rule reads the CLI's value: the target merge reads bundle.target.
	if c.input && !c.in.isManaged(p) {
		return c.in.written(p)
	}
	return c.in.final(p)
}

// isManaged reports whether a managed rule of the active stage sets the field p.
func (in *Interp) isManaged(p path) bool {
	return len(in.matching(p, "managed")) > 0
}

// refPath says whether e is a path: a root name, or a field or index of a path. For a path it
// returns the path. Otherwise it returns the value of e.
func (c *ctx) refPath(e dspec.Expr) (path, bool, *Value) {
	switch e := e.(type) {
	case *dspec.Name:
		if _, bound := c.bind[e.Name]; !bound {
			if p, ok := c.named[e.Name]; ok {
				return p, true, nil
			}
		}
		if c.isPathRoot(e.Name) {
			return path{{Key: e.Name}}, true, nil
		}
	case *dspec.Select:
		p, ok, v := c.refPath(e.X)
		if ok {
			return p.with(seg{Key: e.Name}), true, nil
		}
		return nil, false, v.Get(e.Name)
	case *dspec.Index:
		// .[k] is an entry of this value, as .k is: it is read from ".", not by the path of the field.
		if _, isThis := e.X.(dspec.This); isThis {
			key := c.eval(e.I)
			if key.IsFail() {
				return nil, false, key
			}
			s, isIdx, ok := segOf(key)
			if !ok || c.dot == nil {
				return nil, false, Abs
			}
			return nil, false, indexValue(c.dot, s, isIdx)
		}
		p, ok, v := c.refPath(e.X)
		key := c.eval(e.I)
		if key.IsFail() {
			return nil, false, key
		}
		s, isIdx, ok2 := segOf(key)
		if !ok2 {
			return nil, false, Fail("index is not a key or an element number: " + key.String())
		}
		if ok {
			return p.with(s), true, nil
		}
		if v.IsFail() {
			return nil, false, v
		}
		return nil, false, indexValue(v, s, isIdx)
	case dspec.This:
		if c.hasField {
			return c.field, true, nil
		}
	}
	return nil, false, c.eval(e)
}

// segOf makes the path step for an index key: a string is a map key, an int an element number.
func segOf(key *Value) (seg, bool, bool) {
	if key.K != scalar {
		return seg{}, false, false
	}
	switch v := key.V.(type) {
	case string:
		return seg{Key: v}, false, true
	case int64:
		return seg{Idx: int(v), IsIdx: true}, true, true
	}
	return seg{}, false, false
}

func indexValue(v *Value, s seg, isIdx bool) *Value {
	if v.K == absent {
		return Abs
	}
	if isIdx {
		if v.K == list && s.Idx >= 0 && s.Idx < len(v.Elems) {
			return v.Elems[s.Idx]
		}
		return Abs
	}
	return v.Get(s.Key)
}

// selectValue is X.name or X[i] for a path or for a value.
func (c *ctx) selectValue(e dspec.Expr) *Value {
	p, ok, v := c.refPath(e)
	if ok {
		return c.pathValue(p)
	}
	return v
}

// hasWild reports whether a path expression has a * or [*] step: its value is the list of the matched
// values (LANG "A path with * or [*] evaluates to the list of matched values").
func hasWild(e dspec.Expr) bool {
	switch e := e.(type) {
	case *dspec.Wild:
		return true
	case *dspec.Select:
		return hasWild(e.X)
	case *dspec.Index:
		return hasWild(e.X)
	}
	return false
}

// mapWild applies a step to every value a * matched; a value that does not have the step is left out.
func mapWild(xs *Value, step func(*Value) *Value) *Value {
	if xs.IsFail() {
		return xs
	}
	out := &Value{K: list}
	for _, x := range xs.Elems {
		if v := step(x); v.IsFail() || v.IsSet() {
			out.Elems = append(out.Elems, v)
		}
	}
	return out
}

// children are the values of a map or the elements of a list.
func children(v *Value) []*Value {
	switch v.K {
	case mapv:
		out := make([]*Value, 0, len(v.Keys))
		for _, k := range v.Keys {
			out = append(out, v.Fields[k])
		}
		return out
	case list:
		return v.Elems
	default:
	}
	return nil
}

// wildValue is X.* or X[*] (LANG: a path with * evaluates to the list of matched values).
func (c *ctx) wildValue(x dspec.Expr) *Value {
	container := c.eval(x)
	if container.IsFail() {
		return container
	}
	out := &Value{K: list}
	switch container.K {
	case mapv:
		for _, k := range container.Keys {
			out.Elems = append(out.Elems, container.Fields[k])
		}
	case list:
		out.Elems = append(out.Elems, container.Elems...)
	default:
	}
	return out
}

// accessor is X@userconfig (as a file wrote it) or X@resolved (after default and resolve).
func (c *ctx) accessor(e *dspec.Accessor) *Value {
	var p path
	var ok bool
	var v *Value
	// The accessor is of a field, so .x and ..x name the fields x of this value and of the same map.
	switch x := e.X.(type) {
	case dspec.This:
		p, ok = c.field, c.hasField
	case *dspec.ThisField:
		p, ok = c.field.with(seg{Key: x.Name}), c.hasField
	case *dspec.Sibling:
		if c.hasField && len(c.field) > 0 {
			p, ok = c.field[:len(c.field)-1].with(seg{Key: x.Name}), true
		}
	default:
		p, ok, v = c.refPath(e.X)
	}
	if !ok && v == nil {
		v = c.eval(e.X)
	}
	if ok {
		switch {
		case e.Name != "userconfig":
			return c.in.resolved(p)
		case c.input:
			return c.in.written(p)
		}
		return c.in.userValue(p)
	}
	if e.Name == "resolved" {
		return v
	}
	if v.IsFail() || v.K == absent || v.Loc.File == "" || v.Null {
		return v.absentOrFail()
	}
	// as written: a string whose references were resolved is its text before that
	if v.K == scalar && v.Raw != "" && v.V != v.Raw {
		c := *v
		c.V = v.Raw
		return &c
	}
	return v
}

// absentOrFail is a failure kept as it is, and any other value as absent (a value a rule wrote has
// no location, so its @userconfig is absent).
func (v *Value) absentOrFail() *Value {
	if v.IsFail() {
		return v
	}
	return Abs
}

// call evaluates f(args): a function of the FUNCTIONS section, else a builtin.
func (c *ctx) call(e *dspec.Call) *Value {
	if d, ok := c.in.funcs[e.Name]; ok {
		if len(d.Params) != len(e.Args) {
			return Fail("wrong number of arguments to " + e.Name)
		}
		if c.depth >= maxDepth {
			return Fail("recursion too deep in " + e.Name)
		}
		// An argument that is a path is passed as the path: the body reads its fields, and their
		// accessors, as it reads any path (has_compute(task) reads task.new_cluster@userconfig). Any
		// other argument is passed as its value.
		bind := map[string]*Value{}
		named := map[string]path{}
		for i, p := range d.Params {
			if ap, ok := c.argPath(e.Args[i]); ok {
				named[p] = ap
				continue
			}
			bind[p] = c.eval(e.Args[i])
		}
		fc := &ctx{in: c.in, bind: bind, named: named, input: c.input, phase: c.phase, depth: c.depth + 1}
		return c.in.evalDef(fc, d)
	}
	return c.in.builtin(c, e.Name, e.Args)
}

// argPath is the path an argument names, when it is one: a name, or a field or an element of a path.
// "." is not passed as a path: in a default or a fill it is the input value, not the field.
func (c *ctx) argPath(e dspec.Expr) (path, bool) {
	switch e.(type) {
	case *dspec.Name, *dspec.Select, *dspec.Index:
		if hasWild(e) || c.input {
			return nil, false
		}
		p, ok, _ := c.refPath(e)
		if ok {
			if _, isLet := c.in.lets[p.String()]; isLet {
				return nil, false
			}
		}
		return p, ok
	}
	return nil, false
}

// evalDef evaluates the body of a let or a function in c, with a memoized parse.
func (in *Interp) evalDef(c *ctx, d dspec.Def) *Value {
	if c.depth >= maxDepth {
		return Fail("recursion too deep in " + d.Name)
	}
	if v, ok := in.given[d.Name]; ok {
		return v
	}
	if d.Name == "bundle_root" && in.rootKnown {
		// the bundle folder is found once (L1), from the working directory
		return Str(in.dir)
	}
	ex, err := in.parse(d.Expr)
	if err != nil {
		return Fail("unsupported: " + d.Name + " does not parse: " + err.Error())
	}
	cc := *c
	cc.depth = c.depth + 1
	return cc.eval(ex)
}

// macro evaluates xs.name(v, body) over a list. A map is an error: LANG macros apply to lists.
func (c *ctx) macro(e *dspec.Macro) *Value {
	xs := c.eval(e.X)
	if xs.IsFail() {
		return xs
	}
	// Over an absent list the tests are the ones of an empty list (all holds, exists does not), and
	// the lists a macro makes are absent: a field that is not written is not an empty list.
	if xs.K == absent {
		switch e.Name {
		case "all":
			return Bool(true)
		case "exists", "exists_one":
			return Bool(false)
		}
		return Abs
	}
	if xs.K != list {
		return Fail("macro " + e.Name + " needs a list, got " + xs.String())
	}
	elems := xs.Elems
	body := func(x *Value) *Value { return c.with(map[string]*Value{e.Var: x}).eval(e.Body) }
	switch e.Name {
	case "all", "exists", "exists_one":
		n := 0
		for _, x := range elems {
			b := body(x)
			if b.IsFail() {
				return b
			}
			t, ok := boolOf(b)
			if !ok {
				return Fail("macro " + e.Name + " body is not a bool: " + b.String())
			}
			if t {
				n++
			} else if e.Name == "all" {
				return Bool(false)
			}
		}
		switch e.Name {
		case "all":
			return Bool(true)
		case "exists":
			return Bool(n > 0)
		}
		return Bool(n == 1)
	case "filter":
		out := &Value{K: list}
		for _, x := range elems {
			b := body(x)
			if b.IsFail() {
				return b
			}
			t, ok := boolOf(b)
			if !ok {
				return Fail("filter body is not a bool: " + b.String())
			}
			if t {
				out.Elems = append(out.Elems, x)
			}
		}
		return out
	case "map", "flat_map":
		out := &Value{K: list}
		for _, x := range elems {
			b := body(x)
			if b.IsFail() {
				return b
			}
			if e.Name == "map" {
				if b.IsSet() {
					out.Elems = append(out.Elems, b)
				}
				continue
			}
			if b.K != list {
				if b.K == absent {
					continue
				}
				return Fail("flat_map body is not a list: " + b.String())
			}
			out.Elems = append(out.Elems, b.Elems...)
		}
		return out
	case "closure":
		return c.closure(e, elems)
	}
	return Fail("unsupported: macro " + e.Name)
}

// closure is xs.closure(v, e) (LANG): every element v of the result is applied to e, a list; the
// results not seen before are added, until nothing new is added. Discovery order is kept.
func (c *ctx) closure(e *dspec.Macro, start []*Value) *Value {
	out := &Value{K: list}
	seen := map[string]bool{}
	add := func(x *Value) bool {
		k := x.String()
		if seen[k] {
			return false
		}
		seen[k] = true
		out.Elems = append(out.Elems, x)
		return true
	}
	for _, x := range start {
		add(x)
	}
	for i := 0; i < len(out.Elems); i++ {
		r := c.with(map[string]*Value{e.Var: out.Elems[i]}).eval(e.Body)
		if r.IsFail() {
			return r
		}
		if r.K == absent {
			continue
		}
		if r.K != list {
			return Fail("closure body is not a list: " + r.String())
		}
		for _, x := range r.Elems {
			add(x)
		}
	}
	return out
}

// boolOf reads a bool scalar.
func boolOf(v *Value) (bool, bool) {
	if v.K != scalar {
		return false, false
	}
	b, ok := v.V.(bool)
	return b, ok
}

// unary is ! and unary minus. An absent operand is absent; a failure is passed on.
func unary(op string, x *Value) *Value {
	if x.IsFail() {
		return x
	}
	switch op {
	case "!":
		b, ok := boolOf(x)
		if !ok {
			if x.K == absent {
				return Abs
			}
			return Fail("! needs a bool: " + x.String())
		}
		return Bool(!b)
	case "-":
		switch n := x.V.(type) {
		case int64:
			return Int(-n)
		case float64:
			return Float(-n)
		}
		if x.K == absent {
			return Abs
		}
		return Fail("- needs a number: " + x.String())
	}
	return Fail("unsupported operator " + op)
}

// binary evaluates a binary operator. && and || short-circuit; ?? does not catch a failure.
func (c *ctx) binary(e *dspec.Binary) *Value {
	switch e.Op {
	case "&&", "||":
		l := c.eval(e.L)
		if l.IsFail() {
			return l
		}
		lb, ok := boolOf(l)
		if !ok {
			return Fail(e.Op + " needs bools: " + l.String())
		}
		if (e.Op == "&&" && !lb) || (e.Op == "||" && lb) {
			return Bool(lb)
		}
		r := c.eval(e.R)
		if r.IsFail() {
			return r
		}
		rb, ok := boolOf(r)
		if !ok {
			return Fail(e.Op + " needs bools: " + r.String())
		}
		return Bool(rb)
	case "??":
		l := c.eval(e.L)
		if l.IsFail() || l.IsSet() {
			return l
		}
		return c.eval(e.R)
	}
	l := c.eval(e.L)
	r := c.eval(e.R)
	return binaryOp(e.Op, l, r)
}

// binaryOp is the operator on two evaluated operands.
func binaryOp(op string, l, r *Value) *Value {
	if l.IsFail() {
		return l
	}
	if r.IsFail() {
		return r
	}
	switch op {
	case "==":
		return Bool(Equal(l, r))
	case "!=":
		return Bool(!Equal(l, r))
	case "in":
		return contains(l, r)
	case "<", "<=", ">", ">=":
		c, ok := compare(l, r)
		if !ok {
			return Fail("cannot compare " + l.String() + " and " + r.String())
		}
		switch op {
		case "<":
			return Bool(c < 0)
		case "<=":
			return Bool(c <= 0)
		case ">":
			return Bool(c > 0)
		}
		return Bool(c >= 0)
	}
	// Arithmetic and concatenation: an absent operand makes the result absent.
	if l.K == absent || r.K == absent {
		return Abs
	}
	// "/" on two strings joins paths (the spec's abs(root) / name).
	if op == "/" && l.K == scalar && r.K == scalar {
		ls, lstr := l.V.(string)
		rs, rstr := r.V.(string)
		if lstr && rstr {
			return Str(pathJoin(ls, rs))
		}
	}
	if op == "+" && l.K == list && r.K == list {
		return &Value{K: list, Elems: append(append([]*Value{}, l.Elems...), r.Elems...)}
	}
	if op == "+" {
		ls, lok := l.Text()
		rs, rok := r.Text()
		if lok && rok {
			_, lstr := l.V.(string)
			_, rstr := r.V.(string)
			if lstr || rstr {
				return Str(ls + rs)
			}
		}
	}
	ln, lok := number(l)
	rn, rok := number(r)
	if !lok || !rok {
		return Fail("operator " + op + " needs numbers or strings: " + l.String() + ", " + r.String())
	}
	li, lint := l.V.(int64)
	ri, rint := r.V.(int64)
	if lint && rint {
		switch op {
		case "+":
			return Int(li + ri)
		case "-":
			return Int(li - ri)
		case "*":
			return Int(li * ri)
		case "/":
			if ri == 0 {
				return Fail("division by zero")
			}
			return Int(li / ri)
		}
	}
	switch op {
	case "+":
		return Float(ln + rn)
	case "-":
		return Float(ln - rn)
	case "*":
		return Float(ln * rn)
	case "/":
		return Float(ln / rn)
	}
	return Fail("unsupported operator " + op)
}

func number(v *Value) (float64, bool) {
	switch n := v.V.(type) {
	case int64:
		return float64(n), true
	case float64:
		return n, true
	}
	return 0, false
}

// compare orders two scalars of one kind, or two lists element-wise; a longer list is greater on a
// tie (LANG precise definitions 5).
func compare(l, r *Value) (int, bool) {
	if l.K == list && r.K == list {
		for i := 0; i < len(l.Elems) && i < len(r.Elems); i++ {
			c, ok := compare(l.Elems[i], r.Elems[i])
			if !ok {
				return 0, false
			}
			if c != 0 {
				return c, true
			}
		}
		switch {
		case len(l.Elems) < len(r.Elems):
			return -1, true
		case len(l.Elems) > len(r.Elems):
			return 1, true
		}
		return 0, true
	}
	if l.K != scalar || r.K != scalar {
		return 0, false
	}
	if ls, ok := l.V.(string); ok {
		rs, ok := r.V.(string)
		if !ok {
			return 0, false
		}
		return strings.Compare(ls, rs), true
	}
	ln, lok := number(l)
	rn, rok := number(r)
	if !lok || !rok {
		return 0, false
	}
	switch {
	case ln < rn:
		return -1, true
	case ln > rn:
		return 1, true
	case math.IsNaN(ln) || math.IsNaN(rn):
		return 0, false
	}
	return 0, true
}

// contains is l in r: an element of a list, or a key of a map.
func contains(l, r *Value) *Value {
	switch r.K {
	case list:
		for _, x := range r.Elems {
			if Equal(l, x) {
				return Bool(true)
			}
		}
		return Bool(false)
	case mapv:
		s, ok := l.Text()
		if !ok {
			return Bool(false)
		}
		_, has := r.Fields[s]
		return Bool(has)
	case absent:
		return Abs
	default:
	}
	return Fail("in needs a list or a map: " + r.String())
}
