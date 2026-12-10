package plantext

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type exampleEnum string

type exampleStruct struct {
	Name    string      `json:"name"`
	Mode    exampleEnum `json:"mode,omitempty"`
	Workers int         `json:"workers,omitempty"`
}

func TestNewValue(t *testing.T) {
	var nilStruct *exampleStruct
	cases := []struct {
		name        string
		in          any
		wantText    string
		wantMissing bool
	}{
		{
			name:        "nil",
			in:          nil,
			wantMissing: true,
		},
		{
			name:        "typed nil pointer",
			in:          nilStruct,
			wantMissing: true,
		},
		{
			name:     "string",
			in:       "dbfs:/storage",
			wantText: `"dbfs:/storage"`,
		},
		{
			name:     "empty string is a value",
			in:       "",
			wantText: `""`,
		},
		{
			name:     "enum prints as its string",
			in:       exampleEnum("ENHANCED"),
			wantText: `"ENHANCED"`,
		},
		{
			name:     "newlines, quotes and control characters stay on one line",
			in:       "line one\nline \"two\"\t\x1b[31m",
			wantText: `"line one\nline \"two\"\t\u001b[31m"`,
		},
		{
			name:     "HTML characters are not escaped",
			in:       "a < b && b > c",
			wantText: `"a < b && b > c"`,
		},
		{
			name:     "zero is a value",
			in:       0,
			wantText: "0",
		},
		{
			name:     "false is a value",
			in:       false,
			wantText: "false",
		},
		{
			name:     "a large integer keeps every digit",
			in:       int64(9007199254740993),
			wantText: "9007199254740993",
		},
		{
			name:     "a decoded large integer keeps every digit",
			in:       map[string]any{"id": float64(1 << 40)},
			wantText: "{id: 1099511627776}",
		},
		{
			name:     "float",
			in:       0.25,
			wantText: "0.25",
		},
		{
			name:     "struct prints its JSON fields, sorted",
			in:       exampleStruct{Name: "main", Mode: "LEGACY", Workers: 2},
			wantText: `{mode: "LEGACY", name: "main", workers: 2}`,
		},
		{
			name:     "nested objects and lists",
			in:       map[string]any{"pypi": map[string]any{"package": "requests"}, "tags": []any{"a", 1, true, nil}},
			wantText: `{pypi: {package: "requests"}, tags: ["a", 1, true, null]}`,
		},
		{
			name:     "keys that need quotes get them",
			in:       map[string]any{"spark.executor.memory": "4g", "cost center": "x", "": "y", "a:b": "z"},
			wantText: `{"": "y", "a:b": "z", "cost center": "x", spark.executor.memory: "4g"}`,
		},
		{
			name:     "a credential inside a block is not shown",
			in:       map[string]any{"name": "chat", "external_model": map[string]any{"openai_config": map[string]any{"openai_api_key_plaintext": "sk-secret", "openai_api_base": "https://example.test"}}},
			wantText: `{external_model: {openai_config: {openai_api_base: "https://example.test", openai_api_key_plaintext: (value not shown)}}, name: "chat"}`,
		},
		{
			name:     "the plaintext of a model provider key is not shown",
			in:       map[string]any{"api_key": map[string]any{"plaintext": "sk-secret"}},
			wantText: `{api_key: {plaintext: (value not shown)}}`,
		},
		{
			name:     "a Docker registry password is not shown",
			in:       map[string]any{"basic_auth": map[string]any{"username": "me", "password": "p"}},
			wantText: `{basic_auth: {password: (value not shown), username: "me"}}`,
		},
		{
			name:     "a credential inside a list is not shown",
			in:       []any{map[string]any{"token_plaintext": "t"}},
			wantText: `[{token_plaintext: (value not shown)}]`,
		},
		{
			name:     "empty object and list are values",
			in:       map[string]any{"a": map[string]any{}, "b": []any{}},
			wantText: "{a: {}, b: []}",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := newValue(c.in)
			require.NoError(t, err)
			assert.Equal(t, !c.wantMissing, got.present)
			assert.Equal(t, c.wantText, got.text)
		})
	}
}

func TestNewValueError(t *testing.T) {
	_, err := newValue(make(chan int))
	assert.Error(t, err)
}

func TestTruncated(t *testing.T) {
	cases := []struct {
		name  string
		in    any
		limit int
		want  string
	}{
		{
			name:  "short string",
			in:    "abc",
			limit: 10,
			want:  `"abc"`,
		},
		{
			name:  "string at the limit",
			in:    "abc",
			limit: 5,
			want:  `"abc"`,
		},
		{
			name:  "long string keeps its closing quote",
			in:    "abcdefghij",
			limit: 8,
			want:  `"abcde…"`,
		},
		{
			name:  "characters outside ASCII count once",
			in:    "ééééééééé",
			limit: 8,
			want:  `"ééééé…"`,
		},
		{
			name:  "long object",
			in:    map[string]any{"package": "requests", "repo": "https://example.test/simple"},
			limit: 20,
			want:  `{package: "requests…`,
		},
		{
			name:  "the cut does not split an escaped newline",
			in:    "abcd\nefgh",
			limit: 8,
			want:  `"abcd…"`,
		},
		{
			name:  "the cut does not split an escaped backslash",
			in:    `abcd\efgh`,
			limit: 8,
			want:  `"abcd…"`,
		},
		{
			name:  "an escaped backslash before the cut is kept",
			in:    `abc\defgh`,
			limit: 8,
			want:  `"abc\\…"`,
		},
		{
			name:  "the cut does not split a unicode escape",
			in:    "ab\u2028cdefgh",
			limit: 8,
			want:  `"ab…"`,
		},
		{
			name:  "the cut does not split an escape inside an object",
			in:    map[string]any{"a": "bcd\nefgh"},
			limit: 10,
			want:  `{a: "bcd…`,
		},
		{
			name:  "long number",
			in:    int64(123456789012),
			limit: 6,
			want:  "12345…",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			v, err := newValue(c.in)
			require.NoError(t, err)
			got := v.truncated(c.limit)
			assert.Equal(t, c.want, got)
			assert.LessOrEqual(t, len([]rune(got)), max(c.limit, len([]rune(v.text))))
		})
	}
}

func TestEscape(t *testing.T) {
	assert.Equal(t, `a\nb`, escape("a\nb"))
	assert.Equal(t, `say \"hi\"`, escape(`say "hi"`))
	assert.Empty(t, escape(""))
	assert.Equal(t, strings.Repeat("x", 3), escape("xxx"))
}
