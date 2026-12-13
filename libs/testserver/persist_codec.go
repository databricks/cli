package testserver

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
	"unsafe"

	sdkduration "github.com/databricks/databricks-sdk-go/common/types/duration"
	sdktime "github.com/databricks/databricks-sdk-go/common/types/time"
)

// The world is saved with a structural codec rather than encoding/json. The SDK's
// MarshalJSON drops zero values that are not in ForceSendFields and its UnmarshalJSON
// rebuilds ForceSendFields from what it finds, so a stored object would not come back
// as it was; and encoding/json cannot see the unexported fields and types the fake
// keeps its state in. The codec copies every field, exported or not, by its Go name.

// blobThreshold is the size above which a byte slice is stored in a file of its own,
// so that wheels and notebooks do not bloat the main file.
const blobThreshold = 4096

var timeType = sync.OnceValue(reflect.TypeFor[time.Time])

// jsonTypes are saved through their own JSON methods. They wrap protobuf messages,
// whose internals are not data, and their JSON form is exact: a timestamp or duration
// with nanosecond precision.
var jsonTypes = sync.OnceValue(func() map[reflect.Type]bool {
	return map[reflect.Type]bool{
		reflect.TypeFor[sdktime.Time]():         true,
		reflect.TypeFor[sdkduration.Duration](): true,
	}
})

// transientTypes are types the codec leaves out: a lock is unlocked whenever the world
// is at rest, and the zero value is the unlocked state.
var transientTypes = sync.OnceValue(func() map[reflect.Type]bool {
	return map[reflect.Type]bool{
		reflect.TypeFor[sync.Mutex]():   true,
		reflect.TypeFor[sync.RWMutex](): true,
	}
})

// interfaceTypes are the concrete types the codec accepts in an interface-typed slot,
// by the name it records for them. Values in such slots come from decoded JSON.
var interfaceTypes = sync.OnceValue(func() map[string]reflect.Type {
	types := map[string]reflect.Type{}
	for _, t := range []reflect.Type{
		reflect.TypeFor[string](),
		reflect.TypeFor[bool](),
		reflect.TypeFor[float64](),
		reflect.TypeFor[int](),
		reflect.TypeFor[int64](),
		reflect.TypeFor[json.Number](),
		reflect.TypeFor[json.RawMessage](),
		reflect.TypeFor[map[string]any](),
		reflect.TypeFor[map[string]string](),
		reflect.TypeFor[[]any](),
		reflect.TypeFor[[]string](),
		reflect.TypeFor[[]map[string]any](),
	} {
		types[t.String()] = t
	}
	return types
})

// writable returns v with the restriction on values reached through unexported fields
// lifted, so that the codec can read and set them. v must be addressable.
func writable(v reflect.Value) reflect.Value {
	if v.CanSet() {
		return v
	}
	return reflect.NewAt(v.Type(), unsafe.Pointer(v.UnsafeAddr())).Elem()
}

type pointerKey struct {
	addr uintptr
	typ  reflect.Type
}

type encoder struct {
	// blobs are the byte slices stored beside the main file, by their SHA-256.
	blobs map[string][]byte

	// pointers are the pointers already encoded. Handlers share pointers between
	// objects (one timestamp for a create and an update time, one Git info for a
	// deployment and its version), so a pointer reached again is saved as a reference
	// to the first, and comes back shared.
	pointers   map[pointerKey]*pointerNode
	sharedNext int
}

func newEncoder() *encoder {
	return &encoder{blobs: map[string][]byte{}, pointers: map[pointerKey]*pointerNode{}}
}

// pointerNode is the value a pointer points to. When the pointer is reached more than
// once, the first place holds {"$ptr": id, "$value": value} and the others {"$ptr": id}.
// The encoder visits values in a fixed order (struct fields in declaration order, map
// entries by key), so the IDs are the same for the same world.
type pointerNode struct {
	id    int
	value any
}

