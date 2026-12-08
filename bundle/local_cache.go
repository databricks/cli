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
	localCacheLockFile         = ".lock"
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
	metadata := filepath.Join(base, "entrypoints", localCacheOwnerDir)
	if _, err := readLocalCacheOwner(metadata); err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	if err := os.MkdirAll(metadata, 0o700); err != nil {
		return "", err
	}
	file, err := os.OpenFile(filepath.Join(metadata, localCacheLockFile), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return "", err
	}
	defer file.Close()
	if err := lockLocalCache(file); err != nil {
		return "", fmt.Errorf("cannot lock local cache %s: %w", filepath.ToSlash(base), err)
	}
	if _, err := os.Stat(b.ConfigFilePath); err != nil {
		return "", err
	}

	root := filepath.Dir(b.ConfigFilePath)
	yaml := slices.Contains(config.YAMLFileNames, name)
	owner, err := readLocalCacheOwner(metadata)
	if errors.Is(err, os.ErrNotExist) && yaml {
		owner, err = localCacheOwner(base, root)
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	candidates := localCacheYAMLCandidates(root)
	if slices.Contains(candidates, owner) {
		// Remember known siblings even before their first command, so removing
		// the owner cannot make an existing independent file look like a rename.
		for _, candidate := range candidates {
			if candidate != owner {
				if err := os.MkdirAll(filepath.Join(base, "entrypoints", candidate+localCacheEntrypointSuffix), 0o700); err != nil {
					return "", err
				}
			}
		}
	}
	if owner == name {
		return base, nil
	}
	// A legacy target named "entrypoints" also stores resources.json here.
	// Keep namespace directories distinct from that target's state files.
	namespace := filepath.Join(base, "entrypoints", name+localCacheEntrypointSuffix)
	reserved, err := os.Lstat(namespace)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	// An established JSON/custom entrypoint keeps its independent recovery when
	// a YAML sibling disappears. Only a new namespace could strand legacy state.
	if !yaml && err == nil && reserved.IsDir() {
		return namespace, nil
	}
	unreserved := errors.Is(err, os.ErrNotExist)
	if owner != "" {
		_, err := os.Stat(filepath.Join(root, owner))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		if errors.Is(err, os.ErrNotExist) {
			if yaml && unreserved && len(candidates) == 1 {
				// A YAML rename keeps all recovery, including state whose upload
				// failed after the WAL was committed. An independent sibling has
				// already reserved its namespace and cannot inherit this cache.
				if err := os.Rename(filepath.Join(metadata, owner), filepath.Join(metadata, name)); err != nil {
					return "", err
				}
				return base, nil
			}
			pending, err := hasLegacyLocalCacheFiles(base)
			if err != nil {
				return "", err
			}
			if pending {
				return "", fmt.Errorf("local cache %s belongs to missing YAML root %s; restore that filename to recover its state; if recovery is no longer needed, remove %s or set DATABRICKS_BUNDLE_TMP to a separate empty directory", filepath.ToSlash(base), owner, filepath.ToSlash(base))
			}
		}
	} else if len(candidates) == 0 {
		// Released CLIs did not record the YAML owner. Converting such a root
		// to JSON must not silently leave its local recovery behind either.
		pending, err := hasLegacyLocalCacheFiles(base)
		if err != nil {
			return "", err
		}
		if pending {
			return "", fmt.Errorf("local cache %s contains recovery without a YAML root; restore the original YAML filename to recover its state; if recovery is no longer needed, remove %s or set DATABRICKS_BUNDLE_TMP to a separate empty directory", filepath.ToSlash(base), filepath.ToSlash(base))
		}
	}
	// Reserve before releasing the lock, even if the caller has not written state
	// yet. Otherwise a concurrent rename could give this file two cache paths.
	return namespace, os.MkdirAll(namespace, 0o700)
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
		entries = slices.DeleteFunc(entries, func(entry os.DirEntry) bool { return entry.Name() == localCacheLockFile })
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

func hasLegacyLocalCacheFiles(base string) (bool, error) {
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
				if found, err := hasLocalCacheFiles(filepath.Join(base, entry.Name(), child.Name())); found || err != nil {
					return found, err
				}
			}
		} else if found, err := hasLocalCacheFiles(filepath.Join(base, entry.Name())); found || err != nil {
			return found, err
		}
	}
	return false, nil
}

func hasLocalCacheFiles(path string) (bool, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return false, err
	}
	if !info.IsDir() {
		return true, nil
	}
	entries, err := os.ReadDir(path)
	if err != nil {
		return false, err
	}
	for _, entry := range entries {
		if found, err := hasLocalCacheFiles(filepath.Join(path, entry.Name())); found || err != nil {
			return found, err
		}
	}
	return false, nil
}

func localCacheYAMLCandidates(root string) []string {
	var candidates []string
	for _, name := range config.YAMLFileNames {
		if config.IsBundleRootFile(filepath.Join(root, name)) {
			candidates = append(candidates, name)
		}
	}
	return candidates
}

func localCacheOwner(base, root string) (string, error) {
	path := filepath.Join(base, "entrypoints", localCacheOwnerDir)
	owner, err := readLocalCacheOwner(path)
	if !errors.Is(err, os.ErrNotExist) {
		return owner, err
	}

	candidates := localCacheYAMLCandidates(root)
	if len(candidates) == 0 {
		return "", fmt.Errorf("cannot determine the YAML owner of local cache %s", filepath.ToSlash(base))
	}
	if len(candidates) > 1 {
		unmarked, err := hasLegacyLocalCacheFiles(base)
		if err != nil {
			return "", err
		}
		if unmarked {
			return "", fmt.Errorf("multiple YAML roots could own existing local cache %s; keep only the original YAML root to initialize ownership, or set DATABRICKS_BUNDLE_TMP to a separate empty directory", filepath.ToSlash(base))
		}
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
