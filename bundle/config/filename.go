package config

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/databricks/cli/libs/exitcode"
)

type ConfigFileNames []string

// FileNames contains allowed names of root bundle configuration files.
var FileNames = ConfigFileNames{
	"databricks.yml",
	"databricks.yaml",
	"bundle.yml",
	"bundle.yaml",
}

func (c ConfigFileNames) FindInPath(path string) (string, error) {
	result := ""
	// A file that can't be checked, such as one in a directory the user can't read, is reported as not found, with
	// the file system error kept as the cause.
	var statErr error

	for _, file := range c {
		filePath := filepath.Join(path, file)
		_, err := os.Stat(filePath)
		if err == nil {
			if result != "" {
				return "", fmt.Errorf("multiple bundle root configuration files found in %s", path)
			}
			result = filePath
		} else if statErr == nil && !errors.Is(err, fs.ErrNotExist) {
			statErr = err
		}
	}

	if result == "" {
		if statErr != nil {
			return "", exitcode.WithCause(c[0]+" not found", statErr)
		}
		return "", fmt.Errorf("%s not found", c[0])
	}

	return result, nil
}
