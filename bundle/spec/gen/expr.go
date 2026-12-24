package main

import (
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/databricks/cli/bundle/spec/dspec"
)

// scope is what a name can refer to inside a rule: the node's own value, the map key of the node,
// the resource type, and the loop variables of macros.
type scope struct {
	this      *val           // "."; the node's own field value
	key       string         // Go expression of type rt.Opt[string] for "key", or ""
	typ       string         // the resource group for "group", or ""
	parent    *ppath         // the struct the node's field is in, for "..x"
	vars      map[string]val // macro variables
	keyArgs   []string       // key slots in scope, passed to helpers
	fieldName string         // the last name of the node's pattern (tgt[key] of a merge)
	// locals are the parameter declarations of the Go variables a macro body can name (its element),
	// which a helper of an expression inside the body takes too.
	locals []string
	// res and task are the enclosing resource entry and task, for the names "res" and "task" (nil when
	// the node has none).
	res, task *ppath
}

// eval compiles an expression to a val. Path values stay paths; scalars become Go expressions.
func (c *compiler) eval(e dspec.Expr, sc *scope) (val, error) {
	switch x := e.(type) {
	case *dspec.Lit:
		return c.lit(x)
	case dspec.This:
		if sc.this == nil {
			return val{}, errors.New("'.' outside a rule")
		}
		return *sc.this, nil
	case *dspec.ThisField:
		base, err := c.eval(dspec.This{}, sc)
		if err != nil {
			return val{}, err
		}
		return c.selectField(base, x.Name)
	case *dspec.Sibling:
		if sc.parent == nil {
			return val{}, fmt.Errorf("'..%s' outside a map entry", x.Name)
		}
		return c.selectField(val{path: sc.parent}, x.Name)
	case *dspec.Name:
		return c.name(x.Name, sc)
	case *dspec.Select:
		if dotted, ok := dottedName(x); ok {
			if d, ok := c.lets[dotted]; ok {
				return c.letVal(dotted, d, sc)
			}
		}
		base, err := c.eval(x.X, sc)
		if err != nil {
			return val{}, err
		}
		return c.selectField(base, x.Name)
	case *dspec.Index:
		return c.index(x, sc)
	case *dspec.Wild:
		base, err := c.eval(x.X, sc)
		if err != nil {
			return val{}, err
		}
		if base.path == nil || !lastIsMap(base.path) {
			return val{}, errors.New("wildcard of a non-map")
		}
		return c.keysOf(base.path)
	case *dspec.Accessor:
		if x.Name == "resolved" {
			// the value before the field's own rewrite: a rule that reads it runs before that rewrite
			v, err := c.eval(x.X, sc)
			if v.path != nil {
				pre := *v.path
				pre.pre = true
				v.path = &pre
				if l := pre.leaf; err == nil && l != nil && (l.Kind == KInt || l.Kind == KBool || l.Kind == KFloat) && !pre.user {
					// A number or a bool that a file wrote as a reference has no value of its kind
					// until the reference is resolved: the field holds a zero in its place.
					name, perr := c.genPending(&pre)
					if perr != nil {
						return val{}, perr
					}
					cond := fmt.Sprintf("!s.%s(%s)", name, strings.Join(pre.keyArgs(), ", "))
					if v.cond != "" {
						cond = "(" + v.cond + " && " + cond + ")"
					}
					v.cond = cond
				}
			}
			return v, err
		}
		// "@userconfig" is the value as written by a file: present, with a location. A leaf and a
		// struct that is a field are read through the user accessors: a struct a rule dropped is still
		// written, and one a rule made is not. A map or a list keeps its presence (its location is
		// not modeled).
		v, err := c.eval(x.X, sc)
		if v.path != nil && (v.path.leaf != nil || endsAtStructField(v.path)) {
			u := *v.path
			u.user = true
			v.path = &u
		}
		return v, err
	case *dspec.Unary:
		v, err := c.eval(x.X, sc)
		if err != nil {
			return val{}, err
		}
		if x.Op == "!" {
			return rawBool("!" + c.truthy(v)), nil
		}
		return val{}, fmt.Errorf("unary %s is not supported", x.Op)
	case *dspec.Binary:
		return c.binary(x, sc)
	case *dspec.Ternary:
		return c.ternary(x, sc)
	case *dspec.Call:
		return c.call(x, sc)
	case *dspec.Macro:
		return c.macro(x, sc)
	case *dspec.ListLit:
		return c.listLit(x, sc)
	case *dspec.MapLit:
		return val{}, errors.New("a map literal is only a value of a struct default")
	}
	return val{}, fmt.Errorf("unsupported expression %T", e)
}

func boolVal(e string) val { return val{opt: e, ty: "bool"} }

// rawBool is a boolean that is always set, from a Go bool expression. The expression is one operand
// of && and ||: a call, a negation or a parenthesized expression. The operators keep it a Go bool,
// so they stop at the first operand that decides, as the spec's do.
func rawBool(e string) val { return val{opt: "rt.Bool(" + e + ")", ty: "bool", raw: e} }

// opt is the Go expression of v as an rt.Opt value. A path is read through its getter.
func (c *compiler) opt(v val) string {
	if v.null {
		return "rt.Opt[any]{}"
	}
	if v.path != nil {
		get := c.getterCall(v.path)
		if v.cond != "" {
			return fmt.Sprintf("rt.If(%s, %s)", v.cond, get)
		}
		return get
	}
	return v.opt
}

func (c *compiler) lit(x *dspec.Lit) (val, error) {
	switch x.Kind {
	case dspec.LitStr:
		return val{opt: fmt.Sprintf("rt.Some(%s)", goLiteral(x.Text[1:len(x.Text)-1])), ty: "string"}, nil
	case dspec.LitNum:
		if strings.Contains(x.Text, ".") {
			return val{opt: fmt.Sprintf("rt.Some(%s)", x.Text), ty: "float64"}, nil
		}
		return val{opt: fmt.Sprintf("rt.Some(int64(%s))", x.Text), ty: "int64"}, nil
	case dspec.LitBool:
		return boolVal(fmt.Sprintf("rt.Bool(%s)", x.Text)), nil
	case dspec.LitAbsent:
		return val{null: true}, nil
	}
	return val{}, errors.New("literal")
}

