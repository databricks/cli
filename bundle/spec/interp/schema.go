package interp

import (
	"reflect"
	"strings"

	"github.com/databricks/cli/bundle/config"
)

// schemaRoot is the type the schema facts are read from: the config tree the old pipeline decodes
// into (config.Root). The interpreter is test tooling, so reflection over it is fine here.
var schemaRoot = reflect.TypeFor[config.Root]()

// schemaType is the schema type of a concrete path (LANG precise definition 12): "string", "bool",
// "int", "float", "map" (a Go map), "object" (a Go struct), "list", or "" when the path is not a field
// of the config. A list index step does not change the type of its list's element path; the element
// type is returned for a path that ends in an index.
func schemaType(p path) string {
	t, ok := schemaReflectType(p)
	if !ok {
		return ""
	}
	return typeName(deref(t))
}

// schemaReflectType is the Go type of a path of the config, or false when the path is not a field of it.
func schemaReflectType(p path) (reflect.Type, bool) {
	t := schemaRoot
	for _, s := range p {
		t = deref(t)
		switch {
		case s.IsIdx:
			if t.Kind() != reflect.Slice {
				return nil, false
			}
			t = t.Elem()
		case t.Kind() == reflect.Map:
			t = t.Elem()
		case t.Kind() == reflect.Struct:
			f, ok := jsonField(t, s.Key)
			if !ok {
				return nil, false
			}
			t = f.Type
		default:
			return nil, false
		}
	}
	return t, true
}

// typeName names a Go type in the spec's vocabulary.
func typeName(t reflect.Type) string {
	switch t.Kind() {
	case reflect.String:
		return "string"
	case reflect.Bool:
		return "bool"
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return "int"
	case reflect.Float32, reflect.Float64:
		return "float"
	case reflect.Map:
		return "map"
	case reflect.Slice, reflect.Array:
		return "list"
	case reflect.Struct:
		return "object"
	case reflect.Invalid, reflect.Uintptr, reflect.Complex64, reflect.Complex128, reflect.Chan,
		reflect.Func, reflect.Interface, reflect.UnsafePointer, reflect.Pointer:
		return ""
	}
	return ""
}

func deref(t reflect.Type) reflect.Type {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	return t
}

// jsonField finds the struct field of t whose JSON name is k.
func jsonField(t reflect.Type, k string) (reflect.StructField, bool) {
	for _, f := range promoted(t) {
		name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		if name == k {
			return f, true
		}
	}
	return reflect.StructField{}, false
}

// promoted are the fields of a struct as the config decoder sees them: the fields of an embedded
// struct are its own, and a field of the struct itself comes before (and so shadows) a field of the
// same name in an embedded struct (job_runs.*.lifecycle shadows the lifecycle of every resource).
func promoted(t reflect.Type) []reflect.StructField {
	var out []reflect.StructField
	queue := []reflect.Type{t}
	for i := 0; i < len(queue); i++ {
		for f := range queue[i].Fields() {
			if f.Anonymous && deref(f.Type).Kind() == reflect.Struct && f.Tag.Get("json") == "" {
				queue = append(queue, deref(f.Type))
				continue
			}
			out = append(out, f)
		}
	}
	return out
}

// typeAt is the Go type of the config at p, as declared (a pointer is not followed), and whether the
// last step of p is a struct field (not a map key or a list element). ok is false for a path that is
// not in the config.
func typeAt(p path) (t reflect.Type, isField bool) {
	t = schemaRoot
	for _, s := range p {
		t = deref(t)
		switch {
		case s.IsIdx:
			if t.Kind() != reflect.Slice {
				return nilType, false
			}
			t, isField = t.Elem(), false
		case t.Kind() == reflect.Map:
			t, isField = t.Elem(), false
		case t.Kind() == reflect.Struct:
			f, ok := jsonField(t, s.Key)
			if !ok {
				return nilType, false
			}
			t, isField = f.Type, true
		default:
			return nilType, false
		}
	}
	return t, isField
}

// nilType is the type of a path that is not in the config: an interface, which is no struct.
var nilType = reflect.TypeFor[any]()

// structKeys are the JSON names of the fields of a struct, in the order of the struct.
func structKeys(t reflect.Type) []string {
	var out []string
	for _, f := range promoted(t) {
		if name, _, _ := strings.Cut(f.Tag.Get("json"), ","); name != "" && name != "-" {
			out = append(out, name)
		}
	}
	return out
}
