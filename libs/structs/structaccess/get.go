package structaccess

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
	"sync"

	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/cli/libs/structs/structtag"
)

// NotFoundError is returned when a map key, slice index, or key-value selector is not found.
type NotFoundError struct {
	msg string
}

func (e *NotFoundError) Error() string {
	return e.msg
}

// GetByString returns the value at the given path inside v.
// This is a convenience function that parses the path string and calls Get.
func GetByString(v any, path string) (any, error) {
	if path == "" {
		return v, nil
	}

	pathNode, err := structpath.ParsePath(path)
	if err != nil {
		return nil, err
	}

	return Get(v, pathNode)
}

// getValue returns the reflect.Value at the given path inside v.
// This is the internal function that Get() wraps.
func getValue(v any, path *structpath.PathNode) (reflect.Value, error) {
	if path.IsRoot() {
		return reflect.ValueOf(v), nil
	}

	// Convert path to slice for easier iteration
	pathSegments := path.AsSlice()

	cur := reflect.ValueOf(v)
	for _, node := range pathSegments {
		// Note: wildcards cannot appear in PathNode (Parse rejects them)

		var ok bool
		cur, ok = deref(cur)
		if !ok {
			// cannot proceed further due to nil encountered at current location
			// There could be 2 cases: the type is correct but value is not found due to nil, in this case NotFoundError is 100% correct.
			// It could also be that path up to nil is correct, but not after. We don't know because we stop there. In this case NotFoundError refers to path up to nil.
			return reflect.Value{}, &NotFoundError{node.Parent().String() + ": cannot access nil value"}
		}

		if idx, isIndex := node.Index(); isIndex {
			// If cur is a struct with an EmbeddedSlice field, navigate through it.
			if cur.Kind() == reflect.Struct {
				if embed := findEmbedField(cur); embed.IsValid() {
					cur = embed
				}
			}
			kind := cur.Kind()
			if kind != reflect.Slice && kind != reflect.Array {
				// Terraform represents single-block fields as lists and uses [0] to access them.
				// Treat [0] on a struct as a no-op so TF-style paths work against DABs structs.
				if idx == 0 && kind == reflect.Struct {
					continue
				}
				return reflect.Value{}, fmt.Errorf("%s: cannot index %s", node.String(), kind)
			}
			if idx < 0 || idx >= cur.Len() {
				return reflect.Value{}, &NotFoundError{fmt.Sprintf("%s: index out of range, length is %d", node.String(), cur.Len())}
			}
			cur = cur.Index(idx)
			continue
		}

		if key, value, ok := node.KeyValue(); ok {
			// If cur is a struct with an EmbeddedSlice field, navigate through it.
			if cur.Kind() == reflect.Struct {
				if embed := findEmbedField(cur); embed.IsValid() {
					cur = embed
				}
			}
			nv, err := accessKeyValue(cur, key, value, node)
			if err != nil {
				return reflect.Value{}, err
			}
			cur = nv
			continue
		}

		key, ok := node.StringKey()
		if !ok {
			return reflect.Value{}, errors.New("unsupported path node type")
		}

		nv, err := accessKey(cur, key, node)
		if err != nil {
			return reflect.Value{}, err
		}
		cur = nv
	}

	return cur, nil
}

// Get returns the value at the given path inside v.
// Wildcards ("*" or "[*]") are not supported and return an error.
// Returns NotFoundError when a map key, slice index, or key-value selector is not found.
func Get(v any, path *structpath.PathNode) (any, error) {
	cur, err := getValue(v, path)
	if err != nil {
		return nil, err
	}

	// If the current value is invalid (e.g., omitted due to omitempty), return nil.
	if !cur.IsValid() {
		return nil, nil
	}

	// If the final value is a nil pointer or nil interface, return nil.
	if (cur.Kind() == reflect.Pointer || cur.Kind() == reflect.Interface) && cur.IsNil() {
		return nil, nil
	}

	// Return the resulting value as interface{}; do not force dereference of scalars.
	return cur.Interface(), nil
}