var enumName = regexp.MustCompile(`^[A-Z][A-Z0-9_]*$`)

// name resolves a bare name: a context name, a root field, a let, or a macro variable.
func (c *compiler) name(n string, sc *scope) (val, error) {
	if v, ok := sc.vars[n]; ok {
		return v, nil
	}
	switch n {
	case "key":
		if sc.key == "" {
			return val{}, errors.New("key outside a map entry")
		}
		return val{opt: sc.key, ty: "string"}, nil
	case "group":
		if sc.typ == "" {
			return val{}, errors.New("group outside a resource")
		}
		return val{opt: fmt.Sprintf("rt.Some(%q)", sc.typ), ty: "string"}, nil
	case "res":
		if sc.res == nil {
			return val{}, errors.New("res outside a resource")
		}
		return val{path: sc.res}, nil
	case "task":
		if sc.task == nil {
			return val{}, errors.New("task outside a task")
		}
		return val{path: sc.task}, nil
	case "true", "false":
		return boolVal(fmt.Sprintf("rt.Bool(%s)", n)), nil
	case "field":
		// the path of the node's own field as text (LANG.md), as Go writes a path in a message
		if sc.this == nil || sc.this.path == nil {
			return val{}, errors.New("field outside a rule")
		}
		return val{opt: fmt.Sprintf("rt.Some(fieldPath(%s))", c.pathParts(sc)), ty: "string"}, nil
	}
	// an enum name (ENUM_NAME in LANG) is a string literal: config fields are lowercase
	if enumName.MatchString(n) {
		return val{opt: fmt.Sprintf("rt.Some(%q)", n), ty: "string"}, nil
	}
	if n == "me" {
		// workspace.current_user is not a decoded field: the engine sets it. Its path is kept only so
		// that me.<field> reads the engine's value.
		root := c.schema.Units["config.Root"]
		ws := fieldByJSON(root, "workspace")
		cu := fieldByJSON(ws.Unit, "current_user")
		return val{path: &ppath{segs: []pseg{{field: ws, owner: root}, {field: cu, owner: ws.Unit}}, unit: cu.Unit}}, nil
	}
	if h, ok := handBuiltins[n]; ok {
		if h.ty == "bool" {
			return boolVal(h.method + "()"), nil
		}
		return val{opt: h.method + "()", ty: h.ty}, nil
	}
	if d, ok := c.lets[n]; ok {
		return c.letVal(n, d, sc)
	}
	if n == "host" {
		// effect host (spec §6): the resolved workspace host the engine is given
		return val{opt: "s.hostValue()", ty: "string"}, nil
	}
	if n == "user" || n == "git" {
		// effects (spec §6): the engine's input values, read through the effect accessors
		return val{effect: n}, nil
	}
	root := c.schema.Units["config.Root"]
	return c.selectFieldUnit(root, n, sc)
}

// selectFieldUnit is a root field (or any field of a unit) by name, starting from the root.
func (c *compiler) selectFieldUnit(u *Unit, name string, sc *scope) (val, error) {
	f := fieldByJSON(u, name)
	if f == nil {
		return val{}, fmt.Errorf("%s has no field %q in the slice", u.Name, name)
	}
	return val{path: &ppath{segs: []pseg{{field: f, owner: u}}, unit: f.Unit, leaf: leafOf(f)}, ty: fieldTy(f)}, nil
}

// leafOf is the field when it is a scalar. An object, a map or a list is a path, not a leaf.
func leafOf(f *Field) *Field {
	switch f.Kind {
	case KString, KBool, KInt, KFloat, KAny:
		return f
	default:
		// other kinds need no action here
	}
	return nil
}

func fieldByJSON(u *Unit, name string) *Field {
	for _, f := range u.Fields {
		if f.JSON == name {
			return f
		}
	}
	return nil
}

// currentUserKeys are the spec's names for the fields of the current user that the SCIM user carries
// in camel case (iam.User); the spec writes them as the bundle YAML does, in snake case.
var currentUserKeys = map[string]string{"user_name": "userName", "display_name": "displayName"}

// selectField is base.name for a path or a value that is a path.
func (c *compiler) selectField(base val, name string) (val, error) {
	if base.null {
		return val{null: true}, nil
	}
	if base.effect != "" {
		return val{opt: fmt.Sprintf("s.%sField(%q)", base.effect, name), ty: "string"}, nil
	}
	if base.path == nil {
		return val{}, fmt.Errorf("field %s of a scalar", name)
	}
	p := base.path
	if p.unit == nil {
		return val{}, fmt.Errorf("field %s of a leaf path", name)
	}
	if key, ok := currentUserKeys[name]; ok && p.unit.Name == "config.User" {
		name = key
	}
	f := fieldByJSON(p.unit, name)
	if f == nil {
		if c.severalNodes {
			// a rule of several nodes names a field that only some of their types have: on the
			// others it is absent
			return val{null: true}, nil
		}
		return val{}, fmt.Errorf("%s has no field %q in the slice", p.unit.Name, name)
	}
	np := &ppath{segs: append(append([]pseg(nil), p.segs...), pseg{field: f, owner: p.unit}), unit: f.Unit, leaf: leafOf(f)}
	return val{path: np, cond: base.cond, ty: fieldTy(f)}, nil
}

