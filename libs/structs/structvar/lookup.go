package structvar

import (
	"fmt"
	"reflect"
	"slices"

	"github.com/databricks/cli/libs/structs/structinfo"

	"github.com/databricks/cli/libs/structs/structpath"
)

// LookupError is returned by [View.LookupWithDefaults] when the path cannot be followed.
type LookupError struct {
	msg string
}

func (e *LookupError) Error() string {
	return e.msg
}

// KeyNotFoundError is returned by [View.LookupWithDefaults] for a missing key.
type KeyNotFoundError struct {
	Path        *structpath.PathNode
	Suggestions []string
}

func (e *KeyNotFoundError) Error() string {
	return fmt.Sprintf("key not found at %q%s", e.Path, DidYouMean(e.Suggestions))
}

func indexedKind(c pathComponent) string {
	if c.isKey {
		return "map"
	}
	return "sequence"
}

// LookupWithDefaults returns the value at path. Fields that are declared in the type
// but not set resolve to their zero value: e.g. ${bundle.git.origin_url} resolves to an
// empty string if a bundle isn't located in a Git repository (yet).
func (x View) LookupWithDefaults(path *structpath.PathNode) (View, error) {
	cs, _, err := canonical(path)
	if err != nil {
		return View{}, &LookupError{err.Error()}
	}
	var p *structpath.PathNode
	for _, c := range cs {
		p = c.child(p)
		kind := x.Kind()
		if c.isKey {
			switch kind {
			case KindMap:
			case KindNil:
				return View{}, &LookupError{fmt.Sprintf("expected a %s to index %q, found nil", indexedKind(c), p)}
			default:
				return View{}, &LookupError{fmt.Sprintf("expected a map to index %q, found %s", p, kind)}
			}
			child := x.Get(c.key)
			if !child.IsValid() {
				zero, ok := zeroField(x, c.key)
				if !ok {
					return View{}, &KeyNotFoundError{Path: p, Suggestions: SuggestKeys(lookupKeys(x), c.key)}
				}
				child = zero
			}
			x = child
			continue
		}

		switch kind {
		case KindSequence:
		case KindNil:
			return View{}, &LookupError{fmt.Sprintf("expected a %s to index %q, found nil", indexedKind(c), p)}
		default:
			return View{}, &LookupError{fmt.Sprintf("expected a sequence to index %q, found %s", p, kind)}
		}
		child := x.Index(c.index)
		if !child.IsValid() {
			return View{}, &LookupError{fmt.Sprintf("index out of bounds at %q", p)}
		}
		x = child
	}
	return withMissingFields(x), nil
}

// withMissingFields returns x with the fields of every struct in it that are not set
// filled in with their zero values, like convert.IncludeMissingFields: a reference to a
// whole struct (e.g. ${bundle.git}) resolves to all its fields. The values keep their
// locations; references become the strings that hold them.
func withMissingFields(x View) View {
	if !x.IsValid() || x.Kind() != KindMap && x.Kind() != KindSequence {
		return x
	}
	v, _ := x.deref()
	if !v.IsValid() || !hasStructs(v.Type(), nil) {
		return x
	}
	filled := fillMissing(x.AsAny(), v.Type(), nil)
	return NewView(&filled, nil, x.loc)
}

// hasStructs reports whether values of type t contain a struct.
func hasStructs(t reflect.Type, seen []reflect.Type) bool {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if slices.Contains(seen, t) {
		return false
	}
	switch t.Kind() {
	case reflect.Struct:
		return !structinfo.IsSDKNativeType(t)
	case reflect.Map, reflect.Slice:
		return hasStructs(t.Elem(), append(seen, t))
	default:
		return false
	}
}

