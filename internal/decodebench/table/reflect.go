package table

import (
	"encoding/json"
	"reflect"
	"sync"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/internal/decodebench/core"
	"go.yaml.in/yaml/v4"
)

var (
	rtypesOnce sync.Once
	rtypes     []reflect.Type
)

// DecodeReflect uses the table for lookup and reflect for every write.
func DecodeReflect(file string, doc *yaml.Node, out *config.Root) *core.Result {
	rtypesOnce.Do(func() { rtypes = buildRTypes() })
	st := core.NewStateSized(file, doc)
	root := core.Root(doc)
	if root == nil {
		return st.Result()
	}
	e := st.Push(-1, "", -1, root)
	decR(st, rootType, reflect.ValueOf(out).Elem(), root, e)
	return st.Result()
}

func decR(st *core.State, ti uint16, v reflect.Value, n *yaml.Node, e int32) core.Res {
	t := &types[ti]
	switch t.kind {
	case kString:
		s, r := st.String(n, e)
		if r != core.Skip {
			v.SetString(s)
		}
		return r
	case kBool:
		b, r := st.Bool(n, e)
		if r != core.Skip {
			v.SetBool(b)
		}
		return r
	case kInt, kInt64:
		i, r := st.Int(n, e, 64)
		if r != core.Skip {
			v.SetInt(i)
		}
		return r
	case kFloat64:
		f, r := st.Float(n, e)
		if r != core.Skip {
			v.SetFloat(f)
		}
		return r
	case kAny:
		a, r := st.Any(n, e)
		if r != core.Skip && a != nil {
			v.Set(reflect.ValueOf(a))
		}
		return r
	case kNative:
		return st.Native(n, e, v.Addr().Interface().(json.Unmarshaler))
	case kPtr:
		if types[t.elem].kind == kStruct {
			m, ok := st.Struct(n, e)
			if !ok {
				return core.Skip
			}
			if v.IsNil() {
				v.Set(reflect.New(rtypes[t.elem]))
			}
			fieldsR(st, t.elem, v.Elem(), m, e)
			return core.Set
		}
		tmp := reflect.New(rtypes[t.elem])
		r := decR(st, t.elem, tmp.Elem(), n, e)
		if r != core.Skip {
			v.Set(tmp)
		}
		return r
	case kStruct:
		m, ok := st.Struct(n, e)
		if !ok {
			return core.Skip
		}
		fieldsR(st, ti, v, m, e)
		return core.Set
	case kSlice:
		s, ok := st.Seq(n, e)
		if !ok {
			return core.Skip
		}
		sv := reflect.MakeSlice(rtypes[ti], len(s.Content), len(s.Content))
		for i, c := range s.Content {
			ce := st.Push(e, "", int32(i), c)
			decR(st, t.elem, sv.Index(i), c, ce)
		}
		v.Set(sv)
		return core.Set
	case kMap:
		m, ok := st.Map(n, e)
		if !ok {
			return core.Skip
		}
		if v.IsNil() {
			v.Set(reflect.MakeMapWithSize(rtypes[ti], len(m.Content)/2))
		}
		var dups map[string]struct{}
		for i := 0; i < len(m.Content); i += 2 {
			k, ok := st.Key(m, i, e, &dups)
			if !ok {
				continue
			}
			c := m.Content[i+1]
			ce := st.Push(e, k, -1, c)
			tmp := reflect.New(rtypes[t.elem]).Elem()
			decR(st, t.elem, tmp, c, ce)
			kv := reflect.ValueOf(k)
			if t.flags&flagNamedKey != 0 {
				kv = kv.Convert(rtypes[ti].Key())
			}
			v.SetMapIndex(kv, tmp)
		}
		return core.Set
	}
	panic("unsupported kind")
}

func fieldByIndex(v reflect.Value, f *fdesc) reflect.Value {
	for _, i := range idxPaths[f.idx : f.idx+uint16(f.idxLen)] {
		v = v.Field(int(i))
	}
	return v
}

func fieldsR(st *core.State, ti uint16, v reflect.Value, m *yaml.Node, e int32) {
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
		decR(st, f.typ, fieldByIndex(v, f), c, fe)
		if f.fsf && st.WrittenZero(fe) {
			// The FSF path is the field's path with the last hop replaced.
			fsf := fsfValue(v, f)
			fsf.Set(reflect.Append(fsf, reflect.ValueOf(f.goNameStr())))
		}
	}
}

func fsfValue(v reflect.Value, f *fdesc) reflect.Value {
	path := idxPaths[f.idx : f.idx+uint16(f.idxLen)]
	for _, i := range path[:len(path)-1] {
		v = v.Field(int(i))
	}
	return v.Field(int(f.fsfLast))
}