func (n *pointerNode) MarshalJSON() ([]byte, error) {
	if n.id == 0 {
		return json.Marshal(n.value)
	}
	return json.Marshal(map[string]any{"$ptr": n.id, "$value": n.value})
}

type pointerRef struct{ node *pointerNode }

func (r pointerRef) MarshalJSON() ([]byte, error) {
	return json.Marshal(map[string]any{"$ptr": r.node.id})
}

// encode returns v as a tree of JSON values: map[string]any, []any, string, bool,
// json.Number and nil. at names v in errors.
func (e *encoder) encode(v reflect.Value, at string) (any, error) {
	if v.Type() == timeType() {
		text, err := v.Interface().(time.Time).MarshalText()
		if err != nil {
			return nil, fmt.Errorf("%s: %w", at, err)
		}
		return string(text), nil
	}
	if jsonTypes()[v.Type()] {
		data, err := v.Interface().(json.Marshaler).MarshalJSON()
		if err != nil {
			return nil, fmt.Errorf("%s: %w", at, err)
		}
		tree, err := parseTree(data)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", at, err)
		}
		return tree, nil
	}

	switch v.Kind() {
	case reflect.Bool:
		return v.Bool(), nil
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return json.Number(strconv.FormatInt(v.Int(), 10)), nil
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return json.Number(strconv.FormatUint(v.Uint(), 10)), nil
	case reflect.Float32, reflect.Float64:
		return encodeFloat(v.Float(), v.Type().Bits()), nil
	case reflect.String:
		s := v.String()
		// Dashboards keep their content in strings.
		if len(s) > blobThreshold {
			return e.blob([]byte(s)), nil
		}
		return encodeString(s), nil
	case reflect.Slice:
		if v.IsNil() {
			return nil, nil
		}
		if v.Type().Elem().Kind() == reflect.Uint8 {
			return e.encodeBytes(v.Bytes()), nil
		}
		return e.encodeList(v, at)
	case reflect.Array:
		return e.encodeList(v, at)
	case reflect.Map:
		if v.IsNil() {
			return nil, nil
		}
		return e.encodeMap(v, at)
	case reflect.Pointer:
		if v.IsNil() {
			return nil, nil
		}
		// Values of size zero may share an address without being shared.
		if v.Type().Elem().Size() == 0 {
			return e.encode(v.Elem(), at)
		}
		key := pointerKey{v.Pointer(), v.Type()}
		if node, ok := e.pointers[key]; ok {
			if node.id == 0 {
				e.sharedNext++
				node.id = e.sharedNext
			}
			return pointerRef{node}, nil
		}
		node := &pointerNode{}
		e.pointers[key] = node
		value, err := e.encode(v.Elem(), at)
		if err != nil {
			return nil, err
		}
		node.value = value
		return node, nil
	case reflect.Interface:
		if v.IsNil() {
			return nil, nil
		}
		elem := v.Elem()
		name := elem.Type().String()
		if interfaceTypes()[name] != elem.Type() {
			return nil, fmt.Errorf("%s: cannot save a value of type %s held in an interface", at, name)
		}
		value, err := e.encode(elem, at)
		if err != nil {
			return nil, err
		}
		return map[string]any{"type": name, "value": value}, nil
	case reflect.Struct:
		return e.encodeStruct(v, at, nil, false)
	default:
		return nil, fmt.Errorf("%s: cannot save a value of kind %s", at, v.Kind())
	}
}

func encodeFloat(f float64, bits int) any {
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return strconv.FormatFloat(f, 'g', -1, bits)
	}
	return json.Number(strconv.FormatFloat(f, 'g', -1, bits))
}

// encodeString returns s as a JSON string, or base64 when it is not valid UTF-8, which
// a JSON string would not carry unchanged.
func encodeString(s string) any {
	if utf8.ValidString(s) {
		return s
	}
	return map[string]any{"b64": base64.StdEncoding.EncodeToString([]byte(s))}
}

