package sdkgo

import (
	"testing"

	"github.com/databricks/cli/libs/dyn/convert"
	"github.com/databricks/cli/libs/dyn/jsonloader"
	"github.com/databricks/cli/libs/flags"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestNormalizeMessageMatchesClassic covers the types that the sdk-go requests in
// json_test.go don't have, and the conversions and warnings of each scalar type,
// against the classic --json path: jsonloader.LoadJSON and convert.Normalize on a
// struct with the same fields.
func TestNormalizeMessageMatchesClassic(t *testing.T) {
	m := &Mapping{Schemas: map[string]*Schema{
		"test/v1.Message": {Fields: map[string]*Field{
			"params":     {Go: "Params", Type: JSONTypeObject},
			"rows":       {Go: "Rows", Type: JSONTypeArray, Items: JSONTypeObject},
			"value_from": {Go: "ValueFrom", Type: JSONTypeString},
			"count":      {Go: "Count", Type: JSONTypeInteger},
			"ratio":      {Go: "Ratio", Type: JSONTypeNumber},
			"enabled":    {Go: "Enabled", Type: JSONTypeBoolean},
			"anything":   {Go: "Anything", Type: JSONTypeAny},
			"labels":     {Go: "Labels", Type: JSONTypeMap, Items: JSONTypeString},
			"counts":     {Go: "Counts", Type: JSONTypeArray, Items: JSONTypeInteger},
			"child":      {Go: "Child", Type: JSONTypeObject, Ref: "test/v1.Child"},
			"children":   {Go: "Children", Type: JSONTypeArray, Items: JSONTypeObject, Ref: "test/v1.Child"},
		}},
		"test/v1.Child": {Fields: map[string]*Field{
			"name": {Go: "Name", Type: JSONTypeString},
		}},
	}}
	type child struct {
		Name string `json:"name,omitempty"`
	}
	type message struct {
		Params    map[string]any    `json:"params,omitempty"`
		Rows      []map[string]any  `json:"rows,omitempty"`
		ValueFrom string            `json:"value_from,omitempty"`
		Count     int64             `json:"count,omitempty"`
		Ratio     float64           `json:"ratio,omitempty"`
		Enabled   bool              `json:"enabled,omitempty"`
		Anything  any               `json:"anything,omitempty"`
		Labels    map[string]string `json:"labels,omitempty"`
		Counts    []int64           `json:"counts,omitempty"`
		Child     *child            `json:"child,omitempty"`
		Children  []child           `json:"children,omitempty"`
	}

	cases := []struct {
		name  string
		input string
	}{
		{
			name:  "struct values pass through",
			input: `{"params": {"n": "60", "o": {"v": true}, "l": [1]}, "rows": [{"a": 1}]}`,
		},
		{
			name:  "struct that is not an object",
			input: `{"params": "x", "rows": [1]}`,
		},
		{
			name:  "valueFrom hint",
			input: `{"valueFrom": "x"}`,
		},
		{
			name:  "string from each kind",
			input: `{"labels": {"s": "x", "t": true, "f": false, "i": -7, "big": 9223372036854775808, "x": 1.5, "e": 1e30, "small": 1e-7, "null": null, "map": {}, "list": []}}`,
		},
		{
			name:  "integer from each kind",
			input: `{"counts": [1, 2.0, 1e3, 1.5, 1e30, "3", "+4", " 5", "0x10", "1.0", "", true, null, {}, [], "${var.n}", "${var.n} "]}`,
		},
		{
			name:  "number from each kind",
			input: `{"ratio": 1, "child": {"name": 1.25}, "rows": [{"ratio": 9007199254740993}]}`,
		},
		{
			name:  "fractional number",
			input: `{"ratio": 1.5, "count": 0.5, "labels": {"half": 0.5}}`,
		},
		{
			name:  "number that an integer cannot give exactly",
			input: `{"ratio": 9007199254740993}`,
		},
		{
			name:  "number from strings",
			input: `{"ratio": "1e3", "count": "1e3"}`,
		},
		{
			name:  "number from a string that is not one",
			input: `{"ratio": "fast"}`,
		},
		{
			name:  "number from a reference, a bool, a null and containers",
			input: `[{"ratio": "${var.r}"}, {"ratio": true}, {"ratio": null}, {"ratio": {}}, {"ratio": []}]`,
		},
		{
			name:  "boolean words",
			input: `[{"enabled": "true"}, {"enabled": "Y"}, {"enabled": "on"}, {"enabled": "FALSE"}, {"enabled": "n"}, {"enabled": "Off"}, {"enabled": "tRue"}, {"enabled": "1"}, {"enabled": 1}, {"enabled": null}, {"enabled": "${var.b}"}, {"enabled": [true]}]`,
		},
		{
			name:  "any value",
			input: `{"anything": {"a": [1, 2.5, "x", null, true, 9007199254740993, {"b": {}}]}, "params": {"null": null, "": 1}}`,
		},
		{
			name:  "any null",
			input: `{"anything": null}`,
		},
		{
			name:  "nulls for containers",
			input: `{"params": null, "rows": null, "labels": null, "counts": null, "child": null, "children": [null, {"name": null}]}`,
		},
		{
			name:  "references for containers",
			input: `{"params": "${var.p}", "rows": "${var.r}", "labels": "${var.l}", "child": "${var.c}", "children": ["${var.c}", "$${var.c}"]}`,
		},
		{
			name:  "wrong shapes",
			input: `{"params": [1], "rows": {"a": 1}, "labels": 1, "counts": "x", "child": [], "children": {"name": "x"}, "value_from": {"a": 1}}`,
		},
		{
			name:  "dropped elements don't count in a path",
			input: `{"children": [1, {"nme": "a"}, null, "x", {"nme": "b"}], "counts": ["x", "y", null]}`,
		},
		{
			name:  "repeated field takes the last value at the first position",
			input: `{"count": "x", "nme": 1, "count": 2, "nme": [], "child": {"name": null, "name": "n"}, "labels": {"a": null, "a": "b"}}`,
		},
		{
			name:  "repeated field in a large object",
			input: `{"a": 1, "b": 2, "c": 3, "d": 4, "e": 5, "f": 6, "g": 7, "h": 8, "i": 9, "j": 10, "k": 11, "l": 12, "m": 13, "n": 14, "o": 15, "p": 16, "q": 17, "count": null, "r": 18, "b": 19, "count": 20, "s": 21, "a": 22}`,
		},
		{
			name:  "empty and escaped names",
			input: `{"": 1, "labels": {"": "x", "a.b": null, "c[0]": null}, "children": [{"": 2}], "value_from": 1, "n\"x": 1, "ключ": 1}`,
		},
		{
			name:  "positions over several lines",
			input: "{\r\n  \"nme\": 1,\r\n\t\"count\": null,\n\n  \"children\": [\n    {\"nme\": \"é\", \"name\": null}\n  ]\n}\n",
		},
		{
			// The index is above int64, which doesn't stop it from being a reference.
			name:  "references with an index that doesn't fit an int",
			input: `{"count": "${var.n[99999999999999999999]}", "enabled": "${var.b[9223372036854775808]}", "child": "${var.c[99999999999999999999].d}"}`,
		},
		{
			name:  "top-level reference with an index that doesn't fit an int",
			input: `"${var.x[99999999999999999999]}"`,
		},
		{
			name:  "top-level null",
			input: `null`,
		},
		{
			name:  "top-level reference",
			input: `"${var.x}"`,
		},
		{
			name:  "top-level string",
			input: `"x"`,
		},
		{
			name:  "top-level number",
			input: `1.5`,
		},
		{
			name:  "top-level array",
			input: `[]`,
		},
		{
			name:  "top-level bool",
			input: `true`,
		},
		{
			name:  "empty object",
			input: `{}`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			src, err := jsonloader.LoadJSON([]byte(tc.input), "(inline)")
			require.NoError(t, err)
			source := &jsonSource{name: "(inline)", data: []byte(tc.input)}
			tree, err := parseJSON(source)
			require.NoError(t, err)

			// The classic path decodes an array at the top into a slice of messages.
			var want any = message{}
			schema := "test/v1.Message"
			if tc.input[0] == '[' && tc.input != "[]" {
				want = []message{}
				m.Schemas["test/v1.List"] = &Schema{Fields: map[string]*Field{
					"list": {Go: "List", Type: JSONTypeArray, Items: JSONTypeObject, Ref: schema},
				}}
				schema = "test/v1.List"
				tree = jsonValue{kind: jsonMap, elems: []jsonField{{name: "list", value: tree}}}
			}

			wantValue, wantDiags := convert.Normalize(want, src)
			got, ok, gotDiags := normalizeMessage(m, schema, source, &tree)
			if schema == "test/v1.List" {
				// Take the list out of its message, and the message's name out of the paths.
				got = got.(map[string]any)["list"]
				for i := range gotDiags {
					gotDiags[i].Paths[0] = gotDiags[i].Paths[0].SkipPrefix(1)
				}
			}
			assert.Equal(t, wantDiags, gotDiags)
			assert.Equal(t, wantValue.IsValid(), ok)
			if ok {
				assert.Equal(t, wantValue.AsAny(), got)
			}
		})
	}
}

