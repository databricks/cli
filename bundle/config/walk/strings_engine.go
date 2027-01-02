package walk

import (
	"reflect"
	"slices"
	"strings"
	"sync"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/variable"
	"github.com/databricks/cli/libs/structs/structinfo"
)

var (
	resourcesInfo = sync.OnceValue(func() *structinfo.Type { return structinfo.For(reflect.TypeFor[config.Resources]()) })
	lookupInfo    = sync.OnceValue(func() *structinfo.Type { return structinfo.For(reflect.TypeFor[variable.Lookup]()) })
)

// ruleStrings is the index of the strings rule in structinfo.Type.Walk.
const ruleStrings = 2

var stringType = reflect.TypeFor[string]()

// ifaceOf returns the interface value v (settable) as the *any that [stringsWalk.any] takes.
func ifaceOf(v reflect.Value) *any {
	return v.Addr().Interface().(*any)
}

// strct visits the strings of the struct value v, in field order. A value replaced by a
// pure reference hides what is below it; the reference itself is in
// config.Root.References.
func (c *stringsWalk) strct(t *structinfo.Type, n *Node, v reflect.Value) {
	if n.isRef() {
		return
	}
	ops := t.Walk[ruleStrings]
	for i := range ops {
		c.field(t, n, v, &ops[i])
	}
}

// field visits the field of the struct value v that op describes.
func (c *stringsWalk) field(t *structinfo.Type, n *Node, v reflect.Value, op *structinfo.Op) {
	if t == rootInfo() && c.skipResources && op.Key == "resources" {
		return
	}
	f := &t.Fields[op.Idx]
	fv := structinfo.FieldByIndex(v, f.Index)
	if !fv.IsValid() {
		return
	}
	if op.Kind == structinfo.KindString {
		s := fv.String()
		if c.mode == EmptyFields && s == "" && !op.NoOmitEmpty && t.Forced(v, f) {
			ch := c.child(n, op.Key)
			c.fn(ch, "")
			c.pop()
		}
		if c.match(s) {
			ch := c.child(n, op.Key)
			if r, ok := c.fn(ch, s); ok {
				fv.SetString(r)
			}
			c.pop()
		}
		return
	}
	if op.Kind != structinfo.KindInterface && n.IsRef(op.Key) {
		return
	}
	if c.mode == EmptyFields {
		c.emptyField(t, n, v, op, fv)
	}
	c.visit(op.Elem, n, op.Key, fv)
}

// emptyField visits the field value fv of the struct value v.
func (c *stringsWalk) emptyField(t *structinfo.Type, n *Node, v reflect.Value, op *structinfo.Op, fv reflect.Value) {
	if op.NoOmitEmpty {
		return
	}
	switch {
	case op.Kind == structinfo.KindString:
		if fv.String() != "" || !t.Forced(v, &t.Fields[op.Idx]) {
			return
		}
	case op.Kind == structinfo.KindPtr && op.Elem.Elem.Kind == structinfo.KindString:
		if fv.IsNil() || fv.Elem().String() != "" {
			return
		}
	case op.Kind == structinfo.KindInterface:
		e := fv.Elem()
		if e.Kind() != reflect.String || e.Type() != stringType || e.String() != "" {
			return
		}
	default:
		return
	}
	ch := c.child(n, op.Key)
	c.fn(ch, "")
	c.pop()
}

// visit visits the value v of type t, the field or key k of n.
func (c *stringsWalk) visit(t *structinfo.Type, n *Node, k string, v reflect.Value) {
	switch t.Kind {
	case structinfo.KindString:
		if s := v.String(); c.match(s) {
			ch := c.child(n, k)
			if r, ok := c.fn(ch, s); ok {
				v.SetString(r)
			}
			c.pop()
		}
	case structinfo.KindInterface:
		if !v.IsNil() {
			ch := c.child(n, k)
			c.any(ch, ifaceOf(v))
			c.pop()
		}
	case structinfo.KindPtr:
		if !v.IsNil() {
			if t.Elem.Kind == structinfo.KindStruct {
				ch := c.child(n, k)
				c.strct(t.Elem, ch, v.Elem())
				c.pop()
			} else {
				c.visit(t.Elem, n, k, v.Elem())
			}
		}
	case structinfo.KindStruct:
		ch := c.child(n, k)
		c.strct(t, ch, v)
		c.pop()
	case structinfo.KindSlice:
		if v.Len() == 0 {
			return
		}
		cn := c.child(n, k)
		for i := range v.Len() {
			c.elem(t.Elem, cn, i, v.Index(i))
		}
		c.pop()
	case structinfo.KindMap:
		c.mapValue(t, n, k, v)
	default:
	}
}

