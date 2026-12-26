package structvar

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestParseJSONTrailingContent(t *testing.T) {
	for _, input := range []string{
		`{"a": 1} x`,
		`{"a": 1}}`,
		`{"a": 1}} {"b": 2}`,
		`[1]]`,
		`[1]] [2]`,
		`{"a": 1} {"b": 2}`,
	} {
		_, err := ParseJSON("(inline)", []byte(input))
		assert.ErrorContains(t, err, "unexpected additional content", input)
	}
}

func TestParseJSONTrailingContentLocation(t *testing.T) {
	for _, tc := range []struct {
		input    string
		location string
	}{
		{input: `{"a": 1}}`, location: "(inline):1:9"},
		{input: `{"a": 1}   ]`, location: "(inline):1:12"},
		{input: "{\"a\": 1}\n\n  x", location: "(inline):3:3"},
		{input: "{\"a\": 1}\r\n} {\"b\": 2}", location: "(inline):2:1"},
		{input: `{"a": 1} {"b": 2}`, location: "(inline):1:10"},
	} {
		_, err := ParseJSON("(inline)", []byte(tc.input))
		assert.EqualError(t, err, "error decoding JSON at "+tc.location+": unexpected additional content", tc.input)
	}
}

func TestParseJSONTrailingWhitespace(t *testing.T) {
	_, err := ParseJSON("(inline)", []byte("{\"a\": 1}\n  \t\n"))
	assert.NoError(t, err)
}
