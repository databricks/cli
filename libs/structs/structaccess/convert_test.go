package structaccess

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type (
	CustomString string
	CustomInt    int
)

func TestConvertToString(t *testing.T) {
	tests := []struct {
		name     string
		value    any
		expected string
		errorMsg string
	}{
		// Basic scalar types
		{
			name:     "string",
			value:    "hello",
			expected: "hello",
		},
		{
			name:     "int",
			value:    42,
			expected: "42",
		},
		{
			name:     "float64",
			value:    3.14,
			expected: "3.14",
		},
		{
			name:     "bool true",
			value:    true,
			expected: "true",
		},
		{
			name:     "bool false",
			value:    false,
			expected: "false",
		},

		// Custom types (type aliases)
		{
			name:     "custom string",
			value:    CustomString("world"),
			expected: "world",
		},
		{
			name:     "custom int",
			value:    CustomInt(100),
			expected: "100",
		},

		// Pointers
		{
			name:     "string pointer",
			value:    new("test"),
			expected: "test",
		},
		{
			name:     "int pointer",
			value:    new(123),
			expected: "123",
		},
		{
			name:     "float64 pointer",
			value:    new(2.5),
			expected: "2.5",
		},
		{
			name:     "bool pointer",
			value:    new(true),
			expected: "true",
		},
		{
			name:     "nil string pointer",
			value:    (*string)(nil),
			expected: "",
		},
		{
			name:     "nil int pointer",
			value:    (*int)(nil),
			expected: "",
		},
		{
			name:     "nil float64 pointer",
			value:    (*float64)(nil),
			expected: "",
		},
		{
			name:     "nil bool pointer",
			value:    (*bool)(nil),
			expected: "",
		},
		{
			name:  "nil",
			value: nil,
		},

		// Unsupported types - should return errors
		{
			name:     "slice",
			value:    []int{1, 2, 3},
			errorMsg: "unsupported type for string conversion: []int",
		},
		{
			name:     "map",
			value:    map[string]int{"a": 1},
			errorMsg: "unsupported type for string conversion: map[string]int",
		},
		{
			name:     "struct",
			value:    struct{ X int }{X: 1},
			errorMsg: "unsupported type for string conversion: struct { X int }",
		},
		{
			name:     "pointer to struct",
			value:    &struct{ X int }{X: 1},
			errorMsg: "unsupported type for string conversion: *struct { X int }",
		},
		{
			name:     "channel",
			value:    make(chan int),
			errorMsg: "unsupported type for string conversion: chan int",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := ConvertToString(tt.value)
			if tt.errorMsg != "" {
				require.Error(t, err)
				assert.Equal(t, tt.errorMsg, err.Error())
				assert.Empty(t, result)
			} else {
				require.NoError(t, err)
				assert.Equal(t, tt.expected, result)
			}
		})
	}
}

func TestDecodeJSONAs(t *testing.T) {
	got, err := DecodeJSONAs(reflect.TypeFor[map[string]string](), map[string]any{"team": "analytics"})
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"team": "analytics"}, got)

	got, err = DecodeJSONAs(reflect.TypeFor[[]int64](), []any{json.Number("9007199254740993")})
	require.NoError(t, err)
	assert.Equal(t, []int64{9007199254740993}, got)

	_, err = DecodeJSONAs(reflect.TypeFor[map[string]string](), []any{"a"})
	assert.Error(t, err)
}
