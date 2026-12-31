package plantext

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/databricks/cli/bundle/deployplan"
)

// value is one side of a change (old, new or remote), ready to print.
type value struct {
	// raw is the value as decoded from its JSON form: a string, json.Number,
	// bool, map[string]any or []any.
	raw any
	// present is false for a field that is not set on this side.
	present bool
	// text is how the value is printed in full.
	text string
}

// newValue converts a value of a plan change. A change holds typed values
// (structs, enums) when the plan was just built and decoded JSON when it was read
// from a file; going through JSON makes both print the same.
func newValue(v any) (value, error) {
	encoded, err := encodeJSON(v)
	if err != nil {
		return value{}, err
	}
	decoder := json.NewDecoder(strings.NewReader(encoded))
	// Without UseNumber, an int64 above 2^53 would be rounded.
	decoder.UseNumber()
	var raw any
	if err := decoder.Decode(&raw); err != nil {
		return value{}, err
	}
	if raw == nil {
		return value{}, nil
	}
	var text strings.Builder
	writeFlow(&text, raw)
	return value{raw: raw, present: true, text: text.String()}, nil
}

func encodeJSON(v any) (string, error) {
	var buf bytes.Buffer
	encoder := json.NewEncoder(&buf)
	// The output is a terminal, not HTML: keep <, > and & readable.
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(v); err != nil {
		return "", err
	}
	return strings.TrimSuffix(buf.String(), "\n"), nil
}

// quote returns s as a JSON string, so that a newline or a control character in
// a value cannot break the layout of the plan.
func quote(s string) string {
	encoded, err := encodeJSON(s)
	if err != nil {
		// Encoding a string cannot fail.
		panic(err)
	}
	return encoded
}

// escape returns s as it appears inside a JSON string, without the quotes.
func escape(s string) string {
	quoted := quote(s)
	return quoted[1 : len(quoted)-1]
}

// writeFlow writes v on one line: a scalar as JSON, an object or a list in the
// YAML flow style, which is shorter than JSON and close to the bundle config.
func writeFlow(w *strings.Builder, v any) {
	switch v := v.(type) {
	case string:
		w.WriteString(quote(v))
	case map[string]any:
		w.WriteString("{")
		for i, key := range slices.Sorted(maps.Keys(v)) {
			if i > 0 {
				w.WriteString(", ")
			}
			if isPlainKey(key) {
				w.WriteString(key)
			} else {
				w.WriteString(quote(key))
			}
			w.WriteString(": ")
			if deployplan.IsPlaintextCredential(key) {
				// A block holding a credential, such as a newly added served
				// entity, would print it in full.
				w.WriteString(hiddenText)
				continue
			}
			writeFlow(w, v[key])
		}
		w.WriteString("}")
	case []any:
		w.WriteString("[")
		for i, item := range v {
			if i > 0 {
				w.WriteString(", ")
			}
			writeFlow(w, item)
		}
		w.WriteString("]")
	default:
		// json.Number, bool and nil print as in JSON.
		fmt.Fprint(w, jsonScalar(v))
	}
}

func jsonScalar(v any) string {
	if v == nil {
		return "null"
	}
	return fmt.Sprint(v)
}

// isPlainKey reports whether an object key reads unambiguously without quotes.
func isPlainKey(key string) bool {
	if key == "" {
		return false
	}
	for _, c := range key {
		if c != '_' && c != '-' && c != '.' && (c < '0' || c > '9') && (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') {
			return false
		}
	}
	return true
}

// truncated returns the value's text cut to limit characters, with an ellipsis
// in place of the rest. A string keeps its closing quote.
func (v value) truncated(limit int) string {
	text := []rune(v.text)
	if len(text) <= limit {
		return v.text
	}
	if _, ok := v.raw.(string); ok {
		return string(trimPartialEscape(text[:limit-2])) + `…"`
	}
	return string(trimPartialEscape(text[:limit-1])) + "…"
}

// trimPartialEscape drops an escape sequence that the cut left unfinished at the
// end of text, such as the backslash of "\n" or the first digits of "\u2028".
// Backslashes appear in the text only inside strings, where each starts an
// escape sequence.
func trimPartialEscape(text []rune) []rune {
	for i := 0; i < len(text); i++ {
		if text[i] != '\\' {
			continue
		}
		length := 2
		if i+1 < len(text) && text[i+1] == 'u' {
			length = 6
		}
		if i+length > len(text) {
			return text[:i]
		}
		i += length - 1
	}
	return text
}