// index is base[k]: a map key of a map path, or a constant key of a map literal let.
func (c *compiler) index(x *dspec.Index, sc *scope) (val, error) {
	if m, ok := x.X.(*dspec.Name); ok {
		if d, ok := c.lets[m.Name]; ok {
			body, err := dspec.ParseExpr(d.Expr, c.known)
			if err == nil {
				if ml, ok := body.(*dspec.MapLit); ok {
					if key, ok := constString(x.I, sc); ok {
						for i, mk := range ml.Keys {
							if mk == key {
								return c.eval(ml.Vals[i], sc)
							}
						}
						return val{null: true}, nil
					}
				}
			}
		}
	}
	base, err := c.eval(x.X, sc)
	if err != nil {
		return val{}, err
	}
	if base.path == nil && base.ty == "[]string" {
		lit, ok := x.I.(*dspec.Lit)
		if !ok || lit.Kind != dspec.LitNum {
			return val{}, errors.New("index of a list needs a literal number")
		}
		return val{opt: fmt.Sprintf("rt.At(%s, %s)", c.opt(base), lit.Text), ty: "string"}, nil
	}
	if base.path == nil && base.ty == "any" {
		k, err := c.eval(x.I, sc)
		if err != nil {
			return val{}, err
		}
		return val{opt: fmt.Sprintf("rt.IndexAny(%s, %s)", c.opt(base), c.opt(k)), ty: "any"}, nil
	}
	if base.path == nil {
		return val{}, errors.New("index of a non-path")
	}
	// A struct is indexed by the name of one of its fields: tgt[key] in the merge rule.
	if base.path.unit != nil && !lastIsMap(base.path) {
		if n, ok := x.I.(*dspec.Name); ok && n.Name == "key" {
			return c.selectField(base, sc.fieldName)
		}
		if name, ok := constString(x.I, sc); ok {
			return c.selectField(base, name)
		}
		return val{}, errors.New("index of a struct by a value")
	}
	if !lastIsMap(base.path) {
		return val{}, errors.New("index of a field that is not a map")
	}
	k, err := c.eval(x.I, sc)
	if err != nil {
		return val{}, err
	}
	p := base.path
	last := p.segs[len(p.segs)-1]
	if last.field == nil || last.field.Kind != KMap {
		return val{}, errors.New("index of a field that is not a map")
	}
	elem := last.field.Elem
	if elem.Kind != KObj {
		// an entry of a map of scalars is read through its getter (map_scalar.go)
		if !plainScalar(elem) {
			return val{}, errors.New("index of a map of plain values that is not a map of scalars")
		}
		sm, err := c.scalarMapOf(p)
		if err != nil {
			return val{}, err
		}
		args := append(append([]string{}, p.keyArgs()...), c.opt(k))
		return val{opt: fmt.Sprintf("s.%s(%s)", sm.get, strings.Join(args, ", ")), ty: fieldTy(elem)}, nil
	}
	np := &ppath{segs: append(append([]pseg(nil), p.segs...), pseg{isKey: true, key: c.opt(k), owner: nil}), unit: elem.Unit}
	return val{path: np, cond: base.cond}, nil
}

// constTypeEq folds type == "lit" and type != "lit" of a node's resource type. It reports the value and
// whether e is such a comparison.
func constTypeEq(e dspec.Expr, sc *scope) (bool, bool) {
	b, ok := e.(*dspec.Binary)
	if !ok || sc.typ == "" || (b.Op != "==" && b.Op != "!=") {
		return false, false
	}
	n, ok := b.L.(*dspec.Name)
	if !ok || n.Name != "group" {
		return false, false
	}
	lit, ok := b.R.(*dspec.Lit)
	if !ok || lit.Kind != dspec.LitStr {
		return false, false
	}
	eq := lit.Text[1:len(lit.Text)-1] == sc.typ
	return eq == (b.Op == "=="), true
}

// keysOf is the wildcard of a map path: its keys, sorted.
// dottedName is a chain of selects on a name ("sync.root"), the name a dotted let is written with.
func dottedName(e dspec.Expr) (string, bool) {
	switch x := e.(type) {
	case *dspec.Name:
		return x.Name, true
	case *dspec.Select:
		if base, ok := dottedName(x.X); ok {
			return base + "." + x.Name, true
		}
	}
	return "", false
}

// constString is the string value of an expression known at generate time: a literal, or the
// resource type of the node.
func constString(e dspec.Expr, sc *scope) (string, bool) {
	switch x := e.(type) {
	case *dspec.Lit:
		if x.Kind == dspec.LitStr {
			return x.Text[1 : len(x.Text)-1], true
		}
	case *dspec.Name:
		if x.Name == "group" && sc.typ != "" {
			return sc.typ, true
		}
	}
	return "", false
}

// lastIsMap is whether a path ends at a map field, whose elements are indexed by key.
func lastIsMap(p *ppath) bool {
	last := p.segs[len(p.segs)-1]
	return !last.isKey && last.field != nil && last.field.Kind == KMap
}

// isMapPath reports whether p is the path of a map: a path by name, or "." of a node whose field is
// a map (the node's own path carries its field as the leaf).
func isMapPath(p *ppath) bool {
	return p != nil && lastIsMap(p) && (p.leaf == nil || p.leaf.Kind == KMap)
}

// keysOf is the wildcard of a map path: its keys.
func (c *compiler) keysOf(p *ppath) (val, error) {
	last := p.segs[len(p.segs)-1]
	if last.field == nil || last.field.Kind != KMap {
		return val{}, errors.New("wildcard of a path that is not a map")
	}
	return val{path: p, keys: true}, nil
}

// ternary is c ? a : b. Paths are selected field by field by the caller; scalars are both evaluated.
func (c *compiler) ternary(x *dspec.Ternary, sc *scope) (val, error) {
	cond, err := c.eval(x.C, sc)
	if err != nil {
		return val{}, err
	}
	a, err := c.eval(x.T, sc)
	if err != nil {
		return val{}, err
	}
	b, err := c.eval(x.F, sc)
	if err != nil {
		return val{}, err
	}
	if isObject(a) || isObject(b) {
		// An object is a path: the branch that is not absent is taken, under the condition.
		if a.null && b.path != nil {
			return val{path: b.path, cond: "!(" + c.truthy(cond) + ")"}, nil
		}
		if b.null && a.path != nil {
			return val{path: a.path, cond: c.truthy(cond)}, nil
		}
		return val{}, errors.New("ternary of two objects is not in the slice")
	}
	ty := a.ty
	if a.null {
		ty = b.ty
	}
	if !b.null && a.ty != "" && b.ty != "" {
		if ty, err = unify(a.ty, b.ty); err != nil {
			return val{}, err
		}
	}
	return val{opt: c.condExpr(sc, c.truthy(cond), c.convTo(a, ty), c.convTo(b, ty), ty), ty: ty}, nil
}

