package dyn

import (
	"fmt"
	"reflect"
	"slices"

	"github.com/databricks/cli/libs/diag"
)

type Value struct {
	v any

	k Kind

	// List of locations this value is defined at. The first location in the slice
	// is the location returned by the `.Location()` method and is typically used
	// for reporting errors and warnings associated with the value.
	l []diag.Location

	// Whether or not this value is an anchor.
	// If this node doesn't map to a type, we don't need to warn about it.
	anchor bool

	// For a number: the source text of a scalar that the YAML loader resolved to it,
	// e.g. "0042" for the int 42. A string field uses it verbatim instead of
	// formatting the resolved value, which would drop leading zeros and similar.
	//
	// For a string made from such a number: the text earlier CLI versions produced
	// for it, e.g. "42" for "0042". Deployments made by those versions are identified
	// by it, which is how a change that comes only from keeping the source text is told
	// apart from a real one.
	src string
}

// InvalidValue is equal to the zero-value of Value.
var InvalidValue = Value{
	k: KindInvalid,
}

// NilValue is a convenient constant for a nil value.
var NilValue = Value{
	k: KindNil,
}

// V constructs a new Value with the given value.
func V(v any) Value {
	return NewValue(v, nil)
}

// NewValue constructs a new Value with the given value and location.
func NewValue(v any, loc []diag.Location) Value {
	switch vin := v.(type) {
	case map[string]Value:
		v = newMappingFromGoMap(vin)
	}

	return Value{
		v: v,
		k: kindOf(v),

		// create a copy of the locations, so that mutations to the original slice
		// don't affect new value.
		l: slices.Clone(loc),
	}
}

// WithLocations returns a new Value with its location set to the given value.
func (v Value) WithLocations(loc []diag.Location) Value {
	return Value{
		v: v.v,
		k: v.k,

		// create a copy of the locations, so that mutations to the original slice
		// don't affect new value.
		l: slices.Clone(loc),

		src: v.src,
	}
}

func (v Value) AppendLocationsFromValue(w Value) Value {
	return Value{
		v: v.v,
		k: v.k,
		l: append(v.l, w.l...),

		src: v.src,
	}
}

// WithSourceText returns a copy of the value that remembers the text it was parsed from.
func (v Value) WithSourceText(text string) Value {
	v.src = text
	return v
}

// SourceText returns the text a number was parsed from, if it was recorded.
func (v Value) SourceText() (string, bool) {
	if v.k != KindInt && v.k != KindFloat {
		return "", false
	}
	return v.src, v.src != ""
}

// WithLegacyText returns a copy of the string value that remembers the text earlier
// CLI versions produced for it. Text equal to the value is not recorded.
func (v Value) WithLegacyText(text string) Value {
	if s, ok := v.v.(string); ok && v.k == KindString && s != text {
		v.src = text
	}
	return v
}

// LegacyText returns the text earlier CLI versions produced for a string that
// holds an unquoted number as written, when it differs from the string.
func (v Value) LegacyText() (string, bool) {
	if v.k != KindString {
		return "", false
	}
	return v.src, v.src != ""
}

func (v Value) Kind() Kind {
	return v.k
}

func (v Value) Value() any {
	return v.v
}

func (v Value) Locations() []diag.Location {
	return v.l
}

func (v Value) Location() diag.Location {
	if len(v.l) == 0 {
		return diag.Location{}
	}

	return v.l[0]
}

func (v Value) IsValid() bool {
	return v.k != KindInvalid
}

func (v Value) AsAny() any {
	switch v.k {
	case KindInvalid:
		panic("invoked AsAny on invalid value")
	case KindMap:
		m := v.v.(Mapping)
		out := make(map[string]any, m.Len())
		for _, pair := range m.pairs {
			pk := pair.Key
			pv := pair.Value
			out[pk.MustString()] = pv.AsAny()
		}
		return out
	case KindSequence:
		vv := v.v.([]Value)
		a := make([]any, len(vv))
		for i, v := range vv {
			a[i] = v.AsAny()
		}
		return a
	case KindNil:
		return v.v
	case KindString:
		return v.v
	case KindBool:
		return v.v
	case KindInt:
		return v.v
	case KindFloat:
		return v.v
	case KindTime:
		t := v.v.(Time)
		return t.Time()
	default:
		// Panic because we only want to deal with known types.
		panic(fmt.Sprintf("invalid kind: %d", v.k))
	}
}

func (v Value) IsZero() bool {
	if v.v == nil {
		return true
	}

	switch x := v.v.(type) {
	case Mapping:
		return x.Len() == 0
	case []Value:
		return len(x) == 0
	default:
		return reflect.ValueOf(x).IsZero()
	}
}

func (v Value) Get(key string) Value {
	m, ok := v.AsMap()
	if !ok {
		return InvalidValue
	}

	vv, ok := m.GetByString(key)
	if !ok {
		return InvalidValue
	}

	return vv
}

func (v Value) Index(i int) Value {
	s, ok := v.v.([]Value)
	if !ok {
		return InvalidValue
	}

	if i < 0 || i >= len(s) {
		return InvalidValue
	}

	return s[i]
}

func (v Value) MarkAnchor() Value {
	return Value{
		v: v.v,
		k: v.k,
		l: v.l,

		anchor: true,

		src: v.src,
	}
}

func (v Value) IsAnchor() bool {
	return v.anchor
}

// eq is an internal only method that compares two values.
// It is used to determine if a value has changed during a visit.
// We need a custom implementation because maps and slices
// cannot be compared with the regular == operator.
func (v Value) eq(w Value) bool {
	if v.k != w.k {
		return false
	}
	if !slices.Equal(v.l, w.l) {
		return false
	}

	switch v.k {
	case KindMap:
		// Comparing &v.v to &w.v is always false (value receivers), so compare the Mapping's backing storage.
		vm := v.v.(Mapping)
		wm := w.v.(Mapping)
		lv := vm.Len()
		lw := wm.Len()
		if lv == 0 && lw == 0 {
			return true
		}
		if lv != lw {
			return false
		}
		// Compare pointers to the underlying pairs slice.
		// This is safe because we don't allow maps to be mutated.
		return &vm.pairs[0] == &wm.pairs[0]
	case KindSequence:
		vs := v.v.([]Value)
		ws := w.v.([]Value)
		lv := len(vs)
		lw := len(ws)
		// If both slices are empty, they are equal.
		if lv == 0 && lw == 0 {
			return true
		}
		// If they have different lengths, they are not equal.
		if lv != lw {
			return false
		}
		// They are both non-empty and have the same length.
		// Compare pointers to the underlying slice.
		// This is safe because we don't allow slices to be mutated.
		return &vs[0] == &ws[0]
	default:
		return v.v == w.v
	}
}
