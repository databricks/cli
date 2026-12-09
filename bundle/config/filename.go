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
// An unreadable JSON candidate returns an error so callers can protect it from
// overwrite without letting it enable bundle mode from an ancestor directory.
func IsBundleRootFile(path string) (bool, error) {
	if filepath.Base(path) != jsonRootFileName {
		_, err := os.Stat(path)
		return err == nil, nil
	}
	f, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	defer f.Close()
	v, _, err := yamlloader.LoadYAMLWithDiagnostics(path, f)
	if err == nil {
		return v.Kind() == dyn.KindMap && v.Get("bundle").IsValid(), nil
	}
	// A bundle key before a syntax error still identifies the intended root.
	// Select it so loading reports that error instead of deploying an ancestor.
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return false, nil
	}
	decoder := json.NewDecoder(f)
	first, err := decoder.Token()
	if err != nil || first != json.Delim('{') {
		return false, nil
	}
	for decoder.More() {
		key, err := decoder.Token()
		if err != nil {
			return false, nil
		}
		if key == "bundle" {
			return true, nil
		}
		var value json.RawMessage
		if err := decoder.Decode(&value); err != nil {
			return false, nil
		}
	}
	return false, nil
}

func (c ConfigFileNames) FindInPath(path string) (string, error) {
	result := ""
	jsonResult := ""

	for _, file := range c {
		filePath := filepath.Join(path, file)
		// Keep unreadable candidates in the selected directory for loader diagnostics.
		if isRoot, err := IsBundleRootFile(filePath); isRoot || err != nil {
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