func (e *encoder) encodeBytes(b []byte) any {
	if len(b) <= blobThreshold {
		return base64.StdEncoding.EncodeToString(b)
	}
	return e.blob(b)
}

func (e *encoder) blob(b []byte) any {
	sum := sha256.Sum256(b)
	name := hex.EncodeToString(sum[:])
	e.blobs[name] = b
	return map[string]any{"blob": name}
}

func (e *encoder) encodeList(v reflect.Value, at string) (any, error) {
	out := make([]any, v.Len())
	for i := range v.Len() {
		item, err := e.encode(v.Index(i), at+"["+strconv.Itoa(i)+"]")
		if err != nil {
			return nil, err
		}
		out[i] = item
	}
	return out, nil
}

// encodeMap returns a map with string, integer or boolean keys as an object, which
// json.Marshal writes in key order. Other maps become a list of [key, value] pairs,
// sorted by the encoded key.
func (e *encoder) encodeMap(v reflect.Value, at string) (any, error) {
	// Entries are encoded in key order, so that shared pointers are numbered the same
	// way every time.
	keys := v.MapKeys()
	if objectKey(v.Type().Key().Kind()) && allValidKeys(keys) {
		names := make([]string, len(keys))
		byName := make(map[string]reflect.Value, len(keys))
		for i, k := range keys {
			names[i] = formatKey(k)
			byName[names[i]] = k
		}
		slices.Sort(names)
		out := make(map[string]any, len(keys))
		for _, name := range names {
			item, err := e.encode(v.MapIndex(byName[name]), at+"["+strconv.Quote(name)+"]")
			if err != nil {
				return nil, err
			}
			out[name] = item
		}
		return out, nil
	}

	type pair struct {
		sortKey string
		mapKey  reflect.Value
		key     any
	}
	pairs := make([]pair, 0, len(keys))
	for i, k := range keys {
		key, err := e.encode(k, at+"[key "+strconv.Itoa(i)+"]")
		if err != nil {
			return nil, err
		}
		sortKey, err := json.Marshal(key)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", at, err)
		}
		pairs = append(pairs, pair{string(sortKey), k, key})
	}
	slices.SortFunc(pairs, func(a, b pair) int { return strings.Compare(a.sortKey, b.sortKey) })
	out := make([]any, len(pairs))
	for i, p := range pairs {
		item, err := e.encode(v.MapIndex(p.mapKey), at+"["+p.sortKey+"]")
		if err != nil {
			return nil, err
		}
		out[i] = []any{p.key, item}
	}
	return out, nil
}

func objectKey(kind reflect.Kind) bool {
	switch kind {
	case reflect.String, reflect.Bool,
		reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return true
	default:
		return false
	}
}

func allValidKeys(keys []reflect.Value) bool {
	for _, k := range keys {
		if k.Kind() == reflect.String && !utf8.ValidString(k.String()) {
			return false
		}
	}
	return true
}

func formatKey(k reflect.Value) string {
	switch k.Kind() {
	case reflect.String:
		return k.String()
	case reflect.Bool:
		return strconv.FormatBool(k.Bool())
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return strconv.FormatInt(k.Int(), 10)
	default:
		return strconv.FormatUint(k.Uint(), 10)
	}
}

// encodeStruct returns the fields of v by Go name. Fields named in skip are left out,
// and so are fields with the zero value unless keepZero is set.
func (e *encoder) encodeStruct(v reflect.Value, at string, skip map[string]bool, keepZero bool) (any, error) {
	if !v.CanAddr() {
		addressable := reflect.New(v.Type()).Elem()
		addressable.Set(v)
		v = addressable
	}
	out := map[string]any{}
	t := v.Type()
	for i := range t.NumField() {
		field := t.Field(i)
		if skip[field.Name] || transientTypes()[field.Type] {
			continue
		}
		fv := writable(v.Field(i))
		if !keepZero && isZero(fv) {
			continue
		}
		item, err := e.encode(fv, at+"."+field.Name)
		if err != nil {
			return nil, err
		}
		out[field.Name] = item
	}
	return out, nil
}

