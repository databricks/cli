package yamlutil

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strconv"

	"github.com/databricks/cli/libs/structs/structtag"
	sdkduration "github.com/databricks/databricks-sdk-go/common/types/duration"
	sdkfieldmask "github.com/databricks/databricks-sdk-go/common/types/fieldmask"
	sdktime "github.com/databricks/databricks-sdk-go/common/types/time"
	"go.yaml.in/yaml/v4"
)

// The constructors below build the tree that [Save] writes. A node carries its
// type in Tag, which is what tells the string "true" apart from the boolean, and
// keeps the keys of a mapping in the order they were added.
const (
	tagNull  = "!!null"
	tagStr   = "!!str"
	tagBool  = "!!bool"
	tagInt   = "!!int"
	tagFloat = "!!float"
)

// Null returns a node for an explicit null.
func Null() *yaml.Node {
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: tagNull, Value: "null"}
}

// String returns a string node.
func String(s string) *yaml.Node {
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: tagStr, Value: s}
}

// Bool returns a boolean node.
func Bool(b bool) *yaml.Node {
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: tagBool, Value: strconv.FormatBool(b)}
}

// Int returns an integer node.
func Int(i int64) *yaml.Node {
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: tagInt, Value: strconv.FormatInt(i, 10)}
}

// Float returns a floating point node.
func Float(f float64) *yaml.Node {
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: tagFloat, Value: fmt.Sprint(f)}
}

// Sequence returns a sequence node with the given items.
func Sequence(items ...*yaml.Node) *yaml.Node {
	return &yaml.Node{Kind: yaml.SequenceNode, Content: items}
}

// Mapping returns an empty mapping node. Add entries with [Set].
func Mapping() *yaml.Node {
	return &yaml.Node{Kind: yaml.MappingNode}
}

// Set appends the entry to the mapping m, or replaces the value if the key is
// already there. A nil value is ignored, so that optional entries need no check.
func Set(m *yaml.Node, key string, value *yaml.Node) {
	if value == nil {
		return
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			m.Content[i+1] = value
			return
		}
	}
	m.Content = append(m.Content, String(key), value)
}

// Get returns the value of key in the mapping m, or nil if it has none.
func Get(m *yaml.Node, key string) *yaml.Node {
	if m == nil || m.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return m.Content[i+1]
		}
	}
	return nil
}

// SortKeys orders the keys of the mapping m, and of the mappings nested directly
// in it, alphabetically. It does not descend into sequences: their items keep
// the field order of the struct they were built from.
func SortKeys(m *yaml.Node) {
	if m.Kind != yaml.MappingNode {
		return
	}
	type entry struct{ key, value *yaml.Node }
	entries := make([]entry, 0, len(m.Content)/2)
	for i := 0; i+1 < len(m.Content); i += 2 {
		entries = append(entries, entry{m.Content[i], m.Content[i+1]})
	}
	slices.SortStableFunc(entries, func(a, b entry) int {
		if a.key.Value < b.key.Value {
			return -1
		}
		if a.key.Value > b.key.Value {
			return 1
		}
		return 0
	})
	for i, e := range entries {
		SortKeys(e.value)
		m.Content[2*i] = e.key
		m.Content[2*i+1] = e.value
	}
}

// sdkNativeTypes marshal to a JSON string and are written as that string.
var sdkNativeTypes = []reflect.Type{
	reflect.TypeFor[sdkduration.Duration](),
	reflect.TypeFor[sdktime.Time](),
	reflect.TypeFor[sdkfieldmask.FieldMask](),
}

// FromTyped converts a Go value to a node, naming struct fields by their json
// tag. It returns nil if there is nothing to write.
//
// A zero-valued struct field is left out unless the struct lists it in
// ForceSendFields. Values behind a non-nil pointer, map values and slice
// elements are always written, since they cannot be zero by default. Mapping
// keys follow the order of the struct fields; the keys of a Go map are sorted.
func FromTyped(src any) (*yaml.Node, error) {
	return fromTyped(reflect.ValueOf(src), false)
}

