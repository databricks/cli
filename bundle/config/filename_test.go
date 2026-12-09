package config

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestConfigFileNames_FindInPath(t *testing.T) {
	testCases := []struct {
		name     string
		names    ConfigFileNames
		files    []string
		expected string
		err      string
	}{
		{
			name:     "file found",
			files:    []string{"databricks.yml"},
			expected: "BASE/databricks.yml",
			err:      "",
		},
		{
			name:     "file found",
			files:    []string{"bundle.yml"},
			expected: "BASE/bundle.yml",
			err:      "",
		},
		{
			name:     "JSON file found",
			files:    []string{"databricks.json"},
			expected: "BASE/databricks.json",
		},
		{
			name:     "multiple files found",
			files:    []string{"databricks.yaml", "bundle.yml"},
			expected: "",
			err:      "multiple bundle root configuration files found",
		},
		{
			name:     "YAML wins over JSON",
			files:    []string{"databricks.json", "databricks.yml"},
			expected: "BASE/databricks.yml",
		},
		{
			name:     "legacy YAML wins over JSON",
			files:    []string{"databricks.json", "bundle.yaml"},
			expected: "BASE/bundle.yaml",
		},
		{
			name:  "multiple YAML files with JSON remain ambiguous",
			files: []string{"databricks.json", "databricks.yml", "bundle.yaml"},
			err:   "multiple bundle root configuration files found",
		},
		{
			name:  "custom names remain ambiguous",
			names: ConfigFileNames{"a.yml", "b.yml"},
			files: []string{"a.yml", "b.yml"},
			err:   "multiple bundle root configuration files found",
		},
		{
			name:     "JSON first still yields to YAML",
			names:    ConfigFileNames{"databricks.json", "databricks.yml"},
			files:    []string{"databricks.json", "databricks.yml"},
			expected: "BASE/databricks.yml",
		},
		{
			name:  "only conventional JSON is fallback",
			names: ConfigFileNames{"custom.json", "a.yml"},
			files: []string{"custom.json", "a.yml"},
			err:   "multiple bundle root configuration files found",
		},
		{
			name:     "file not found",
			files:    []string{},
			expected: "",
			err:      ErrConfigFileNotFound.Error(),
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			projectDir := t.TempDir()
			for _, file := range tc.files {
				require.NoError(t, os.WriteFile(filepath.Join(projectDir, file), []byte(`{"bundle":{"name":"test"}}`), 0o600))
			}

			names := tc.names
			if names == nil {
				names = FileNames
			}
			result, err := names.FindInPath(projectDir)

			expected := strings.Replace(tc.expected, "BASE/", projectDir+string(os.PathSeparator), 1)
			assert.Equal(t, expected, result)

			if tc.err != "" {
				assert.ErrorContains(t, err, tc.err)
			} else {
				assert.NoError(t, err)
			}
		})
	}
}

func TestIsBundleRootFileJSON(t *testing.T) {
	for _, tc := range []struct {
		name  string
		input string
		want  bool
	}{
		{
			name:  "bundle object",
			input: `{"bundle":{"name":"test"}}`,
			want:  true,
		},
		{
			name:  "invalid bundle value still gets schema diagnostics",
			input: `{"bundle":[]}`,
			want:  true,
		},
		{
			name:  "null bundle still gets schema diagnostics",
			input: `{"bundle":null}`,
			want:  true,
		},
		{
			name:  "job specification",
			input: `{"name":"job","tasks":[]}`,
		},
		{
			name:  "include fragment",
			input: `{"resources":{"jobs":{}}}`,
		},
		{
			name:  "array",
			input: `[{"bundle":{"name":"test"}}]`,
		},
		{
			name:  "malformed bundle value",
			input: `{"bundle":`,
			want:  true,
		},
		{
			name:  "malformed bundle after another key",
			input: `{"resources":{"jobs":{}},"bundle":{"name":"test"}`,
			want:  true,
		},
		{
			name:  "malformed job specification",
			input: `{"name":"job","tasks":[}`,
		},
		{
			name:  "malformed array with nested bundle key",
			input: `[{"bundle":{"name":"test"}}`,
		},
		{
			name:  "malformed fragment with nested bundle key",
			input: `{"variables":{"bundle":"value"}`,
		},
		{
			name: "empty file",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), jsonRootFileName)
			require.NoError(t, os.WriteFile(path, []byte(tc.input), 0o600))
			root, err := IsBundleRootFile(path)
			require.NoError(t, err)
			assert.Equal(t, tc.want, root)
		})
	}
}

func TestIsBundleRootFileUnreadableJSON(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, jsonRootFileName)
	require.NoError(t, os.WriteFile(path, []byte(`{"bundle":{"name":"test"}}`), 0o000))
	if _, err := os.ReadFile(path); !errors.Is(err, fs.ErrPermission) {
		t.Skip("file read permissions are not enforced")
	}
	root, err := IsBundleRootFile(path)
	assert.False(t, root)
	assert.ErrorIs(t, err, fs.ErrPermission)
	selected, err := FileNames.FindInPath(dir)
	require.NoError(t, err)
	assert.Equal(t, path, selected)
}
