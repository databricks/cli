package yamlloader_test

import (
	"bytes"
	"os"
	"testing"

	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/dyn/yamlloader"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v4"
)

func TestYAMLErrorMapMerge(t *testing.T) {
	for _, file := range []string{
		"testdata/error_01.yml",
		"testdata/error_02.yml",
		"testdata/error_03.yml",
	} {
		input, err := os.ReadFile(file)
		require.NoError(t, err)

		t.Run(file, func(t *testing.T) {
			t.Run("reference", func(t *testing.T) {
				var ref any
				err = yaml.Unmarshal(input, &ref)
				assert.ErrorContains(t, err, "map merge requires map or sequence of maps as the value")
			})

			t.Run("self", func(t *testing.T) {
				_, err := yamlloader.LoadYAML(file, bytes.NewBuffer(input))
				assert.ErrorContains(t, err, "map merge requires map or sequence of maps as the value")
			})
		})
	}
}

func TestYAMLDuplicateKeyReference(t *testing.T) {
	var ref any
	err := yaml.Unmarshal([]byte("a: 1\na: 2\n"), &ref)
	assert.ErrorContains(t, err, `mapping key "a" already defined at line 1`)
}

func TestYAMLDuplicateKeyLoadYAMLError(t *testing.T) {
	_, err := yamlloader.LoadYAML("file.yml", bytes.NewBufferString("x:\n  a: 1\n  a: 2\n"))
	var le *yamlloader.LocationError
	require.ErrorAs(t, err, &le)
	assert.Equal(t, diag.Location{File: "file.yml", Line: 3, Column: 3}, le.Loc)
	assert.Contains(t, le.Summary, `duplicate key "a" (first defined at line 2, column 3)`)
}

func TestYAMLDuplicateKeyQuotedInFlowMapping(t *testing.T) {
	_, diags, err := yamlloader.LoadYAMLWithDiagnostics("file.yml", bytes.NewBufferString(`{a: 1, "a": 2}`))
	require.NoError(t, err)
	require.Len(t, diags, 1)
	assert.Contains(t, diags[0].Summary, `duplicate key "a" (first defined at line 1, column 2)`)
}

func TestYAMLDuplicateKeyIgnoresIntKeys(t *testing.T) {
	_, diags, err := yamlloader.LoadYAMLWithDiagnostics("file.yml", bytes.NewBufferString("1: a\n\"1\": b\n"))
	assert.ErrorContains(t, err, "invalid key tag: !!int")
	assert.Empty(t, diags)
}

func TestYAMLDuplicateKeyMergeOverrideIsNotDuplicate(t *testing.T) {
	v, diags, err := yamlloader.LoadYAMLWithDiagnostics("file.yml", bytes.NewBufferString("base: &base\n  a: 1\nderived:\n  <<: *base\n  a: 2\n"))
	require.NoError(t, err)
	assert.Empty(t, diags)
	assert.Equal(t, 2, v.Get("derived").Get("a").AsAny())
}

func TestYAMLDuplicateKeyThroughAliasReportedOnce(t *testing.T) {
	_, diags, err := yamlloader.LoadYAMLWithDiagnostics("file.yml", bytes.NewBufferString("base: &base\n  a: 1\n  a: 2\nx: *base\ny: *base\n"))
	require.NoError(t, err)
	require.Len(t, diags, 1)
	assert.Equal(t, []diag.Location{{File: "file.yml", Line: 3, Column: 3}}, diags[0].Locations)
}

func TestYAMLDuplicateKeyWarnings(t *testing.T) {
	v, diags, err := yamlloader.LoadYAMLWithDiagnostics("file.yml", bytes.NewBufferString("a: 1\nb: 2\n\"a\": 3\n"))
	require.NoError(t, err)
	require.Len(t, diags, 1)
	assert.Equal(t, diag.Warning, diags[0].Severity)
	assert.Equal(t, `duplicate key "a" (first defined at line 1, column 1); the last value is used`, diags[0].Summary)
	assert.Equal(t, []diag.Location{{File: "file.yml", Line: 3, Column: 1}}, diags[0].Locations)

	// The last value is used, at the position of the first key, as before.
	assert.Equal(t, map[string]any{"a": 3, "b": 2}, v.AsAny())
	m, _ := v.AsMap()
	assert.Equal(t, "a", m.Keys()[0].AsAny())
}

func TestYAMLDuplicateKeyWarningsKeptOnError(t *testing.T) {
	_, diags, err := yamlloader.LoadYAMLWithDiagnostics("file.yml", bytes.NewBufferString("tags: {7: x}\ntags: {a: b}\n"))
	assert.ErrorContains(t, err, "invalid key tag: !!int")
	require.Len(t, diags, 1)
	assert.Contains(t, diags[0].Summary, `duplicate key "tags"`)
}

func TestYAMLDuplicateKeyPaths(t *testing.T) {
	input := "jobs:\n  - a: 1\n    a: 2\nm:\n  <<: {b: 1, b: 2}\nn:\n  <<: [{c: 1, c: 2}]\n"
	_, diags, err := yamlloader.LoadYAMLWithDiagnostics("file.yml", bytes.NewBufferString(input))
	require.NoError(t, err)
	var paths []string
	for _, d := range diags {
		require.Len(t, d.Paths, 1)
		paths = append(paths, d.Paths[0].String())
	}
	assert.Equal(t, []string{"jobs[0].a", "m.b", "n.c"}, paths)
}

func TestYAMLDuplicateKeyEmptyKeyHasNoPath(t *testing.T) {
	// dyn.Key("") would read as an index, so no path is set under an empty key.
	input := "tags:\n  \"\": a\n  \"\": b\nx:\n  \"\":\n    c: 1\n    c: 2\n"
	_, diags, err := yamlloader.LoadYAMLWithDiagnostics("file.yml", bytes.NewBufferString(input))
	require.NoError(t, err)
	require.Len(t, diags, 2)
	assert.Empty(t, diags[0].Paths)
	assert.Empty(t, diags[1].Paths)
	assert.Equal(t, diag.Location{File: "file.yml", Line: 7, Column: 5}, diags[1].Locations[0])
}
