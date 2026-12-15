package convert

import (
	"reflect"
	"slices"
	"sync"

	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/structs/structtag"
)

type orderedField struct {
	key               string
	index             []int
	forceEmpty        bool
	isStruct          bool
	hasDeepForceEmpty bool
	goName            string
	fsfIndex          []int
}

// structInfo holds the type information we need to efficiently
// convert data from a [dyn.Value] to a Go struct.
type structInfo struct {
	// ordered holds pre-resolved field metadata in FieldNames order to avoid
	// allocating a FieldValue slice or doing map lookups on every conversion.
	ordered []orderedField

	// orderByKey maps JSON field name to index in ordered.
	orderByKey map[string]int

	// forceSendIdx is the direct field index of ForceSendFields on this struct, or -1.
	forceSendIdx int

	// FieldNames is ordered list of fields
	FieldNames []string

	// Fields maps the JSON-name of the field to the field's index for use with [FieldByIndex].
	Fields map[string][]int

	// ValueField maps to the field with a [dyn.Value].
	// The underlying type is expected to only have one of these.
	ValueField []int

	// Tracks which fields do not have omitempty annotation
	ForceEmpty map[string]bool

	// Maps JSON-name of the field to Golang struct name
	GolangNames map[string]string

	// ForceSendFieldsIndex maps the JSON-name of the field to the index path (for
	// use with [reflect.Value.FieldByIndex]) of the ForceSendFields slice that
	// governs it: the one declared by the struct that also declares the field.
	// The path is static per type, so we resolve it once here rather than walking
	// the value at conversion time. It can be more than one element deep because a
	// field's declaring struct may be embedded several levels down (e.g.
	// PostgresProject -> PostgresProjectConfig -> ProjectSpec). A field whose
	// declaring struct has no ForceSendFields has no entry.
	ForceSendFieldsIndex map[string][]int
}

// structInfoCache caches type information.
var structInfoCache sync.Map // map[reflect.Type]*structInfo

// getStructInfo returns the [structInfo] for the given type.
// It lazily populates a cache, so the first call for a given
// type is slower than subsequent calls for that same type.
func getStructInfo(typ reflect.Type) *structInfo {
	if cached, ok := structInfoCache.Load(typ); ok {
		return cached.(*structInfo)
	}
	si := buildStructInfo(typ)
	actual, _ := structInfoCache.LoadOrStore(typ, &si)
	return actual.(*structInfo)
}

// buildStructInfo populates a new [structInfo] for the given type.
func buildStructInfo(typ reflect.Type) structInfo {
	out := structInfo{
		forceSendIdx:         -1,
		Fields:               make(map[string][]int),
		ForceEmpty:           make(map[string]bool),
		GolangNames:          make(map[string]string),
		ForceSendFieldsIndex: make(map[string][]int),
	}
	if sf, ok := typ.FieldByName("ForceSendFields"); ok && len(sf.Index) == 1 {
		out.forceSendIdx = sf.Index[0]
	}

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
				queue = append(queue, append(prefix, sf.Index...))
				continue
			}

			// If this field has type [dyn.Value], we populate it with the source [dyn.Value] from [ToTyped].
			if sf.IsExported() && sf.Type == configValueType {
				if out.ValueField != nil {
					panic("multiple dyn.Value fields")
				}
				out.ValueField = append(prefix, sf.Index...)
				continue
			}

			jtag := structtag.JSONTag(sf.Tag.Get("json"))
			name := jtag.Name()
			if name == "" || name == "-" {
				continue
			}

			// Top level fields always take precedence.
			// Therefore, if it is already set, we ignore it.
			if _, ok := out.Fields[name]; ok {
				continue
			}

			out.FieldNames = append(out.FieldNames, name)
			out.Fields[name] = append(prefix, sf.Index...)
			if !jtag.OmitEmpty() && !jtag.OmitZero() {
				out.ForceEmpty[name] = true
			}
			out.GolangNames[name] = sf.Name

			// The field is declared directly in this struct, so it is governed by
			// this struct's ForceSendFields (if it has one).
			if forceSendFieldsIndex != nil {
				out.ForceSendFieldsIndex[name] = forceSendFieldsIndex
			}
		}
	}

	out.ordered = make([]orderedField, len(out.FieldNames))
	out.orderByKey = make(map[string]int, len(out.FieldNames))
	for i, name := range out.FieldNames {
		out.orderByKey[name] = i
		idx := out.Fields[name]
		ft := typ.FieldByIndex(idx).Type
		isStruct := ft.Kind() == reflect.Struct && !slices.Contains(sdkNativeTypes, ft)
		var deepFE bool
		if isStruct {
			deepFE = structHasForceEmpty(ft, map[reflect.Type]bool{typ: true})
		}
		out.ordered[i] = orderedField{
			key:               name,
			index:             idx,
			forceEmpty:        out.ForceEmpty[name],
			isStruct:          isStruct,
			hasDeepForceEmpty: deepFE,
			goName:            out.GolangNames[name],
			fsfIndex:          out.ForceSendFieldsIndex[name],
		}
	}

	return out
}

func structHasForceEmpty(typ reflect.Type, seen map[reflect.Type]bool) bool {
	if seen[typ] {
		return false
	}
	seen[typ] = true
	for sf := range typ.Fields() {
		if sf.Anonymous {
			ft := sf.Type
			if ft.Kind() == reflect.Pointer {
				ft = ft.Elem()
			}
			if ft.Kind() == reflect.Struct && structHasForceEmpty(ft, seen) {
				return true
			}
			continue
		}
		jtag := structtag.JSONTag(sf.Tag.Get("json"))
		name := jtag.Name()
		if name == "" || name == "-" {
			continue
		}
		if !jtag.OmitEmpty() && !jtag.OmitZero() {
			return true
		}
		if sf.Type.Kind() == reflect.Struct && !slices.Contains(sdkNativeTypes, sf.Type) {
			if structHasForceEmpty(sf.Type, seen) {
				return true
			}
		}
	}
	return false
}

type FieldValue struct {
	Key      string
	Value    reflect.Value
	IsForced bool
}

func (s *structInfo) FieldValues(v reflect.Value) []FieldValue {
	out := make([]FieldValue, 0, len(s.Fields))

	for _, k := range s.FieldNames {
		fv := fieldByIndex(v, s.Fields[k])

		if fv.IsValid() {
			isForced := true

			// TODO: we should use isEmptyForOmitEmpty instead of IsZero()
			if fv.IsZero() {
				isForced = s.isForceSend(v, k)
			}

			out = append(out, FieldValue{
				Key:      k,
				Value:    fv,
				IsForced: isForced,
			})
		}
	}

	return out
}

// isForceSend reports whether the field named k is listed in the ForceSendFields
// that governs it (see structInfo.ForceSendFieldsIndex).
func (s *structInfo) isForceSend(v reflect.Value, k string) bool {
	return isForceSendByIndex(v, s.ForceSendFieldsIndex[k], s.GolangNames[k])
}

func isForceSendByIndex(v reflect.Value, index []int, goName string) bool {
	if len(index) == 0 {
		return false
	}
	fsf := fieldByIndex(v, index)
	if !fsf.IsValid() {
		return false
	}
	return slices.Contains(fsf.Interface().([]string), goName)
}

// fieldByIndex resolves the value at the given index path, dereferencing embedded
// pointer structs on the way. It returns an invalid value if a nil pointer is met.
func fieldByIndex(v reflect.Value, index []int) reflect.Value {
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

// Type of [dyn.Value].
var configValueType = reflect.TypeFor[dyn.Value]()
