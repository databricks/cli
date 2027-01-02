package sdkgo

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/cli/libs/testdiff"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestNormalizeMessageMatchesClassic covers the types that the sdk-go requests in
// json_test.go don't have, and the conversions and warnings of each scalar type,
// against a golden that records what the classic --json path (jsonloader.LoadJSON and
// convert.Normalize on a struct with the same fields) returned when it was written. Don't
// regenerate it to accept a difference: -update writes what normalizeMessage returns.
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
	cases := normalizeCases

	sections := goldenSections(t, "normalize_message")
	var out strings.Builder
	ran := 0
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			source := &jsonSource{name: "(inline)", data: []byte(tc.input)}
			tree, err := parseJSON(source)
			require.NoError(t, err)

			// The classic path decodes an array at the top into a slice of messages.
			schema := "test/v1.Message"
			if tc.input[0] == '[' && tc.input != "[]" {
				m.Schemas["test/v1.List"] = &Schema{Fields: map[string]*Field{
					"list": {Go: "List", Type: JSONTypeArray, Items: JSONTypeObject, Ref: schema},
				}}
				schema = "test/v1.List"
				tree = jsonValue{kind: jsonMap, elems: []jsonField{{name: "list", value: tree}}}
			}

			got, ok, gotDiags := normalizeMessage(m, schema, source, &tree)
			if schema == "test/v1.List" {
				// Take the list out of its message, and the message's name out of the paths.
				got = got.(map[string]any)["list"]
				for i := range gotDiags {
					gotDiags[i].Paths[0] = gotDiags[i].Paths[0].SkipPrefix(1)
				}
			}
			var section strings.Builder
			writeNormalizeCase(&section, tc.name, tc.input, got, ok, gotDiags)
			out.WriteString(section.String())
			if !testdiff.OverwriteMode {
				want, found := sections[tc.name]
				require.True(t, found, "no case %q in the golden; run with -update", tc.name)
				testdiff.AssertEqualTexts(t, goldenPath("normalize_message"), "actual", want, testdiff.NormalizeNewlines(section.String()))
			}
			ran++
		})
	}
	checkGolden(t, "normalize_message", out.String(), ran == len(cases))
}

// normalizeCases are the inputs of the normalize_message golden.
var normalizeCases = []struct {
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
		name:  "dropped elements keep the index as written",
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

// TestJsonFlagMatchesNormalizeGolden runs the inputs of the normalize_message golden
// through the classic --json flag (flags.JsonFlag.Unmarshal), whose decoder is
// libs/structs/structvar since libs/dyn was removed, and compares its warnings with the
// ones the golden recorded from libs/dyn's normalization. The values and the errors of
// the flag's later step, which decodes the normalized value into the typed struct (e.g.
// a reference in an integer field), are not part of the golden.
func TestJsonFlagMatchesNormalizeGolden(t *testing.T) {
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
	sections := goldenSections(t, "normalize_message")
	for _, tc := range normalizeCases {
		t.Run(tc.name, func(t *testing.T) {
			var flag flags.JsonFlag
			require.NoError(t, flag.Set(tc.input))
			var diags diag.Diagnostics
			if tc.input[0] == '[' && tc.input != "[]" {
				var v []message
				diags = flag.Unmarshal(&v)
			} else {
				var v message
				diags = flag.Unmarshal(&v)
			}
			var got strings.Builder
			warnings := slices.DeleteFunc(diags, func(d diag.Diagnostic) bool { return d.Severity != diag.Warning })
			writeNormalizeCase(&got, tc.name, tc.input, nil, false, warnings)
			want, found := sections[tc.name]
			require.True(t, found, "no case %q in the golden", tc.name)
			assert.Equal(t, normalizeDiagnostics(want), normalizeDiagnostics(got.String()))
		})
	}
}

// normalizeDiagnostics returns the diagnostic lines of a golden section.
func normalizeDiagnostics(section string) string {
	var out []string
	for line := range strings.SplitSeq(testdiff.NormalizeNewlines(section), "\n") {
		if !strings.HasPrefix(line, "=== ") && !strings.HasPrefix(line, "input: ") && !strings.HasPrefix(line, "value: ") {
			out = append(out, line)
		}
	}
	return strings.Join(out, "\n")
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
			name:  "list element index as written",
			input: `{"children": [1, {"name": "a"}, {"odd": null}]}`,
			want:  `unsupported climod type "odd" at children[2].odd`,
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

// TestParseJSONMatchesClassic checks the errors of malformed input against the ones of the
// classic --json flag (flags.JsonFlag.Validate).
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
			var flag flags.JsonFlag
			source := "(inline)"
			if input == "" {
				// The flag rejects an empty inline value; an empty file has the same contents.
				source = filepath.Join(t.TempDir(), "empty.json")
				require.NoError(t, os.WriteFile(source, nil, 0o644))
				require.NoError(t, flag.Set("@"+source))
			} else {
				require.NoError(t, flag.Set(input))
			}
			want := flag.Validate()
			require.Error(t, want)
			_, err := parseJSON(&jsonSource{name: source, data: []byte(input)})
			assert.EqualError(t, err, want.Error())
		})
	}
}

