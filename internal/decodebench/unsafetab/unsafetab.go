// Package unsafetab decodes through per-type field tables built from
// reflection once at init (name -> offset, kind, element table) and writes
// through unsafe.Pointer arithmetic with a small set of kind-specific writers.
//
// Reflection is left only where Go offers no typed alternative without
// generated code: allocating a new struct for a pointer, allocating a slice
// backing array of a non-string element type, and inserting into a map whose
// element is not string. Allocation must go through the runtime with the right
// type so the GC knows which words are pointers; unsafe.Pointer alone cannot
// express that.
package unsafetab

import (
	"encoding/json"
	"reflect"
	"sync"
	"unsafe"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/internal/decodebench/core"
	"github.com/databricks/cli/internal/decodebench/schema"
	"go.yaml.in/yaml/v4"
)

type utype struct {
	kind     schema.Kind
	elem     *utype
	rt       reflect.Type
	size     uintptr
	fields   []ufield
	byName   map[string]int32
	special  special
	namedKey bool // map key is a named string type
}

type special uint8

const (
	none special = iota
	stringSlice
	stringMap
)

type ufield struct {
	name   string
	goName string
	off    uintptr
	t      *utype
	hasFSF bool
	fsfOff uintptr
}

var (
	once     sync.Once
	rootType *utype
)

// Init builds the tables; Decode calls it on first use. Exposed so the
// benchmark can measure init cost separately.
func Init() {
	once.Do(func() { rootType = build(reflect.TypeFor[config.Root]()) })
}

// Build constructs fresh tables (for measuring init cost repeatedly).
func Build() any { return build(reflect.TypeFor[config.Root]()) }

func build(rt reflect.Type) *utype {
	g := schema.Build(rt)
	ts := make([]*utype, len(g.Types))
	for i, t := range g.Types {
		ts[i] = &utype{kind: t.Kind, rt: t.RT, size: t.RT.Size()}
	}
	for i, t := range g.Types {
		u := ts[i]
		if t.Elem != nil {
			u.elem = ts[t.Elem.ID]
		}
		if t.Kind == schema.Map {
			u.namedKey = t.Key.RT.PkgPath() != ""
		}
		if t.RT == reflect.TypeFor[[]string]() {
			u.special = stringSlice
		}
		if t.RT == reflect.TypeFor[map[string]string]() {
			u.special = stringMap
		}
		if t.Kind == schema.Struct {
			u.fields = make([]ufield, len(t.Fields))
			u.byName = make(map[string]int32, len(t.Fields))
			for j, f := range t.Fields {
				u.fields[j] = ufield{name: f.Name, goName: f.GoName, off: f.Offset, t: ts[f.Type.ID], hasFSF: f.HasFSF, fsfOff: f.FSFOffset}
				u.byName[f.Name] = int32(j)
			}
		}
	}
	return ts[g.Root.ID]
}

func Decode(file string, doc *yaml.Node, out *config.Root) *core.Result {
	Init()
	st := core.NewStateSized(file, doc)
	root := core.Root(doc)
	if root == nil {
		return st.Result()
	}
	e := st.Push(-1, "", -1, root)
	dec(st, rootType, unsafe.Pointer(out), root, e)
	return st.Result()
}

