package structvar

import (
	"encoding/json"
	"iter"
	"reflect"
	"slices"
	"strings"

	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/structs/structpath"
)

type option uint8

const (
	// includeZero keeps zero values: the value is behind a pointer, a map value,
	// a slice element, or held in an interface.
	includeZero option = 1 << iota

	// fromInterface is set for values held in an interface (e.g. variable defaults).
	fromInterface
)

// View is a read-only view of a typed value with its references and locations, as the
// configuration tree they describe.
//
// A value is present if it is not zero, is listed in its struct's ForceSendFields, holds
// a pure reference, or is behind a pointer, a map value or a slice element. Decoding
// records an explicitly written zero value in ForceSendFields, so it stays present. A
// written zero that ForceSendFields cannot record (e.g. `enabled: false` of a job queue,
// `presets: {}`) is present only in a [View.Written] or [View.WrittenAll] view, which
// also consult locations.
//
// The zero View is invalid and represents an absent value.
type View struct {
	v reflect.Value

	// Locations of the value.
	loc *Locations

	// The references of the whole value the view was created for, and the part of them
	// at this value and below (nil if none), so that walking down a view costs no path
	// strings.
	refs map[string]string
	rt   *refTrie

	opts  option
	valid bool

	// written makes zero values that have locations present (see [View.Written]);
	// writtenAll also those that ForceSendFields cannot record (see [View.WrittenAll]).
	written    bool
	writtenAll bool
}

// NewView returns the view of the typed value v (typically a pointer to a struct)
// with references refs (keyed by path string) and locations.
func NewView(v any, refs map[string]string, locs *Locations) View {
	return View{v: reflect.ValueOf(v), loc: locs, refs: refs, rt: newRefTrie(refs), valid: true}
}

// refTrie holds the references of a value by the components of their paths.
type refTrie struct {
	ref   string
	keys  map[string]*refTrie
	elems map[int]*refTrie
}

// newRefTrie returns the trie of refs (keyed by path string), or nil if there are none.
func newRefTrie(refs map[string]string) *refTrie {
	if len(refs) == 0 {
		return nil
	}
	root := &refTrie{}
	for k, ref := range refs {
		n := root
		if k != "" {
			p, err := structpath.ParsePath(k)
			if err != nil {
				continue
			}
			cs, _ := components(p)
			for _, c := range cs {
				n = n.insert(c)
			}
		}
		n.ref = ref
	}
	return root
}

func (t *refTrie) insert(c pathComponent) *refTrie {
	var m *refTrie
	if c.isKey {
		if t.keys == nil {
			t.keys = map[string]*refTrie{}
		}
		if m = t.keys[c.key]; m == nil {
			m = &refTrie{}
			t.keys[c.key] = m
		}
		return m
	}
	if t.elems == nil {
		t.elems = map[int]*refTrie{}
	}
	if m = t.elems[c.index]; m == nil {
		m = &refTrie{}
		t.elems[c.index] = m
	}
	return m
}

// key returns the references at key k and below; the nil trie has none.
func (t *refTrie) key(k string) *refTrie {
	if t == nil {
		return nil
	}
	return t.keys[k]
}

func (t *refTrie) index(i int) *refTrie {
	if t == nil {
		return nil
	}
	return t.elems[i]
}

// at returns the reference held at this value, if any.
func (t *refTrie) at() string {
	if t == nil {
		return ""
	}
	return t.ref
}

// Written returns a view of the same value where a zero value that was written in the
// configuration (it has locations) is also present if it is sent anyway: a scalar field
// without omitempty (e.g. `enabled: false` of a job queue) or a struct value (e.g. a
// null `bundle:`). Such a field is serialized the same either way, so presence only
// matters to readers of the configuration: merges and target overrides (a written zero
// replaces the value it is merged into), JSON output and telemetry of what the user
// wrote. A written zero of an omitempty field is present only if ForceSendFields records
// it; otherwise (e.g. `branch: ""` of bundle.git) it is the same as not writing it.
func (x View) Written() View {
	x.written = true
	return x
}