// costly are the calls that make a branch of ?: worth skipping: the effects, the helpers of macros
// and of other branches, and the path functions that allocate.
var costly = []string{"s.macro", "s.cond", "s.stat(", "s.glob(", "s.read(", "rt.Ancestors(", "rt.ReplaceAll(", "rt.Rel(", "rt.Abs("}

// condExpr is cond ? a : b as a Go expression. Go evaluates the arguments of a call, so rt.Cond
// computes both branches; when one is costly the expression is a helper method that computes only
// the branch taken. The expressions have no side effects, so the result is the same.
func (c *compiler) condExpr(sc *scope, cond, a, b, ty string) string {
	if !textHasAny(a, costly) && !textHasAny(b, costly) {
		return fmt.Sprintf("rt.Cond(%s, %s, %s)", cond, a, b)
	}
	body := fmt.Sprintf("rt.Opt[%s] {\n\tif %s {\n\t\treturn %s\n\t}\n\treturn %s\n}\n\n", ty, cond, a, b)
	return c.helper("cond", sc, nil, nil, body)
}

// helper emits a helper method of an expression and returns its call. It takes the slots and the
// anchors of the node, the variables of the macro bodies it is in, and params, with the arguments
// args. body is the method from its result type on. The lets are inlined, so one expression is
// compiled many times: two helpers with the same parameters and body are one method.
func (c *compiler) helper(prefix string, sc *scope, params, args []string, body string) string {
	var ps, as []string
	for _, k := range sc.keyArgs {
		ps = append(ps, slotDecl(k))
		as = append(as, k)
	}
	ps = append(ps, anchorParams()...)
	as = append(as, anchorArgs()...)
	for _, l := range sc.locals {
		name, _, _ := strings.Cut(l, " ")
		ps = append(ps, l)
		as = append(as, name)
	}
	ps = append(ps, params...)
	as = append(as, args...)
	sig := "(" + strings.Join(ps, ", ") + ") " + body
	name, ok := c.helpers[prefix+sig]
	if !ok {
		name = fmt.Sprintf("%s%d", prefix, c.nextID)
		c.nextID++
		if c.helpers == nil {
			c.helpers = map[string]string{}
		}
		c.helpers[prefix+sig] = name
		c.methods = append(c.methods, "func (s *state) "+name+sig)
	}
	return fmt.Sprintf("s.%s(%s)", name, strings.Join(as, ", "))
}

// isObject is whether a value is a struct or map path, which is not a scalar.
func isObject(v val) bool { return v.path != nil && v.path.leaf == nil }

// truthy is the Go bool of a condition; a path condition is its presence and value.
func (c *compiler) truthy(v val) string {
	if v.raw != "" && v.path == nil {
		return v.raw
	}
	return "rt.Truthy(" + c.opt(v) + ")"
}

// unify returns the common type of two scalar types. An absent-or-any value makes the result any.
func unify(a, b string) (string, error) {
	if a == b {
		return a, nil
	}
	if a == "any" || b == "any" {
		return "any", nil
	}
	return "", fmt.Errorf("types %s and %s do not unify", a, b)
}

// convTo is v as an Opt of type ty (only any is a conversion; other types must match).
func (c *compiler) convTo(v val, ty string) string {
	if v.null {
		return "rt.Opt[" + ty + "]{}"
	}
	if v.ty == ty {
		return c.opt(v)
	}
	return "rt.ToAny(" + c.opt(v) + ")"
}

func (c *compiler) binary(x *dspec.Binary, sc *scope) (val, error) {
	// type == "lit" is a constant in a node: a && whose left side is false is false, and its right side
	// (which may name a field of another type, such as res.git_source) is not compiled.
	if x.Op == "&&" {
		if v, ok := constTypeEq(x.L, sc); ok {
			if !v {
				return boolVal("rt.Bool(false)"), nil
			}
			return c.eval(x.R, sc)
		}
	}
	l, err := c.eval(x.L, sc)
	if err != nil {
		return val{}, err
	}
	r, err := c.eval(x.R, sc)
	if err != nil {
		return val{}, err
	}
	switch x.Op {
	case "??":
		if (l.path != nil && l.path.leaf == nil) || (r.path != nil && r.path.leaf == nil) {
			return val{}, errors.New("?? of an object is not in the slice")
		}
		ty, err := unify(l.ty, r.ty)
		if err != nil {
			return val{}, err
		}
		return val{opt: fmt.Sprintf("rt.Or(%s, %s)", c.convTo(l, ty), c.convTo(r, ty)), ty: ty}, nil
	case "&&":
		return rawBool(fmt.Sprintf("(%s && %s)", c.truthy(l), c.truthy(r))), nil
	case "||":
		return rawBool(fmt.Sprintf("(%s || %s)", c.truthy(l), c.truthy(r))), nil
	case "==", "!=":
		if l.null || r.null {
			other := l
			if l.null {
				other = r
			}
			if other.null {
				return boolVal(fmt.Sprintf("rt.Bool(%t)", x.Op == "==")), nil
			}
			return boolVal(fmt.Sprintf("rt.Bool(%t)", x.Op == "!=")), nil
		}
		fn := map[string]string{"==": "rt.Eq", "!=": "rt.Ne"}[x.Op]
		ty, err := unify(l.ty, r.ty)
		if err != nil {
			return val{}, err
		}
		if ty == "any" {
			return val{}, errors.New("comparison of any values is not in the slice")
		}
		return boolVal(fmt.Sprintf("%s(%s, %s)", fn, c.opt(l), c.opt(r))), nil
	case "<", "<=", ">", ">=":
		fn := map[string]string{"<": "rt.Lt", "<=": "rt.Le", ">": "rt.Gt", ">=": "rt.Ge"}[x.Op]
		ty, err := unify(l.ty, r.ty)
		if err != nil {
			return val{}, err
		}
		return boolVal(fmt.Sprintf("%s(%s, %s)", fn, c.convTo(l, ty), c.convTo(r, ty))), nil
	case "in":
		if r.ty != "[]string" {
			return val{}, errors.New("in of a non-list")
		}
		return boolVal(fmt.Sprintf("rt.In(%s, %s)", c.opt(l), c.opt(r))), nil
	case "+":
		if l.ty != "string" || r.ty != "string" {
			return val{}, errors.New("+ of non-strings is not in the slice")
		}
		return val{opt: fmt.Sprintf("rt.Concat(%s, %s)", c.opt(l), c.opt(r)), ty: "string"}, nil
	}
	return val{}, fmt.Errorf("operator %s is not in the slice", x.Op)
}

