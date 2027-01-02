package walk

import (
	"reflect"
	"sync"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/libs/structs/structinfo"
)

// ruleWalk walks the configuration structs by the cached [structinfo.Type] of each struct:
// only the fields that lead to something the rule looks at are visited.
type ruleWalk struct {
	arena

	rule    int // index into structinfo.Type.Walk
	missing func(n *Node, field string)
	enum    func(n *Node, s string, valid []string)
}

// arenaBlock is the number of nodes in one block of the arena; the first block covers
// every configuration seen in practice, deeper paths (e.g. for_each_task nested many
// levels) take more blocks.
const arenaBlock = 64

// arena holds the nodes of the path being visited by a walk, so that handing a node to a
// callback does not allocate it: a callback is an indirect call, which would make a node
// on the Go stack escape. Callbacks must not keep the node. Nodes link to their parents,
// so a node never moves: the arena grows by whole blocks.
type arena struct {
	nodes [arenaBlock]Node
	more  []*[arenaBlock]Node
	depth int
}

// next returns the next free node of the arena and takes it until pop.
func (a *arena) next() *Node {
	d := a.depth
	a.depth++
	if d < arenaBlock {
		return &a.nodes[d]
	}
	d -= arenaBlock
	block := d / arenaBlock
	if block == len(a.more) {
		a.more = append(a.more, new([arenaBlock]Node))
	}
	return &a.more[block][d%arenaBlock]
}

// child returns the node of the key k of n, stored in the arena until pop.
func (a *arena) child(n *Node, k string) *Node {
	c := a.next()
	*c = n.Child(k)
	return c
}

// elemNode returns the node of the element i of n, stored in the arena until pop.
func (a *arena) elemNode(n *Node, i int) *Node {
	c := a.next()
	*c = n.Elem(i)
	return c
}

// root stores n as the first node of the arena.
func (a *arena) root(n Node) *Node {
	c := a.next()
	*c = n
	return c
}

func (a *arena) pop() {
	a.depth--
}

var rootInfo = sync.OnceValue(func() *structinfo.Type { return structinfo.For(reflect.TypeFor[config.Root]()) })

// Required calls missing for each required field of the configuration that is not set.
func Required(root *config.Root, missing func(n *Node, field string)) {
	e := &ruleWalk{rule: 0, missing: missing}
	n := e.root(RootWithReferences(root))
	e.strct(rootInfo(), n, reflect.ValueOf(root).Elem())
}

// Enums calls enum for each value of an enum field that is not empty.
func Enums(root *config.Root, enum func(n *Node, s string, valid []string)) {
	e := &ruleWalk{rule: 1, enum: enum}
	n := e.root(Root(root))
	e.strct(rootInfo(), n, reflect.ValueOf(root).Elem())
}

// strct walks the struct value v, which is invalid for a node without fields (a forced
// nil value or a pure reference).
func (e *ruleWalk) strct(t *structinfo.Type, n *Node, v reflect.Value) {
	if e.rule == 0 {
		if !v.IsValid() {
			for _, i := range t.Required {
				e.missing(n, t.Fields[i].Key)
			}
			return
		}
		for _, i := range t.Required {
			f := &t.Fields[i]
			if !e.present(t, n, v, f) {
				e.missing(n, f.Key)
			}
		}
	} else if !v.IsValid() {
		return
	}
	ops := t.Walk[e.rule]
	for i := range ops {
		if t == rootInfo() {
			if k := t.Fields[ops[i].Idx].Key; k == "targets" || k == "environments" {
				continue
			}
		}
		e.field(t, n, v, &ops[i])
	}
}

