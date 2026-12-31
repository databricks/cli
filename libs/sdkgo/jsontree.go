package sdkgo

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"sort"

	"github.com/databricks/cli/libs/diag"
)

// jsonKind is the kind of a JSON value. The names are the ones that the classic --json
// diagnostics print.
type jsonKind uint8

const (
	jsonMap jsonKind = iota
	jsonSequence
	jsonString
	jsonBool
	jsonInt
	jsonFloat
	jsonNil
)

func (k jsonKind) String() string {
	return [...]string{"map", "sequence", "string", "bool", "int", "float", "nil"}[k]
}

// jsonValue is a parsed JSON value with its position in the input.
type jsonValue struct {
	kind jsonKind

	// offset is the byte offset that diagnostics report for the value: the opening
	// bracket of an object or an array, and the end of a scalar, since the decoder
	// doesn't report where a scalar starts.
	offset int64

	// num holds a bool (0 or 1), an int64 or the bits of a float64.
	num uint64
	str string

	// elems are the fields of an object, in input order, or the elements of an
	// array, which have no name.
	elems []jsonField
}

type jsonField struct {
	name string

	// offset is the byte offset of the first character of the name.
	offset int64
	value  jsonValue
}

func (v *jsonValue) bool() bool {
	return v.num != 0
}

func (v *jsonValue) int() int64 {
	return int64(v.num)
}

func (v *jsonValue) float() float64 {
	return math.Float64frombits(v.num)
}

// any returns v as the value that encoding/json decodes it to, except that an integer
// that fits an int64 is one.
func (v *jsonValue) any() any {
	switch v.kind {
	case jsonMap:
		out := make(map[string]any, len(v.elems))
		for i := range v.elems {
			out[v.elems[i].name] = v.elems[i].value.any()
		}
		return out
	case jsonSequence:
		out := make([]any, len(v.elems))
		for i := range v.elems {
			out[i] = v.elems[i].value.any()
		}
		return out
	case jsonString:
		return v.str
	case jsonBool:
		return v.bool()
	case jsonInt:
		return v.int()
	case jsonFloat:
		return v.float()
	default:
		return nil
	}
}

// jsonSource is the input of --json. It maps byte offsets to locations.
type jsonSource struct {
	// name is what diagnostics print as the file: "(inline)", "(stdin)" or a path.
	name string
	data []byte

	// lineStarts holds the offset of the first byte of each line. It is built for
	// the first location, since most inputs need none.
	lineStarts []int64
}

func (s *jsonSource) location(offset int64) diag.Location {
	if s.lineStarts == nil {
		s.lineStarts = []int64{0}
		for i, b := range s.data {
			if b == '\n' {
				s.lineStarts = append(s.lineStarts, int64(i+1))
			}
		}
	}
	line := max(sort.Search(len(s.lineStarts), func(i int) bool {
		return s.lineStarts[i] > offset
	})-1, 0)
	return diag.Location{
		File:   s.name,
		Line:   line + 1,
		Column: int(offset-s.lineStarts[line]) + 1,
	}
}

// indexedObjectSize is the number of fields from which the parser looks up a repeated
// name in a map instead of scanning the fields.
const indexedObjectSize = 16

// parseJSON parses the input into a tree of values with positions. Its errors and
// positions are the ones of the classic --json flag, jsonloader.LoadJSON in libs/dyn.
// Keep them in sync; TestParseJSONMatchesClassic compares the two through flags.JsonFlag.
func parseJSON(s *jsonSource) (jsonValue, error) {
	decoder := json.NewDecoder(bytes.NewReader(s.data))
	// Keep int64 values above 2^53 exact.
	decoder.UseNumber()

	value, err := parseJSONValue(decoder)
	if err != nil {
		if errors.Is(err, io.EOF) {
			err = errors.New("unexpected end of JSON input")
		}
		return jsonValue{}, fmt.Errorf("error decoding JSON at %s: %w", s.location(decoder.InputOffset()), err)
	}

	// Anything but whitespace after the value is an error. More reports false for a
	// stray '}' or ']', so the next token must be the end of the input. More is
	// called to skip the whitespace, so that the offset is the one of the content.
	decoder.More()
	offset := decoder.InputOffset()
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return jsonValue{}, fmt.Errorf("error decoding JSON at %s: unexpected additional content", s.location(offset))
	}
	return value, nil
}

func parseJSONValue(decoder *json.Decoder) (jsonValue, error) {
	token, err := decoder.Token()
	if err != nil {
		return jsonValue{}, err
	}
	offset := decoder.InputOffset()

	switch tok := token.(type) {
	case json.Delim:
		switch tok {
		case '{':
			return parseJSONObject(decoder, offset-1)
		case '[':
			value := jsonValue{kind: jsonSequence, offset: offset - 1}
			for decoder.More() {
				elem, err := parseJSONValue(decoder)
				if err != nil {
					return jsonValue{}, err
				}
				value.elems = append(value.elems, jsonField{value: elem})
			}
			// Consume the closing ']'.
			if _, err := decoder.Token(); err != nil {
				return jsonValue{}, err
			}
			return value, nil
		}
	case json.Number:
		// An integer that overflows int64 is a float64, as it is without UseNumber.
		if i, err := tok.Int64(); err == nil {
			return jsonValue{kind: jsonInt, offset: offset, num: uint64(i)}, nil
		}
		f, err := tok.Float64()
		if err != nil {
			return jsonValue{}, fmt.Errorf("invalid number %q: %w", tok.String(), err)
		}
		return jsonValue{kind: jsonFloat, offset: offset, num: math.Float64bits(f)}, nil
	case string:
		return jsonValue{kind: jsonString, offset: offset, str: tok}, nil
	case bool:
		value := jsonValue{kind: jsonBool, offset: offset}
		if tok {
			value.num = 1
		}
		return value, nil
	case nil:
		return jsonValue{kind: jsonNil, offset: offset}, nil
	}

	return jsonValue{}, fmt.Errorf("unexpected token: %v", token)
}

// parseJSONObject parses the fields of an object after its opening brace. A repeated
// name keeps its first position and takes its last value.
func parseJSONObject(decoder *json.Decoder, offset int64) (jsonValue, error) {
	value := jsonValue{kind: jsonMap, offset: offset}
	var index map[string]int
	for decoder.More() {
		token, err := decoder.Token()
		if err != nil {
			return jsonValue{}, err
		}
		name, ok := token.(string)
		if !ok {
			return jsonValue{}, errors.New("expected string for object key")
		}
		// The decoder is past the closing quote of the name.
		nameOffset := decoder.InputOffset() - int64(len(name)+1)

		fieldValue, err := parseJSONValue(decoder)
		if err != nil {
			return jsonValue{}, err
		}

		existing := -1
		if index != nil {
			if i, ok := index[name]; ok {
				existing = i
			}
		} else {
			for i := range value.elems {
				if value.elems[i].name == name {
					existing = i
					break
				}
			}
		}
		if existing >= 0 {
			value.elems[existing].value = fieldValue
			continue
		}

		value.elems = append(value.elems, jsonField{name: name, offset: nameOffset, value: fieldValue})
		if index != nil {
			index[name] = len(value.elems) - 1
		} else if len(value.elems) == indexedObjectSize {
			index = make(map[string]int, 2*indexedObjectSize)
			for i := range value.elems {
				index[value.elems[i].name] = i
			}
		}
	}
	// Consume the closing '}'.
	if _, err := decoder.Token(); err != nil {
		return jsonValue{}, err
	}
	return value, nil
}