// WrittenAll is [View.Written] where every written zero scalar is present, also one of
// an omitempty field that ForceSendFields cannot record (e.g. `branch: ""` of
// bundle.git). Use it as the source of a merge that must see the files as written, such
// as merging an included file: there such a zero replaces the value it is merged into.
func (x View) WrittenAll() View {
	x.written = true
	x.writtenAll = true
	return x
}

// writtenZero reports whether the zero field k (value fv; forceEmpty if it has no
// omitempty) of the struct x is a written zero that the view makes present (see
// [View.Written]).
func (x View) writtenZero(k string, forceEmpty bool, fv reflect.Value) bool {
	if !x.written || fv.Kind() != reflect.Struct && !forceEmpty && !x.writtenAll {
		return false
	}
	switch fv.Kind() {
	case reflect.Bool, reflect.String,
		reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64,
		reflect.Float32, reflect.Float64,
		// A struct value (not a pointer) is always serialized; written empty or null
		// (e.g. `bundle:`), it keeps its locations.
		reflect.Struct:
		return len(x.loc.Key(k).Get()) > 0
	default:
		return false
	}
}

// View returns the view of sv.
func (sv *StructVar) View() View {
	return NewView(sv.Value, sv.Refs, sv.Locations)
}

// ref returns the pure reference held by the value, if its type cannot hold a string.
func (x View) ref() string {
	return x.rt.at()
}

// childKey returns a view of the child value v at key k.
func (x View) childKey(v reflect.Value, k string, opts option) View {
	return View{v: v, loc: x.loc.Key(k), refs: x.refs, rt: x.rt.key(k), opts: opts, valid: true, written: x.written, writtenAll: x.writtenAll}
}

// childIndex returns a view of the child value v at index i.
func (x View) childIndex(v reflect.Value, i int, opts option) View {
	return View{v: v, loc: x.loc.Index(i), refs: x.refs, rt: x.rt.index(i), opts: opts, valid: true, written: x.written, writtenAll: x.writtenAll}
}

// IsValid reports whether the value is present.
func (x View) IsValid() bool {
	return x.valid
}

// Locations returns the source locations of the value.
func (x View) Locations() []diag.Location {
	if !x.valid {
		return nil
	}
	return x.loc.Get()
}

// Location returns the first source location of the value.
func (x View) Location() diag.Location {
	locs := x.loc.Get()
	if !x.valid || len(locs) == 0 {
		return diag.Location{}
	}
	return locs[0]
}

// Reflect returns the typed value the view is based on (it may be a pointer or interface).
// It is settable if it was reached through pointers or is the root pointer's element.
func (x View) Reflect() reflect.Value {
	return x.v
}

// Locs returns the locations of this value and the values below it.
func (x View) Locs() *Locations {
	return x.loc
}

// elemOptions returns the options for a map value or a slice element: they keep
// zero values.
func elemOptions(v reflect.Value) option {
	if v.Kind() == reflect.Interface {
		return includeZero | fromInterface
	}
	return includeZero
}

// deref follows pointers and interfaces; it returns an invalid value for nil.
func (x View) deref() (reflect.Value, option) {
	v, opts := x.v, x.opts
	for {
		switch v.Kind() {
		case reflect.Pointer:
			if v.IsNil() {
				return reflect.Value{}, opts
			}
			v = v.Elem()
			// A pointer to a zero value was intentionally set.
			opts |= includeZero
		case reflect.Interface:
			if v.IsNil() {
				return reflect.Value{}, opts
			}
			v = v.Elem()
		default:
			return v, opts
		}
	}
}

