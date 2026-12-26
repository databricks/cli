package interp

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// kind is what a Value holds.
type kind uint8

const (
	// absent is a missing value. A null is absent too (K2).
	absent kind = iota
	// scalar holds a string, bool, int64 or float64 in V.
	scalar
	// list holds its elements in Elems.
	list
	// mapv holds its entries in Keys (in order) and Fields.
	mapv
	// failure is an effect or operation that failed; Msg says why. Every operation on it yields it.
	failure
)

// Loc is where a file wrote a value. The zero Loc is a value no file wrote (a rule's value, K-accessor
// @userconfig is absent for it).
type Loc struct {
	File      string
	Line, Col int
}

// Value is one value of the generic tree the interpreter runs on. It is not the typed config: the
// interpreter is test tooling, so it trades speed and types for a value that every builtin can read.
type Value struct {
	K      kind
	V      any // scalar: string, bool, int64 or float64
	Elems  []*Value
	Keys   []string
	Fields map[string]*Value
	Loc    Loc
	// Null marks a key written with an explicit null: its value is absent, but its location counts
	// (LANG "Precise definitions" 11).
	Null bool
	// Anchor marks a value that a YAML anchor names; KeyLoc is where a file wrote each key of a map. The
	// load reads both for its warnings (an unknown key that is an anchor is not reported).
	Anchor bool
	KeyLoc map[string]Loc
	// OfAbsent marks the empty list a macro makes of an absent list (LANG "Absent").
	OfAbsent bool
	// Raw is the as-written text of a string with a ${...} reference (X1). "" when there is none.
	Raw string
	// Msg is the reason of a failure, and Origin the field whose rule made it (a failure read from
	// another field keeps that field as its origin, so E-effect is reported once).
	Msg    string
	Origin string
}

// Abs is the absent value.
var Abs = &Value{K: absent}

// Str, Bool, Int and Float make scalars.
func Str(s string) *Value    { return &Value{K: scalar, V: s} }
func Bool(b bool) *Value     { return &Value{K: scalar, V: b} }
func Int(i int64) *Value     { return &Value{K: scalar, V: i} }
func Float(f float64) *Value { return &Value{K: scalar, V: f} }

// List makes a list of elems.
func List(elems ...*Value) *Value { return &Value{K: list, Elems: elems} }

// StrList makes a list of strings.
func StrList(xs []string) *Value {
	out := &Value{K: list}
	for _, x := range xs {
		out.Elems = append(out.Elems, Str(x))
	}
	return out
}

// Fail makes a failure value with the reason msg.
func Fail(msg string) *Value { return &Value{K: failure, Msg: msg} }

// NewMap makes an empty map.
func NewMap() *Value { return &Value{K: mapv, Fields: map[string]*Value{}} }

// Set adds or replaces key k of a map, keeping the key order of first insertion.
func (v *Value) Set(k string, x *Value) {
	if v.Fields == nil {
		v.Fields = map[string]*Value{}
	}
	if _, ok := v.Fields[k]; !ok {
		v.Keys = append(v.Keys, k)
	}
	v.Fields[k] = x
}

// Delete removes key k of a map.
func (v *Value) Delete(k string) {
	if _, ok := v.Fields[k]; !ok {
		return
	}
	delete(v.Fields, k)
	for i, x := range v.Keys {
		if x == k {
			v.Keys = append(v.Keys[:i:i], v.Keys[i+1:]...)
			return
		}
	}
}

// Get returns the child k of a map, or Abs.
func (v *Value) Get(k string) *Value {
	if v == nil {
		return Abs
	}
	if v.K == failure {
		return v
	}
	if v.K != mapv {
		return Abs
	}
	if x, ok := v.Fields[k]; ok {
		return x
	}
	return Abs
}

// IsSet reports whether v is neither absent nor a failure (LANG is_present: x is not absent).
func (v *Value) IsSet() bool { return v != nil && v.K != absent && v.K != failure }

// IsFail reports whether v is a failure.
func (v *Value) IsFail() bool { return v != nil && v.K == failure }

// Text is the scalar text of a scalar value (LANG text(): strings as they are, bools and ints in
// their literal form). ok is false for absent, failure, lists and maps.
func (v *Value) Text() (string, bool) {
	if v == nil || v.K != scalar {
		return "", false
	}
	switch x := v.V.(type) {
	case string:
		return x, true
	case bool:
		return strconv.FormatBool(x), true
	case int64:
		return strconv.FormatInt(x, 10), true
	case float64:
		return fmt.Sprint(x), true
	}
	return "", false
}

// String renders a value for messages and debugging. Maps are JSON-like with sorted keys.
func (v *Value) String() string {
	if v == nil {
		return "<nil>"
	}
	switch v.K {
	case absent:
		return "absent"
	case failure:
		return "failure(" + v.Msg + ")"
	case scalar:
		if s, ok := v.Text(); ok {
			return fmt.Sprintf("%q", s)
		}
	case list:
		parts := make([]string, len(v.Elems))
		for i, e := range v.Elems {
			parts[i] = e.String()
		}
		return "[" + strings.Join(parts, ", ") + "]"
	case mapv:
		keys := append([]string(nil), v.Keys...)
		slices.Sort(keys)
		parts := make([]string, len(keys))
		for i, k := range keys {
			parts[i] = k + ": " + v.Fields[k].String()
		}
		return "{" + strings.Join(parts, ", ") + "}"
	}
	return "?"
}

// Equal is LANG == on final values: scalars by value, lists and maps element-wise, absent equal to
// absent only.
func Equal(a, b *Value) bool {
	if a.K != b.K {
		return false
	}
	switch a.K {
	case absent:
		return true
	case failure:
		return a.Msg == b.Msg
	case scalar:
		return a.V == b.V
	case list:
		if len(a.Elems) != len(b.Elems) {
			return false
		}
		for i := range a.Elems {
			if !Equal(a.Elems[i], b.Elems[i]) {
				return false
			}
		}
		return true
	case mapv:
		if len(a.Keys) != len(b.Keys) {
			return false
		}
		for _, k := range a.Keys {
			bv, ok := b.Fields[k]
			if !ok || !Equal(a.Fields[k], bv) {
				return false
			}
		}
		return true
	}
	return false
}

// settled is the value as a field holds it: the empty list a macro made of an absent list is absent.
func (v *Value) settled() *Value {
	if v.K == list && v.OfAbsent {
		return Abs
	}
	return v
}
