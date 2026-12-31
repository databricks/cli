package config

import (
	"fmt"
	"os"
	"path/filepath"
)

type ConfigFileNames []string

// FileNames contains allowed names of root bundle configuration files.
var FileNames = ConfigFileNames{
	"databricks.yml",
	"databricks.yaml",
	"bundle.yml",
	"bundle.yaml",
}

// IsConfigFile reports whether path has the extension of a bundle configuration file.
func IsConfigFile(path string) bool {
	switch filepath.Ext(path) {
	case ".yml", ".yaml", ".json":
		return true
	}
	return false
}

// FileDir returns the directory that holds the file at path. filepath.Dir cleans the
// path as text, which takes "link/.." to the directory holding link while the file
// system resolves it from link's target, so links are then resolved first.
func FileDir(path string) string {
	dir := filepath.Dir(path)
	parent, _ := filepath.Split(path)
	if parent == "" {
		return dir
	}
	want, err := os.Stat(parent)
	if err != nil {
		return dir
	}
	if got, err := os.Stat(dir); err == nil && os.SameFile(got, want) {
		return dir
	}
	if resolved, err := filepath.EvalSymlinks(parent); err == nil {
		return resolved
	}
	return dir
}

func (c ConfigFileNames) FindInPath(path string) (string, error) {
	result := ""

	for _, file := range c {
		filePath := filepath.Join(path, file)
		_, err := os.Stat(filePath)
		if err == nil {
			if result != "" {
				return "", fmt.Errorf("multiple bundle root configuration files found in %s", path)
			}
			result = filePath
		}
	}

	if result == "" {
		return "", fmt.Errorf("%s not found", c[0])
	}

	return result, nil
}