// Kind returns the kind of the value in the configuration tree.
func (x View) Kind() Kind {
	if !x.valid {
		return KindInvalid
	}
	v, opts := x.deref()
	if !v.IsValid() {
		return KindNil
	}
	ref := x.ref()
	switch v.Kind() {
	case reflect.Struct:
		if ref != "" {
			return KindString
		}
		if IsSDKNativeType(v.Type()) {
			if _, ok := sdkNativeString(v, opts); ok {
				return KindString
			}
			return KindNil
		}
		// A struct is present if a field is, or if it is kept (e.g. behind a pointer).
		// Locations never make a value present: an empty struct is absent.
		if opts&includeZero != 0 || x.hasFields(v) {
			return KindMap
		}
		return KindNil
	case reflect.Map:
		if ref != "" {
			return KindString
		}
		if v.IsNil() {
			return KindNil
		}
		return KindMap
	case reflect.Slice:
		if ref != "" {
			return KindString
		}
		if v.IsNil() {
			return KindNil
		}
		return KindSequence
	case reflect.String, reflect.Bool, reflect.Int, reflect.Int32, reflect.Int64, reflect.Float32, reflect.Float64:
		if ref != "" {
			return KindString
		}
		// A zero value is absent unless it is kept (forced, or behind a pointer).
		if v.IsZero() && opts&includeZero == 0 {
			return KindNil
		}
		switch v.Kind() {
		case reflect.String:
			return KindString
		case reflect.Bool:
			return KindBool
		case reflect.Float32, reflect.Float64:
			return KindFloat
		default:
			return KindInt
		}
	default:
		return KindInvalid
	}
}

func sdkNativeString(v reflect.Value, opts option) (string, bool) {
	if v.IsZero() && opts&includeZero == 0 {
		return "", false
	}
	// SDK native types implement json.Marshaler and marshal to a JSON string.
	buf, err := json.Marshal(v.Interface())
	if err != nil {
		return "", false
	}
	var s string
	if json.Unmarshal(buf, &s) != nil {
		return "", false
	}
	if s == "" && opts&includeZero == 0 {
		return "", false
	}
	return s, true
}

// isZero reports whether the value is zero: nil, an empty map or sequence, or a zero
// scalar.
func (x View) isZero() bool {
	switch x.Kind() {
	case KindInvalid, KindNil:
		return true
	case KindMap:
		for range x.MapItems() {
			return false
		}
		return true
	case KindSequence:
		v, _ := x.deref()
		return v.Len() == 0
	default:
		if x.ref() != "" {
			return false
		}
		s, ok := x.AsString()
		if ok {
			return s == ""
		}
		v, _ := x.deref()
		return v.IsZero()
	}
}

// field returns the view of the struct field k, and whether it is represented.
func (x View) field(info *StructInfo, sv reflect.Value, k string, fv reflect.Value, isForced bool) (View, bool) {
	var opts option
	if fv.Kind() == reflect.Interface {
		opts = includeZero | fromInterface
	}
	child := x.childKey(fv, k, opts)
	kind := child.Kind()

	// The field is not zero-valued, or it's forced. Locations do not make it present.
	if kind == KindNil && !isForced {
		return View{}, false
	}

	// A zero field is absent unless forced (it may still be a reference: check the view too).
	if fv.Kind() != reflect.Struct && fv.IsZero() && child.isZero() && !info.ForceEmpty[k] && !isForced {
		return View{}, false
	}

	// A forced field with a nil value is represented by its zero value.
	if isForced && kind == KindNil {
		child.opts |= includeZero
	}
	return child, true
}

func (x View) hasFields(v reflect.Value) bool {
	return !x.eachField(v, func(string, bool, View) bool { return false })
}

