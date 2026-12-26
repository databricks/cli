package engine

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/variable"
	sdkduration "github.com/databricks/databricks-sdk-go/common/types/duration"
	sdkfieldmask "github.com/databricks/databricks-sdk-go/common/types/fieldmask"
	sdktime "github.com/databricks/databricks-sdk-go/common/types/time"
)

// The decoder (refl_sdecode.go) has no function per type: it reads a table of each struct type,
// built from reflection the first time a value of the type is decoded and kept for the process, so
// a new field of a config or SDK type needs no regeneration to be read. The table follows the
// generator's model (gen/schema.go): the same keys, in the same order, so a field's number is its
// index in the F array of the generated meta struct.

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
	// rText is a struct of the SDK that a file writes as one string: a duration, a time, a field
	// mask (gen.KText). It is read as a string, which is its kind in the flat schema, and parsed by
	// the type's own JSON.
	rText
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
	// shorthand marks the element whose value an input rule rewrites before it is decoded.
	shorthand bool
	// emptyIfNull marks the element that is an empty object when it is written with no value.
	emptyIfNull bool
	// zero is the nil of a pointer type, for a map entry written as null.
	zero reflect.Value
	// sch is the record of the type in the flat schema (gen_schema.go), or -1 when it is not known.
	sch int32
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
	// strMetas marks a child meta of type map[string]FieldMeta, written without reflection.
	strMetas bool
	// forceSend is the path of the ForceSendFields list that takes a written zero, or nil.
	forceSend []int
	// class is the merge class of a list (scAppend, scSet, scKeyed).
	class uint8
	// records is whether the old pipeline's tree keeps a zero written to the field (spec §4, N7):
	// the field has no omitempty, or the struct that declares it has ForceSendFields. A pointer and
	// a value of type any record too, which their type says.
	records bool
	// later is set for a field that the load does not decode until it is read: the resources of a
	// target, which only the selected target needs. sch is its type in the flat schema, which the
	// load checks it with meanwhile.
	later bool
	sch   int32
	// internal is set for a field tagged bundle:"internal" that the CLI fills in itself: a file that
	// writes it is warned and the value is not decoded (internalField).
	internal bool
}

type reflStruct struct {
	fields []reflField
	byName map[string]int32
	// embedded are the paths of the structs the type embeds through a pointer. The decoder makes
	// them all, so that a field they promote is read without a test, whichever keys a file wrote.
	embedded [][]int
}

// makeEmbedded allocates the structs that the struct v embeds through a pointer.
func (st *reflStruct) makeEmbedded(v reflect.Value) {
	for _, index := range st.embedded {
		if e := reflAt(v, index); e.IsNil() {
			e.Set(reflect.New(e.Type().Elem()))
		}
	}
}

// reflStructs maps the reflect.Type of a struct to its *reflStruct.
var reflStructs sync.Map

// reflSchema maps the reflect.Type of a struct to the index of its record in the flat schema. A
// struct is entered when the table of a struct that holds it is built, so a table that is asked for
// by type alone (sreflInto) finds its record.
var reflSchema sync.Map

// reflKnown are the types the tables name.
type reflKnown struct {
	stringSlice, stringMap, stringMetas, shorthandElem, variableElem reflect.Type
	root                                                             *reflType
	// text are the SDK types with their own JSON, which the old pipeline reads and writes as
	// strings (libs/dyn/convert/sdk_native_types.go).
	text []reflect.Type
}

var reflTypes = sync.OnceValue(func() *reflKnown {
	return &reflKnown{
		stringSlice:   reflect.TypeFor[[]string](),
		stringMap:     reflect.TypeFor[map[string]string](),
		stringMetas:   reflect.TypeFor[map[string]FieldMeta](),
		shorthandElem: reflect.TypeFor[variable.TargetVariable](),
		variableElem:  reflect.TypeFor[variable.Variable](),
		root:          &reflType{kind: rObj, typ: reflect.TypeFor[config.Root](), metaTyp: reflect.TypeFor[RootMeta]()},
		text:          []reflect.Type{reflect.TypeFor[sdkduration.Duration](), reflect.TypeFor[sdktime.Time](), reflect.TypeFor[sdkfieldmask.FieldMask]()},
	}
})

// info is the table of the struct of an object type.
func (t *reflType) info() *reflStruct {
	if st := t.st.Load(); st != nil {
		return st
	}
	v, ok := reflStructs.Load(t.typ)
	if !ok {
		v, _ = reflStructs.LoadOrStore(t.typ, buildReflStruct(t.typ, t.metaTyp, t.sch))
	}
	st := v.(*reflStruct)
	t.st.Store(st)
	return st
}

// reflCand is a field of a struct or of a struct it embeds, before the choice between fields of
// the same key.
type reflCand struct {
	sf    reflect.StructField
	key   string
	omit  bool
	depth int
	index []int
	// forceSend is the path of the ForceSendFields list of the struct that declares the field, or nil.
	forceSend []int
}

