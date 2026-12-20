package table

import (
	"unsafe"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/internal/decodebench/core"
	"go.yaml.in/yaml/v4"
)

// DecodeUnsafe writes through unsafe.Pointer at table offsets.
func DecodeUnsafe(file string, doc *yaml.Node, out *config.Root) *core.Result {
	st := core.NewStateSized(file, doc)
	root := core.Root(doc)
	if root == nil {
		return st.Result()
	}
	e := st.Push(-1, "", -1, root)
	decU(st, rootType, unsafe.Pointer(out), root, e)
	return st.Result()
}

func decU(st *core.State, ti uint16, p unsafe.Pointer, n *yaml.Node, e int32) core.Res {
	t := &types[ti]
	switch t.kind {
	case kString:
		s, r := st.String(n, e)
		if r != core.Skip {
			*(*string)(p) = s
		}
		return r
	case kBool:
		b, r := st.Bool(n, e)
		if r != core.Skip {
			*(*bool)(p) = b
		}
		return r
	case kInt:
		i, r := st.Int(n, e, 64)
		if r != core.Skip {
			*(*int)(p) = int(i)
		}
		return r
	case kInt64:
		i, r := st.Int(n, e, 64)
		if r != core.Skip {
			*(*int64)(p) = i
		}
		return r
	case kFloat64:
		f, r := st.Float(n, e)
		if r != core.Skip {
			*(*float64)(p) = f
		}
		return r
	case kAny:
		a, r := st.Any(n, e)
		if r != core.Skip && a != nil {
			*(*any)(p) = a
		}
		return r
	case kNative:
		return st.Native(n, e, nativeAt(ti, p))
	case kPtr:
		pp := (*unsafe.Pointer)(p)
		if types[t.elem].kind == kStruct {
			m, ok := st.Struct(n, e)
			if !ok {
				return core.Skip
			}
			if *pp == nil {
				*pp = allocNew(t.elem)
			}
			fieldsU(st, t.elem, *pp, m, e)
			return core.Set
		}
		tmp := allocNew(t.elem)
		r := decU(st, t.elem, tmp, n, e)
		if r != core.Skip {
			*pp = tmp
		}
		return r
	case kStruct:
		m, ok := st.Struct(n, e)
		if !ok {
			return core.Skip
		}
		fieldsU(st, ti, p, m, e)
		return core.Set
	case kSlice:
		s, ok := st.Seq(n, e)
		if !ok {
			return core.Skip
		}
		data := makeSlice(ti, p, len(s.Content))
		es := uintptr(types[t.elem].size)
		for i, c := range s.Content {
			ce := st.Push(e, "", int32(i), c)
			decU(st, t.elem, unsafe.Add(data, uintptr(i)*es), c, ce)
		}
		return core.Set
	case kMap:
		m, ok := st.Map(n, e)
		if !ok {
			return core.Skip
		}
		makeMap(ti, p, len(m.Content)/2)
		var dups map[string]struct{}
		for i := 0; i < len(m.Content); i += 2 {
			k, ok := st.Key(m, i, e, &dups)
			if !ok {
				continue
			}
			c := m.Content[i+1]
			ce := st.Push(e, k, -1, c)
			tmp := allocNew(t.elem)
			decU(st, t.elem, tmp, c, ce)
			mapStore(ti, p, k, tmp)
		}
		return core.Set
	}
	panic("unsupported kind")
}

func fieldsU(st *core.State, ti uint16, p unsafe.Pointer, m *yaml.Node, e int32) {
	t := &types[ti]
	var dups map[string]struct{}
	for i := 0; i < len(m.Content); i += 2 {
		k, ok := st.Key(m, i, e, &dups)
		if !ok {
			continue
		}
		fi := lookup(t, k)
		if fi < 0 {
			st.UnknownField(m, i, e, k)
			continue
		}
		f := &fields[int(t.first)+fi]
		c := m.Content[i+1]
		fe := st.Push(e, f.nameStr(), -1, c)
		decU(st, f.typ, unsafe.Add(p, f.off), c, fe)
		if f.fsf && st.WrittenZero(fe) {
			fsf := (*[]string)(unsafe.Add(p, f.fsfOff))
			*fsf = append(*fsf, f.goNameStr())
		}
	}
}