// isZero is reflect.Value.IsZero except that negative zero, which IsZero counts as zero,
// is not: a field the caller set to -0 must come back as -0.
func isZero(v reflect.Value) bool {
	if k := v.Kind(); k == reflect.Float32 || k == reflect.Float64 {
		return v.Float() == 0 && !math.Signbit(v.Float())
	}
	return v.IsZero()
}

// decoder fills Go values from the tree encode produced. The Go type drives it, so the
// tree carries no type names except in interface-typed slots.
type decoder struct {
	// blob returns the content of the named blob.
	blob func(name string) ([]byte, error)

	// pointers are the shared pointers by their ID, and defined those whose value has
	// been decoded. A reference may come before the value it refers to.
	pointers map[int]reflect.Value
	defined  map[int]bool
}

func newDecoder(blob func(name string) ([]byte, error)) *decoder {
	return &decoder{blob: blob, pointers: map[int]reflect.Value{}, defined: map[int]bool{}}
}

// decodeShared sets v, a pointer, from a shared pointer's reference or value.
func (d *decoder) decodeShared(obj map[string]any, v reflect.Value, at string) error {
	n, ok := obj["$ptr"].(json.Number)
	id, err := strconv.Atoi(string(n))
	if !ok || err != nil || id <= 0 {
		return typeError(at, "a pointer ID", obj["$ptr"])
	}
	p, ok := d.pointers[id]
	if !ok {
		p = reflect.New(v.Type().Elem())
		d.pointers[id] = p
	}
	if p.Type() != v.Type() {
		return fmt.Errorf("%s: pointer %d is a %s and a %s", at, id, p.Type(), v.Type())
	}
	value, hasValue := obj["$value"]
	if len(obj) != 1 && (!hasValue || len(obj) != 2) {
		return typeError(at, "a pointer", obj)
	}
	if hasValue {
		if d.defined[id] {
			return fmt.Errorf("%s: pointer %d has two values", at, id)
		}
		d.defined[id] = true
		if err := d.decode(value, p.Elem(), at); err != nil {
			return err
		}
	}
	v.Set(p)
	return nil
}

// checkPointers fails when a reference names a pointer whose value never came.
func (d *decoder) checkPointers() error {
	for id := range d.pointers {
		if !d.defined[id] {
			return fmt.Errorf("pointer %d is referred to but has no value", id)
		}
	}
	return nil
}

