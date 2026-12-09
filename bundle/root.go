package bundle

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"unicode"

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
		path, err = config.FileNames.FindInPath(path)
		if err != nil {
			return "", err
		}
	} else if !info.Mode().IsRegular() || !config.IsConfigFile(path) {
		return "", errors.New("expected a .yml, .yaml, or .json configuration file")
	}
	path, err = filepath.Abs(path)
	if err != nil {
		return "", err
	}
	path, err = configPathWithActualCase(path)
	if err != nil {
		return "", err
	}
	name, err := localCacheConfigName(path)
	if err != nil {
		return "", err
	}
	if slices.Contains(config.FileNames, name) {
		// Conventional files share recovery, so explicit selection must reject
		// competing roots just like directory discovery does.
		found, err := config.FileNames.FindInPath(filepath.Dir(path))
		if err != nil && !errors.Is(err, config.ErrConfigFileNotFound) {
			return "", err
		}
		if err == nil && filepath.Base(found) != name {
			return "", fmt.Errorf("multiple bundle root configuration files found in %s", filepath.ToSlash(filepath.Dir(path)))
		}
	}
	return path, nil
}

// Keep symlink entries, but use their on-disk spelling: repository paths sent to
// auto-deploy must also work in a case-sensitive checkout.
func configPathWithActualCase(path string) (string, error) {
	parent := filepath.Dir(path)
	if parent == path {
		return path, nil
	}
	dir, err := configPathWithActualCase(parent)
	if err != nil {
		return "", err
	}
	name := filepath.Base(path)
	info, err := os.Lstat(path)
	if err != nil {
		return "", err
	}
	// On a case-sensitive filesystem the accessible spelling is already exact.
	// Windows also needs to expand 8.3 aliases, which need not differ only in case.
	list := runtime.GOOS == "windows"
	if !list {
		alternate := []rune(name)
		for i, r := range alternate {
			other := unicode.ToUpper(r)
			if other == r {
				other = unicode.ToLower(r)
			}
			if other != r {
				alternate[i] = other
				alias, err := os.Lstat(filepath.Join(parent, string(alternate)))
				list = err == nil && os.SameFile(info, alias)
				break
			}
		}
	}
	if !list {
		return filepath.Join(dir, name), nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		// Searching a directory does not require permission to list its entries.
		// Keep the accessible spelling when only canonicalization is unavailable.
		return filepath.Join(dir, name), nil //nolint:nilerr // Reading an accessible config does not require directory-list permission.
	}
	for _, entry := range entries {
		if entry.Name() == name {
			return filepath.Join(dir, name), nil
		}
	}
	match := ""
	for _, entry := range entries {
		other, err := entry.Info()
		if err == nil && os.SameFile(info, other) {
			match = entry.Name()
			if strings.EqualFold(match, name) {
				break
			}
		}
	}
	if match == "" {
		return "", &os.PathError{Op: "stat", Path: path, Err: os.ErrNotExist}
	}
	return filepath.Join(dir, match), nil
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
func getRootWithTraversal(required bool) (string, diag.Diagnostics) {
	wd, err := os.Getwd()
	if err != nil {
		return "", diag.FromErr(err)
	}
	wd = filepath.Clean(wd)

	for _, file := range config.YAMLFileNames {
		path, err := folders.FindDirWithLeaf(wd, file)
		if err == nil {
			// Keep legacy YAML priority, but make a skipped nearer JSON root visible.
			for dir := wd; dir != path; {
				jsonFile := filepath.Join(dir, "databricks.json")
				if isRoot, err := config.IsBundleRootFile(jsonFile); isRoot && err == nil {
					diags := diag.Warningf("Bundle configuration %s takes precedence over nearer %s", filepath.ToSlash(filepath.Join(path, file)), filepath.ToSlash(jsonFile))
					diags[0].Detail = fmt.Sprintf("Set %s=%s to select the nearer bundle explicitly.", env.RootVariable, filepath.ToSlash(jsonFile))
					return path, diags
				}
				parent := filepath.Dir(dir)
				if parent == dir {
					break
				}
				dir = parent
			}
			return path, nil
		}
	}
	// An unrelated JSON file must not hide a JSON bundle in an ancestor.
	for dir := wd; ; {
		isRoot, err := config.IsBundleRootFile(filepath.Join(dir, "databricks.json"))
		if isRoot || (required && err != nil && dir == wd) {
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
	dir, diags := getRootWithTraversal(required)
	if dir == "" {
		if required {
			return "", diags
		}
		return "", nil
	}
	file, err = resolveConfigFile(dir)
	return file, diags.Extend(diag.FromErr(err))
}