func fromTyped(v reflect.Value, includeZero bool) (*yaml.Node, error) {
	for v.Kind() == reflect.Interface {
		if v.IsNil() {
			return nil, nil
		}
		v = v.Elem()
	}
	for v.Kind() == reflect.Pointer {
		if v.IsNil() {
			return nil, nil
		}
		v = v.Elem()
		includeZero = true
	}

	switch v.Kind() {
	case reflect.Struct:
		if slices.Contains(sdkNativeTypes, v.Type()) {
			return fromSDKNative(v, includeZero)
		}
		return fromStruct(v, includeZero)
	case reflect.Map:
		return fromMap(v)
	case reflect.Slice:
		if v.IsNil() {
			return nil, nil
		}
		out := Sequence()
		for i := range v.Len() {
			item, err := fromTyped(v.Index(i), true)
			if err != nil {
				return nil, err
			}
			out.Content = append(out.Content, orNull(item))
		}
		return out, nil
	case reflect.String:
		if v.IsZero() && !includeZero {
			return nil, nil
		}
		return String(v.String()), nil
	case reflect.Bool:
		if v.IsZero() && !includeZero {
			return nil, nil
		}
		return Bool(v.Bool()), nil
	case reflect.Int, reflect.Int32, reflect.Int64:
		if v.IsZero() && !includeZero {
			return nil, nil
		}
		return Int(v.Int()), nil
	case reflect.Float32, reflect.Float64:
		if v.IsZero() && !includeZero {
			return nil, nil
		}
		return Float(v.Float()), nil
	case reflect.Invalid:
		return nil, nil
	default:
		return nil, fmt.Errorf("unsupported type: %s", v.Kind())
	}
}

func orNull(n *yaml.Node) *yaml.Node {
	if n == nil {
		return Null()
	}
	return n
}

func fromSDKNative(v reflect.Value, includeZero bool) (*yaml.Node, error) {
	if v.IsZero() && !includeZero {
		return nil, nil
	}
	data, err := json.Marshal(v.Interface())
	if err != nil {
		return nil, err
	}
	var s string
	if err := json.Unmarshal(data, &s); err != nil {
		return nil, err
	}
	if s == "" && !includeZero {
		return nil, nil
	}
	return String(s), nil
}

func fromMap(v reflect.Value) (*yaml.Node, error) {
	if v.IsNil() {
		return nil, nil
	}
	if v.Type().Key().Kind() != reflect.String {
		return nil, fmt.Errorf("unsupported map key type: %s", v.Type().Key().Kind())
	}
	keys := v.MapKeys()
	slices.SortFunc(keys, func(a, b reflect.Value) int {
		switch {
		case a.String() < b.String():
			return -1
		case a.String() > b.String():
			return 1
		}
		return 0
	})
	out := Mapping()
	for _, k := range keys {
		item, err := fromTyped(v.MapIndex(k), true)
		if err != nil {
			return nil, err
		}
		out.Content = append(out.Content, String(k.String()), orNull(item))
	}
	return out, nil
}

type structField struct {
	key   string
	name  string
	index []int
	// forceSend is the index path of the ForceSendFields slice of the struct
	// that declares the field, or nil if that struct has none.
	forceSend []int
}

