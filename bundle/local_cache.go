package bundle

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/libs/atomicfile"
)

const localCacheOwnerFile = ".bundle-root"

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
	}
	return filepath.Join(base, "entrypoints", name), nil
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
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	owner := strings.TrimSpace(string(data))
	if !slices.Contains(config.YAMLFileNames, owner) {
		return "", fmt.Errorf("invalid local cache owner in %s; restore the YAML filename that owns this cache", filepath.ToSlash(path))
	}
	return owner, nil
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
				if child.Name() == localCacheOwnerFile || (strings.HasPrefix(child.Name(), "."+localCacheOwnerFile+".") && strings.HasSuffix(child.Name(), ".tmp")) {
					continue
				}
				if child.IsDir() && config.IsConfigFile(child.Name()) {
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
	path := filepath.Join(base, "entrypoints", localCacheOwnerFile)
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
			return "", fmt.Errorf("multiple YAML roots could own existing local cache %s; restore %s with the original YAML filename, or set DATABRICKS_BUNDLE_TMP to a separate empty directory", filepath.ToSlash(base), filepath.ToSlash(path))
		}
	}

	// A hard link publishes complete contents exclusively. Losing concurrent
	// initializers read the winner instead of overwriting or guessing ownership.
	err = atomicfile.Write(path, []byte(candidates[0]+"\n"), 0o600, atomicfile.MkDir(0o700), atomicfile.CreateOnly())
	if err != nil && !errors.Is(err, os.ErrExist) {
		return "", err
	}
	return readLocalCacheOwner(path)
}