// A type that the mapping has and the walk doesn't know is an error that names the
// path of the value.
func TestNormalizeMessageUnsupportedType(t *testing.T) {
	m := &Mapping{Schemas: map[string]*Schema{
		"test/v1.Message": {Fields: map[string]*Field{
			"odd":      {Go: "Odd", Type: "odd"},
			"children": {Go: "Children", Type: JSONTypeArray, Items: JSONTypeObject, Ref: "test/v1.Child"},
			"matrix":   {Go: "Matrix", Type: JSONTypeArray, Items: JSONTypeArray},
			"labels":   {Go: "Labels", Type: JSONTypeMap, Items: "odd"},
		}},
		"test/v1.Child": {Fields: map[string]*Field{
			"name": {Go: "Name", Type: JSONTypeString},
			"odd":  {Go: "Odd", Type: "odd"},
		}},
	}}

	cases := []struct {
		name  string
		input string
		want  string
	}{
		{
			name:  "top-level field",
			input: `{"odd": 1}`,
			want:  `unsupported climod type "odd" at odd`,
		},
		{
			name:  "field of a list element",
			input: `{"children": [{"name": "a"}, {"odd": 1}]}`,
			want:  `unsupported climod type "odd" at children[1].odd`,
		},
		{
			name:  "list element counts only the kept ones",
			input: `{"children": [1, {"name": "a"}, {"odd": null}]}`,
			want:  `unsupported climod type "odd" at children[1].odd`,
		},
		{
			name:  "list of lists",
			input: `{"matrix": [[1]]}`,
			want:  `unsupported climod type "array" at matrix[0]`,
		},
		{
			name:  "map value",
			input: `{"labels": {"a.b": 1}}`,
			want:  `unsupported climod type "odd" at labels.a.b`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			source := &jsonSource{name: "(inline)", data: []byte(tc.input)}
			tree, err := parseJSON(source)
			require.NoError(t, err)
			_, _, diags := normalizeMessage(m, "test/v1.Message", source, &tree)
			assert.EqualError(t, diags.Error(), tc.want)
		})
	}
}

