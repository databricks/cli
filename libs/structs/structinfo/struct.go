// Package structinfo holds cached, per-type information about structs: the fields by JSON
// name, which of them omit empty values, and the ForceSendFields that governs each.
package structinfo

import (
	"reflect"
	"slices"
	"sync"

	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/cli/libs/structs/structtag"
	sdkduration "github.com/databricks/databricks-sdk-go/common/types/duration"
	sdkfieldmask "github.com/databricks/databricks-sdk-go/common/types/fieldmask"
	sdktime "github.com/databricks/databricks-sdk-go/common/types/time"
)

// Struct holds the type information of a struct for converting between
// the configuration tree and the typed value: JSON names, omitempty, ForceSendFields.
type Struct struct {
	// List holds the fields in the order they are declared, the fields of the embedded
	// structs after those of the struct itself.
	List []StructField

	// ByKey maps the JSON name of a field to its index in List.
	ByKey map[string]int

	// ForceSendGroups holds the distinct index paths (for [FieldByIndex]) of the
	// ForceSendFields slices that govern the fields: each field is governed by the one
	// declared by the struct that declares the field, which may be embedded several
	// levels down (e.g. PostgresProject -> PostgresProjectConfig -> ProjectSpec).
	ForceSendGroups [][]int

	// ForceSendTargets maps, per ForceSendGroups entry, the Go field names listed in
	// that ForceSendFields to their index in List.
	ForceSendTargets []map[string]int
}

// Field returns the field with the JSON name k, or nil if there is none.
func (s *Struct) Field(k string) *StructField {
	i, ok := s.ByKey[k]
	if !ok {
		return nil
	}
	return &s.List[i]
}

// Index returns the index path (for [FieldByIndex]) of the field with the JSON name k.
func (s *Struct) Index(k string) ([]int, bool) {
	if f := s.Field(k); f != nil {
		return f.Index, true
	}
	return nil, false
}

// ForceSendIndex returns the index path of the ForceSendFields that governs the field with
// the JSON name k, if the struct that declares the field has one.
func (s *Struct) ForceSendIndex(k string) ([]int, bool) {
	if f := s.Field(k); f != nil && f.ForceSendGroup >= 0 {
		return s.ForceSendGroups[f.ForceSendGroup], true
	}
	return nil, false
}

// StructField describes a field of a struct.
type StructField struct {
	Key        string
	Index      []int
	GolangName string

	// ForceEmpty is set for fields without omitempty.
	ForceEmpty bool

	// Dot is set if Key can be written as a dotted path component (see
	// [structpath.NewDotString]), which is true for every JSON name in practice.
	Dot bool

	// ForceSendGroup is the index in [Struct.ForceSendGroups] of the
	// ForceSendFields governing the field, or -1.
	ForceSendGroup int
}

var structCache sync.Map // reflect.Type -> *Struct

// StructOf returns the [Struct] for the given type.
// It lazily populates a cache, so the first call for a given
// type is slower than subsequent calls for that same type.
func StructOf(typ reflect.Type) *Struct {
	if si, ok := structCache.Load(typ); ok {
		return si.(*Struct)
	}
	si, _ := structCache.LoadOrStore(typ, newStruct(typ))
	return si.(*Struct)
}

