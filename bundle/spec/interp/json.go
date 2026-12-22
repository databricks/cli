package interp

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
)

// parseJSON reads JSON text into a value, the way the CLI loads a JSON file (libs/dyn/jsonloader): the
// keys of an object keep their order, a number that is an int64 is an int, and an error names the place
// it was found at in source, the name of the file the text came from. The JSON literal null is absent.
func parseJSON(text, source string) (*Value, error) {
	dec := json.NewDecoder(bytes.NewReader([]byte(text)))
	dec.UseNumber()
	v, err := jsonValue(dec)
	if err != nil {
		if errors.Is(err, io.EOF) {
			err = errors.New("unexpected end of JSON input")
		}
		return nil, fmt.Errorf("error decoding JSON at %s: %w", jsonPosition(text, source, dec.InputOffset()), err)
	}
	// Anything but whitespace after the value is an error; More skips the whitespace.
	dec.More()
	at := dec.InputOffset()
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("error decoding JSON at %s: unexpected additional content", jsonPosition(text, source, at))
	}
	return v, nil
}

// jsonPosition is the place of a byte offset in text as file:line:column.
func jsonPosition(text, source string, offset int64) string {
	line, start := 1, 0
	for i := 0; i < len(text) && int64(i) < offset; i++ {
		if text[i] == '\n' {
			line++
			start = i + 1
		}
	}
	return fmt.Sprintf("%s:%d:%d", source, line, int(offset)-start+1)
}

func jsonValue(dec *json.Decoder) (*Value, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	switch tok := tok.(type) {
	case json.Delim:
		switch tok {
		case '{':
			out := NewMap()
			for dec.More() {
				kt, err := dec.Token()
				if err != nil {
					return nil, err
				}
				key, ok := kt.(string)
				if !ok {
					return nil, errors.New("expected string for object key")
				}
				v, err := jsonValue(dec)
				if err != nil {
					return nil, err
				}
				out.Set(key, v)
			}
			_, err := dec.Token()
			return out, err
		case '[':
			out := &Value{K: list}
			for dec.More() {
				v, err := jsonValue(dec)
				if err != nil {
					return nil, err
				}
				out.Elems = append(out.Elems, v)
			}
			_, err := dec.Token()
			return out, err
		}
	case json.Number:
		if i, err := tok.Int64(); err == nil {
			return Int(i), nil
		}
		f, err := tok.Float64()
		if err != nil {
			return nil, fmt.Errorf("invalid number %q: %w", tok.String(), err)
		}
		return Float(f), nil
	case string:
		return Str(tok), nil
	case bool:
		return Bool(tok), nil
	case nil:
		return Abs, nil
	}
	return nil, fmt.Errorf("unexpected token: %v", tok)
}
