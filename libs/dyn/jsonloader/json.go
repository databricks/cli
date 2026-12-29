package jsonloader

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/dyn"
)

// LoadJSON is repeated as parseJSON in libs/sdkgo/jsontree.go, which doesn't import this
// package. TestParseJSONErrors in libs/sdkgo checks its positions and error texts against
// a golden this function wrote.
func LoadJSON(data []byte, source string) (dyn.Value, error) {
	offset := BuildLineOffsets(data)
	offset.SetSource(source)

	reader := bytes.NewReader(data)
	decoder := json.NewDecoder(reader)

	// Use json.Number to avoid losing precision on int64 values above 2^53 (e.g. job and run IDs).
	decoder.UseNumber()

	// Start decoding from the top-level value
	value, err := decodeValue(decoder, &offset)
	if err != nil {
		if errors.Is(err, io.EOF) {
			err = errors.New("unexpected end of JSON input")
		}
		// Get the current offset for error reporting
		errorOffset := decoder.InputOffset()
		errorLocation := offset.GetPosition(errorOffset)
		return dyn.InvalidValue, fmt.Errorf("error decoding JSON at %s: %w", errorLocation, err)
	}

	// Anything but whitespace after the top-level value is an error. decoder.More() alone reports false
	// for a stray '}' or ']' and would drop what follows it, so require the next token to be EOF.
	// More() is still called for its side effect: it skips the whitespace, so the offset points at the content.
	decoder.More()
	errorOffset := decoder.InputOffset()
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		errorLocation := offset.GetPosition(errorOffset)
		return dyn.InvalidValue, fmt.Errorf("error decoding JSON at %s: unexpected additional content", errorLocation)
	}

	return value, nil
}

func decodeValue(decoder *json.Decoder, o *Offset) (dyn.Value, error) {
	// Read the next JSON token
	token, err := decoder.Token()
	if err != nil {
		return dyn.InvalidValue, err
	}

	// Get the current byte offset and the location.
	// We will later use this location to store the location of the value in the file
	// For objects and arrays, we will store the location of the opening '{' or '['
	// For primitive types, we will store the location of the value itself (end of the value)
	// We can't reliably calculate the beginning of the value for primitive types because
	// the decoder doesn't provide the offset of the beginning of the value and the value might or might not be quoted.
	offset := decoder.InputOffset()
	location := o.GetPosition(offset)

	switch tok := token.(type) {
	case json.Delim:
		switch tok {
		case '{':
			location = o.GetPosition(offset - 1)
			// Decode JSON object
			obj := dyn.NewMapping()
			for decoder.More() {
				// Decode the key
				keyToken, err := decoder.Token()
				if err != nil {
					return invalidValueWithLocation(decoder, o), err
				}
				key, ok := keyToken.(string)
				if !ok {
					return invalidValueWithLocation(decoder, o), errors.New("expected string for object key")
				}

				// Get the offset of the key by subtracting the length of the key and the '"' character
				keyOffset := decoder.InputOffset() - int64(len(key)+1)
				loc := []diag.Location{o.GetPosition(keyOffset)}

				// Decode the value recursively
				val, err := decodeValue(decoder, o)
				if err != nil {
					return invalidValueWithLocation(decoder, o), err
				}

				obj.SetLoc(key, loc, val)
			}
			// Consume the closing '}'
			if _, err := decoder.Token(); err != nil {
				return invalidValueWithLocation(decoder, o), err
			}
			return dyn.NewValue(obj, []diag.Location{location}), nil
		case '[':
			location = o.GetPosition(offset - 1)
			// Decode JSON array
			var arr []dyn.Value
			for decoder.More() {
				val, err := decodeValue(decoder, o)
				if err != nil {
					return invalidValueWithLocation(decoder, o), err
				}
				arr = append(arr, val)
			}
			// Consume the closing ']'
			if _, err := decoder.Token(); err != nil {
				return invalidValueWithLocation(decoder, o), err
			}
			return dyn.NewValue(arr, []diag.Location{location}), nil
		}
	case json.Number:
		// Integers that overflow int64 fall back to float64, matching the decoder's behavior without UseNumber.
		if i64, err := tok.Int64(); err == nil {
			return dyn.NewValue(i64, []diag.Location{location}), nil
		}
		f64, err := tok.Float64()
		if err != nil {
			return invalidValueWithLocation(decoder, o), fmt.Errorf("invalid number %q: %w", tok.String(), err)
		}
		return dyn.NewValue(f64, []diag.Location{location}), nil
	default:
		return dyn.NewValue(tok, []diag.Location{location}), nil
	}

	return invalidValueWithLocation(decoder, o), fmt.Errorf("unexpected token: %v", token)
}

func invalidValueWithLocation(decoder *json.Decoder, o *Offset) dyn.Value {
	location := o.GetPosition(decoder.InputOffset())
	return dyn.InvalidValue.WithLocations([]diag.Location{location})
}