// elem visits the element i of a slice, whose value is v.
func (c *stringsWalk) elem(t *structinfo.Type, cn *Node, i int, v reflect.Value) {
	ch := c.elemNode(cn, i)
	switch t.Kind {
	case structinfo.KindString:
		if s := v.String(); c.match(s) {
			if r, ok := c.fn(ch, s); ok {
				v.SetString(r)
			}
		}
	case structinfo.KindInterface:
		if !v.IsNil() {
			c.any(ch, ifaceOf(v))
		}
	case structinfo.KindPtr:
		if !v.IsNil() {
			c.target(t.Elem, ch, v.Elem())
		}
	default:
		c.target(t, ch, v)
	}
	c.pop()
}

// target visits the value v of type t, whose node n is already made.
func (c *stringsWalk) target(t *structinfo.Type, n *Node, v reflect.Value) {
	switch t.Kind {
	case structinfo.KindStruct:
		c.strct(t, n, v)
	case structinfo.KindString:
		if s := v.String(); c.match(s) {
			if r, ok := c.fn(n, s); ok {
				v.SetString(r)
			}
		}
	case structinfo.KindInterface:
		if !v.IsNil() {
			c.any(n, ifaceOf(v))
		}
	case structinfo.KindPtr:
		if !v.IsNil() {
			c.target(t.Elem, n, v.Elem())
		}
	case structinfo.KindSlice:
		for i := range v.Len() {
			c.elem(t.Elem, n, i, v.Index(i))
		}
	case structinfo.KindMap:
		c.mapElems(t, n, v)
	default:
	}
}

// mapValue visits the map value v, the field or key k of n.
func (c *stringsWalk) mapValue(t *structinfo.Type, n *Node, k string, v reflect.Value) {
	if v.IsNil() {
		return
	}
	cn := c.child(n, k)
	c.mapElems(t, cn, v)
	c.pop()
}

// mapElems visits the map value v, whose node is cn. The keys are
// visited in sorted order.
func (c *stringsWalk) mapElems(t *structinfo.Type, cn *Node, v reflect.Value) {
	if v.Len() == 0 {
		return
	}
	keys := v.MapKeys()
	slices.SortFunc(keys, func(a, b reflect.Value) int { return strings.Compare(a.String(), b.String()) })
	et := t.Elem
	for _, key := range keys {
		ch := c.child(cn, key.String())
		mv := v.MapIndex(key)
		switch et.Kind {
		case structinfo.KindPtr:
			// The pointer is not changed: visit what it points to.
			if !mv.IsNil() {
				c.target(et.Elem, ch, mv.Elem())
			}
		case structinfo.KindString:
			// Map values are not addressable: write the replacement back.
			if s := mv.String(); c.match(s) {
				if r, ok := c.fn(ch, s); ok {
					v.SetMapIndex(key, reflect.ValueOf(r).Convert(et.Typ))
				}
			}
		default:
			cp := reflect.New(et.Typ).Elem()
			cp.Set(mv)
			c.target(et, ch, cp)
			v.SetMapIndex(key, cp)
		}
		c.pop()
	}
}

// resource visits the strings of the resource name of type typ, whose node rn is the node
// of "resources". A name that is not in the configuration visits nothing: the callers pass names
// that exist.
func (c *stringsWalk) resource(rn *Node, r *config.Resources, typ, name string) {
	rv := reflect.ValueOf(r).Elem()
	for i := range resourcesInfo().Fields {
		f := &resourcesInfo().Fields[i]
		if f.Key != typ {
			continue
		}
		m := structinfo.FieldByIndex(rv, f.Index)
		q := m.MapIndex(reflect.ValueOf(name).Convert(f.Typ.Key()))
		if !q.IsValid() || q.IsNil() || f.Type.Elem.Elem.Has&structinfo.RuleStrings == 0 {
			return
		}
		ch := rn.Child(typ)
		en := ch.Child(name)
		c.strct(f.Type.Elem.Elem, c.root(en), q.Elem())
		return
	}
}