// TestParseJSONMatchesClassic checks the errors of malformed input against the classic
// --json path, jsonloader.LoadJSON.
func TestParseJSONMatchesClassic(t *testing.T) {
	inputs := []string{
		``, ` `, "\n", `{`, `[`, `{"a"`, `{"a":`, `{"a": 1`, `{"a": 1,`, `[1`, `[1,`, `nul`, `-`, `"abc`,
		`{"a": 1}}`, `{"a": 1}]`, `[1]]`, `[1]}`, `{"a": 1} x`, `{"a": 1} {"b": 2}`, `{"a": 1} // c`, `1 2`, `null 1`,
		"{\"a\": 1}\n\n  x", "{\"a\": 1}\n\n  }",
		"{\"a\": 1}\nx", "{\"a\": 1}\n{\"b\": 2}", "{\"a\": 1}\r\n]",
		`{"a": [1}`, `{"a": 1]`, `[{"a": 1]`, `[1}`, "{\n  \"a\": {\"b\": [1, 2}\n}",
		`{"a": 1,}`, `[1,]`, `{a: 1}`, `{"a": 'x'}`, `{1: 2}`, `{"a" 1}`, `{"a": 1 "b": 2}`, `[1 2]`, `{"a": tru}`, `}`, `]`, `{"a": 01}`,
		"{\"a\": \"x\ny\"}", `{"a": "\x"}`, "\xff",
		"{\n  \"a\": 1,\n  \"b\": 1e999\n}", `1e999`, `-1e999`,
		"{\r\n  \"a\": [1, 2,\r\n  \"b\"\r\n  }\r\n}",
	}
	for _, input := range inputs {
		t.Run(input, func(t *testing.T) {
			_, wantErr := jsonloader.LoadJSON([]byte(input), "(inline)")
			require.Error(t, wantErr)
			_, err := parseJSON(&jsonSource{name: "(inline)", data: []byte(input)})
			assert.EqualError(t, err, wantErr.Error())
		})
	}
}