// newStruct populates a new [Struct] for the given type.
func newStruct(typ reflect.Type) *Struct {
	out := &Struct{ByKey: map[string]int{}}

	// Queue holds the indexes of the structs to visit.
	// It is initialized with a single empty slice to visit the top level struct.
	queue := [][]int{{}}
	for i := 0; i < len(queue); i++ {
		prefix := queue[i]

		// Traverse embedded anonymous types (if prefix is non-empty).
		styp := typ
		if len(prefix) > 0 {
			styp = styp.FieldByIndex(prefix).Type
		}

		// Dereference pointer type.
		if styp.Kind() == reflect.Pointer {
			styp = styp.Elem()
		}

		// Index path to the ForceSendFields declared by this struct, if any. All
		// fields declared directly by this struct are governed by it. The len==1
		// check excludes a ForceSendFields promoted from an embedded struct: that
		// one governs the embedded struct's own fields, which we visit separately.
		var forceSendFieldsIndex []int
		if sf, ok := styp.FieldByName("ForceSendFields"); ok && len(sf.Index) == 1 {
			forceSendFieldsIndex = append(slices.Clone(prefix), sf.Index...)
		}

		nf := styp.NumField()
		for j := range nf {
			sf := styp.Field(j)

			// Recurse into anonymous fields.
			if sf.Anonymous {
				queue = append(queue, slices.Concat(prefix, sf.Index))
				continue
			}

			jtag := structtag.JSONTag(sf.Tag.Get("json"))
			name := jtag.Name()
			if name == "" || name == "-" {
				continue
			}

			// Top level fields always take precedence.
			// Therefore, if it is already set, we ignore it.
			if _, ok := out.ByKey[name]; ok {
				continue
			}

			// The field is declared directly in this struct, so it is governed by
			// this struct's ForceSendFields (if it has one).
			group := -1
			if forceSendFieldsIndex != nil {
				group = forceSendGroup(out, forceSendFieldsIndex)
			}
			out.ByKey[name] = len(out.List)
			out.List = append(out.List, StructField{
				Key:            name,
				Index:          slices.Concat(prefix, sf.Index),
				GolangName:     sf.Name,
				ForceEmpty:     !jtag.OmitEmpty() && !jtag.OmitZero(),
				Dot:            structpath.NewStringKey(nil, name).IsDotString(),
				ForceSendGroup: group,
			})
		}
	}

	out.ForceSendTargets = make([]map[string]int, len(out.ForceSendGroups))
	for i, f := range out.List {
		if f.ForceSendGroup < 0 {
			continue
		}
		m := out.ForceSendTargets[f.ForceSendGroup]
		if m == nil {
			m = map[string]int{}
			out.ForceSendTargets[f.ForceSendGroup] = m
		}
		m[f.GolangName] = i
	}
	return out
}

// forceSendGroup returns the index of the ForceSendFields path index in
// out.ForceSendGroups, adding it if needed.
func forceSendGroup(out *Struct, index []int) int {
	for i, g := range out.ForceSendGroups {
		if slices.Equal(g, index) {
			return i
		}
	}
	out.ForceSendGroups = append(out.ForceSendGroups, index)
	return len(out.ForceSendGroups) - 1
}

// IsForceSend reports whether the field named k is listed in the ForceSendFields
// that governs it (see [Struct.ForceSendIndex]).
func (s *Struct) IsForceSend(v reflect.Value, k string) bool {
	index, ok := s.ForceSendIndex(k)
	if !ok {
		return false
	}
	fsf := FieldByIndex(v, index)
	if !fsf.IsValid() {
		return false
	}
	return slices.Contains(fsf.Interface().([]string), s.Field(k).GolangName)
}

// FieldByIndex resolves the value at the given index path, dereferencing embedded
// pointer structs on the way. It returns an invalid value if a nil pointer is met.
func FieldByIndex(v reflect.Value, index []int) reflect.Value {
	for i, x := range index {
		if i > 0 {
			if v.Kind() == reflect.Pointer && v.Type().Elem().Kind() == reflect.Struct {
				if v.IsNil() {
					return reflect.Value{}
				}
				v = v.Elem()
			}
		}
		v = v.Field(x)
	}
	return v
}

// GetOrNewFieldByIndex resolves the value at the given index path within an addressable
// struct, allocating intermediate structs embedded as pointer types along the way.
func GetOrNewFieldByIndex(v reflect.Value, index []int) reflect.Value {
	for i, x := range index {
		if i > 0 {
			if v.Kind() == reflect.Pointer {
				if v.IsNil() {
					v.Set(reflect.New(v.Type().Elem()))
				}
				v = v.Elem()
			}
		}
		v = v.Field(x)
	}
	return v
}

// sdkNativeTypes are SDK types with custom JSON marshaling to and from a string.
// The configuration represents them as strings.
var sdkNativeTypes = []reflect.Type{
	reflect.TypeFor[sdkduration.Duration](),   // Protobuf duration format (e.g., "300s")
	reflect.TypeFor[sdktime.Time](),           // RFC3339 timestamp format (e.g., "2023-12-25T10:30:00Z")
	reflect.TypeFor[sdkfieldmask.FieldMask](), // Comma-separated paths (e.g., "name,age,email")
}

// IsSDKNativeType reports whether typ is an SDK type represented as a string.
func IsSDKNativeType(typ reflect.Type) bool {
	return slices.Contains(sdkNativeTypes, typ)
}
