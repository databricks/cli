// Package refl decodes with reflection and per-type struct info cached lazily
// in a sync.Map, the way libs/dyn/convert does.
package refl

import (
	"encoding/json"
	"reflect"
	"sync"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/internal/decodebench/core"
	"github.com/databricks/cli/internal/decodebench/schema"
	"go.yaml.in/yaml/v4"
)

type structInfo struct {
	fields []schema.Field
	byName map[string]int
}

var cache sync.Map // reflect.Type -> *structInfo

func info(rt reflect.Type) *structInfo {
	if v, ok := cache.Load(rt); ok {
		return v.(*structInfo)
	}
	si := &structInfo{fields: schema.FieldsOf(rt), byName: map[string]int{}}
	for i, f := range si.fields {
		si.byName[f.Name] = i
	}
	v, _ := cache.LoadOrStore(rt, si)
	return v.(*structInfo)
}

func Decode(file string, doc *yaml.Node, out *config.Root) *core.Result {
	st := core.NewStateSized(file, doc)
	DecodeInto(st, doc, reflect.ValueOf(out).Elem())
	return st.Result()
}

func DecodeInto(st *core.State, doc *yaml.Node, v reflect.Value) {
	root := core.Root(doc)
	if root == nil {
		return
	}
	e := st.Push(-1, "", -1, root)
	decodeValue(st, v, root, e)
}

func decodeValue(st *core.State, v reflect.Value, n *yaml.Node, e int32) core.Res {
	switch v.Kind() {
	case reflect.String:
		s, r := st.String(n, e)
		if r != core.Skip {
			v.SetString(s)
		}
		return r
	case reflect.Bool:
		b, r := st.Bool(n, e)
		if r != core.Skip {
			v.SetBool(b)
		}
		return r
	case reflect.Int, reflect.Int64:
		i, r := st.Int(n, e, 64)
		if r != core.Skip {
			v.SetInt(i)
		}
		return r
	case reflect.Float64:
		f, r := st.Float(n, e)
		if r != core.Skip {
			v.SetFloat(f)
		}
		return r
	case reflect.Interface:
		a, r := st.Any(n, e)
		if r != core.Skip && a != nil {
			v.Set(reflect.ValueOf(a))
		}
		return r
	case reflect.Pointer:
		et := v.Type().Elem()
		if et.Kind() == reflect.Struct && !schema.IsNative(et) {
			m, ok := st.Struct(n, e)
			if !ok {
				return core.Skip
			}
			if v.IsNil() {
				v.Set(reflect.New(et))
			}
			decodeStruct(st, v.Elem(), m, e)
			return core.Set
		}
		tmp := reflect.New(et)
		r := decodeValue(st, tmp.Elem(), n, e)
		if r != core.Skip {
			v.Set(tmp)
		}
		return r
	case reflect.Struct:
		if schema.IsNative(v.Type()) {
			return st.Native(n, e, v.Addr().Interface().(json.Unmarshaler))
		}
		m, ok := st.Struct(n, e)
		if !ok {
			return core.Skip
		}
		decodeStruct(st, v, m, e)
		return core.Set
	case reflect.Slice:
		s, ok := st.Seq(n, e)
		if !ok {
			return core.Skip
		}
		sv := reflect.MakeSlice(v.Type(), len(s.Content), len(s.Content))
		for i, c := range s.Content {
			ce := st.Push(e, "", int32(i), c)
			decodeValue(st, sv.Index(i), c, ce)
		}
		v.Set(sv)
		return core.Set
	case reflect.Map:
		m, ok := st.Map(n, e)
		if !ok {
			return core.Skip
		}
		if v.IsNil() {
			v.Set(reflect.MakeMapWithSize(v.Type(), len(m.Content)/2))
		}
		et := v.Type().Elem()
		var dups map[string]struct{}
		for i := 0; i < len(m.Content); i += 2 {
			k, ok := st.Key(m, i, e, &dups)
			if !ok {
				continue
			}
			c := m.Content[i+1]
			ce := st.Push(e, k, -1, c)
			tmp := reflect.New(et).Elem()
			decodeValue(st, tmp, c, ce)
			kv := reflect.ValueOf(k)
			if kt := v.Type().Key(); kt != kv.Type() {
				kv = kv.Convert(kt)
			}
			v.SetMapIndex(kv, tmp)
		}
		return core.Set
	}
	panic("unsupported kind " + v.Kind().String())
}

func decodeStruct(st *core.State, v reflect.Value, m *yaml.Node, e int32) {
	si := info(v.Type())
	var dups map[string]struct{}
	for i := 0; i < len(m.Content); i += 2 {
		k, ok := st.Key(m, i, e, &dups)
		if !ok {
			continue
		}
		fi, ok := si.byName[k]
		if !ok {
			st.UnknownField(m, i, e, k)
			continue
		}
		f := &si.fields[fi]
		c := m.Content[i+1]
		fe := st.Push(e, f.Name, -1, c)
		decodeValue(st, v.FieldByIndex(f.Index), c, fe)
		if f.HasFSF && st.WrittenZero(fe) {
			fsf := v.FieldByIndex(f.FSFIndex)
			fsf.Set(reflect.Append(fsf, reflect.ValueOf(f.GoName)))
		}
	}
}