// decode sets v, which must be settable, from tree.
func (d *decoder) decode(tree any, v reflect.Value, at string) error {
	if v.Type() == timeType() {
		s, ok := tree.(string)
		if !ok {
			return typeError(at, "a time", tree)
		}
		var t time.Time
		if err := t.UnmarshalText([]byte(s)); err != nil {
			return fmt.Errorf("%s: %w", at, err)
		}
		v.Set(reflect.ValueOf(t))
		return nil
	}
	if jsonTypes()[v.Type()] {
		data, err := json.Marshal(tree)
		if err != nil {
			return fmt.Errorf("%s: %w", at, err)
		}
		if err := v.Addr().Interface().(json.Unmarshaler).UnmarshalJSON(data); err != nil {
			return fmt.Errorf("%s: %w", at, err)
		}
		return nil
	}

	if tree == nil {
		switch v.Kind() {
		case reflect.Slice, reflect.Map, reflect.Pointer, reflect.Interface:
			v.SetZero()
			return nil
		default:
			return typeError(at, v.Kind().String(), tree)
		}
	}

	switch v.Kind() {
	case reflect.Bool:
		b, ok := tree.(bool)
		if !ok {
			return typeError(at, "a boolean", tree)
		}
		v.SetBool(b)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		n, ok := tree.(json.Number)
		if !ok {
			return typeError(at, "an integer", tree)
		}
		i, err := strconv.ParseInt(string(n), 10, 64)
		if err != nil || v.OverflowInt(i) {
			return fmt.Errorf("%s: %s is not a valid %s", at, n, v.Type())
		}
		v.SetInt(i)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		n, ok := tree.(json.Number)
		if !ok {
			return typeError(at, "an integer", tree)
		}
		u, err := strconv.ParseUint(string(n), 10, 64)
		if err != nil || v.OverflowUint(u) {
			return fmt.Errorf("%s: %s is not a valid %s", at, n, v.Type())
		}
		v.SetUint(u)
	case reflect.Float32, reflect.Float64:
		var s string
		switch n := tree.(type) {
		case json.Number:
			s = string(n)
		case string:
			s = n
		default:
			return typeError(at, "a number", tree)
		}
		f, err := strconv.ParseFloat(s, v.Type().Bits())
		if err != nil {
			return fmt.Errorf("%s: %w", at, err)
		}
		v.SetFloat(f)
	case reflect.String:
		s, err := d.decodeString(tree, at)
		if err != nil {
			return err
		}
		v.SetString(s)
	case reflect.Slice:
		if v.Type().Elem().Kind() == reflect.Uint8 {
			b, err := d.decodeBytes(tree, at)
			if err != nil {
				return err
			}
			v.SetBytes(b)
			return nil
		}
		list, ok := tree.([]any)
		if !ok {
			return typeError(at, "a list", tree)
		}
		v.Set(reflect.MakeSlice(v.Type(), len(list), len(list)))
		return d.decodeList(list, v, at)
	case reflect.Array:
		list, ok := tree.([]any)
		if !ok || len(list) != v.Len() {
			return typeError(at, fmt.Sprintf("a list of %d", v.Len()), tree)
		}
		return d.decodeList(list, v, at)
	case reflect.Map:
		return d.decodeMap(tree, v, at)
	case reflect.Pointer:
		if obj, ok := tree.(map[string]any); ok {
			if _, shared := obj["$ptr"]; shared {
				return d.decodeShared(obj, v, at)
			}
		}
		p := reflect.New(v.Type().Elem())
		if err := d.decode(tree, p.Elem(), at); err != nil {
			return err
		}
		v.Set(p)
	case reflect.Interface:
		obj, ok := tree.(map[string]any)
		if !ok {
			return typeError(at, "a typed value", tree)
		}
		name, _ := obj["type"].(string)
		t, ok := interfaceTypes()[name]
		if !ok || len(obj) != 2 {
			return fmt.Errorf("%s: cannot load a value of type %q held in an interface", at, name)
		}
		value := reflect.New(t).Elem()
		if err := d.decode(obj["value"], value, at); err != nil {
			return err
		}
		v.Set(value)
	case reflect.Struct:
		return d.decodeStruct(tree, v, at)
	default:
		return fmt.Errorf("%s: cannot load a value of kind %s", at, v.Kind())
	}
	return nil
}

func typeError(at, want string, got any) error {
	return fmt.Errorf("%s: expected %s, found %T", at, want, got)
}

func (d *decoder) decodeString(tree any, at string) (string, error) {
	switch s := tree.(type) {
	case string:
		return s, nil
	case map[string]any:
		if _, ok := s["blob"]; ok {
			b, err := d.decodeBytes(tree, at)
			return string(b), err
		}
		encoded, ok := s["b64"].(string)
		if !ok || len(s) != 1 {
			return "", typeError(at, "a string", tree)
		}
		b, err := base64.StdEncoding.DecodeString(encoded)
		if err != nil {
			return "", fmt.Errorf("%s: %w", at, err)
		}
		return string(b), nil
	default:
		return "", typeError(at, "a string", tree)
	}
}

