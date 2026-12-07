package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
)

type ConfigFileNames []string

const jsonRootFileName = "databricks.json"

// YAMLFileNames are the legacy roots excluded from root-level include globs.
var YAMLFileNames = ConfigFileNames{
	"databricks.yml",
	"databricks.yaml",
	"bundle.yml",
	"bundle.yaml",
}

// FileNames preserves filename-first discovery priority, with JSON as a fallback.
var FileNames = append(slices.Clone(YAMLFileNames), jsonRootFileName)

// ErrConfigFileNotFound indicates that a directory contains no conventional root configuration.
var ErrConfigFileNotFound = errors.New("bundle configuration file not found")

// IsConfigFile reports whether path has a supported bundle configuration extension.
func IsConfigFile(path string) bool {
	switch filepath.Ext(path) {
	case ".yml", ".yaml", ".json":
		return true
	}
	return false
}

func (c ConfigFileNames) FindInPath(path string) (string, error) {
	result := ""
	jsonResult := ""

	for _, file := range c {
		filePath := filepath.Join(path, file)
		_, err := os.Stat(filePath)
		if err == nil {
			// A sibling databricks.json can be an existing YAML bundle's fragment.
			if file == jsonRootFileName {
				jsonResult = filePath
				continue
			}
			if result != "" {
				return "", fmt.Errorf("multiple bundle root configuration files found in %s", filepath.ToSlash(path))
			}
			result = filePath
		}
	}

	if result == "" {
		result = jsonResult
	}
	if result == "" {
		return "", ErrConfigFileNotFound
	}

	return result, nil
}