// writeNormalizeCase writes the result of one case: the value, with the Go type of each
// scalar, and every field of each diagnostic.
func writeNormalizeCase(out *strings.Builder, name, input string, value any, ok bool, diags diag.Diagnostics) {
	fmt.Fprintf(out, "=== %s\ninput: %q\n", name, input)
	if ok {
		fmt.Fprintf(out, "value: %s\n", renderValue(value))
	} else {
		out.WriteString("value: (none)\n")
	}
	for _, d := range diags {
		fmt.Fprintf(out, "%s: %q\n", severityName[d.Severity], d.Summary)
		if d.Detail != "" {
			fmt.Fprintf(out, "  detail: %q\n", d.Detail)
		}
		for _, p := range d.Paths {
			fmt.Fprintf(out, "  path: %q\n", p.String())
		}
		for _, l := range d.Locations {
			fmt.Fprintf(out, "  location: %s:%d:%d\n", l.File, l.Line, l.Column)
		}
		if d.ID != "" {
			fmt.Fprintf(out, "  id: %s\n", d.ID)
		}
	}
}

var severityName = map[diag.Severity]string{diag.Error: "error", diag.Warning: "warning", diag.Recommendation: "recommendation"}

// renderValue writes v with sorted map keys and the Go type of every value, so that
// int64(1) and float64(1) differ.
func renderValue(v any) string {
	var parts []string
	switch v := v.(type) {
	case nil:
		return "nil"
	case map[string]any:
		if v == nil {
			return fmt.Sprintf("%#v", v)
		}
		for _, k := range slices.Sorted(maps.Keys(v)) {
			parts = append(parts, fmt.Sprintf("%q: %s", k, renderValue(v[k])))
		}
	case []any:
		if v == nil {
			return fmt.Sprintf("%#v", v)
		}
		for _, e := range v {
			parts = append(parts, renderValue(e))
		}
	default:
		return fmt.Sprintf("%T(%#v)", v, v)
	}
	return fmt.Sprintf("%T{%s}", v, strings.Join(parts, ", "))
}

func goldenPath(name string) string {
	return filepath.Join("testdata", name+".golden")
}

// goldenSections returns the cases of testdata/<name>.golden by name: each runs from its
// "=== <name>" line to the next one, so a subtest run on its own is checked too.
// Newlines are normalized: git autocrlf checks goldens out with CRLF on Windows.
func goldenSections(t *testing.T, name string) map[string]string {
	t.Helper()
	if testdiff.OverwriteMode {
		return nil
	}
	data, err := os.ReadFile(goldenPath(name))
	require.NoError(t, err, "run with -update to create the golden")
	sections := map[string]string{}
	var current string
	for _, line := range strings.SplitAfter(testdiff.NormalizeNewlines(string(data)), "\n") {
		if header, ok := strings.CutPrefix(line, "=== "); ok {
			current = strings.TrimSuffix(header, "\n")
		}
		if current != "" {
			sections[current] += line
		}
	}
	return sections
}

// checkGolden compares got with testdata/<name>.golden. With -update the file is
// rewritten instead. Both sides are compared with newlines normalized: git autocrlf
// checks goldens out with CRLF on Windows. The golden holds every case, so the whole file
// is compared or written only when complete is set: all cases ran (no -run filter) and
// passed; each case is compared with its own section as it runs.
func checkGolden(t *testing.T, name, got string, complete bool) {
	t.Helper()
	if !complete {
		return
	}
	path := goldenPath(name)
	if testdiff.OverwriteMode {
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
		require.NoError(t, os.WriteFile(path, []byte(got), 0o644))
		return
	}
	want, err := os.ReadFile(path)
	require.NoError(t, err, "run with -update to create the golden")
	testdiff.AssertEqualTexts(t, path, "actual", testdiff.NormalizeNewlines(string(want)), testdiff.NormalizeNewlines(got))
}
