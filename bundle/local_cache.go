package bundle

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/databricks/cli/bundle/config"
)

const localCacheEntrypointSuffix = ".d"

// ScopeLocalCacheDir keeps conventional roots in the existing shared cache, so
// renames and YAML/JSON conversions retain all local recovery. Root resolution
// rejects competing conventional files before this path is used. Explicit custom
// entrypoints have separate namespaces. Computing the path creates no files.
func (b *Bundle) ScopeLocalCacheDir(base string) (string, error) {
	if b.ConfigFilePath == "" {
		return "", errors.New("cannot determine local cache without a bundle configuration file")
	}
	base, err := filepath.Abs(base)
	if err != nil {
		return "", err
	}
	name, err := localCacheConfigName(b.ConfigFilePath)
	if err != nil {
		return "", err
	}
	if slices.Contains(config.FileNames, name) {
		return base, nil
	}
	return localCacheNamespace(base, name)
}

func localCacheNamespace(base, name string) (string, error) {
	dir := filepath.Join(base, "entrypoints")
	// The suffix keeps a config named resources.json from colliding with the
	// resources.json state file of a conventional root's target named entrypoints.
	raw := name + localCacheEntrypointSuffix
	if len(raw) <= 255 {
		return filepath.Join(dir, raw), nil
	}
	compact := fmt.Sprintf("%x%s", sha256.Sum256([]byte(name)), localCacheEntrypointSuffix)
	entries, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	// Preserve an existing raw namespace on filesystems with a larger name limit.
	rawExists := slices.ContainsFunc(entries, func(entry os.DirEntry) bool { return entry.Name() == raw })
	compactExists := slices.ContainsFunc(entries, func(entry os.DirEntry) bool { return entry.Name() == compact })
	if rawExists && compactExists {
		return "", fmt.Errorf("conflicting local caches for bundle root %s in %s; preserve recovery and keep only the original cache directory", name, filepath.ToSlash(dir))
	}
	if rawExists {
		return filepath.Join(dir, raw), nil
	}
	return filepath.Join(dir, compact), nil
}

func localCacheConfigName(path string) (string, error) {
	name := filepath.Base(path)
	if slices.Contains(config.FileNames, name) {
		return name, nil
	}
	info, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	root := filepath.Dir(path)
	// Discovery spells conventional names consistently even when the filesystem
	// accepts a different case. Use that same identity for an explicit spelling.
	for _, candidate := range config.FileNames {
		if strings.EqualFold(candidate, name) {
			other, err := os.Stat(filepath.Join(root, candidate))
			if err == nil && os.SameFile(info, other) {
				return candidate, nil
			}
		}
	}
	path, err = configPathWithActualCase(path)
	if err != nil {
		return "", err
	}
	return filepath.Base(path), nil
}
