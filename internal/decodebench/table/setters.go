package table

import (
	"encoding/json"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/internal/decodebench/core"
	"go.yaml.in/yaml/v4"
)

// DecodeSetters writes through generated typed accessors; no unsafe, no reflect.
func DecodeSetters(file string, doc *yaml.Node, out *config.Root) *core.Result {
	st := core.NewStateSized(file, doc)
	root := core.Root(doc)
	if root == nil {
		return st.Result()
	}
	e := st.Push(-1, "", -1, root)
	decS(st, rootType, out, root, e)
	return st.Result()
}

func decS(st *core.State, ti uint16, p any, n *yaml.Node, e int32) core.Res {
	t := &types[ti]
	switch t.kind {
	case kString:
		s, r := st.String(n, e)
		if r != core.Skip {
			setString(ti, p, s)
		}
		return r
	case kBool:
		b, r := st.Bool(n, e)
		if r != core.Skip {
			setBool(ti, p, b)
		}
		return r
	case kInt, kInt64:
		i, r := st.Int(n, e, 64)
		if r != core.Skip {
			setInt(ti, p, i)
		}
		return r
	case kFloat64:
		f, r := st.Float(n, e)
		if r != core.Skip {
			setFloat(ti, p, f)
		}
		return r
	case kAny:
		a, r := st.Any(n, e)
		if r != core.Skip && a != nil {
			*p.(*any) = a
		}
		return r
	case kNative:
		return st.Native(n, e, p.(json.Unmarshaler))
	case kPtr:
		if types[t.elem].kind == kStruct {
			m, ok := st.Struct(n, e)
			if !ok {
				return core.Skip
			}
			fieldsS(st, t.elem, ptrStruct(ti, p), m, e)
			return core.Set
		}
		tmp := newValue(t.elem)
		r := decS(st, t.elem, tmp, n, e)
		if r != core.Skip {
			ptrStore(ti, p, tmp)
		}
		return r
	case kStruct:
		m, ok := st.Struct(n, e)
		if !ok {
			return core.Skip
		}
		fieldsS(st, ti, p, m, e)
		return core.Set
	case kSlice:
		s, ok := st.Seq(n, e)
		if !ok {
			return core.Skip
		}
		sliceMake(ti, p, len(s.Content))
		for i, c := range s.Content {
			ce := st.Push(e, "", int32(i), c)
			decS(st, t.elem, sliceElem(ti, p, i), c, ce)
		}
		return core.Set
	case kMap:
		m, ok := st.Map(n, e)
		if !ok {
			return core.Skip
		}
		mapMake(ti, p, len(m.Content)/2)
		var dups map[string]struct{}
		for i := 0; i < len(m.Content); i += 2 {
			k, ok := st.Key(m, i, e, &dups)
			if !ok {
				continue
			}
			c := m.Content[i+1]
			ce := st.Push(e, k, -1, c)
			tmp := newValue(t.elem)
			decS(st, t.elem, tmp, c, ce)
			mapPut(ti, p, k, tmp)
		}
		return core.Set
	}
	panic("unsupported kind")
}

func fieldsS(st *core.State, ti uint16, p any, m *yaml.Node, e int32) {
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
		decS(st, f.typ, fieldPtr(ti, p, fi), c, fe)
		if f.fsf && st.WrittenZero(fe) {
			fsf := fsfPtr(ti, p, fi)
			*fsf = append(*fsf, f.goNameStr())
		}
	}
}
