package engine

import (
	"fmt"
	"reflect"
	"sync"
	"sync/atomic"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/variable"
)

// The reflection decoder (refl_decode.go for nodes, refl_sdecode.go for events) does what the
// generated decoders do without a function per type: it reads a table of each struct type, built
// from reflection the first time a value of the type is decoded and kept for the process. The
// table follows the generator's model (gen/schema.go): the same keys, in the same order, so a
// field's number is its index in the F array of the generated meta struct.

// reflKind is the shape of a value, as the generator's Kind.
type reflKind uint8

const (
	rString reflKind = iota
	rBool
	rInt
	rFloat
	rAny
	rObj
	rList
	rMap
)

// reflType describes the type of a field or of an element.
type reflType struct {
	kind reflKind
	ptr  bool
	// typ is the type without its pointer.
	typ  reflect.Type
	elem *reflType
	// metaTyp is the meta struct of an object, read from the meta field of the struct that holds it.
	metaTyp reflect.Type
	// st is the table of an object's struct, built on first use.
	st atomic.Pointer[reflStruct]
	// strs marks []string and map[string]string, which are written without reflection.
	strs bool
	// shorthand marks the element whose node an input rule rewrites before it is decoded.
	shorthand bool
	// zero is the nil of a pointer type, for a map entry written as null.
	zero reflect.Value
	// empty is the list type's slice of no elements, for a list written empty.
	empty reflect.Value
}

// reflField is one decoded key of a struct. Its number in the meta's F array is its index in
// reflStruct.fields.
type reflField struct {
	name   string
	goName string
	// index is the path of the field from the struct value, through embedded structs.
	index []int
	t     *reflType
	// meta is the index of the field's child meta in the meta struct, or -1; metaTyp is its type.
	meta    int
	metaTyp reflect.Type
	// metaEmpty is the child meta of an empty list of objects.
	metaEmpty reflect.Value
	// strMetas marks a child meta of type map[string]FieldMeta, written without reflection.
	strMetas bool
	// forceSend is the path of the ForceSendFields list that takes a written zero, or nil.
	forceSend []int
}

type reflStruct struct {
	fields []reflField
	byName map[string]int32
}

var (
	reflStructs       sync.Map // reflect.Type of a struct -> *reflStruct
	fieldMetaType     = reflect.TypeFor[FieldMeta]()
	stringType        = reflect.TypeFor[string]()
	stringsType       = reflect.TypeFor[[]string]()
	stringMapType     = reflect.TypeFor[map[string]string]()
	stringMetasType   = reflect.TypeFor[map[string]FieldMeta]()
	shorthandElemType = reflect.TypeFor[variable.TargetVariable]()
	rootReflType      = &reflType{kind: rObj, typ: reflect.TypeFor[config.Root](), metaTyp: reflect.TypeFor[RootMeta]()}
)

// info is the table of the struct of an object type.
func (t *reflType) info() *reflStruct {
	if st := t.st.Load(); st != nil {
		return st
	}
	v, ok := reflStructs.Load(t.typ)
	if !ok {
		v, _ = reflStructs.LoadOrStore(t.typ, buildReflStruct(t.typ, t.metaTyp))
	}
	st := v.(*reflStruct)
	t.st.Store(st)
	return st
}

func buildReflStruct(t, meta reflect.Type) *reflStruct {
	st := &reflStruct{byName: map[string]int32{}}
	st.flatten(t, meta, nil, 0, reflJSONDepths(t, 0, map[string]int{}))
	return st
}

// reflEmbedded is the struct an embedded field holds, directly or through a pointer, or nil.
func reflEmbedded(t reflect.Type) reflect.Type {
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t.Kind() != reflect.Struct {
		return nil
	}
	return t
}

// reflJSONKey is the JSON key of a field and whether its tag has omitempty or omitzero; the key
// is "" when the field is not encoded.
func reflJSONKey(sf reflect.StructField) (string, bool) {
	key := sf.Name
	omit := false
	if tag, ok := sf.Tag.Lookup("json"); ok {
		name, opts, _ := cutComma(tag)
		if name == "-" {
			return "", false
		}
		if name != "" {
			key = name
		}
		for opts != "" {
			var o string
			o, opts, _ = cutComma(opts)
			omit = omit || o == "omitempty" || o == "omitzero"
		}
	}
	return key, omit
}

func cutComma(s string) (string, string, bool) {
	for i := range len(s) {
		if s[i] == ',' {
			return s[:i], s[i+1:], true
		}
	}
	return s, "", false
}

