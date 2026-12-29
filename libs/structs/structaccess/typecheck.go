package structaccess

import (
	"errors"
	"fmt"
	"reflect"

	"github.com/databricks/cli/libs/structs/structinfo"

	"github.com/databricks/cli/libs/structs/structpath"
)

// ValidateByString reports whether the given path string is valid for the provided type.
// It returns nil if the path resolves fully, or an error indicating where resolution failed.
// This is a convenience function that parses the path string and calls ValidatePattern.
// Wildcards are allowed in the path.
func ValidateByString(t reflect.Type, path string) error {
	if path == "" {
		return nil
	}

	patternNode, err := structpath.ParsePattern(path)
	if err != nil {
		return err
	}

	return ValidatePattern(t, patternNode)
}

// ValidatePath reports whether the given path is valid for the provided type.
// It returns nil if the path resolves fully, or an error indicating where resolution failed.
// Paths cannot contain wildcards.
func ValidatePath(t reflect.Type, path *structpath.PathNode) error {
	// PathNode is type definition of PatternNode, so we can cast directly
	return ValidatePattern(t, (*structpath.PatternNode)(path))
}

// ValidatePattern reports whether the given pattern path is valid for the provided type.
// It returns nil if the path resolves fully, or an error indicating where resolution failed.
// Patterns may include wildcards ([*] and .*).
func ValidatePattern(t reflect.Type, path *structpath.PatternNode) error {
	_, err := resolveNodeSliceType(t, path.AsSlice())
	return err
}

// TypeAt returns the type of the field the given path resolves to in t, with
// pointers dereferenced, or an error indicating where resolution failed.
func TypeAt(t reflect.Type, path *structpath.PathNode) (reflect.Type, error) {
	typ, err := resolveNodeSliceType(t, (*structpath.PatternNode)(path).AsSlice())
	if err != nil {
		return nil, err
	}
	for typ.Kind() == reflect.Pointer {
		typ = typ.Elem()
	}
	return typ, nil
}

// resolveNodeSliceType walks nodes from t and returns the type it ends on.
func resolveNodeSliceType(t reflect.Type, nodes []*structpath.PatternNode) (reflect.Type, error) {
	cur := t
	for _, node := range nodes {
		// Always dereference pointers at the type level.
		for cur.Kind() == reflect.Pointer {
			cur = cur.Elem()
		}

		// Index access: slice/array
		if idx, isIndex := node.Index(); isIndex {
			if cur.Kind() == reflect.Struct {
				if embedType := findEmbedFieldType(cur); embedType != nil {
					cur = embedType
				}
			}
			kind := cur.Kind()
			if kind != reflect.Slice && kind != reflect.Array {
				// Terraform represents single-block fields as lists and uses [0] to access them.
				// Treat [0] on a struct as a no-op so TF-style paths work against DABs structs.
				if idx == 0 && kind == reflect.Struct {
					continue
				}
				return nil, fmt.Errorf("%s: cannot index %s", node.String(), kind)
			}
			cur = cur.Elem()
			continue
		}

		// Handle wildcards - treat like index/key access
		if node.BracketStar() {
			if cur.Kind() == reflect.Struct {
				if embedType := findEmbedFieldType(cur); embedType != nil {
					cur = embedType
				}
			}
			kind := cur.Kind()
			if kind != reflect.Slice && kind != reflect.Array {
				return nil, fmt.Errorf("%s: cannot use [*] on %s", node.String(), kind)
			}
			cur = cur.Elem()
			continue
		}
		if node.DotStar() {
			if cur.Kind() != reflect.Map {
				return nil, fmt.Errorf("%s: cannot use .* on %s", node.String(), cur.Kind())
			}
			cur = cur.Elem()
			continue
		}

		// Handle key-value selector: validates that we can index the slice/array
		if _, _, isKeyValue := node.KeyValue(); isKeyValue {
			if cur.Kind() == reflect.Struct {
				if embedType := findEmbedFieldType(cur); embedType != nil {
					cur = embedType
				}
			}
			kind := cur.Kind()
			if kind != reflect.Slice && kind != reflect.Array {
				return nil, fmt.Errorf("%s: cannot use key-value syntax on %s", node.String(), kind)
			}
			cur = cur.Elem()
			continue
		}

		key, ok := node.StringKey()

		if !ok {
			return nil, errors.New("unsupported path node type")
		}

		switch cur.Kind() {
		case reflect.Struct:
			sf, ok := FindStructFieldByKeyType(cur, key)
			if !ok {
				return nil, fmt.Errorf("%s: field %q not found in %s", node.String(), key, cur.String())
			}
			cur = sf.Type
		case reflect.Map:
			kt := cur.Key()
			if kt.Kind() != reflect.String {
				return nil, fmt.Errorf("%s: map key must be string, got %s", node.String(), kt)
			}
			cur = cur.Elem()
		default:
			return nil, fmt.Errorf("%s: cannot access key %q on %s", node.String(), key, cur.Kind())
		}
	}

	return cur, nil
}

// FindStructFieldByKeyType returns the field of struct type t with the JSON name key, also
// in the structs t embeds (see [structinfo.StructOf]). Internal and read-only fields and the
// EmbeddedSlice field are not found.
func FindStructFieldByKeyType(t reflect.Type, key string) (reflect.StructField, bool) {
	if t.Kind() != reflect.Struct {
		return reflect.StructField{}, false
	}
	f := accessibleField(structinfo.StructOf(t), key)
	if f == nil {
		return reflect.StructField{}, false
	}
	return t.FieldByIndex(f.Index), true
}