func dec(st *core.State, t *utype, p unsafe.Pointer, n *yaml.Node, e int32) core.Res {
	switch t.kind {
	case schema.String:
		s, r := st.String(n, e)
		if r != core.Skip {
			*(*string)(p) = s
		}
		return r
	case schema.Bool:
		b, r := st.Bool(n, e)
		if r != core.Skip {
			*(*bool)(p) = b
		}
		return r
	case schema.Int:
		i, r := st.Int(n, e, 64)
		if r != core.Skip {
			*(*int)(p) = int(i)
		}
		return r
	case schema.Int64:
		i, r := st.Int(n, e, 64)
		if r != core.Skip {
			*(*int64)(p) = i
		}
		return r
	case schema.Float64:
		f, r := st.Float(n, e)
		if r != core.Skip {
			*(*float64)(p) = f
		}
		return r
	case schema.Any:
		a, r := st.Any(n, e)
		if r != core.Skip && a != nil {
			*(*any)(p) = a
		}
		return r
	case schema.Native:
		return st.Native(n, e, reflect.NewAt(t.rt, p).Interface().(json.Unmarshaler))
	case schema.Ptr:
		pp := (*unsafe.Pointer)(p)
		if t.elem.kind == schema.Struct {
			m, ok := st.Struct(n, e)
			if !ok {
				return core.Skip
			}
			if *pp == nil {
				*pp = reflect.New(t.elem.rt).UnsafePointer()
			}
			fields(st, t.elem, *pp, m, e)
			return core.Set
		}
		tmp := reflect.New(t.elem.rt).UnsafePointer()
		r := dec(st, t.elem, tmp, n, e)
		if r != core.Skip {
			*pp = tmp
		}
		return r
	case schema.Struct:
		m, ok := st.Struct(n, e)
		if !ok {
			return core.Skip
		}
		fields(st, t, p, m, e)
		return core.Set
	case schema.Slice:
		s, ok := st.Seq(n, e)
		if !ok {
			return core.Skip
		}
		ln := len(s.Content)
		var data unsafe.Pointer
		if t.special == stringSlice {
			out := make([]string, ln)
			*(*[]string)(p) = out
			data = unsafe.Pointer(unsafe.SliceData(out))
		} else {
			sv := reflect.MakeSlice(t.rt, ln, ln)
			reflect.NewAt(t.rt, p).Elem().Set(sv)
			data = sv.UnsafePointer()
		}
		es := t.elem.size
		for i, c := range s.Content {
			ce := st.Push(e, "", int32(i), c)
			dec(st, t.elem, unsafe.Add(data, uintptr(i)*es), c, ce)
		}
		return core.Set
	case schema.Map:
		m, ok := st.Map(n, e)
		if !ok {
			return core.Skip
		}
		if t.special == stringMap {
			mp := (*map[string]string)(p)
			if *mp == nil {
				*mp = make(map[string]string, len(m.Content)/2)
			}
			var dups map[string]struct{}
			for i := 0; i < len(m.Content); i += 2 {
				k, ok := st.Key(m, i, e, &dups)
				if !ok {
					continue
				}
				c := m.Content[i+1]
				ce := st.Push(e, k, -1, c)
				var tmp string
				dec(st, t.elem, unsafe.Pointer(&tmp), c, ce)
				(*mp)[k] = tmp
			}
			return core.Set
		}
		mv := reflect.NewAt(t.rt, p).Elem()
		if mv.IsNil() {
			mv.Set(reflect.MakeMapWithSize(t.rt, len(m.Content)/2))
		}
		var dups map[string]struct{}
		for i := 0; i < len(m.Content); i += 2 {
			k, ok := st.Key(m, i, e, &dups)
			if !ok {
				continue
			}
			c := m.Content[i+1]
			ce := st.Push(e, k, -1, c)
			tmp := reflect.New(t.elem.rt)
			dec(st, t.elem, tmp.UnsafePointer(), c, ce)
			kv := reflect.ValueOf(k)
			if t.namedKey {
				kv = kv.Convert(t.rt.Key())
			}
			mv.SetMapIndex(kv, tmp.Elem())
		}
		return core.Set
	}
	panic("unsupported kind")
}

func fields(st *core.State, t *utype, p unsafe.Pointer, m *yaml.Node, e int32) {
	var dups map[string]struct{}
	for i := 0; i < len(m.Content); i += 2 {
		k, ok := st.Key(m, i, e, &dups)
		if !ok {
			continue
		}
		fi, ok := t.byName[k]
		if !ok {
			st.UnknownField(m, i, e, k)
			continue
		}
		f := &t.fields[fi]
		c := m.Content[i+1]
		fe := st.Push(e, f.name, -1, c)
		dec(st, f.t, unsafe.Add(p, f.off), c, fe)
		if f.hasFSF && st.WrittenZero(fe) {
			fsf := (*[]string)(unsafe.Add(p, f.fsfOff))
			*fsf = append(*fsf, f.goName)
		}
	}
}