func (c *compiler) listLit(x *dspec.ListLit, sc *scope) (val, error) {
	if len(x.Elems) == 0 {
		return val{opt: "rt.Some([]string{})", ty: "[]string"}, nil
	}
	var items []string
	for _, e := range x.Elems {
		v, err := c.eval(e, sc)
		if err != nil {
			return val{}, err
		}
		if v.ty != "string" {
			return val{}, errors.New("list literal of non-strings is not in the slice")
		}
		items = append(items, c.opt(v)+".V")
	}
	return val{opt: fmt.Sprintf("rt.Some([]string{%s})", strings.Join(items, ", ")), ty: "[]string"}, nil
}

// call compiles a builtin or an inlined function.
func (c *compiler) call(x *dspec.Call, sc *scope) (val, error) {
	if _, hand := handBuiltins[x.Name]; hand {
		return c.handCall(x, sc)
	}
	if x.Name == "defs" {
		// defs(field) on the node of a field of a struct: the places where the files wrote the key,
		// a key written as null counted (LANG.md, Precise definitions 11). The meta of the field has
		// them. Any other argument needs the definitions by path, which the engine does not keep.
		n, ok := x.Args[0].(*dspec.Name)
		if len(x.Args) != 1 || !ok || n.Name != "field" || sc.this == nil || sc.this.path == nil {
			return val{}, errors.New("defs is compiled for the field of its own node only")
		}
		name, err := c.genWritten(sc.this.path)
		if err != nil {
			return val{}, err
		}
		return val{opt: fmt.Sprintf("rt.Some(s.%s(%s))", name, strings.Join(sc.this.path.keyArgs(), ", ")), ty: "int64"}, nil
	}
	if x.Name == "lookup" {
		// lookup(..lookup) is the engine's, by the key of the variable: the lookup is an effect, and
		// it is asked once every variable has its value (step_variables.go).
		if sc.key == "" {
			return val{}, errors.New("lookup outside a variable")
		}
		return val{opt: fmt.Sprintf("s.lookup(%s)", sc.key), ty: "any"}, nil
	}
	if d, ok := c.funcs[x.Name]; ok {
		body, err := dspec.ParseExpr(d.Expr, c.known)
		if err != nil {
			return val{}, fmt.Errorf("function %s: %w", x.Name, err)
		}
		if len(x.Args) != len(d.Params) {
			return val{}, fmt.Errorf("%s takes %d arguments", x.Name, len(d.Params))
		}
		vars := map[string]val{}
		maps.Copy(vars, sc.vars)
		args := make([]val, len(d.Params))
		for i, p := range d.Params {
			a, err := c.eval(x.Args[i], sc)
			if err != nil {
				return val{}, err
			}
			args[i] = a
			vars[p] = a
		}
		inner := *sc
		inner.vars = vars
		if v, ok := c.boundCall(x.Name, d, body, args, sc); ok {
			return v, nil
		}
		return c.eval(body, &inner)
	}
	args := make([]val, len(x.Args))
	for i, a := range x.Args {
		v, err := c.eval(a, sc)
		if err != nil {
			return val{}, err
		}
		args[i] = v
	}
	opt := func(i int) string { return c.opt(args[i]) }
	need := func(n int) error {
		if len(args) != n {
			return fmt.Errorf("%s takes %d arguments", x.Name, n)
		}
		return nil
	}
	switch x.Name {
	case "fail":
		// a failure value is not modeled: fail(msg) is absent here, so the value it makes is not set.
		// The error Go raises is not reported (LANG: failure values; see the spec-language notes).
		if err := need(1); err != nil {
			return val{}, err
		}
		return val{opt: "rt.Opt[string]{}", ty: "string"}, nil
	case "is_present":
		if err := need(1); err != nil {
			return val{}, err
		}
		if p := args[0].path; p != nil && p.leaf == nil && lastIsMap(p) {
			name, err := c.mapPresentOf(p)
			if err != nil {
				return val{}, err
			}
			return rawBool(fmt.Sprintf("s.%s(%s)", name, strings.Join(p.keyArgs(), ", "))), nil
		}
		if args[0].path != nil {
			return rawBool(c.presence(args[0].path, args[0].cond)), nil
		}
		return boolVal(fmt.Sprintf("rt.IsSet(%s)", opt(0))), nil
	case "env":
		if err := need(1); err != nil {
			return val{}, err
		}
		return val{opt: "s.env(" + opt(0) + ".V)", ty: "string"}, nil
	case "flag":
		if err := need(1); err != nil {
			return val{}, err
		}
		lit, ok := x.Args[0].(*dspec.Lit)
		if !ok || lit.Kind != dspec.LitStr {
			return val{}, errors.New("flag needs a literal name")
		}
		// The engine answers absent for a flag it does not model (only target and var are inputs).
		return val{opt: fmt.Sprintf("s.flag(%s)", goLiteral(lit.Text[1:len(lit.Text)-1])), ty: "string"}, nil
	case "under", "starts_with", "ends_with", "contains", "rel", "trim", "split", "join", "stat", "glob", "read":
		return c.stringBuiltin(x.Name, args)
	case "abs", "dir", "base", "lower", "is_abs", "has_ref", "strip_marks", "slash", "ancestors":
		return c.stringBuiltin(x.Name, args)
	case "is_map", "is_kind":
		// is_kind(x, kind) with a literal kind; is_map(x) is is_kind(x, "map")
		kind := "map"
		if x.Name == "is_kind" {
			if err := need(2); err != nil {
				return val{}, err
			}
			lit, ok := x.Args[1].(*dspec.Lit)
			if !ok || lit.Kind != dspec.LitStr {
				return val{}, errors.New("is_kind needs a literal kind")
			}
			kind = lit.Text[1 : len(lit.Text)-1]
		} else if err := need(1); err != nil {
			return val{}, err
		}
		return boolVal(fmt.Sprintf("rt.Bool(rt.IsKind(%s, %q))", c.opt(args[0]), kind)), nil
	case "to_json":
		if err := need(1); err != nil {
			return val{}, err
		}
		return val{opt: fmt.Sprintf("rt.ToJSON(%s)", c.opt(args[0])), ty: "string"}, nil
	case "file_of":
		// file_of(x): the file a list element was written in (its meta, see listGetterCalls)
		if err := need(1); err != nil {
			return val{}, err
		}
		if p := args[0].path; args[0].elemMeta == "" && p != nil && p.leaf != nil {
			// a scalar: its meta names the file it was written in (fill_pairs.go is not involved; file_meta.go)
			name, err := c.fieldMetaOf(p)
			if err != nil {
				return val{}, err
			}
			return val{opt: fmt.Sprintf("s.fileOf(s.%s(%s))", name, strings.Join(p.keyArgs(), ", ")), ty: "string"}, nil
		}
		if args[0].elemMeta == "" {
			return val{}, errors.New("file_of of a value without a location: only list elements of sync paths and scalars are compiled")
		}
		return val{opt: "s.fileOf(" + args[0].elemMeta + ")", ty: "string"}, nil
	case "matches", "replace":
		return c.regexBuiltin(x.Name, x.Args, args, sc)
	case "exists", "all":
		return val{}, fmt.Errorf("%s is a macro", x.Name)
	case "keys":
		if err := need(1); err != nil {
			return val{}, err
		}
		if !isMapPath(args[0].path) {
			return val{}, errors.New("keys of a non-map")
		}
		return c.keysList(args[0].path)
	case "len":
		if err := need(1); err != nil {
			return val{}, err
		}
		if isMapPath(args[0].path) {
			k, err := c.keysList(args[0].path)
			if err != nil {
				return val{}, err
			}
			return val{opt: fmt.Sprintf("rt.Len(%s)", k.opt), ty: "int64"}, nil
		}
		return val{opt: fmt.Sprintf("rt.Len(%s)", opt(0)), ty: "int64"}, nil
	case "first_present":
		// first_present(a, b, ...) is a ?? b ?? ...
		if len(args) == 0 {
			return val{}, errors.New("first_present needs arguments")
		}
		ty := args[0].ty
		e := c.convTo(args[0], ty)
		for _, a := range args[1:] {
			t, err := unify(ty, a.ty)
			if err != nil {
				return val{}, err
			}
			e = fmt.Sprintf("rt.Or(%s, %s)", c.convTo(val{opt: e, ty: t}, t), c.convTo(a, t))
			ty = t
		}
		return val{opt: e, ty: ty}, nil
	case "first_nonzero":
		// first_nonzero(a, b, ...): the first number that is set and not 0, else the last argument
		if len(args) < 2 {
			return val{}, errors.New("first_nonzero needs two arguments or more")
		}
		ty := args[0].ty
		for _, a := range args[1:] {
			t, err := unify(ty, a.ty)
			if err != nil {
				return val{}, err
			}
			ty = t
		}
		if ty != "int64" && ty != "float64" {
			return val{}, fmt.Errorf("first_nonzero of %s: numbers only", ty)
		}
		parts := make([]string, len(args))
		for i, a := range args {
			parts[i] = c.convTo(a, ty)
		}
		return val{opt: "rt.FirstNonzero(" + strings.Join(parts, ", ") + ")", ty: ty}, nil
	case "sort":
		if err := need(1); err != nil {
			return val{}, err
		}
		if args[0].ty != "[]string" {
			return val{}, errors.New("sort of a value that is not a list of strings")
		}
		return val{opt: "rt.Sort(" + opt(0) + ")", ty: "[]string"}, nil
	case "unique":
		return val{}, errors.New("unique is not in the slice")
	}
	return val{}, fmt.Errorf("builtin %s is not in the slice", x.Name)
}

