package structaccess

import (
	"errors"
	"fmt"
	"reflect"

	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/cli/libs/structs/structtag"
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
			sf, _, ok := FindStructFieldByKeyType(cur, key)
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

// FindStructFieldByKeyType searches exported fields of struct type t for a field matching key.
// It matches json tag name (when present and not "-") only.
// It also searches embedded anonymous structs (pointer or value) recursively.
// Returns the StructField, the declaring owner type, and whether it was found.
func FindStructFieldByKeyType(t reflect.Type, key string) (reflect.StructField, reflect.Type, bool) {
	if t.Kind() != reflect.Struct {
		return reflect.StructField{}, reflect.TypeOf(nil), false
	}

	// First pass: direct fields
	if sf, ok := findDirectFieldByKeyType(t, key); ok {
		return sf, t, true
	}

	// Second pass: search embedded anonymous structs breadth-first, mirroring findStructFieldByKey
	// (get.go) so a path validates against the same field Get and Set resolve it to, which is
	// the one encoding/json serializes: the shallower of two same-named fields.
	// See findStructFieldByKey: a cycle must not be walked twice, but a type reachable twice
	// within one level is a diamond and its two matches are the ambiguity json omits.
	seen := map[reflect.Type]bool{t: true}
	level := embeddedStructTypes(t)
	for len(level) > 0 {
		var next []reflect.Type
		var found []struct {
			field reflect.StructField
			owner reflect.Type
		}
		for _, ft := range level {
			if sf, ok := findDirectFieldByKeyType(ft, key); ok {
				found = append(found, struct {
					field reflect.StructField
					owner reflect.Type
				}{sf, ft})
				continue
			}
			for _, deeper := range embeddedStructTypes(ft) {
				if seen[deeper] {
					continue
				}
				next = append(next, deeper)
			}
		}
		for _, ft := range next {
			seen[ft] = true
		}
		if len(found) == 1 {
			return found[0].field, found[0].owner, true
		}
		if len(found) > 1 {
			// Ambiguous at this depth, which encoding/json resolves by omitting the field; see
			// findStructFieldByKey in get.go.
			return reflect.StructField{}, reflect.TypeOf(nil), false
		}
		level = next
	}

	return reflect.StructField{}, reflect.TypeOf(nil), false
}

// findDirectFieldByKeyType matches key against the struct's own fields, by json tag name.
func findDirectFieldByKeyType(t reflect.Type, key string) (reflect.StructField, bool) {
	for sf := range t.Fields() {
		if sf.PkgPath != "" { // unexported
			continue
		}
		if IsSkippedField(sf) || sf.Name == EmbeddedSliceFieldName {
			continue
		}
		name := structtag.JSONTag(sf.Tag.Get("json")).Name()
		if name != key {
			continue
		}
		// Skip fields marked as internal/readonly
		btag := structtag.BundleTag(sf.Tag.Get("bundle"))
		if btag.Internal() || btag.ReadOnly() {
			continue
		}
		return sf, true
	}
	return reflect.StructField{}, false
}

// IsSkippedField reports whether encoding/json omits the field entirely. Only
// the exact tag `json:"-"` does that: `json:"-,"` and `json:"-,omitempty"`
// name the field "-", which is a distinction structtag's parsed name cannot
// carry (it reports "-" for both).
func IsSkippedField(sf reflect.StructField) bool {
	return sf.Tag.Get("json") == "-"
}

// embeddedStructTypes returns the anonymous struct fields of t, dereferenced.
func embeddedStructTypes(t reflect.Type) []reflect.Type {
	var out []reflect.Type
	for sf := range t.Fields() {
		if !sf.Anonymous {
			continue
		}
		ft := sf.Type
		for ft.Kind() == reflect.Pointer {
			ft = ft.Elem()
		}
		if ft.Kind() == reflect.Struct {
			out = append(out, ft)
		}
	}
	return out
}

// IsFlattenedEmbed reports whether the field is an embed encoding/json flattens into the
// outer object. An anonymous field that carries a json *name* is a named field instead: it
// serializes as a nested object under that name. The name is what matters, not the presence
// of a tag: `json:",omitempty"` leaves the name empty, so such a field is still flattened.
func IsFlattenedEmbed(sf reflect.StructField) bool {
	if !sf.Anonymous {
		return false
	}
	if structtag.JSONTag(sf.Tag.Get("json")).Name() != "" {
		return false
	}
	// Only an anonymous *struct* is promoted. An embedded scalar, slice or interface
	// is a member named after its type, not a flattened embed.
	ft := sf.Type
	for ft.Kind() == reflect.Pointer {
		ft = ft.Elem()
	}
	return ft.Kind() == reflect.Struct
}
