// Package combin decodes with closures composed once per type at init
// ("decoder combinators"). Each type gets one decFn; a struct's decFn holds
// per-field decFns and offsets, so the hot path is indirect calls with no
// kind switch. Writes go through unsafe.Pointer; allocation and non-string
// map inserts use reflect, for the same reason as in unsafetab.
package combin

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

type decFn func(st *core.State, p unsafe.Pointer, n *yaml.Node, e int32) core.Res

type field struct {
	name   string
	goName string
	off    uintptr
	dec    *decFn
	hasFSF bool
	fsfOff uintptr
}

var (
	once    sync.Once
	rootDec decFn
)

func Init() {
	once.Do(func() { rootDec = build(reflect.TypeFor[config.Root]()) })
}

func Build() any { return build(reflect.TypeFor[config.Root]()) }

func build(rt reflect.Type) decFn {
	g := schema.Build(rt)
	cells := make([]*decFn, len(g.Types))
	for i := range cells {
		cells[i] = new(decFn)
	}
	for i, t := range g.Types {
		*cells[i] = compile(t, cells)
	}
	return *cells[g.Root.ID]
}

func compile(t *schema.Type, cells []*decFn) decFn {
	switch t.Kind {
	case schema.String:
		return func(st *core.State, p unsafe.Pointer, n *yaml.Node, e int32) core.Res {
			s, r := st.String(n, e)
			if r != core.Skip {
				*(*string)(p) = s
			}
			return r
		}
	case schema.Bool:
		return func(st *core.State, p unsafe.Pointer, n *yaml.Node, e int32) core.Res {
			b, r := st.Bool(n, e)
			if r != core.Skip {
				*(*bool)(p) = b
			}
			return r
		}
	case schema.Int:
		return func(st *core.State, p unsafe.Pointer, n *yaml.Node, e int32) core.Res {
			i, r := st.Int(n, e, 64)
			if r != core.Skip {
				*(*int)(p) = int(i)
			}
			return r
		}
	case schema.Int64:
		return func(st *core.State, p unsafe.Pointer, n *yaml.Node, e int32) core.Res {
			i, r := st.Int(n, e, 64)
			if r != core.Skip {
				*(*int64)(p) = i
			}
			return r
		}
	case schema.Float64:
		return func(st *core.State, p unsafe.Pointer, n *yaml.Node, e int32) core.Res {
			f, r := st.Float(n, e)
			if r != core.Skip {
				*(*float64)(p) = f
			}
			return r
		}
	case schema.Any:
		return func(st *core.State, p unsafe.Pointer, n *yaml.Node, e int32) core.Res {
			a, r := st.Any(n, e)
			if r != core.Skip && a != nil {
				*(*any)(p) = a
			}
			return r
		}
	case schema.Native:
		rt := t.RT
		return func(st *core.State, p unsafe.Pointer, n *yaml.Node, e int32) core.Res {
			return st.Native(n, e, reflect.NewAt(rt, p).Interface().(json.Unmarshaler))
		}
	case schema.Ptr:
		ert := t.Elem.RT
		if t.Elem.Kind == schema.Struct {
			fields := structFields(t.Elem, cells)
			return func(st *core.State, p unsafe.Pointer, n *yaml.Node, e int32) core.Res {
				m, ok := st.Struct(n, e)
				if !ok {
					return core.Skip
				}
				pp := (*unsafe.Pointer)(p)
				if *pp == nil {
					*pp = reflect.New(ert).UnsafePointer()
				}
				fields(st, *pp, m, e)
				return core.Set
			}
		}
		elem := cells[t.Elem.ID]
		return func(st *core.State, p unsafe.Pointer, n *yaml.Node, e int32) core.Res {
			tmp := reflect.New(ert).UnsafePointer()
			r := (*elem)(st, tmp, n, e)
			if r != core.Skip {
				*(*unsafe.Pointer)(p) = tmp
			}
			return r
		}
	case schema.Struct:
		fields := structFields(t, cells)
		return func(st *core.State, p unsafe.Pointer, n *yaml.Node, e int32) core.Res {
			m, ok := st.Struct(n, e)
			if !ok {
				return core.Skip
			}
			fields(st, p, m, e)
			return core.Set
		}
	case schema.Slice:
		rt := t.RT
		elem := cells[t.Elem.ID]
		es := t.Elem.RT.Size()
		alloc := func(p unsafe.Pointer, ln int) unsafe.Pointer {
			sv := reflect.MakeSlice(rt, ln, ln)
			reflect.NewAt(rt, p).Elem().Set(sv)
			return sv.UnsafePointer()
		}
		if rt == reflect.TypeFor[[]string]() {
			alloc = func(p unsafe.Pointer, ln int) unsafe.Pointer {
				out := make([]string, ln)
				*(*[]string)(p) = out
				return unsafe.Pointer(unsafe.SliceData(out))
			}
		}
		return func(st *core.State, p unsafe.Pointer, n *yaml.Node, e int32) core.Res {
			s, ok := st.Seq(n, e)
			if !ok {
				return core.Skip
			}
			data := alloc(p, len(s.Content))
			for i, c := range s.Content {
				ce := st.Push(e, "", int32(i), c)
				(*elem)(st, unsafe.Add(data, uintptr(i)*es), c, ce)
			}
			return core.Set
		}
	case schema.Map:
		elem := cells[t.Elem.ID]
		if t.RT == reflect.TypeFor[map[string]string]() {
			return func(st *core.State, p unsafe.Pointer, n *yaml.Node, e int32) core.Res {
				m, ok := st.Map(n, e)
				if !ok {
					return core.Skip
				}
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
					(*elem)(st, unsafe.Pointer(&tmp), c, ce)
					(*mp)[k] = tmp
				}
				return core.Set
			}
		}
		rt, ert := t.RT, t.Elem.RT
		kt := t.Key.RT
		named := kt.PkgPath() != ""
		return func(st *core.State, p unsafe.Pointer, n *yaml.Node, e int32) core.Res {
			m, ok := st.Map(n, e)
			if !ok {
				return core.Skip
			}
			mv := reflect.NewAt(rt, p).Elem()
			if mv.IsNil() {
				mv.Set(reflect.MakeMapWithSize(rt, len(m.Content)/2))
			}
			var dups map[string]struct{}
			for i := 0; i < len(m.Content); i += 2 {
				k, ok := st.Key(m, i, e, &dups)
				if !ok {
					continue
				}
				c := m.Content[i+1]
				ce := st.Push(e, k, -1, c)
				tmp := reflect.New(ert)
				(*elem)(st, tmp.UnsafePointer(), c, ce)
				kv := reflect.ValueOf(k)
				if named {
					kv = kv.Convert(kt)
				}
				mv.SetMapIndex(kv, tmp.Elem())
			}
			return core.Set
		}
	}
	panic("unsupported kind")
}

