package engine

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"reflect"
	"slices"
	"strconv"
	"unicode/utf8"

	"github.com/databricks/cli/bundle/config"
)

// AppendJSON appends the JSON of the tree to dst: the text "bundle validate -o json" prints for
// the configuration. With indent the text is laid out as json.MarshalIndent does with two spaces,
// which is what the command prints; without, it is compact. meta may be nil for a tree that no
// file wrote.
//
// The old pipeline prints the typed tree converted back to its dynamic value, with the dynamic
// value of the files as the reference (libs/dyn/convert FromTyped), and marshals the result as a
// map. The generated encoder (gen_json.go) writes the same text from the typed tree and the meta,
// which holds what the reference is read for: whether a key was written, and the text of a
// reference that is not resolved. The rules, for a field of a struct:
//
//   - Order. The members of every object are in the order of their keys, compared as bytes: the
//     fields of a struct as well as the keys of a map. Promoted fields of embedded structs are
//     members of the outer object.
//   - A value that is not zero is written: a string, a number, a bool, a pointer that is not nil
//     (with the value it points to, a zero included), a list or a map that is not nil (an empty one
//     as [] or {}), a value of type any that is not nil.
//   - A zero scalar is written when the struct lists the field in its ForceSendFields: the decoder
//     lists a zero that a file wrote, and a rule one that it sets. Without the list (most structs
//     of the bundle itself have none), a written zero of a field with omitempty is not kept, and
//     neither is it by the old pipeline.
//   - A null in a struct that has a ForceSendFields list is kept, since the old conversion lists
//     every key written with an empty value: a scalar is its zero, a nil pointer, list, map or any
//     is null, a struct held by value is {}.
//   - A zero scalar of a field that has no omitempty is written when a file wrote its key, and is
//     null when the file wrote the key with a null. The same holds for a nil pointer, list, map or
//     any, which is then null.
//   - A pending reference. A field that is not a string and was written as one reference that is
//     not resolved (${resources.jobs.a.id} in a number) holds its zero in the typed tree; the text
//     is Meta.Refs[FieldMeta.Ref] and is written as a string. When the reference resolves, the
//     decoder that applies the value clears Ref. A string field holds its text itself, so its Ref
//     is not read.
//   - A struct held by value is written when it has a member to write. Without one it is {} when a
//     file wrote its key with a mapping, null when with a null (but see above), and left out
//     otherwise. A struct
//     behind a pointer that is not nil is always written, as {} without members.
//   - The elements of a list and the entries of a map are all written, zeros included; a nil
//     pointer or nil any among them is null, a struct without members {}.
//   - A value of type any is written by its dynamic type: nil, string, bool, int64, int, float64,
//     json.Number (as the number it is), map[string]any, []any, []string and map[string]string.
//     Another type is an error: the engine makes no other.
//   - Scalars are written as encoding/json writes them, strings with its HTML escaping (<, > and &
//     as <, > and &) and floats in its shortest form.
//
// Sensitive values are not the encoder's concern: the caller redacts the tree it passes
// (dresources.RedactSensitiveConfigValues), which changes strings only, so the meta still fits.
//
// Known difference: a struct held by value whose only content is in fields that have no JSON key
// counts as empty here; the old conversion writes {} for it whether or not a file wrote the key.
func AppendJSON(dst []byte, cfg *config.Root, meta *Meta, indent bool) ([]byte, error) {
	if meta == nil {
		meta = &Meta{}
	}
	e := jsonEncoder{meta: meta, buf: dst, indent: indent}
	e.open('{')
	e.jsonRoot(cfg, meta.Root)
	e.shut('}')
	return e.buf, e.err
}

// jsonEncoder appends JSON text to buf. It allocates only to grow buf and the scratch list of keys.
type jsonEncoder struct {
	meta   *Meta
	buf    []byte
	indent bool
	depth  int
	// first is set while the object or the list being written has no member yet.
	first bool
	// keys is the scratch of the sorted keys of the maps being written: a stack, one segment per
	// map, since a map is written inside another.
	keys []string
	err  error
}

func (e *jsonEncoder) raw(s string) { e.buf = append(e.buf, s...) }

// open starts an object or a list.
func (e *jsonEncoder) open(c byte) {
	e.buf = append(e.buf, c)
	e.depth++
	e.first = true
}

// shut ends an object or a list. One without members stays on one line.
func (e *jsonEncoder) shut(c byte) {
	e.depth--
	if !e.first {
		e.newline()
	}
	e.buf = append(e.buf, c)
	e.first = false
}

