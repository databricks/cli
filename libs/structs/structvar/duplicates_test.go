package structvar_test

import (
	"strings"
	"testing"

	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/cli/libs/structs/structvar"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v4"
)

// duplicateKeyWarnings parses input and returns its duplicate key warnings.
func duplicateKeyWarnings(t *testing.T, input string) diag.Diagnostics {
	t.Helper()
	node, err := structvar.ParseYAML(strings.NewReader(input))
	require.NoError(t, err)
	return structvar.DuplicateKeyWarnings("file.yml", node)
}

// TestDuplicateKeyReference shows why duplicates are found on the parsed nodes:
// decoding YAML into Go values rejects them.
func TestDuplicateKeyReference(t *testing.T) {
	var ref any
	err := yaml.Unmarshal([]byte("a: 1\na: 2\n"), &ref)
	assert.ErrorContains(t, err, `mapping key "a" already defined at line 1`)
}

func TestDuplicateKeyWarnings(t *testing.T) {
	input := "a: 1\nb: 2\n\"a\": 3\n"
	diags := duplicateKeyWarnings(t, input)
	require.Len(t, diags, 1)
	assert.Equal(t, diag.Warning, diags[0].Severity)
	assert.Equal(t, diag.YAMLDuplicateKey, diags[0].ID)
	assert.Equal(t, `duplicate key "a" (first defined at line 1, column 1); the last value is used`, diags[0].Summary)
	assert.Equal(t, []diag.Location{{File: "file.yml", Line: 3, Column: 1}}, diags[0].Locations)

	// The last value is used, with its location. A typed map has no key order, so the
	// position of the key is not checked.
	var v any
	sv, _, err := structvar.DecodeYAML("file.yml", strings.NewReader(input), &v)
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"a": 3, "b": 2}, v)
	assert.Equal(t, []diag.Location{{File: "file.yml", Line: 3, Column: 6}}, sv.Locations.Exact(structpath.MustParsePath("a")))
}

func TestDuplicateKeyQuotedInFlowMapping(t *testing.T) {
	diags := duplicateKeyWarnings(t, `{a: 1, "a": 2}`)
	require.Len(t, diags, 1)
	assert.Contains(t, diags[0].Summary, `duplicate key "a" (first defined at line 1, column 2)`)
}

func TestDuplicateKeyIgnoresIntKeys(t *testing.T) {
	// 1 and "1" are different keys to YAML; the int key is rejected when the file loads.
	node, err := structvar.ParseYAML(strings.NewReader("1: a\n\"1\": b\n"))
	require.NoError(t, err)
	assert.ErrorContains(t, structvar.ValidateYAMLNode("file.yml", node), "invalid key tag: !!int")
	assert.Empty(t, structvar.DuplicateKeyWarnings("file.yml", node))
}

func TestDuplicateKeyWarningsKeptOnError(t *testing.T) {
	input := "tags: {7: x}\ntags: {a: b}\n"
	node, err := structvar.ParseYAML(strings.NewReader(input))
	require.NoError(t, err)
	assert.ErrorContains(t, structvar.ValidateYAMLNode("file.yml", node), "invalid key tag: !!int")
	diags := structvar.DuplicateKeyWarnings("file.yml", node)
	require.Len(t, diags, 1)
	assert.Contains(t, diags[0].Summary, `duplicate key "tags"`)
}

func TestDuplicateKeyMergeOverrideIsNotDuplicate(t *testing.T) {
	input := "base: &base\n  a: 1\nderived:\n  <<: *base\n  a: 2\n"
	assert.Empty(t, duplicateKeyWarnings(t, input))

	var v struct {
		Derived struct {
			A int `json:"a"`
		} `json:"derived"`
	}
	_, _, err := structvar.DecodeYAML("file.yml", strings.NewReader(input), &v)
	require.NoError(t, err)
	assert.Equal(t, 2, v.Derived.A)
}

func TestDuplicateKeyThroughAliasReportedOnce(t *testing.T) {
	diags := duplicateKeyWarnings(t, "base: &base\n  a: 1\n  a: 2\nx: *base\ny: *base\n")
	require.Len(t, diags, 1)
	assert.Equal(t, []diag.Location{{File: "file.yml", Line: 3, Column: 3}}, diags[0].Locations)
}

func TestDuplicateKeyPaths(t *testing.T) {
	// A duplicate inside a mapping that a merge key brings in, alone or in a list,
	// has the path of the mapping it is merged into.
	diags := duplicateKeyWarnings(t, "jobs:\n  - a: 1\n    a: 2\nm:\n  <<: {b: 1, b: 2}\nn:\n  <<: [{c: 1, c: 2}]\n")
	var paths []string
	for _, d := range diags {
		require.Len(t, d.Paths, 1)
		paths = append(paths, d.Paths[0].String())
	}
	assert.Equal(t, []string{"jobs[0].a", "m.b", "n.c"}, paths)
}

func TestDuplicateKeyEmptyKeyHasNoPath(t *testing.T) {
	// A duplicate empty key, and a duplicate under an empty key, have no path.
	diags := duplicateKeyWarnings(t, "tags:\n  \"\": a\n  \"\": b\nx:\n  \"\":\n    c: 1\n    c: 2\n")
	require.Len(t, diags, 2)
	assert.Empty(t, diags[0].Paths)
	assert.Empty(t, diags[1].Paths)
	assert.Equal(t, diag.Location{File: "file.yml", Line: 7, Column: 5}, diags[1].Locations[0])
}