// accessKey returns the field or map entry value selected by key from v.
// v must be non-pointer, non-interface reflect.Value.
func accessKey(v reflect.Value, key string, path *structpath.PathNode) (reflect.Value, error) {
	switch v.Kind() {
	case reflect.Struct:
		fv, fm, owner, ok := findStructFieldMetaByKey(v, key)
		if !ok {
			return reflect.Value{}, fmt.Errorf("%s: field %q not found in %s", path.String(), key, v.Type())
		}

		// ForceSendFields is only managed by the struct that declares the field.
		force := forceSendFieldsContains(owner, fm.sf.Name)

		// Honor omitempty: if present and value is empty and not forced, treat as omitted (nil).
		if fm.omitEmpty && !force {
			if fv.Kind() == reflect.Pointer {
				if fv.IsNil() {
					return reflect.Value{}, nil
				}
				// Non-nil pointer: return the dereferenced value.
				// JSON omitempty only omits nil pointers, not pointers to zero values.
				// Returning the dereferenced value is consistent with GetStructDiff,
				// which recursively dereferences non-nil pointers.
				return fv.Elem(), nil
			} else if isEmptyForOmitEmpty(fv) {
				return reflect.Value{}, nil
			}
		}
		return fv, nil
	case reflect.Map:
		kt := v.Type().Key()
		if kt.Kind() != reflect.String {
			return reflect.Value{}, fmt.Errorf("%s: map key must be string, got %s", path.String(), kt)
		}
		mk := reflect.ValueOf(key)
		if kt != mk.Type() {
			mk = mk.Convert(kt)
		}
		mv := v.MapIndex(mk)
		if !mv.IsValid() {
			return reflect.Value{}, &NotFoundError{fmt.Sprintf("%s: key %q not found in map", path.String(), key)}
		}
		return mv, nil
	default:
		return reflect.Value{}, fmt.Errorf("%s: cannot access key %q on %s", path.String(), key, v.Kind())
	}
}

// accessKeyValue searches for an element in a slice/array where a field matching key has the given value.
// v must be a slice or array. Returns the first matching element.
func accessKeyValue(v reflect.Value, key, value string, path *structpath.PathNode) (reflect.Value, error) {
	kind := v.Kind()
	if kind != reflect.Slice && kind != reflect.Array {
		return reflect.Value{}, fmt.Errorf("%s: cannot use key-value syntax on %s", path.String(), kind)
	}

	for i := range v.Len() {
		elem := v.Index(i)

		// Dereference pointers/interfaces in the element
		elemDeref, ok := deref(elem)
		if !ok {
			continue // Skip nil elements
		}

		// Element must be a struct to have fields
		if elemDeref.Kind() != reflect.Struct {
			return reflect.Value{}, fmt.Errorf("%s: key-value syntax requires slice elements to be structs, got %s", path.String(), elemDeref.Kind())
		}

		// Try to get the field value
		fieldVal, err := accessKey(elemDeref, key, path)
		if err != nil {
			continue // Field not found in this element, try next
		}

		// Check if the field value matches
		if !fieldVal.IsValid() {
			continue
		}

		// Only string fields are supported for key-value matching
		if fieldVal.Kind() != reflect.String {
			continue
		}

		if fieldVal.String() == value {
			return elem, nil
		}
	}

	return reflect.Value{}, &NotFoundError{fmt.Sprintf("%s: no element found with %s=%q", path.String(), key, value)}
}

type directFieldMeta struct {
	idx       int
	sf        reflect.StructField
	omitEmpty bool
}

type structMeta struct {
	direct       map[string]directFieldMeta
	embeds       []int
	forceSendIdx int
}

var structMetaCache sync.Map // map[reflect.Type]*structMeta

// getStructMeta returns the fields of struct type t that can be accessed by JSON name, its
// embedded structs and its own ForceSendFields, building them on the first call for t. When
// two fields share a JSON name, the first declared one wins.
func getStructMeta(t reflect.Type) *structMeta {
	if cached, ok := structMetaCache.Load(t); ok {
		return cached.(*structMeta)
	}
	meta := &structMeta{
		direct:       make(map[string]directFieldMeta),
		forceSendIdx: -1,
	}
	for i := range t.NumField() {
		sf := t.Field(i)
		if sf.Name == "ForceSendFields" && !sf.Anonymous {
			meta.forceSendIdx = i
		}
		if sf.Anonymous {
			ft := sf.Type
			for ft.Kind() == reflect.Pointer {
				ft = ft.Elem()
			}
			if ft.Kind() == reflect.Struct {
				meta.embeds = append(meta.embeds, i)
			}
			continue
		}
		// EmbeddedSlice fields are not accessible by name.
		if sf.PkgPath != "" || sf.Name == EmbeddedSliceFieldName || IsSkippedField(sf) {
			continue
		}
		jtag := structtag.JSONTag(sf.Tag.Get("json"))
		name := jtag.Name()
		if name == "" {
			continue
		}
		// Skip fields marked as internal or readonly via bundle tag.
		btag := structtag.BundleTag(sf.Tag.Get("bundle"))
		if btag.Internal() || btag.ReadOnly() {
			continue
		}
		if _, exists := meta.direct[name]; !exists {
			meta.direct[name] = directFieldMeta{
				idx:       i,
				sf:        sf,
				omitEmpty: jtag.OmitEmpty(),
			}
		}
	}
	actual, _ := structMetaCache.LoadOrStore(t, meta)
	return actual.(*structMeta)
}