// eachField calls fn for the represented fields of the struct v, in declaration order,
// until fn returns false. It returns false if fn did. fn also gets whether the key can
// be a dotted path component, so callers building paths need not check it.
//
// The traversal helpers take a callback rather than returning an iterator so that
// walking a value does not allocate a closure per visited node.
func (x View) eachField(v reflect.Value, fn func(string, bool, View) bool) bool {
	info := GetStructInfo(v.Type())

	// Mark the fields listed in the struct's ForceSendFields, read once per visit.
	var forcedBuf [128]bool
	var forced []bool
	if len(info.List) <= len(forcedBuf) {
		forced = forcedBuf[:len(info.List)]
	} else {
		forced = make([]bool, len(info.List))
	}
	for g, index := range info.ForceSendGroups {
		names := FieldByIndex(v, index)
		if !names.IsValid() {
			continue
		}
		for j := range names.Len() {
			if i, ok := info.ForceSendTargets[g][names.Index(j).String()]; ok {
				forced[i] = true
			}
		}
	}

	for i := range info.List {
		f := &info.List[i]
		fv := FieldByIndex(v, f.Index)
		if !fv.IsValid() {
			continue
		}
		isForced := forced[i] || !fv.IsZero() || x.writtenZero(f.Key, f.ForceEmpty, fv)
		if !isForced && x.isAbsentZeroField(fv, f.Key) {
			continue
		}
		child, ok := x.field(info, v, f.Key, fv, isForced)
		if ok && !fn(f.Key, f.Dot, child) {
			return false
		}
	}
	return true
}

// containsString reports whether the []string value s (possibly invalid) contains name.
// It iterates with reflect: converting s with Interface would allocate.
func containsString(s reflect.Value, name string) bool {
	if !s.IsValid() {
		return false
	}
	for i := range s.Len() {
		if s.Index(i).String() == name {
			return true
		}
	}
	return false
}

// isAbsentZeroField reports whether the zero, unforced field fv (key k) is absent
// without building its view: [View.field] would find it absent, because it is neither
// a struct nor an interface (whose presence depends on their contents) and holds no
// reference.
func (x View) isAbsentZeroField(fv reflect.Value, k string) bool {
	switch fv.Kind() {
	case reflect.Struct, reflect.Interface:
		return false
	default:
	}
	return x.rt.key(k).at() == ""
}

// eachMapItem calls fn for the entries of a map value (struct fields in declaration
// order, map entries in key order) until fn returns false. It returns false if fn did.
func (x View) eachMapItem(fn func(string, bool, View) bool) bool {
	if x.ref() != "" {
		return true
	}
	v, _ := x.deref()
	switch {
	case !v.IsValid():
	case v.Kind() == reflect.Struct && !IsSDKNativeType(v.Type()):
		return x.eachField(v, fn)
	case v.Kind() == reflect.Map:
		keys := v.MapKeys()
		slices.SortFunc(keys, func(a, b reflect.Value) int {
			return strings.Compare(a.String(), b.String())
		})
		for _, key := range keys {
			ev := v.MapIndex(key)
			k := key.String()
			if !fn(k, false, x.childKey(ev, k, elemOptions(ev))) {
				return false
			}
		}
	}
	return true
}

// eachElem calls fn for the elements of a sequence value until fn returns false.
// It returns false if fn did.
func (x View) eachElem(fn func(int, View) bool) bool {
	if x.Kind() != KindSequence {
		return true
	}
	v, _ := x.deref()
	for i := range v.Len() {
		ev := v.Index(i)
		if !fn(i, x.childIndex(ev, i, elemOptions(ev))) {
			return false
		}
	}
	return true
}

// MapItems returns the entries of a map value: struct fields in declaration order,
// map entries in key order.
func (x View) MapItems() iter.Seq2[string, View] {
	return func(yield func(string, View) bool) {
		x.eachMapItem(func(k string, _ bool, c View) bool { return yield(k, c) })
	}
}

// Sequence returns the elements of a sequence value.
func (x View) Sequence() iter.Seq2[int, View] {
	return func(yield func(int, View) bool) { x.eachElem(yield) }
}