// reflJSONDepths maps every JSON key of t to the depth of the field encoding/json uses for it:
// the shallowest one.
func reflJSONDepths(t reflect.Type, depth int, out map[string]int) map[string]int {
	for i := range t.NumField() {
		sf := t.Field(i)
		if sf.Anonymous && reflEmbedded(sf.Type) != nil {
			reflJSONDepths(reflEmbedded(sf.Type), depth+1, out)
			continue
		}
		if !sf.IsExported() {
			continue
		}
		key, _ := reflJSONKey(sf)
		if key == "" {
			continue
		}
		if d, ok := out[key]; !ok || depth < d {
			out[key] = depth
		}
	}
	return out
}

// flatten adds the JSON keys of t, promoting the keys of embedded structs as encoding/json does.
func (st *reflStruct) flatten(t, meta reflect.Type, prefix []int, depth int, depths map[string]int) {
	forceSend := -1
	for i := range t.NumField() {
		if sf := t.Field(i); sf.Name == "ForceSendFields" && !sf.Anonymous {
			forceSend = i
		}
	}
	for i := range t.NumField() {
		sf := t.Field(i)
		index := append(append(make([]int, 0, len(prefix)+1), prefix...), i)
		if sf.Anonymous && reflEmbedded(sf.Type) != nil {
			st.flatten(reflEmbedded(sf.Type), meta, index, depth+1, depths)
			continue
		}
		if !sf.IsExported() {
			continue
		}
		key, omit := reflJSONKey(sf)
		if key == "" || depths[key] != depth {
			continue
		}
		if _, ok := st.byName[key]; ok {
			continue
		}
		f := reflField{name: key, goName: sf.Name, index: index, t: newReflType(sf.Type), meta: -1}
		if mf, ok := meta.FieldByName(sf.Name + "Meta"); ok {
			f.meta, f.metaTyp = mf.Index[0], mf.Type
			f.strMetas = mf.Type == stringMetasType
			switch {
			case f.t.kind == rObj:
				f.t.metaTyp = mf.Type.Elem()
			case f.t.kind == rList && f.t.elem.kind == rObj:
				f.t.elem.metaTyp = mf.Type.Elem()
				f.metaEmpty = reflect.MakeSlice(mf.Type, 0, 0)
			case f.t.kind == rMap && f.t.elem.kind == rObj:
				f.t.elem.metaTyp = mf.Type.Elem().Elem()
			}
		}
		if forceSend >= 0 && omit && !f.t.ptr && f.t.kind < rAny {
			f.forceSend = append(index[:len(index)-1:len(index)-1], forceSend)
		}
		st.byName[key] = int32(len(st.fields))
		st.fields = append(st.fields, f)
	}
}

func newReflType(t reflect.Type) *reflType {
	rt := &reflType{}
	if t.Kind() == reflect.Pointer {
		rt.ptr = true
		rt.zero = reflect.Zero(t)
		t = t.Elem()
	}
	rt.typ = t
	switch t.Kind() {
	case reflect.String:
		rt.kind = rString
	case reflect.Bool:
		rt.kind = rBool
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		rt.kind = rInt
	case reflect.Float32, reflect.Float64:
		rt.kind = rFloat
	case reflect.Interface:
		rt.kind = rAny
	case reflect.Struct:
		rt.kind = rObj
		rt.shorthand = rt.ptr && t == shorthandElemType
	case reflect.Slice:
		rt.kind, rt.elem = rList, newReflType(t.Elem())
		rt.strs = t == stringsType
		rt.empty = reflect.MakeSlice(t, 0, 0)
	case reflect.Map:
		if t.Key().Kind() != reflect.String {
			panic(fmt.Sprintf("map key %s is not a string", t.Key()))
		}
		rt.kind, rt.elem = rMap, newReflType(t.Elem())
		rt.strs = t == stringMapType
	default:
		panic(fmt.Sprintf("kind %s is not supported", t.Kind()))
	}
	return rt
}

// reflAt is the field of v at the index path. An embedded pointer on the way is allocated.
func reflAt(v reflect.Value, index []int) reflect.Value {
	for _, i := range index {
		if v.Kind() == reflect.Pointer {
			if v.IsNil() {
				v.Set(reflect.New(v.Type().Elem()))
			}
			v = v.Elem()
		}
		v = v.Field(i)
	}
	return v
}

// reflResize makes the slice dst, which is addressable, a new slice of n zero elements. The slice
// is grown in place, since a slice made by reflection costs an allocation for its header.
func reflResize(dst, empty reflect.Value, n int) {
	if n == 0 {
		dst.Set(empty)
		return
	}
	dst.SetZero()
	dst.Grow(n)
	dst.SetLen(n)
}

// reflMeta is the FieldMeta that v holds, v being addressable.
func reflMeta(v reflect.Value) *FieldMeta {
	return v.Addr().Interface().(*FieldMeta)
}