// present reports whether the required field f of the struct value v counts as set.
// Presence comes from the value and ForceSendFields, and for a scalar without omitempty,
// from its locations (it was written): a scalar
// or a struct is set if it is not zero or is in ForceSendFields; a pointer, slice, map
// or interface if it is not nil. A value that cannot hold a string can also be replaced
// by a pure reference.
func (e *ruleWalk) present(t *structinfo.Type, n *Node, v reflect.Value, f *structinfo.Field) bool {
	fv := structinfo.FieldByIndex(v, f.Index)
	if !fv.IsValid() {
		return false
	}
	switch f.Kind {
	case structinfo.KindString:
		return fv.String() != "" || t.Forced(v, f) || writtenZero(n, f)
	case structinfo.KindPtr, structinfo.KindSlice, structinfo.KindMap, structinfo.KindInterface:
		return !fv.IsNil() || n.IsRef(f.Key)
	case structinfo.KindStruct:
		return !fv.IsZero() || t.Forced(v, f) || n.HasRefs(f.Key) || n.Written(f.Key)
	default:
		return !fv.IsZero() || t.Forced(v, f) || n.IsRef(f.Key) || writtenZero(n, f)
	}
}

// writtenZero reports whether the zero scalar field f of the struct at n, a field
// without omitempty, was written in the configuration, e.g. `enabled: false` of a job
// queue: it is set, and it is sent. A written zero of an omitempty field that
// ForceSendFields cannot record (`job_id: 0` of a run_job_task) is not sent, so it is
// not set.
func writtenZero(n *Node, f *structinfo.Field) bool {
	return f.Required && len(n.locs.Key(f.Key).Get()) > 0
}

// field visits the field of the struct value v that the walk entry op describes.
func (e *ruleWalk) field(t *structinfo.Type, n *Node, v reflect.Value, op *structinfo.Op) {
	f := &t.Fields[op.Idx]
	fv := structinfo.FieldByIndex(v, f.Index)
	if !fv.IsValid() {
		return
	}
	ft := op.Elem
	switch {
	case op.Kind == structinfo.KindPtr:
		if !fv.IsNil() {
			c := e.child(n, f.Key)
			e.strct(ft.Elem, c, fv.Elem())
			e.pop()
		} else if e.rule == 0 && n.IsRef(f.Key) {
			c := e.child(n, f.Key)
			e.strct(ft.Elem, c, reflect.Value{})
			e.pop()
		}
	case op.Enum:
		if s := fv.String(); s != "" || t.Forced(v, f) || writtenZero(n, f) {
			c := e.child(n, f.Key)
			e.enum(c, s, ft.Enum)
			e.pop()
		}
	case op.Kind == structinfo.KindStruct:
		if e.rule == 1 || !fv.IsZero() || t.Forced(v, f) || n.HasRefs(f.Key) || n.Written(f.Key) {
			c := e.child(n, f.Key)
			e.strct(ft, c, fv)
			e.pop()
		}
	case op.Kind == structinfo.KindSlice:
		if fv.Len() > 0 {
			c := e.child(n, f.Key)
			e.container(ft, c, fv)
			e.pop()
		}
	case op.Kind == structinfo.KindMap:
		if !fv.IsNil() {
			c := e.child(n, f.Key)
			e.container(ft, c, fv)
			e.pop()
		}
	}
}

// container visits the elements of the slice or map value v, whose node is c.
func (e *ruleWalk) container(t *structinfo.Type, c *Node, v reflect.Value) {
	if t.Kind == structinfo.KindSlice {
		for i := range v.Len() {
			el := e.elemNode(c, i)
			e.elem(t.Elem, el, v.Index(i))
			e.pop()
		}
		return
	}
	it := v.MapRange()
	for it.Next() {
		k := it.Key().String()
		if k == "" {
			continue
		}
		el := e.child(c, k)
		e.elem(t.Elem, el, it.Value())
		e.pop()
	}
}

// elem visits the element value v of type t, whose node is el.
func (e *ruleWalk) elem(t *structinfo.Type, el *Node, v reflect.Value) {
	switch {
	case t.Enum != nil:
		e.enum(el, v.String(), t.Enum)
	case t.Kind == structinfo.KindPtr:
		e.strct(t.Elem, el, v.Elem())
	case t.Kind == structinfo.KindStruct:
		e.strct(t, el, v)
	case t.Kind == structinfo.KindSlice || t.Kind == structinfo.KindMap:
		e.container(t, el, v)
	}
}
