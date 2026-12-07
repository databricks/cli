package bundle

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/env"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/folders"
)

func resolveConfigFile(path string) (string, bool, error) {
	info, err := os.Stat(path)
	if err != nil {
		return "", false, err
	}
	if info.IsDir() {
		file, err := config.FileNames.FindInPath(path)
		return file, false, err
	}
	if !info.Mode().IsRegular() || !config.IsConfigFile(path) {
		return "", false, errors.New("expected a .yml, .yaml, or .json configuration file")
	}
	file, err := filepath.Abs(path)
	return file, true, err
}

// ConfigFileFromEnv returns the explicitly selected configuration file, or an empty path if unset.
func ConfigFileFromEnv(ctx context.Context) (string, error) {
	file, _, err := configFileFromEnv(ctx)
	return file, err
}

func configFileFromEnv(ctx context.Context) (string, bool, error) {
	path, ok := env.Root(ctx)
	if !ok {
		return "", false, nil
	}
	file, explicitFile, err := resolveConfigFile(path)
	if err != nil {
		return "", false, fmt.Errorf("%s=%q: %w", env.RootVariable, filepath.ToSlash(path), err)
	}
	return file, explicitFile, nil
}

// getRootWithTraversal returns the bundle root by traversing the filesystem
// from the working directory to the root looking for a configuration file.
func getRootWithTraversal() (string, diag.Diagnostics) {
	wd, err := os.Getwd()
	if err != nil {
		return "", diag.FromErr(err)
	}

	for _, file := range config.FileNames {
		path, err := folders.FindDirWithLeaf(wd, file)
		if err == nil {
			return path, nil
		}
	}

	return "", diag.Diagnostics{{
		Severity: diag.Error,
		Summary:  "Unable to locate the bundle root: bundle configuration file not found.",
		Detail:   fmt.Sprintf("Run this command from a directory that contains a bundle, or set %s to the bundle directory or configuration file.\nAlternatively, create a new bundle with 'databricks bundle init'.", env.RootVariable),
	}}
}

func findConfigFile(ctx context.Context, required bool) (string, bool, diag.Diagnostics) {
	file, explicitFile, err := configFileFromEnv(ctx)
	if err != nil {
		return "", false, diag.Diagnostics{{
			Severity: diag.Error,
			Summary:  fmt.Sprintf("Invalid bundle root %s", err),
			Detail:   fmt.Sprintf("Set %s to a bundle directory or a .yml, .yaml, or .json configuration file.", env.RootVariable),
		}}
	}
	if file != "" {
		return file, explicitFile, nil
	}
	dir, diags := getRootWithTraversal()
	if dir == "" {
		if required {
			return "", false, diags
		}
		return "", false, nil
	}
	file, err = config.FileNames.FindInPath(dir)
	return file, false, diag.FromErr(err)
}