// presence is the Opt[bool] that a path is set; a conditional path also requires its condition.
func (c *compiler) presence(p *ppath, cond string) string {
	e := fmt.Sprintf("%s(%s)", c.hasFunc(p), strings.Join(p.keyArgs(), ", "))
	if cond != "" {
		return fmt.Sprintf("(%s && %s)", cond, e)
	}
	return e
}

func (c *compiler) stringBuiltin(name string, args []val) (val, error) {
	s := make([]string, len(args))
	for i, a := range args {
		s[i] = c.opt(a)
	}
	switch name {
	case "under":
		return boolVal(fmt.Sprintf("rt.Under(%s, %s)", s[0], s[1])), nil
	case "starts_with":
		return boolVal(fmt.Sprintf("rt.StartsWith(%s, %s)", s[0], s[1])), nil
	case "ends_with":
		return boolVal(fmt.Sprintf("rt.EndsWith(%s, %s)", s[0], s[1])), nil
	case "contains":
		return boolVal(fmt.Sprintf("rt.Contains(%s, %s)", s[0], s[1])), nil
	case "is_abs":
		return boolVal(fmt.Sprintf("rt.IsAbs(%s)", s[0])), nil
	case "has_ref":
		return rawBool(fmt.Sprintf("rt.HasRefText(%s.V)", s[0])), nil
	case "rel":
		return val{opt: fmt.Sprintf("rt.Rel(%s, %s)", s[0], s[1]), ty: "string"}, nil
	case "abs":
		return val{opt: fmt.Sprintf("rt.Abs(%s)", s[0]), ty: "string"}, nil
	case "dir":
		return val{opt: fmt.Sprintf("rt.Dir(%s)", s[0]), ty: "string"}, nil
	case "base":
		return val{opt: fmt.Sprintf("rt.Base(%s)", s[0]), ty: "string"}, nil
	case "lower":
		return val{opt: fmt.Sprintf("rt.Lower(%s)", s[0]), ty: "string"}, nil
	case "strip_marks":
		return val{opt: fmt.Sprintf("rt.StripMarks(%s)", s[0]), ty: "string"}, nil
	case "slash":
		return val{opt: fmt.Sprintf("rt.Slash(%s)", s[0]), ty: "string"}, nil
	case "ancestors":
		return val{opt: fmt.Sprintf("rt.Ancestors(%s)", s[0]), ty: "[]string"}, nil
	case "trim":
		return val{opt: fmt.Sprintf("rt.Trim(%s, %s)", s[0], s[1]), ty: "string"}, nil
	case "split":
		return val{opt: fmt.Sprintf("rt.Split(%s, %s)", s[0], s[1]), ty: "[]string"}, nil
	case "join":
		if args[0].ty != "[]string" {
			return val{}, errors.New("join of a value that is not a list of strings")
		}
		return val{opt: fmt.Sprintf("rt.Join(%s, %s)", s[0], s[1]), ty: "string"}, nil
	case "stat":
		// an effect: the engine reads the file system (state.stat)
		return val{opt: fmt.Sprintf("s.stat(%s)", s[0]), ty: "string"}, nil
	case "glob":
		// an effect: the files that match a pattern (state.glob)
		return val{opt: fmt.Sprintf("s.glob(%s)", s[0]), ty: "[]string"}, nil
	case "read":
		// an effect: the contents of a file, absent when it cannot be read (state.read)
		return val{opt: fmt.Sprintf("s.read(%s)", s[0]), ty: "string"}, nil
	}
	return val{}, fmt.Errorf("%s", name)
}