// Get returns the value of key k of a map value, or an invalid value.
func (x View) Get(k string) View {
	if x.Kind() != KindMap {
		return View{}
	}
	v, _ := x.deref()
	switch v.Kind() {
	case reflect.Struct:
		info := GetStructInfo(v.Type())
		index, ok := info.Fields[k]
		if !ok {
			return View{}
		}
		fv := FieldByIndex(v, index)
		if !fv.IsValid() {
			return View{}
		}
		// The same presence as [View.eachField].
		isForced := !fv.IsZero() || info.IsForceSend(v, k) || x.writtenZero(k, info.ForceEmpty[k], fv)
		child, ok := x.field(info, v, k, fv, isForced)
		if !ok {
			return View{}
		}
		return child
	case reflect.Map:
		ev := v.MapIndex(reflect.ValueOf(k).Convert(v.Type().Key()))
		if !ev.IsValid() {
			return View{}
		}
		child := x.childKey(ev, k, elemOptions(ev))
		return child
	default:
		return View{}
	}
}

// Index returns element i of a sequence value, or an invalid value.
func (x View) Index(i int) View {
	if x.Kind() != KindSequence {
		return View{}
	}
	v, _ := x.deref()
	if i < 0 || i >= v.Len() {
		return View{}
	}
	ev := v.Index(i)
	child := x.childIndex(ev, i, elemOptions(ev))
	return child
}

// Lookup returns the value at path, or an invalid value if there is none.
func (x View) Lookup(path *structpath.PathNode) View {
	p, ok := components(path)
	if !ok {
		return View{}
	}
	return x.lookupComponents(p)
}

func (x View) lookupComponents(path []pathComponent) View {
	for _, c := range path {
		if c.isKey {
			x = x.Get(c.key)
		} else {
			x = x.Index(c.index)
		}
		if !x.valid {
			return x
		}
	}
	return x
}

// AsString returns the string value (a string, a pure reference, or an SDK native value).
func (x View) AsString() (string, bool) {
	if x.Kind() != KindString {
		return "", false
	}
	if ref := x.ref(); ref != "" {
		return ref, true
	}
	v, opts := x.deref()
	if v.Kind() == reflect.Struct {
		return sdkNativeString(v, opts)
	}
	return v.String(), true
}

// AsBool returns the bool value.
func (x View) AsBool() (bool, bool) {
	if x.Kind() != KindBool {
		return false, false
	}
	v, _ := x.deref()
	return v.Bool(), true
}

// AsInt returns the int value.
func (x View) AsInt() (int64, bool) {
	if x.Kind() != KindInt {
		return 0, false
	}
	v, _ := x.deref()
	return v.Int(), true
}

// AsFloat returns the float value.
func (x View) AsFloat() (float64, bool) {
	if x.Kind() != KindFloat {
		return 0, false
	}
	v, _ := x.deref()
	return v.Float(), true
}

// AsAny returns the value as a generic Go value (map[string]any, []any, string,
// bool, int64 or int, float64, or nil).
func (x View) AsAny() any {
	switch x.Kind() {
	case KindMap:
		out := map[string]any{}
		for k, c := range x.MapItems() {
			out[k] = c.AsAny()
		}
		return out
	case KindSequence:
		out := []any{} //nolint:gocritic // an empty sequence renders as [], not null
		for _, c := range x.Sequence() {
			out = append(out, c.AsAny())
		}
		return out
	case KindString:
		s, _ := x.AsString()
		return s
	case KindBool:
		b, _ := x.AsBool()
		return b
	case KindInt:
		v, opts := x.deref()
		// Values held in an interface keep the type the YAML loader produced (int),
		// typed fields hold the normalized int64.
		if opts&fromInterface != 0 && v.Type() == reflect.TypeFor[int]() {
			return int(v.Int())
		}
		return v.Int()
	case KindFloat:
		f, _ := x.AsFloat()
		return f
	default:
		return nil
	}
}