// shutEntry ends the object of an element of a list or a map of objects. An element written as one
// reference that is still pending has no member: it is written as the text of the reference.
func (e *jsonEncoder) shutEntry(self FieldMeta) {
	if e.first && self.Pres() == Set && self.Ref(e.meta) != 0 {
		e.depth--
		e.buf = e.buf[:len(e.buf)-1]
		e.str(e.meta.Refs[self.Ref(e.meta)])
		e.first = false
		return
	}
	e.shut('}')
}

func (e *jsonEncoder) newline() {
	if !e.indent {
		return
	}
	e.buf = append(e.buf, '\n')
	for range e.depth {
		e.buf = append(e.buf, ' ', ' ')
	}
}

// sep starts a member or an element: the comma after the one before, and the line.
func (e *jsonEncoder) sep() {
	if !e.first {
		e.buf = append(e.buf, ',')
	}
	e.first = false
	e.newline()
}

// key starts a member whose key is given as its JSON text with the colon ("name":).
func (e *jsonEncoder) key(quoted string) {
	e.sep()
	e.buf = append(e.buf, quoted...)
	if e.indent {
		e.buf = append(e.buf, ' ')
	}
}

// mapKey starts a member whose key is a key of a map.
func (e *jsonEncoder) mapKey(k string) {
	e.sep()
	e.str(k)
	e.buf = append(e.buf, ':')
	if e.indent {
		e.buf = append(e.buf, ' ')
	}
}

// jsonMark is where a member started, so it can be taken back.
type jsonMark struct {
	n     int
	first bool
}

// begin starts a member that is an object which may turn out to have no member.
func (e *jsonEncoder) begin(quoted string) jsonMark {
	at := jsonMark{n: len(e.buf), first: e.first}
	e.key(quoted)
	e.open('{')
	return at
}

// end ends the object that begin started. Without members it is taken back, and written by what
// the file wrote for its key: a mapping, a null, a reference that is pending, or nothing. sent is
// set for a field of a struct that lists what it sends: a null there is an empty object.
func (e *jsonEncoder) end(at jsonMark, fm FieldMeta, sent bool) {
	if !e.first {
		e.shut('}')
		return
	}
	e.depth--
	switch {
	case fm.Pres() == Set && fm.Ref(e.meta) != 0:
		e.buf = e.buf[:len(e.buf)-1]
		e.str(e.meta.Refs[fm.Ref(e.meta)])
		e.first = false
	case fm.Pres() == Set || fm.Pres() == Null && sent:
		e.buf = append(e.buf, '}')
		e.first = false
	case fm.Pres() == Null:
		e.buf = append(e.buf[:len(e.buf)-1], "null"...)
		e.first = false
	default:
		e.buf, e.first = e.buf[:at.n], at.first
	}
}

// zero writes a scalar field that is zero and not a string: the text of its pending reference, or
// its zero (lit) or null by the rules of AppendJSON. forced: the struct lists the field as sent;
// forceEmpty: the field has no omitempty; sent: the struct has a list of what it sends.
func (e *jsonEncoder) zero(quoted string, fm FieldMeta, lit string, forced, forceEmpty, sent bool) {
	if fm.Pres() == Set && fm.Ref(e.meta) != 0 {
		e.key(quoted)
		e.str(e.meta.Refs[fm.Ref(e.meta)])
		return
	}
	e.zeroString(quoted, fm.Pres(), lit, forced, forceEmpty, sent)
}

// zeroString is zero for a string field, which holds the text of a reference itself.
func (e *jsonEncoder) zeroString(quoted string, pres Presence, lit string, forced, forceEmpty, sent bool) {
	switch {
	case forced || sent && pres == Null || forceEmpty && pres == Set:
		e.key(quoted)
		e.raw(lit)
	case forceEmpty && pres == Null:
		e.key(quoted)
		e.raw("null")
	}
}

// absent writes a field that is nil (a pointer, an object, a list, a map or an any): the text of
// its pending reference, or null when its key was written and the field has no omitempty, or was
// written as null in a struct that lists what it sends.
func (e *jsonEncoder) absent(quoted string, fm FieldMeta, forceEmpty, sent bool) {
	switch {
	case fm.Pres() == Set && fm.Ref(e.meta) != 0:
		e.key(quoted)
		e.str(e.meta.Refs[fm.Ref(e.meta)])
	case forceEmpty && fm.Pres() != Absent || sent && fm.Pres() == Null:
		e.key(quoted)
		e.raw("null")
	}
}

// native writes a value of an SDK type that is one string in JSON: a duration, a time, a field mask.
func (e *jsonEncoder) native(v json.Marshaler) {
	text, err := v.MarshalJSON()
	if err != nil {
		e.fail(err)
		return
	}
	e.buf = append(e.buf, text...)
}

