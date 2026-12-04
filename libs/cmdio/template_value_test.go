package cmdio

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// valueItem holds an optional field the way the classic Go SDK does, as a value.
type valueItem struct {
	Name       string
	Definition string
	Count      int64
	Enabled    bool
}

// pointerItem holds an optional field the way the modular Go SDK does, as a pointer
// that is nil while the field is unset.
type pointerItem struct {
	Name       *string
	Definition *string
	Count      *int64
	Enabled    *bool
}

func TestTemplateValueAndPrettyJSON(t *testing.T) {
	name := "a"
	definition := `{"b":1}`
	count := int64(3)
	testCases := []struct {
		name     string
		v        any
		template string
		expected string
	}{
		{
			name:     "value field set",
			v:        valueItem{Name: name},
			template: "[{{.Name | value}}]",
			expected: "[a]",
		},
		{
			name:     "value field unset",
			v:        valueItem{},
			template: "[{{.Name | value}}]",
			expected: "[]",
		},
		{
			name:     "pointer field set",
			v:        pointerItem{Name: &name},
			template: "[{{.Name | value}}]",
			expected: "[a]",
		},
		{
			name:     "pointer field unset",
			v:        pointerItem{},
			template: "[{{.Name | value}}]",
			expected: "[]",
		},
		{
			name:     "value number and bool unset",
			v:        valueItem{},
			template: "[{{.Count | value}} {{.Enabled | value}}]",
			expected: "[0 false]",
		},
		{
			name:     "pointer number set",
			v:        pointerItem{Count: &count},
			template: "[{{.Count | value}}]",
			expected: "[3]",
		},
		{
			name:     "pointer number and bool unset",
			v:        pointerItem{},
			template: "[{{.Count | value}} {{.Enabled | value}}]",
			expected: "[0 false]",
		},
		{
			name:     "pretty_json of an empty string",
			v:        valueItem{},
			template: "[{{.Definition | pretty_json}}]",
			expected: "[]",
		},
		{
			name:     "pretty_json of a value field set",
			v:        valueItem{Definition: definition},
			template: "{{.Definition | value | pretty_json}}",
			expected: "{\n  \"b\": 1\n}",
		},
		{
			name:     "pretty_json of a value field unset",
			v:        valueItem{},
			template: "[{{.Definition | value | pretty_json}}]",
			expected: "[]",
		},
		{
			name:     "pretty_json of a pointer field set",
			v:        pointerItem{Definition: &definition},
			template: "{{.Definition | value | pretty_json}}",
			expected: "{\n  \"b\": 1\n}",
		},
		{
			name:     "pretty_json of a pointer field unset",
			v:        pointerItem{},
			template: "[{{.Definition | value | pretty_json}}]",
			expected: "[]",
		},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			cmdIO := NewTestIOWith(nil, &out, &out, TestOptions{})
			cmdIO.template = tc.template
			ctx := InContext(t.Context(), cmdIO)
			require.NoError(t, Render(ctx, tc.v))
			assert.Equal(t, tc.expected, out.String())
		})
	}
}