// A bytes field with a decoder takes the text that its server takes, as its flag or
// argument does, and holds the canonical base64 that sdk-go decodes to the same bytes.
func TestNormalizeMessageDecodesBase64(t *testing.T) {
	m := &Mapping{Schemas: map[string]*Schema{
		"test/v1.Message": {Fields: map[string]*Field{
			"script": {Go: "Script", Type: JSONTypeBytes, Base64: flags.DecodeJacksonBase64},
			"data":   {Go: "Data", Type: JSONTypeBytes},
		}},
	}}
	cases := []struct {
		name    string
		input   string
		want    map[string]any
		wantErr string
	}{
		{
			name:  "canonical base64",
			input: `{"script": "ZWNobyBoaQ=="}`,
			want:  map[string]any{"script": "ZWNobyBoaQ=="},
		},
		{
			name:  "a line break between groups",
			input: `{"script": "ZWNo\nbyBoaQ=="}`,
			want:  map[string]any{"script": "ZWNobyBoaQ=="},
		},
		{
			name:  "nonzero padding bits",
			input: `{"script": "ZWNobyBoaR=="}`,
			want:  map[string]any{"script": "ZWNobyBoaQ=="},
		},
		{
			name:  "a field without a decoder",
			input: `{"data": "ZWNobyBoaR=="}`,
			want:  map[string]any{"data": "ZWNobyBoaR=="},
		},
		{
			name:    "text that the decoder refuses",
			input:   `{"script": "echo hi"}`,
			want:    map[string]any{},
			wantErr: "invalid script: must be standard base64 with padding",
		},
		{
			// The field stays empty, which sdk-go sends as "", as the classic command does,
			// since only a required one must not be empty, which the command checks after
			// --json.
			name:  "empty",
			input: `{"script": ""}`,
			want:  map[string]any{"script": ""},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			source := &jsonSource{name: "(inline)", data: []byte(tc.input)}
			tree, err := parseJSON(source)
			require.NoError(t, err)
			got, ok, diags := normalizeMessage(m, "test/v1.Message", source, &tree)
			require.True(t, ok)
			if tc.wantErr == "" {
				assert.NoError(t, diags.Error())
			} else {
				assert.EqualError(t, diags.Error(), tc.wantErr)
			}
			assert.Equal(t, tc.want, got)
		})
	}
}