// nativeField writes the member of such a value that is not a pointer, and reports whether it did:
// a zero is left out, as the old conversion leaves it out (libs/dyn/convert fromTypedSDKNative).
func (e *jsonEncoder) nativeField(quoted string, v json.Marshaler) bool {
	if reflect.ValueOf(v).IsZero() {
		return false
	}
	e.key(quoted)
	e.native(v)
	return true
}

func (e *jsonEncoder) boolean(b bool) {
	if b {
		e.raw("true")
	} else {
		e.raw("false")
	}
}

func (e *jsonEncoder) integer(i int64) { e.buf = strconv.AppendInt(e.buf, i, 10) }

// float writes a float as encoding/json does: the shortest text that reads back, with an exponent
// only for a very small or a very large value.
func (e *jsonEncoder) float(f float64) {
	if math.IsInf(f, 0) || math.IsNaN(f) {
		e.fail(errors.New("a number that is not finite has no JSON"))
		return
	}
	format := byte('f')
	if abs := math.Abs(f); abs != 0 && (abs < 1e-6 || abs >= 1e21) {
		format = 'e'
	}
	e.buf = strconv.AppendFloat(e.buf, f, format, -1, 64)
	if format == 'e' {
		// e-09 is written e-9
		n := len(e.buf)
		if n >= 4 && e.buf[n-4] == 'e' && (e.buf[n-3] == '-' || e.buf[n-3] == '+') && e.buf[n-2] == '0' {
			e.buf[n-2] = e.buf[n-1]
			e.buf = e.buf[:n-1]
		}
	}
}

const jsonHex = "0123456789abcdef"

// str writes a string as encoding/json does with its HTML escaping.
func (e *jsonEncoder) str(s string) {
	b := append(e.buf, '"')
	start := 0
	for i := 0; i < len(s); {
		if c := s[i]; c < utf8.RuneSelf {
			if c >= ' ' && c != '"' && c != '\\' && c != '<' && c != '>' && c != '&' {
				i++
				continue
			}
			b = append(b, s[start:i]...)
			switch c {
			case '\\', '"':
				b = append(b, '\\', c)
			case '\b':
				b = append(b, '\\', 'b')
			case '\f':
				b = append(b, '\\', 'f')
			case '\n':
				b = append(b, '\\', 'n')
			case '\r':
				b = append(b, '\\', 'r')
			case '\t':
				b = append(b, '\\', 't')
			default:
				b = append(b, '\\', 'u', '0', '0', jsonHex[c>>4], jsonHex[c&0xF])
			}
			i++
			start = i
			continue
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		switch {
		case r == utf8.RuneError && size == 1:
			b = append(b, s[start:i]...)
			b = append(b, `�`...)
			start = i + size
		case r == ' ' || r == ' ':
			b = append(b, s[start:i]...)
			b = append(b, '\\', 'u', '2', '0', '2', jsonHex[r&0xF])
			start = i + size
		}
		i += size
	}
	b = append(b, s[start:]...)
	e.buf = append(b, '"')
}

// any writes a value of type any by its dynamic type.
func (e *jsonEncoder) any(v any) {
	switch x := v.(type) {
	case nil:
		e.raw("null")
	case string:
		e.str(x)
	case bool:
		e.boolean(x)
	case int64:
		e.integer(x)
	case int:
		e.integer(int64(x))
	case float64:
		e.float(x)
	case json.Number:
		e.raw(x.String())
	case map[string]any:
		base := len(e.keys)
		e.open('{')
		for _, k := range sortedKeys(e, x) {
			e.mapKey(k)
			e.any(x[k])
		}
		e.shut('}')
		e.keys = e.keys[:base]
	case []any:
		e.open('[')
		for _, el := range x {
			e.sep()
			e.any(el)
		}
		e.shut(']')
	case []string:
		e.open('[')
		for _, el := range x {
			e.sep()
			e.str(el)
		}
		e.shut(']')
	case map[string]string:
		base := len(e.keys)
		e.open('{')
		for _, k := range sortedKeys(e, x) {
			e.mapKey(k)
			e.str(x[k])
		}
		e.shut('}')
		e.keys = e.keys[:base]
	default:
		e.fail(fmt.Errorf("a value of type %T has no JSON", v))
		e.raw("null")
	}
}

// fail keeps the first error.
func (e *jsonEncoder) fail(err error) {
	if e.err == nil {
		e.err = err
	}
}

// sortedKeys pushes the keys of m on the scratch of e, sorted, and returns them. The caller cuts
// the scratch back to its length before the call when it is done with them.
func sortedKeys[K ~string, V any](e *jsonEncoder, m map[K]V) []string {
	base := len(e.keys)
	for k := range m {
		e.keys = append(e.keys, string(k))
	}
	keys := e.keys[base:]
	slices.Sort(keys)
	return keys
}