// reflCollect lists the encoded fields of t in order, with the fields of embedded structs in the
// place of the embedding, as the generator's model does. The paths of the structs embedded through
// a pointer are added to embedded.
func reflCollect(out []reflCand, t reflect.Type, prefix []int, depth int, embedded *[][]int) []reflCand {
	first := len(out)
	var forceSend []int
	for i := range t.NumField() {
		sf := t.Field(i)
		index := append(append(make([]int, 0, len(prefix)+1), prefix...), i)
		if sf.Anonymous {
			if emb := reflEmbedded(sf.Type); emb != nil {
				if sf.Type.Kind() == reflect.Pointer {
					*embedded = append(*embedded, index)
				}
				out = reflCollect(out, emb, index, depth+1, embedded)
				continue
			}
		}
		if sf.Name == "ForceSendFields" {
			forceSend = index
		}
		if !sf.IsExported() || reflOutputOnly(sf.Type) {
			continue
		}
		key, omit := reflJSONKey(sf)
		if key == "" {
			continue
		}
		out = append(out, reflCand{sf: sf, key: key, omit: omit, depth: depth, index: index})
	}
	if forceSend != nil {
		for i := first; i < len(out); i++ {
			if out[i].depth == depth {
				out[i].forceSend = forceSend
			}
		}
	}
	return out
}

// reflOutputOnly is whether a field holds a section the CLI adds to its output (config.Root's
// __locations and __references), not configuration: the generator's model leaves it out too.
func reflOutputOnly(t reflect.Type) bool {
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	return strings.Contains(t.PkgPath()+"/", "/libs/dyn/")
}

// buildReflStruct is the table of struct t, whose meta struct is meta. A key that several fields
// have goes to the shallowest one, as in encoding/json, and to the first of these.
func buildReflStruct(t, meta reflect.Type, sch int32) *reflStruct {
	if sch < 0 {
		if v, ok := reflSchema.Load(t); ok {
			sch = v.(int32)
		}
	}
	var embedded [][]int
	cands := reflCollect(make([]reflCand, 0, 2*t.NumField()), t, nil, 0, &embedded)
	depths := make(map[string]int, len(cands))
	for i := range cands {
		if d, ok := depths[cands[i].key]; !ok || cands[i].depth < d {
			depths[cands[i].key] = cands[i].depth
		}
	}
	// the child metas follow Self and F, each named after its field
	type childMeta struct {
		index int
		typ   reflect.Type
	}
	metas := make(map[string]childMeta, meta.NumField())
	for j := 2; j < meta.NumField(); j++ {
		mf := meta.Field(j)
		metas[strings.TrimSuffix(mf.Name, "Meta")] = childMeta{j, mf.Type}
	}
	st := &reflStruct{byName: make(map[string]int32, len(depths)), fields: make([]reflField, 0, len(depths)), embedded: embedded}
	types := make([]reflType, len(depths))
	for i := range cands {
		c := &cands[i]
		if depths[c.key] != c.depth {
			continue
		}
		if _, ok := st.byName[c.key]; ok {
			continue
		}
		ft := &types[len(st.fields)]
		f := reflField{name: c.key, goName: c.sf.Name, index: c.index, t: ft, meta: -1, records: !c.omit || c.forceSend != nil}
		fsch := int32(-1)
		if sch >= 0 {
			if sf := schemaTypes[sch].field(c.key); sf != nil {
				fsch, f.class = int32(sf.typ), sf.class
				f.sch, f.later = fsch, t == targetType && c.key == "resources"
			}
		}
		initReflType(ft, c.sf.Type, fsch)
		if mf, ok := metas[c.sf.Name]; ok {
			f.meta, f.metaTyp = mf.index, mf.typ
			f.strMetas = mf.typ == reflTypes().stringMetas
			switch {
			case ft.kind == rObj:
				ft.metaTyp = mf.typ.Elem()
			case ft.kind == rList && ft.elem.kind == rObj:
				ft.elem.metaTyp = mf.typ.Elem()
			case ft.kind == rMap && ft.elem.kind == rObj:
				ft.elem.metaTyp = mf.typ.Elem().Elem()
			}
		}
		if c.omit && !ft.ptr && ft.kind < rAny {
			f.forceSend = c.forceSend
		}
		f.internal = isInternalField(t, c.sf)
		st.byName[c.key] = int32(len(st.fields))
		st.fields = append(st.fields, f)
	}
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
		name, opts, _ := strings.Cut(tag, ",")
		if name == "-" {
			return "", false
		}
		if name != "" {
			key = name
		}
		for opts != "" {
			var o string
			o, opts, _ = strings.Cut(opts, ",")
			omit = omit || o == "omitempty" || o == "omitzero"
		}
	}
	return key, omit
}

func initReflType(rt *reflType, t reflect.Type, sch int32) {
	rt.sch = sch
	elemSch := int32(-1)
	if sch >= 0 {
		elemSch = int32(schemaTypes[sch].ref)
	}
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
		if slices.Contains(reflTypes().text, t) {
			rt.kind = rText
			break
		}
		rt.kind = rObj
		if sch >= 0 {
			reflSchema.Store(t, sch)
		}
		rt.shorthand = rt.ptr && t == reflTypes().shorthandElem
		rt.emptyIfNull = rt.ptr && t == reflTypes().variableElem && emptyVariable
	case reflect.Slice:
		rt.kind, rt.elem = rList, &reflType{}
		initReflType(rt.elem, t.Elem(), elemSch)
		rt.strs = t == reflTypes().stringSlice
	case reflect.Map:
		if t.Key().Kind() != reflect.String {
			panic(fmt.Sprintf("map key %s is not a string", t.Key()))
		}
		rt.kind, rt.elem = rMap, &reflType{}
		initReflType(rt.elem, t.Elem(), elemSch)
		rt.strs = t == reflTypes().stringMap
	default:
		panic(fmt.Sprintf("kind %s is not supported", t.Kind()))
	}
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
func reflResize(dst reflect.Value, n int) {
	if n == 0 {
		dst.Set(reflect.MakeSlice(dst.Type(), 0, 0))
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
