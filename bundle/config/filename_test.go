package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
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
				f1, _ := os.Create(filepath.Join(projectDir, file))
				f1.Close()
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