// fillMissing fills in the fields that v, the configuration tree of a value of type t,
// does not have, with their zero values (see [withMissingFields]). seen holds the struct
// types being filled, to stop at recursive types.
func fillMissing(v any, t reflect.Type, seen []reflect.Type) any {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	switch t.Kind() {
	case reflect.Struct:
		if structinfo.IsSDKNativeType(t) {
			return v
		}
		m, ok := v.(map[string]any)
		if !ok {
			return v // null or a reference
		}
		seen = append(seen, t)
		info := structinfo.StructOf(t)
		for _, f := range info.List {
			k, ft := f.Key, t.FieldByIndex(f.Index).Type
			if c, ok := m[k]; ok {
				m[k] = fillMissing(c, ft, seen)
				continue
			}
			for ft.Kind() == reflect.Pointer {
				ft = ft.Elem()
			}
			if slices.Contains(seen, ft) {
				continue
			}
			if zero, ok := zeroTree(ft, seen); ok {
				m[k] = zero
			}
		}
		return m
	case reflect.Map:
		if m, ok := v.(map[string]any); ok {
			for k, c := range m {
				m[k] = fillMissing(c, t.Elem(), seen)
			}
		}
		return v
	case reflect.Slice:
		if s, ok := v.([]any); ok {
			for i, c := range s {
				s[i] = fillMissing(c, t.Elem(), seen)
			}
		}
		return v
	default:
		return v
	}
}

// zeroTree returns the configuration tree of the zero value of t, the way
// convert.IncludeMissingFields fills in a missing field, and false for types it skips.
func zeroTree(t reflect.Type, seen []reflect.Type) (any, bool) {
	switch t.Kind() {
	case reflect.Struct:
		// An SDK native type (e.g. a duration) is a string that "" does not decode into.
		if structinfo.IsSDKNativeType(t) {
			return nil, false
		}
		return fillMissing(map[string]any{}, t, seen), true
	case reflect.Map:
		return fillMissing(map[string]any{}, t, seen), true
	case reflect.Slice:
		return []any{}, true
	case reflect.String:
		return "", true
	case reflect.Bool:
		return false, true
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return int64(0), true
	case reflect.Float32, reflect.Float64:
		return float64(0), true
	default:
		return nil, false
	}
}

// structType returns the struct type of the value, if it is a struct.
func structType(x View) (reflect.Type, bool) {
	t := x.Reflect().Type()
	for t.Kind() == reflect.Pointer || t.Kind() == reflect.Interface {
		if t.Kind() == reflect.Interface {
			v := x.Reflect()
			for v.Kind() == reflect.Pointer || v.Kind() == reflect.Interface {
				if v.IsNil() {
					return nil, false
				}
				v = v.Elem()
			}
			t = v.Type()
			continue
		}
		t = t.Elem()
	}
	return t, t.Kind() == reflect.Struct && !structinfo.IsSDKNativeType(t)
}

// fillableFieldType returns the type of the struct field with JSON name k, if a field of
// that type is given a zero value when it is not set (see convert.IncludeMissingFields).
func fillableFieldType(t reflect.Type, k string) (reflect.Type, bool) {
	info := structinfo.StructOf(t)
	index, ok := info.Index(k)
	if !ok {
		return nil, false
	}
	ft := t.FieldByIndex(index).Type
	for ft.Kind() == reflect.Pointer {
		ft = ft.Elem()
	}
	if structinfo.IsSDKNativeType(ft) {
		return nil, false
	}
	switch ft.Kind() {
	case reflect.Struct, reflect.Map, reflect.Slice, reflect.String, reflect.Bool,
		reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64, reflect.Float32, reflect.Float64:
		return ft, true
	default:
		return nil, false
	}
}

// zeroField returns the zero value of the struct field k of x that is not set.
func zeroField(x View, k string) (View, bool) {
	t, ok := structType(x)
	if !ok {
		return View{}, false
	}
	ft, ok := fillableFieldType(t, k)
	if !ok {
		return View{}, false
	}
	zero := reflect.New(ft)
	switch ft.Kind() {
	case reflect.Map:
		zero.Elem().Set(reflect.MakeMap(ft))
	case reflect.Slice:
		zero.Elem().Set(reflect.MakeSlice(ft, 0, 0))
	default:
	}
	return NewView(zero.Interface(), nil, nil), true
}

// lookupKeys returns the keys a lookup in x can find, for "did you mean" suggestions.
func lookupKeys(x View) []string {
	var keys []string
	for k := range x.MapItems() {
		keys = append(keys, k)
	}
	if t, ok := structType(x); ok {
		for _, f := range structinfo.StructOf(t).List {
			k := f.Key
			if _, ok := fillableFieldType(t, k); ok && !slices.Contains(keys, k) {
				keys = append(keys, k)
			}
		}
	}
	return keys
}