func (d *decoder) decodeBytes(tree any, at string) ([]byte, error) {
	switch b := tree.(type) {
	case string:
		out, err := base64.StdEncoding.DecodeString(b)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", at, err)
		}
		return out, nil
	case map[string]any:
		name, ok := b["blob"].(string)
		if !ok || len(b) != 1 {
			return nil, typeError(at, "bytes", tree)
		}
		out, err := d.blob(name)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", at, err)
		}
		return out, nil
	default:
		return nil, typeError(at, "bytes", tree)
	}
}

func (d *decoder) decodeList(list []any, v reflect.Value, at string) error {
	for i, item := range list {
		if err := d.decode(item, v.Index(i), at+"["+strconv.Itoa(i)+"]"); err != nil {
			return err
		}
	}
	return nil
}

func (d *decoder) decodeMap(tree any, v reflect.Value, at string) error {
	t := v.Type()
	out := reflect.MakeMap(t)
	switch m := tree.(type) {
	case map[string]any:
		if !objectKey(t.Key().Kind()) {
			return typeError(at, "a list of pairs", tree)
		}
		for name, item := range m {
			key := reflect.New(t.Key()).Elem()
			if err := parseKey(name, key); err != nil {
				return fmt.Errorf("%s: %w", at, err)
			}
			value := reflect.New(t.Elem()).Elem()
			if err := d.decode(item, value, at+"["+strconv.Quote(name)+"]"); err != nil {
				return err
			}
			out.SetMapIndex(key, value)
		}
	case []any:
		for i, item := range m {
			p, ok := item.([]any)
			if !ok || len(p) != 2 {
				return typeError(at, "a [key, value] pair", item)
			}
			key := reflect.New(t.Key()).Elem()
			if err := d.decode(p[0], key, at+"[key "+strconv.Itoa(i)+"]"); err != nil {
				return err
			}
			value := reflect.New(t.Elem()).Elem()
			if err := d.decode(p[1], value, at+"["+strconv.Itoa(i)+"]"); err != nil {
				return err
			}
			out.SetMapIndex(key, value)
		}
	default:
		return typeError(at, "a map", tree)
	}
	v.Set(out)
	return nil
}

func parseKey(name string, key reflect.Value) error {
	switch key.Kind() {
	case reflect.String:
		key.SetString(name)
	case reflect.Bool:
		b, err := strconv.ParseBool(name)
		if err != nil {
			return err
		}
		key.SetBool(b)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		i, err := strconv.ParseInt(name, 10, 64)
		if err != nil || key.OverflowInt(i) {
			return fmt.Errorf("%q is not a valid %s key", name, key.Type())
		}
		key.SetInt(i)
	default:
		u, err := strconv.ParseUint(name, 10, 64)
		if err != nil || key.OverflowUint(u) {
			return fmt.Errorf("%q is not a valid %s key", name, key.Type())
		}
		key.SetUint(u)
	}
	return nil
}

// decodeStruct sets the fields tree names and leaves the others zero. A name the struct
// has no field for is an error: the value was saved by a version of the fake that kept
// state this one cannot hold.
func (d *decoder) decodeStruct(tree any, v reflect.Value, at string) error {
	obj, ok := tree.(map[string]any)
	if !ok {
		return typeError(at, "an object", tree)
	}
	t := v.Type()
	names := make([]string, 0, len(obj))
	for name := range obj {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		field, ok := t.FieldByName(name)
		if !ok || len(field.Index) != 1 || transientTypes()[field.Type] {
			return fmt.Errorf("%s: %s has no field %s", at, t, name)
		}
		if err := d.decode(obj[name], writable(v.Field(field.Index[0])), at+"."+name); err != nil {
			return err
		}
	}
	return nil
}

// parseTree parses data with numbers kept as json.Number, so that no integer passes
// through float64, and fails on trailing data.
func parseTree(data []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var tree any
	if err := dec.Decode(&tree); err != nil {
		return nil, err
	}
	if dec.More() {
		return nil, errors.New("unexpected data after the end")
	}
	return tree, nil
}
