// Package schema describes the type graph reachable from a root type using
// reflection. It applies the field rules of libs/dyn/convert (JSON tag names,
// embedded structs inlined breadth-first with the shallowest field winning,
// ForceSendFields owned by the struct that declares the field). It runs once:
// at init time for the table-at-init approaches, or at generation time.
package schema

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"reflect"
	"sort"

	"github.com/databricks/cli/libs/structs/structtag"
	sdkduration "github.com/databricks/databricks-sdk-go/common/types/duration"
	sdkfieldmask "github.com/databricks/databricks-sdk-go/common/types/fieldmask"
	sdktime "github.com/databricks/databricks-sdk-go/common/types/time"
)

// NativeTypes are the SDK types listed in libs/dyn/convert/sdk_native_types.go.
var NativeTypes = []reflect.Type{
	reflect.TypeFor[sdkduration.Duration](),
	reflect.TypeFor[sdktime.Time](),
	reflect.TypeFor[sdkfieldmask.FieldMask](),
}

func IsNative(rt reflect.Type) bool {
	for _, n := range NativeTypes {
		if rt == n {
			return true
		}
	}
	return false
}

type Kind uint8

const (
	String Kind = iota + 1
	Bool
	Int
	Int64
	Float64
	Any
	Struct
	Ptr
	Slice
	Map
	// Native: SDK types written as a string and decoded by their
	// UnmarshalJSON (duration.Duration, time.Time, fieldmask.FieldMask), as
	// in libs/dyn/convert.
	Native
)

func (k Kind) String() string {
	return [...]string{"", "string", "bool", "int", "int64", "float64", "any", "struct", "ptr", "slice", "map", "native"}[k]
}

// Type is one node of the graph. Named string types share Kind String.
type Type struct {
	ID     int
	Kind   Kind
	RT     reflect.Type
	Elem   *Type   // Ptr, Slice, Map
	Key    *Type   // Map; a string kind, possibly named
	Fields []Field // Struct, in declaration (FieldNames) order
	Sorted []int   // Struct: indexes into Fields sorted by Name
}

type Field struct {
	Name   string // JSON name
	GoName string
	Index  []int // reflect index path through embedded structs
	Offset uintptr
	Type   *Type

	// HasFSF: the declaring struct has ForceSendFields, so a written zero
	// value (null, false, 0, "", {} or [], see core.State.WrittenZero) is
	// recorded there, as libs/dyn/convert does.
	HasFSF    bool
	FSFIndex  []int
	FSFOffset uintptr
	// OffsetPath is the chain of (struct type, field name) hops used to
	// generate unsafe.Offsetof expressions.
	Hops []Hop
}

type Hop struct {
	Struct reflect.Type
	GoName string
}

type Graph struct {
	Root  *Type
	Types []*Type
	byRT  map[reflect.Type]*Type
}

func Build(root reflect.Type) *Graph {
	g := &Graph{byRT: map[reflect.Type]*Type{}}
	g.Root = g.typ(root)
	return g
}

func (g *Graph) Lookup(rt reflect.Type) *Type {
	return g.byRT[rt]
}

func (g *Graph) typ(rt reflect.Type) *Type {
	if t, ok := g.byRT[rt]; ok {
		return t
	}
	t := &Type{ID: len(g.Types), RT: rt}
	g.byRT[rt] = t
	g.Types = append(g.Types, t)
	switch rt.Kind() {
	case reflect.String:
		t.Kind = String
	case reflect.Bool:
		t.Kind = Bool
	case reflect.Int:
		t.Kind = Int
	case reflect.Int64:
		t.Kind = Int64
	case reflect.Float64:
		t.Kind = Float64
	case reflect.Interface:
		if rt.NumMethod() != 0 {
			panic(fmt.Sprintf("unsupported interface %s", rt))
		}
		t.Kind = Any
	case reflect.Pointer:
		t.Kind = Ptr
		t.Elem = g.typ(rt.Elem())
	case reflect.Slice:
		t.Kind = Slice
		t.Elem = g.typ(rt.Elem())
	case reflect.Map:
		if rt.Key().Kind() != reflect.String {
			panic(fmt.Sprintf("unsupported map key in %s", rt))
		}
		t.Kind = Map
		t.Key = g.typ(rt.Key())
		t.Elem = g.typ(rt.Elem())
	case reflect.Struct:
		if IsNative(rt) {
			t.Kind = Native
			break
		}
		t.Kind = Struct
		g.fields(t)
	default:
		panic(fmt.Sprintf("unsupported kind %s (%s)", rt.Kind(), rt))
	}
	return t
}

