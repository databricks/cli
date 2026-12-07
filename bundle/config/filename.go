package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

type ConfigFileNames []string

// FileNames contains the names used for automatic root configuration discovery.
var FileNames = ConfigFileNames{
	"databricks.yml",
	"databricks.yaml",
	"bundle.yml",
	"bundle.yaml",
	"databricks.json",
}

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

	for _, file := range c {
		filePath := filepath.Join(path, file)
		_, err := os.Stat(filePath)
		if err == nil {
			if result != "" {
				return "", fmt.Errorf("multiple bundle root configuration files found in %s", filepath.ToSlash(path))
			}
			result = filePath
		}
	}

	if result == "" {
		return "", ErrConfigFileNotFound
	}

	return result, nil
}