// structFields lists the fields with a json name, those of the struct itself
// before those of its embedded structs. An outer field hides an embedded field
// of the same name.
func structFields(typ reflect.Type) []structField {
	var out []structField
	seen := map[string]bool{}
	queue := [][]int{{}}
	for i := 0; i < len(queue); i++ {
		prefix := queue[i]
		styp := typ
		if len(prefix) > 0 {
			styp = styp.FieldByIndex(prefix).Type
		}
		if styp.Kind() == reflect.Pointer {
			styp = styp.Elem()
		}
		if styp.Kind() != reflect.Struct {
			continue
		}

		var forceSend []int
		if sf, ok := styp.FieldByName("ForceSendFields"); ok && len(sf.Index) == 1 {
			forceSend = append(slices.Clone(prefix), sf.Index...)
		}

		for j := range styp.NumField() {
			sf := styp.Field(j)
			if sf.Anonymous {
				queue = append(queue, append(slices.Clone(prefix), sf.Index...))
				continue
			}
			name := structtag.JSONTag(sf.Tag.Get("json")).Name()
			if name == "" || name == "-" || seen[name] {
				continue
			}
			seen[name] = true
			out = append(out, structField{
				key:       name,
				name:      sf.Name,
				index:     append(slices.Clone(prefix), sf.Index...),
				forceSend: forceSend,
			})
		}
	}
	return out
}

// fieldByIndex is [reflect.Value.FieldByIndex] that returns an invalid value,
// rather than panic, if the path goes through a nil embedded pointer.
func fieldByIndex(v reflect.Value, index []int) reflect.Value {
	for i, x := range index {
		if i > 0 && v.Kind() == reflect.Pointer {
			if v.IsNil() {
				return reflect.Value{}
			}
			v = v.Elem()
		}
		v = v.Field(x)
	}
	return v
}

func fromStruct(v reflect.Value, includeZero bool) (*yaml.Node, error) {
	out := Mapping()
	for _, f := range structFields(v.Type()) {
		fv := fieldByIndex(v, f.index)
		if !fv.IsValid() {
			continue
		}
		if fv.IsZero() {
			forced := false
			if fsf := fieldByIndex(v, f.forceSend); f.forceSend != nil && fsf.IsValid() {
				names, _ := reflect.TypeAssert[[]string](fsf)
				forced = slices.Contains(names, f.name)
			}
			if !forced {
				continue
			}
		}

		item, err := fromTyped(fv, fv.Kind() == reflect.Interface)
		if err != nil {
			return nil, err
		}
		if item == nil {
			// The field is set or forced, so write its zero value.
			item, err = fromTyped(fv, true)
			if err != nil {
				return nil, err
			}
		}
		out.Content = append(out.Content, String(f.key), orNull(item))
	}

	if len(out.Content) == 0 && !includeZero {
		return nil, nil
	}
	return out, nil
}

// FromStruct converts a struct to a mapping for a generated configuration file.
// It returns the mapping dst, which may already hold entries the caller built
// by hand, with the remaining fields of the struct appended: first the keys
// named in first, in that order, then the others alphabetically. Nested mappings
// are sorted alphabetically too. Fields named in skip and entries with a null
// value are left out.
func FromStruct(src any, first, skip []string, dst *yaml.Node) (*yaml.Node, error) {
	m, err := FromTyped(src)
	if err != nil {
		return nil, err
	}
	// A struct with no field set converts to nothing.
	if m == nil {
		return nil, errors.New("expected map, got nil")
	}
	if m.Kind != yaml.MappingNode {
		return nil, fmt.Errorf("expected map, got %T", src)
	}
	SortKeys(m)

	// Entries built by the caller win over the struct's.
	fromStruct := Mapping()
	for i := 0; i+1 < len(m.Content); i += 2 {
		key, value := m.Content[i].Value, m.Content[i+1]
		if value.Tag == tagNull || slices.Contains(skip, key) || Get(dst, key) != nil {
			continue
		}
		fromStruct.Content = append(fromStruct.Content, m.Content[i], value)
	}

	out := Mapping()
	for _, key := range first {
		Set(out, key, Get(dst, key))
		Set(out, key, Get(fromStruct, key))
	}
	for _, src := range []*yaml.Node{dst, fromStruct} {
		for i := 0; i+1 < len(src.Content); i += 2 {
			if !slices.Contains(first, src.Content[i].Value) {
				out.Content = append(out.Content, src.Content[i], src.Content[i+1])
			}
		}
	}
	*dst = *out
	return dst, nil
}