// regexBuiltin is matches and replace with a literal pattern, compiled once per process by a
// generated sync.OnceValue (a constant, not state).
func (c *compiler) regexBuiltin(name string, argExprs []dspec.Expr, args []val, sc *scope) (val, error) {
	pat, ok := c.constString(argExprs[1], 0)
	if !ok {
		return val{}, fmt.Errorf("%s needs a constant pattern", name)
	}
	re := c.regexpVar(goLiteral(pat))
	s := c.opt(args[0])
	if name == "matches" {
		return boolVal(fmt.Sprintf("rt.Matches(%s, %s())", s, re)), nil
	}
	with, ok := c.constString(argExprs[2], 0)
	if !ok {
		return val{}, errors.New("replace needs a constant replacement")
	}
	return val{opt: fmt.Sprintf("rt.ReplaceAll(%s, %s(), %s)", s, re, goLiteral(with)), ty: "string"}, nil
}

// constString is the value of a string expression that is known when the rules are generated: a
// string literal, a "+" of such values, or a let whose body is one. Spec strings have no escapes, so a
// literal is its text as written.
func (c *compiler) constString(e dspec.Expr, depth int) (string, bool) {
	if depth > 16 {
		return "", false
	}
	switch x := e.(type) {
	case *dspec.Lit:
		if x.Kind != dspec.LitStr {
			return "", false
		}
		return x.Text[1 : len(x.Text)-1], true
	case *dspec.Binary:
		if x.Op != "+" {
			return "", false
		}
		l, ok := c.constString(x.L, depth+1)
		if !ok {
			return "", false
		}
		r, ok := c.constString(x.R, depth+1)
		return l + r, ok
	case *dspec.Name:
		d, ok := c.lets[x.Name]
		if !ok {
			return "", false
		}
		body, err := dspec.ParseExpr(d.Expr, c.known)
		if err != nil {
			return "", false
		}
		return c.constString(body, depth+1)
	default:
		// other expressions are not constant strings
	}
	return "", false
}

// regexpVar names the package variable of a literal pattern.
func (c *compiler) regexpVar(lit string) string {
	for name, l := range c.regexps {
		if l == lit {
			return name
		}
	}
	name := "re" + strconv.Itoa(len(c.regexps)+1)
	c.regexps[name] = lit
	c.regOrd = append(c.regOrd, name)
	return name
}

func (c *compiler) keysList(p *ppath) (val, error) {
	return val{opt: c.keysFunc(p) + "(" + strings.Join(p.keyArgs(), ", ") + ")", ty: "[]string"}, nil
}

