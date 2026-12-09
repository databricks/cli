package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/dyn/yamlloader"
)

type ConfigFileNames []string

const jsonRootFileName = "databricks.json"

// YAMLFileNames are checked before databricks.json during discovery and excluded
// from root-level include globs.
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
	switch strings.ToLower(filepath.Ext(path)) {
	case ".yml", ".yaml", ".json":
		return true
	}
	return false
}

// IsBundleRootFile recognizes a conventional root at path. JSON needs a top-level
// bundle key so job specifications and include fragments do not enable bundle mode.
func IsBundleRootFile(path string) bool {
	if filepath.Base(path) != jsonRootFileName {
		_, err := os.Stat(path)
		return err == nil
	}
	f, err := os.Open(path)
	if err != nil {
		// Keep unreadable candidates so loading reports the error instead of
		// selecting an ancestor bundle with potentially different resources.
		return !errors.Is(err, os.ErrNotExist)
	}
	defer f.Close()
	v, _, err := yamlloader.LoadYAMLWithDiagnostics(path, f)
	if err == nil {
		return v.Kind() == dyn.KindMap && v.Get("bundle").IsValid()
	}
	// A bundle key before a syntax error still identifies the intended root.
	// Select it so loading reports that error instead of deploying an ancestor.
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return false
	}
	decoder := json.NewDecoder(f)
	first, err := decoder.Token()
	if err != nil || first != json.Delim('{') {
		return false
	}
	for decoder.More() {
		key, err := decoder.Token()
		if err != nil {
			return false
		}
		if key == "bundle" {
			return true
		}
		var value json.RawMessage
		if err := decoder.Decode(&value); err != nil {
			return false
		}
	}
	return false
}

func (c ConfigFileNames) FindInPath(path string) (string, error) {
	result := ""
	jsonResult := ""

	for _, file := range c {
		filePath := filepath.Join(path, file)
		if IsBundleRootFile(filePath) {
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
