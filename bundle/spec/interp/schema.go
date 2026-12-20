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
	t := schemaRoot
	for _, s := range p {
		t = deref(t)
		switch {
		case s.IsIdx:
			if t.Kind() != reflect.Slice {
				return ""
			}
			t = t.Elem()
		case t.Kind() == reflect.Map:
			t = t.Elem()
		case t.Kind() == reflect.Struct:
			f, ok := jsonField(t, s.Key)
			if !ok {
				return ""
			}
			t = f.Type
		default:
			return ""
		}
	}
	return typeName(deref(t))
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
	for f := range t.Fields() {
		name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		if name == k {
			return f, true
		}
	}
	return reflect.StructField{}, false
}