type fieldsFn func(st *core.State, p unsafe.Pointer, m *yaml.Node, e int32)

func structFields(t *schema.Type, cells []*decFn) fieldsFn {
	fs := make([]field, len(t.Fields))
	byName := make(map[string]*field, len(t.Fields))
	for i, f := range t.Fields {
		fs[i] = field{name: f.Name, goName: f.GoName, off: f.Offset, dec: cells[f.Type.ID], hasFSF: f.HasFSF, fsfOff: f.FSFOffset}
		byName[f.Name] = &fs[i]
	}
	return func(st *core.State, p unsafe.Pointer, m *yaml.Node, e int32) {
		var dups map[string]struct{}
		for i := 0; i < len(m.Content); i += 2 {
			k, ok := st.Key(m, i, e, &dups)
			if !ok {
				continue
			}
			f, ok := byName[k]
			if !ok {
				st.UnknownField(m, i, e, k)
				continue
			}
			c := m.Content[i+1]
			fe := st.Push(e, f.name, -1, c)
			(*f.dec)(st, unsafe.Add(p, f.off), c, fe)
			if f.hasFSF && st.WrittenZero(fe) {
				fsf := (*[]string)(unsafe.Add(p, f.fsfOff))
				*fsf = append(*fsf, f.goName)
			}
		}
	}
}

func Decode(file string, doc *yaml.Node, out *config.Root) *core.Result {
	Init()
	st := core.NewStateSized(file, doc)
	root := core.Root(doc)
	if root == nil {
		return st.Result()
	}
	e := st.Push(-1, "", -1, root)
	rootDec(st, unsafe.Pointer(out), root, e)
	return st.Result()
}