// findStructFieldMetaByKey is findStructFieldByKey with the field's cached metadata.
func findStructFieldMetaByKey(v reflect.Value, key string) (reflect.Value, directFieldMeta, reflect.Value, bool) {
	// First pass: direct fields
	meta := getStructMeta(v.Type())
	if fm, ok := meta.direct[key]; ok {
		return v.Field(fm.idx), fm, v, true
	}
	if len(meta.embeds) == 0 {
		return reflect.Value{}, directFieldMeta{}, reflect.Value{}, false
	}

	// Second pass: search embedded anonymous structs (flattening semantics) breadth-first, one
	// level of embedding at a time. Not depth-first: encoding/json resolves a name declared at
	// two embedding depths in favor of the shallower one, so descending fully into the first
	// embed could pick a field three levels down over the same name two levels down in a
	// later one -- and then reading or writing the field would not be the field serialized
	// under that name.
	type embedNode struct {
		val  reflect.Value
		meta *structMeta
	}
	// seen visits each embedded type once, as encoding/json's typeFields does. Without it a
	// struct embedding a pointer to itself would enqueue the same type forever whenever the
	// key is not found at all.
	seen := map[reflect.Type]bool{v.Type(): true}
	var level []embedNode
	for _, idx := range meta.embeds {
		if fv, ok := derefEmbedded(v.Field(idx)); ok && !seen[fv.Type()] {
			seen[fv.Type()] = true
			level = append(level, embedNode{val: fv, meta: getStructMeta(fv.Type())})
		}
	}
	for len(level) > 0 {
		var next []embedNode
		for _, node := range level {
			if fm, ok := node.meta.direct[key]; ok {
				return node.val.Field(fm.idx), fm, node.val, true
			}
			for _, idx := range node.meta.embeds {
				if fv, ok := derefEmbedded(node.val.Field(idx)); ok && !seen[fv.Type()] {
					seen[fv.Type()] = true
					next = append(next, embedNode{val: fv, meta: getStructMeta(fv.Type())})
				}
			}
		}
		level = next
	}

	return reflect.Value{}, directFieldMeta{}, reflect.Value{}, false
}

func derefEmbedded(fv reflect.Value) (reflect.Value, bool) {
	for fv.Kind() == reflect.Pointer {
		if fv.IsNil() {
			// Not initialized; can't descend.
			return reflect.Value{}, false
		}
		fv = fv.Elem()
	}
	if fv.Kind() != reflect.Struct {
		return reflect.Value{}, false
	}
	return fv, true
}

// findStructFieldByKey searches exported fields of struct v for a field matching key.
// It matches json tag name (when present and not "-") only.
// It also searches embedded anonymous structs recursively (flattening semantics), which
// FindStructFieldByKeyType does too: a bundle resource embeds a config struct that embeds
// the SDK request struct, so its fields sit two levels down.
// Returns: fieldValue, structField, owner (the struct value declaring the field), found
func findStructFieldByKey(v reflect.Value, key string) (reflect.Value, reflect.StructField, reflect.Value, bool) {
	fv, fm, owner, ok := findStructFieldMetaByKey(v, key)
	if !ok {
		return reflect.Value{}, reflect.StructField{}, reflect.Value{}, false
	}
	return fv, fm.sf, owner, true
}

// forceSendFields returns the ForceSendFields slice a struct declares itself. A struct that
// embeds another shadows it deliberately -- see resources.PostgresProjectConfig -- so only
// the declaring struct tracks a field of its own.
func forceSendFields(owner reflect.Value) reflect.Value {
	if !owner.IsValid() || owner.Kind() != reflect.Struct {
		return reflect.Value{}
	}
	idx := getStructMeta(owner.Type()).forceSendIdx
	if idx < 0 {
		return reflect.Value{}
	}
	return owner.Field(idx)
}

// forceSendFieldsContains reports whether a struct forces the named field to be sent.
func forceSendFieldsContains(owner reflect.Value, name string) bool {
	fsf := forceSendFields(owner)
	if !fsf.IsValid() {
		return false
	}
	fields, ok := reflect.TypeAssert[[]string](fsf)
	return ok && slices.Contains(fields, name)
}

// isEmptyForOmitEmpty returns true if the value should be omitted by JSON omitempty.
// This matches JSON encoder behavior, which is different from reflect.IsZero() for slices/maps.
func isEmptyForOmitEmpty(v reflect.Value) bool {
	switch v.Kind() {
	case reflect.Slice, reflect.Map, reflect.Array:
		return v.Len() == 0
	case reflect.Interface, reflect.Pointer:
		return v.IsNil()
	case reflect.Struct:
		// Pointers to structs are not considered empty if pointer != nil
		// Structs as values are never empty and omitempty on them has no effect.
		return false
	default:
		return v.IsZero()
	}
}

// deref dereferences pointers and interfaces until it reaches a non-pointer, non-interface value.
// Returns ok=false if it encounters a nil pointer/interface.
func deref(v reflect.Value) (reflect.Value, bool) {
	for {
		switch v.Kind() {
		case reflect.Invalid:
			return v, false
		case reflect.Pointer:
			if v.IsNil() {
				return reflect.Value{}, false
			}
			v = v.Elem()
		case reflect.Interface:
			if v.IsNil() {
				return reflect.Value{}, false
			}
			v = v.Elem()
		default:
			return v, true
		}
	}
}