// macro compiles xs.all(v, e), xs.exists(v, e) and xs.filter(v, e) for xs a map's wildcard (the
// elements are its paths, one per key) or a list of strings. The body is a helper method that takes
// the key slots in scope and the list, so the generated code has no closures.
func (c *compiler) macro(x *dspec.Macro, sc *scope) (val, error) {
	src, err := c.eval(x.X, sc)
	if err != nil {
		return val{}, err
	}
	var srcOpt, metaOpt string
	var elem val
	// The element variable is named by the depth of the macro, so the body of a macro inside another
	// names both elements (a helper of the inner body takes the outer element as a parameter).
	kv, elemMeta := "kv", "elemMeta"
	if depth := countPrefix(sc.locals, "kv"); depth > 0 {
		kv, elemMeta = fmt.Sprintf("kv_%d", depth), fmt.Sprintf("elemMeta_%d", depth)
	}
	switch {
	case src.keys && src.path != nil:
		// a map of objects, as the wildcard path resources.jobs.* gives: the elements are its values
		srcOpt = c.keysFunc(src.path) + "(" + strings.Join(src.path.keyArgs(), ", ") + ")"
		elemUnit := src.path.segs[len(src.path.segs)-1].field.Elem.Unit
		elem = val{path: &ppath{segs: append(append([]pseg(nil), src.path.segs...), pseg{isKey: true, key: "rt.Some(" + kv + ")"}), unit: elemUnit}}
	case src.path != nil && listWithMetas(src.path):
		// a list of strings that keeps where each element was written: each element carries its meta
		srcOpt, metaOpt = c.listGetterCalls(src.path)
		elem = val{opt: "rt.Some(" + kv + ")", ty: "string", elemMeta: elemMeta}
	case src.ty == "[]string":
		srcOpt = c.opt(src)
		elem = val{opt: "rt.Some(" + kv + ")", ty: "string"}
	default:
		return val{}, fmt.Errorf("%s of a value that is not a list or a map (ty=%q path=%v)", x.Name, src.ty, src.path != nil && src.path.leaf == nil)
	}
	vars := map[string]val{}
	maps.Copy(vars, sc.vars)
	vars[x.Var] = elem
	inner := *sc
	inner.vars = vars
	inner.locals = append(slices.Clone(sc.locals), kv+" string")
	if metaOpt != "" {
		inner.locals = append(inner.locals, elemMeta+" FieldMeta")
	}
	body, err := c.eval(x.Body, &inner)
	if err != nil {
		return val{}, fmt.Errorf("%s body: %w", x.Name, err)
	}
	prefix := "macro" + strings.ToUpper(x.Name[:1]) + x.Name[1:]
	params := []string{"xs rt.Opt[[]string]"}
	args := []string{srcOpt}
	if metaOpt != "" {
		params = append(params, "ms []FieldMeta")
		args = append(args, metaOpt)
	}
	// the loop binds the element's meta only when the body reads it, so no variable is unused
	header := "\tfor _, " + kv + " := range xs.V {\n"
	if metaOpt != "" {
		header = "\tfor i, " + kv + " := range xs.V {\n\t\t" + elemMeta + " := metaAt(ms, i)\n\t\t_ = " + elemMeta + "\n"
	}
	cond := c.opt(body)
	switch x.Name {
	case "all":
		return boolVal(c.helper(prefix, sc, params, args, fmt.Sprintf("rt.Opt[bool] {\n\tif !xs.Ok {\n\t\treturn rt.Opt[bool]{}\n\t}\n%s\t\tif !%s {\n\t\t\treturn rt.Bool(false)\n\t\t}\n\t}\n\treturn rt.Bool(true)\n}\n\n", header, c.truthy(body)))), nil
	case "exists":
		return boolVal(c.helper(prefix, sc, params, args, fmt.Sprintf("rt.Opt[bool] {\n\tif !xs.Ok {\n\t\treturn rt.Opt[bool]{}\n\t}\n%s\t\tif %s {\n\t\t\treturn rt.Bool(true)\n\t\t}\n\t}\n\treturn rt.Bool(false)\n}\n\n", header, c.truthy(body)))), nil
	case "filter":
		if elem.ty != "string" {
			return val{}, errors.New("filter over paths is not in the slice")
		}
		return val{opt: c.helper(prefix, sc, params, args, fmt.Sprintf("rt.Opt[[]string] {\n\tif !xs.Ok {\n\t\treturn rt.Opt[[]string]{}\n\t}\n\tout := []string{}\n%s\t\tif %s {\n\t\t\tout = append(out, "+kv+")\n\t\t}\n\t}\n\treturn rt.Some(out)\n}\n\n", header, c.truthy(body))), ty: "[]string"}, nil
	case "flat_map":
		// flat_map over strings: the body is a list of strings; the lists are joined in order. An
		// absent body makes the whole result absent, as map does.
		if elem.ty != "string" || body.ty != "[]string" {
			return val{}, errors.New("flat_map is only compiled over lists of strings to lists of strings")
		}
		return val{opt: c.helper(prefix, sc, params, args, fmt.Sprintf("rt.Opt[[]string] {\n\tif !xs.Ok {\n\t\treturn rt.Opt[[]string]{}\n\t}\n\tout := []string{}\n%s\t\tv := %s\n\t\tif !v.Ok {\n\t\t\treturn rt.Opt[[]string]{}\n\t\t}\n\t\tout = append(out, v.V...)\n\t}\n\treturn rt.Some(out)\n}\n\n", header, cond)), ty: "[]string"}, nil
	case "map":
		// map over strings: the body is a string; an absent element makes the whole list absent
		if elem.ty != "string" || body.ty != "string" {
			return val{}, errors.New("map is only compiled over lists of strings to strings")
		}
		return val{opt: c.helper(prefix, sc, params, args, fmt.Sprintf("rt.Opt[[]string] {\n\tif !xs.Ok {\n\t\treturn rt.Opt[[]string]{}\n\t}\n\tout := []string{}\n%s\t\tv := %s\n\t\tif !v.Ok {\n\t\t\treturn rt.Opt[[]string]{}\n\t\t}\n\t\tout = append(out, v.V)\n\t}\n\treturn rt.Some(out)\n}\n\n", header, cond)), ty: "[]string"}, nil
	}
	return val{}, fmt.Errorf("macro %s is not in the slice", x.Name)
}

// countPrefix is the number of strings that start with prefix.
func countPrefix(xs []string, prefix string) int {
	n := 0
	for _, x := range xs {
		if strings.HasPrefix(x, prefix) {
			n++
		}
	}
	return n
}

// handCall calls a builtin the engine implements in Go: its name is the engine method.
func (c *compiler) handCall(x *dspec.Call, sc *scope) (val, error) {
	var args []string
	for _, a := range x.Args {
		v, err := c.eval(a, sc)
		if err != nil {
			return val{}, err
		}
		args = append(args, c.opt(v))
	}
	h := handBuiltins[x.Name]
	return val{opt: fmt.Sprintf("%s(%s)", h.method, strings.Join(args, ", ")), ty: h.ty}, nil
}
