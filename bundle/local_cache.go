package bundle

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/databricks/cli/bundle/config"
)

const (
	localCacheOwnerDir         = ".bundle-root"
	localCacheEntrypointSuffix = ".d"
)

// ScopeLocalCacheDir gives each entrypoint a stable cache, before target selection.
// Conventional YAML keeps its existing recovery files through a persistent owner
// record. Discovery priority must never transfer those files to a sibling root.
func (b *Bundle) ScopeLocalCacheDir(base string) (string, error) {
	if b.ConfigFilePath == "" {
		return base, nil
	}
	name, err := localCacheConfigName(b.ConfigFilePath)
	if err != nil {
		return "", err
	}
	if slices.Contains(config.YAMLFileNames, name) {
		owner, err := localCacheOwner(base, filepath.Dir(b.ConfigFilePath))
		if err != nil {
			return "", err
		}
		if owner == name {
			return base, nil
		}
		if _, err := os.Stat(filepath.Join(filepath.Dir(b.ConfigFilePath), owner)); err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return "", fmt.Errorf("local cache %s belongs to missing YAML root %s; restore that filename to recover its state, or set DATABRICKS_BUNDLE_TMP to a separate empty directory", filepath.ToSlash(base), owner)
			}
			return "", err
		}
	}
	// A legacy target named "entrypoints" also stores resources.json here.
	// Keep namespace directories distinct from that target's state files.
	return filepath.Join(base, "entrypoints", name+localCacheEntrypointSuffix), nil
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
	entries, err := os.ReadDir(root)
	if err != nil {
		return "", err
	}
	for _, entry := range entries {
		if strings.EqualFold(entry.Name(), name) {
			other, err := os.Stat(filepath.Join(root, entry.Name()))
			if err != nil {
				return "", err
			}
			if os.SameFile(info, other) {
				return entry.Name(), nil
			}
		}
	}
	return "", fmt.Errorf("configuration file %s is no longer present", filepath.ToSlash(path))
}

func readLocalCacheOwner(path string) (string, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return "", err
	}
	if info.IsDir() {
		entries, err := os.ReadDir(path)
		if err != nil {
			return "", err
		}
		if len(entries) == 0 {
			// Initialization may have stopped after creating the metadata directory.
			return "", os.ErrNotExist
		}
		if len(entries) == 1 && entries[0].Type().IsRegular() && slices.Contains(config.YAMLFileNames, entries[0].Name()) {
			return entries[0].Name(), nil
		}
	}
	return "", fmt.Errorf("invalid local cache owner in %s; restore the file named for the YAML filename that owns this cache", filepath.ToSlash(path))
}

func hasUnmarkedLocalCache(base string) (bool, error) {
	entries, err := os.ReadDir(base)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return false, err
	}
	for _, entry := range entries {
		if entry.Name() == "entrypoints" && entry.IsDir() {
			nested, err := os.ReadDir(filepath.Join(base, entry.Name()))
			if err != nil {
				return false, err
			}
			for _, child := range nested {
				if child.Name() == localCacheOwnerDir {
					continue
				}
				if child.IsDir() && strings.HasSuffix(child.Name(), localCacheEntrypointSuffix) && config.IsConfigFile(strings.TrimSuffix(child.Name(), localCacheEntrypointSuffix)) {
					continue
				}
				// "entrypoints" itself can also be a preexisting target name.
				return true, nil
			}
		} else if entry.IsDir() || entry.Type()&os.ModeSymlink != 0 {
			return true, nil
		}
	}
	return false, nil
}

func localCacheOwner(base, root string) (string, error) {
	path := filepath.Join(base, "entrypoints", localCacheOwnerDir)
	owner, err := readLocalCacheOwner(path)
	if !errors.Is(err, os.ErrNotExist) {
		return owner, err
	}

	var candidates []string
	for _, name := range config.YAMLFileNames {
		if config.IsBundleRootFile(filepath.Join(root, name)) {
			candidates = append(candidates, name)
		}
	}
	if len(candidates) == 0 {
		return "", fmt.Errorf("cannot determine the YAML owner of local cache %s", filepath.ToSlash(base))
	}
	if len(candidates) > 1 {
		unmarked, err := hasUnmarkedLocalCache(base)
		if err != nil {
			return "", err
		}
		if unmarked {
			// Another command may have published ownership since the first read.
			if owner, err := readLocalCacheOwner(path); !errors.Is(err, os.ErrNotExist) {
				return owner, err
			}
			return "", fmt.Errorf("multiple YAML roots could own existing local cache %s; keep only the original YAML root to initialize ownership, or set DATABRICKS_BUNDLE_TMP to a separate empty directory", filepath.ToSlash(base))
		}
	}

	if err := os.MkdirAll(path, 0o700); err != nil {
		return "", err
	}
	// The filename is the complete record, published atomically without hard links.
	// A file also keeps destroy's empty-directory cleanup from removing ownership
	// when the legacy target is named "entrypoints".
	file, err := os.OpenFile(filepath.Join(path, candidates[0]), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err == nil {
		if err := file.Close(); err != nil {
			return "", err
		}
	} else if !errors.Is(err, os.ErrExist) {
		return "", err
	}
	return readLocalCacheOwner(path)
}
