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
	for _, f := range promoted(t) {
		name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		if name == k {
			return f, true
		}
	}
	return reflect.StructField{}, false
}

// promoted are the fields of a struct as encoding/json sees them: the fields of an embedded struct
// are its own, one level deeper.
func promoted(t reflect.Type) []reflect.StructField {
	var out []reflect.StructField
	for f := range t.Fields() {
		if f.Anonymous && deref(f.Type).Kind() == reflect.Struct && f.Tag.Get("json") == "" {
			out = append(out, promoted(deref(f.Type))...)
			continue
		}
		out = append(out, f)
	}
	return out
}

// alwaysEmitted reports whether the JSON of the config has the field at p even when it is empty: a
// struct value is encoded as {} (the old pipeline does), a pointer is not.
func alwaysEmitted(p path) bool {
	t := schemaRoot
	var last reflect.StructField
	for _, s := range p {
		t = deref(t)
		switch {
		case s.IsIdx:
			if t.Kind() != reflect.Slice {
				return false
			}
			t = t.Elem()
		case t.Kind() == reflect.Map:
			t = t.Elem()
		case t.Kind() == reflect.Struct:
			f, ok := jsonField(t, s.Key)
			if !ok {
				return false
			}
			last = f
			t = f.Type
		default:
			return false
		}
	}
	// encoding/json never omits a struct value, whatever its tag says; a pointer is written when set.
	return last.Type.Kind() == reflect.Struct
}

// omittedEmpty reports whether the JSON of the config leaves out the value c at p: an empty map, list
// or string of a field whose tag has omitempty. encoding/json never omits a struct, whatever its tag.
func omittedEmpty(p path, c *Value) bool {
	empty := (c.K == mapv && len(c.Keys) == 0) || (c.K == list && len(c.Elems) == 0) || (c.K == scalar && c.V == "")
	if !empty || schemaType(p) == "object" {
		return false
	}
	f, ok := schemaField(p)
	if !ok {
		return false
	}
	opts := f.Tag.Get("json")
	return strings.Contains(opts, "omitempty") || strings.Contains(opts, "omitzero")
}

// schemaField is the struct field of the config at p, if p is one.
func schemaField(p path) (reflect.StructField, bool) {
	t := schemaRoot
	var last reflect.StructField
	for _, s := range p {
		t = deref(t)
		switch {
		case s.IsIdx:
			if t.Kind() != reflect.Slice {
				return last, false
			}
			t = t.Elem()
		case t.Kind() == reflect.Map:
			t = t.Elem()
		case t.Kind() == reflect.Struct:
			f, ok := jsonField(t, s.Key)
			if !ok {
				return last, false
			}
			last = f
			t = f.Type
		default:
			return last, false
		}
	}
	return last, last.Name != ""
}

// alwaysFields are the JSON names of the non-pointer struct fields of the config struct at p. The
// encoder writes each of them even when nothing sets it (as {}), so they are children of p in the
// output whether a file or a rule names them.
func alwaysFields(p path) []string {
	t := schemaRoot
	for _, s := range p {
		t = deref(t)
		switch {
		case s.IsIdx:
			if t.Kind() != reflect.Slice {
				return nil
			}
			t = t.Elem()
		case t.Kind() == reflect.Map:
			t = t.Elem()
		case t.Kind() == reflect.Struct:
			f, ok := jsonField(t, s.Key)
			if !ok {
				return nil
			}
			t = f.Type
		default:
			return nil
		}
	}
	t = deref(t)
	if t.Kind() != reflect.Struct {
		return nil
	}
	var out []string
	for _, f := range promoted(t) {
		name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		if name != "" && name != "-" && f.Type.Kind() == reflect.Struct {
			out = append(out, name)
		}
	}
	return out
}
