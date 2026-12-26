// Package typefp computes a structural SHA-256 fingerprint of a Go type's
// JSON-visible shape so cached entries can be reused across CLI releases when
// the type is unchanged and invalidated automatically when it changes.
package typefp

import (
	"crypto/sha256"
	"encoding"
	"encoding/hex"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"reflect"
	"strconv"
	"sync"
)

// ErrUnsupportedType reports a type that encoding/json cannot represent
// (channels, functions, complex numbers, unsafe pointers, or maps with
// unsupported key types).
var ErrUnsupportedType = errors.New("typefp: type is not JSON-serializable")

// Bump domain whenever the descriptor grammar changes.
const domain = "databricks-cli-cache/typefp/1\x00"

// Resolved lazily so CLI startup does no reflect work.
var (
	textMarshalerType = sync.OnceValue(reflect.TypeFor[encoding.TextMarshaler])
	textAppenderType  = sync.OnceValue(reflect.TypeFor[encoding.TextAppender])

	marshalerInterfaces = sync.OnceValue(func() []reflect.Type {
		return []reflect.Type{
			reflect.TypeFor[json.Marshaler](),
			reflect.TypeFor[json.Unmarshaler](),
			reflect.TypeFor[jsonv2.MarshalerTo](),
			reflect.TypeFor[jsonv2.UnmarshalerFrom](),
			textMarshalerType(),
			reflect.TypeFor[encoding.TextUnmarshaler](),
			textAppenderType(),
		}
	})
)

// Result is the memoized structural fingerprint of a Go type.
type Result struct {
	Hash   string
	Opaque bool // true when the type contains an interface
	Err    error
}

// Memoized per root type because ref:N indices are relative to the root walk.
var cache sync.Map // map[reflect.Type]Result

// Of returns a strict structural digest of the JSON-visible Go shape of t.
// Any structural change invalidates the digest; custom-marshaler types hash
// both their qualified name and their fields (changes inside a custom
// marshaler's implementation require bumping Spec.Version).
func Of(t reflect.Type) Result {
	if v, ok := cache.Load(t); ok {
		return v.(Result)
	}
	h := sha256.New()
	_, _ = io.WriteString(h, domain)
	w := &walker{out: h, seen: map[visitKey]int{}}
	var r Result
	if err := w.walk(t); err != nil {
		r.Err = err
	} else {
		r.Opaque = w.opaque
		r.Hash = hex.EncodeToString(h.Sum(nil))
	}
	v, _ := cache.LoadOrStore(t, r)
	return v.(Result)
}

type visitKey struct {
	typ     reflect.Type
	lenient bool
}

type walker struct {
	out     io.Writer
	seen    map[visitKey]int // first-visit pre-order ID for composite types (cycles + DAG diamonds)
	opaque  bool
	lenient int // >0 inside a custom marshaler: record unsupported kinds instead of failing
}

func (w *walker) write(parts ...string) {
	for _, p := range parts {
		_, _ = io.WriteString(w.out, p)
	}
}

func (w *walker) walk(t reflect.Type) error {
	if t.Kind() == reflect.Interface {
		w.opaque = true
		w.write("iface:", typeName(t))
		return nil
	}
	// Number every composite type on first visit so both recursive cycles and
	// shared diamond subgraphs walk in O(V+E) time instead of exponential paths.
	switch t.Kind() {
	case reflect.Struct, reflect.Pointer, reflect.Slice, reflect.Array, reflect.Map:
		k := visitKey{typ: t, lenient: w.lenient > 0}
		if id, ok := w.seen[k]; ok {
			w.write("ref:", strconv.Itoa(id))
			return nil
		}
		w.seen[k] = len(w.seen)
	default:
	}
	if t.Kind() != reflect.Pointer && hasCustomMarshaler(t) {
		w.write("custom:", typeName(t), "(")
		w.lenient++
		err := w.walkKind(t)
		w.lenient--
		w.write(")")
		return err
	}
	return w.walkKind(t)
}

func (w *walker) walkKind(t reflect.Type) error {
	switch k := t.Kind(); k {
	case reflect.Bool, reflect.String, reflect.Float32, reflect.Float64,
		reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		w.write(k.String())
		return nil
	case reflect.Pointer:
		return w.wrap("ptr(", t.Elem(), ")")
	case reflect.Slice:
		return w.wrap("slice(", t.Elem(), ")")
	case reflect.Array:
		return w.wrap("array["+strconv.Itoa(t.Len())+"](", t.Elem(), ")")
	case reflect.Map:
		if !isValidMapKey(t.Key()) {
			return w.unsupported(t)
		}
		// Valid map keys are primitives or TextMarshaler/TextAppender (walked
		// leniently), so walking t.Key() cannot fail.
		_ = w.wrap("map[", t.Key(), "]")
		return w.wrap("(", t.Elem(), ")")
	case reflect.Struct:
		w.write("struct{")
		for sf := range t.Fields() {
			tag := sf.Tag.Get("json")
			elem := sf.Type
			if elem.Kind() == reflect.Pointer {
				elem = elem.Elem()
			}
			// Include exported fields and unexported embedded structs (whose
			// exported fields encoding/json promotes).
			if tag == "-" || (!sf.IsExported() && (!sf.Anonymous || elem.Kind() != reflect.Struct)) {
				continue
			}
			w.write(strconv.Quote(sf.Name), " ", strconv.Quote(tag))
			if sf.Anonymous {
				w.write(" embedded")
			}
			if err := w.wrap(":", sf.Type, ";"); err != nil {
				return err
			}
		}
		w.write("}")
		return nil
	default:
		return w.unsupported(t)
	}
}

func (w *walker) wrap(prefix string, elem reflect.Type, suffix string) error {
	w.write(prefix)
	if err := w.walk(elem); err != nil {
		return err
	}
	w.write(suffix)
	return nil
}

func (w *walker) unsupported(t reflect.Type) error {
	if w.lenient > 0 {
		w.write("unsupported:", t.Kind().String())
		return nil
	}
	return fmt.Errorf("%w: %s", ErrUnsupportedType, t)
}

func typeName(t reflect.Type) string {
	if t.Name() == "" {
		if t.Kind() == reflect.Interface && t.NumMethod() == 0 {
			return "any"
		}
		return t.String()
	}
	if t.PkgPath() == "" {
		return t.Name()
	}
	return t.PkgPath() + "." + t.Name()
}

func hasCustomMarshaler(t reflect.Type) bool {
	pt := reflect.PointerTo(t)
	for _, m := range marshalerInterfaces() {
		if t.Implements(m) || pt.Implements(m) {
			return true
		}
	}
	return false
}

func isValidMapKey(k reflect.Type) bool {
	switch k.Kind() {
	case reflect.String,
		reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return true
	default:
		return k.Implements(textMarshalerType()) || k.Implements(textAppenderType())
	}
}
