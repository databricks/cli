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

func resolveConfigFile(path string) (string, error) {
	info, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	if info.IsDir() {
		return config.FileNames.FindInPath(path)
	}
	if !info.Mode().IsRegular() || !config.IsConfigFile(path) {
		return "", errors.New("expected a .yml, .yaml, or .json configuration file")
	}
	return filepath.Abs(path)
}

// ConfigFileFromEnv resolves DATABRICKS_BUNDLE_ROOT as a configuration file or
// bundle directory, or returns an empty path when the override is unset.
func ConfigFileFromEnv(ctx context.Context) (string, error) {
	path, ok := env.Root(ctx)
	if !ok {
		return "", nil
	}
	file, err := resolveConfigFile(path)
	if err != nil {
		return "", fmt.Errorf("%s=%q: %w", env.RootVariable, filepath.ToSlash(path), err)
	}
	return file, nil
}

// getRootWithTraversal returns the bundle root by traversing the filesystem
// from the working directory to the root looking for a configuration file.
func getRootWithTraversal() (string, diag.Diagnostics) {
	wd, err := os.Getwd()
	if err != nil {
		return "", diag.FromErr(err)
	}

	for _, file := range config.YAMLFileNames {
		path, err := folders.FindDirWithLeaf(wd, file)
		if err == nil {
			return path, nil
		}
	}
	// An unrelated JSON file must not hide a JSON bundle in an ancestor.
	for dir := wd; ; {
		if _, err := config.FileNames.FindInPath(dir); err == nil {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}

	return "", diag.Diagnostics{{
		Severity: diag.Error,
		Summary:  "Unable to locate the bundle root: bundle configuration file not found.",
		Detail:   fmt.Sprintf("Run this command from a directory that contains a bundle, or set %s to the bundle directory or configuration file.\nAlternatively, create a new bundle with 'databricks bundle init'.", env.RootVariable),
	}}
}

// FindConfigFile resolves the root override or discovers a bundle from the working
// directory. A missing root is an error only when required is true.
func FindConfigFile(ctx context.Context, required bool) (string, diag.Diagnostics) {
	file, err := ConfigFileFromEnv(ctx)
	if err != nil {
		return "", diag.Diagnostics{{
			Severity: diag.Error,
			Summary:  fmt.Sprintf("Invalid bundle root %s", err),
			Detail:   fmt.Sprintf("Set %s to a bundle directory or a .yml, .yaml, or .json configuration file.", env.RootVariable),
		}}
	}
	if file != "" {
		return file, nil
	}
	dir, diags := getRootWithTraversal()
	if dir == "" {
		if required {
			return "", diags
		}
		return "", nil
	}
	file, err = config.FileNames.FindInPath(dir)
	return file, diag.FromErr(err)
}