func isScalar(k reflect.Kind) bool {
	switch k {
	case reflect.String, reflect.Bool, reflect.Int, reflect.Int64, reflect.Float64:
		return true
	}
	return false
}

func (g *Graph) fields(t *Type) {
	t.Fields = FieldsOf(t.RT)
	// Resolve field types after the field list is complete so that recursive
	// types see a fully built parent.
	for i := range t.Fields {
		t.Fields[i].Type = g.typ(t.RT.FieldByIndex(t.Fields[i].Index).Type)
	}
	t.Sorted = make([]int, len(t.Fields))
	for i := range t.Sorted {
		t.Sorted[i] = i
	}
	sort.Slice(t.Sorted, func(a, b int) bool { return t.Fields[t.Sorted[a]].Name < t.Fields[t.Sorted[b]].Name })
}

// FieldsOf lists the decodable fields of a struct type; Field.Type is unset.
func FieldsOf(rt reflect.Type) []Field {
	var out []Field
	type item struct {
		index []int
		hops  []Hop
	}
	seen := map[string]bool{}
	queue := []item{{}}
	for qi := 0; qi < len(queue); qi++ {
		prefix := queue[qi]
		styp := rt
		if len(prefix.index) > 0 {
			styp = rt.FieldByIndex(prefix.index).Type
		}
		if styp.Kind() != reflect.Struct {
			panic(fmt.Sprintf("embedded non-struct %s in %s", styp, rt))
		}
		var fsfIndex []int
		if sf, ok := styp.FieldByName("ForceSendFields"); ok && len(sf.Index) == 1 {
			fsfIndex = append(append([]int{}, prefix.index...), sf.Index...)
		}
		for j := range styp.NumField() {
			sf := styp.Field(j)
			idx := append(append([]int{}, prefix.index...), j)
			hops := append(append([]Hop{}, prefix.hops...), Hop{Struct: styp, GoName: sf.Name})
			if sf.Anonymous {
				// Embedded pointers (only config.User's *iam.User, a
				// read-only field the CLI fills in) are not inlined: writing
				// through them needs an allocation on the path.
				if sf.Type.Kind() == reflect.Pointer {
					continue
				}
				queue = append(queue, item{index: idx, hops: hops})
				continue
			}
			if !sf.IsExported() {
				continue
			}
			name := structtag.JSONTag(sf.Tag.Get("json")).Name()
			if name == "" || name == "-" {
				continue
			}
			if seen[name] {
				continue
			}
			seen[name] = true
			f := Field{
				Name:   name,
				GoName: sf.Name,
				Index:  idx,
				Offset: offsetOf(rt, idx),
				Hops:   hops,
			}
			if fsfIndex != nil {
				f.HasFSF = true
				f.FSFIndex = fsfIndex
				f.FSFOffset = offsetOf(rt, fsfIndex)
			}
			out = append(out, f)
		}
	}
	return out
}

func offsetOf(rt reflect.Type, index []int) uintptr {
	var off uintptr
	for _, i := range index {
		f := rt.Field(i)
		off += f.Offset
		rt = f.Type
	}
	return off
}

// NumFields counts struct fields across the graph.
func (g *Graph) NumFields() (structs, fields int) {
	for _, t := range g.Types {
		if t.Kind == Struct {
			structs++
			fields += len(t.Fields)
		}
	}
	return
}

// Fingerprint hashes everything the generated decoders depend on: types,
// kinds, field names, Go paths and ForceSendFields ownership. Generated code
// records it; a test compares it with the live structs so that a stale
// generation fails CI instead of silently dropping new fields.
func (g *Graph) Fingerprint() string {
	h := sha256.New()
	for _, t := range g.Types {
		fmt.Fprintf(h, "%d %s %s", t.ID, t.Kind, t.RT)
		if t.Elem != nil {
			fmt.Fprintf(h, " elem=%d", t.Elem.ID)
		}
		if t.Key != nil {
			fmt.Fprintf(h, " key=%s", t.Key.RT)
		}
		h.Write([]byte{'\n'})
		for _, f := range t.Fields {
			fmt.Fprintf(h, "  %s %s %v %d %v %v\n", f.Name, f.GoName, f.Index, f.Type.ID, f.HasFSF, f.FSFIndex)
		}
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}
