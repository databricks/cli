package bundle

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/databricks/cli/bundle/config"
)

const (
	localCacheOwnerDir         = ".bundle-root"
	localCacheLockFile         = ".lock"
	localCacheSiblingsDir      = "siblings"
	localCacheRootsDir         = "roots"
	localCacheEntrypointSuffix = ".d"
)

type localCacheSelection struct {
	mu         sync.Mutex
	base       string
	configFile string
	path       string
}

// ScopeLocalCacheDir gives each entrypoint a stable cache, before target selection.
// The first successful selection records ownership and is reused for this Bundle,
// so later state and Python accesses do not repeat filesystem locks and discovery.
func (b *Bundle) ScopeLocalCacheDir(base string) (string, error) {
	base, err := filepath.Abs(base)
	if err != nil {
		return "", err
	}
	cached := &b.localCache
	cached.mu.Lock()
	defer cached.mu.Unlock()
	if cached.path != "" && cached.base == base && cached.configFile == b.ConfigFilePath {
		return cached.path, nil
	}
	cached.path = ""
	path, err := b.scopeLocalCacheDir(base)
	if err != nil {
		return "", err
	}
	cached.base = base
	cached.configFile = b.ConfigFilePath
	cached.path = path
	return path, nil
}

// Conventional roots keep existing recovery through a persistent owner record.
// Discovery priority must never transfer those files to a sibling root.
func (b *Bundle) scopeLocalCacheDir(base string) (string, error) {
	if b.ConfigFilePath == "" {
		return "", errors.New("cannot determine local cache without a bundle configuration file")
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
	registrations, defaultCache, err := localCacheRootRegistrations(base, root)
	if err != nil {
		return "", err
	}
	if defaultCache {
		// A prerelease cache beneath this physical root predates registrations.
		// An external shared TMP cannot establish that association by itself.
		if err := registerExistingLocalCaches(base, registrations); err != nil {
			return "", err
		}
	}
	yaml := slices.Contains(config.YAMLFileNames, name)
	owner, ownerErr := readLocalCacheOwner(metadata)
	if ownerErr != nil && !errors.Is(ownerErr, os.ErrNotExist) {
		return "", ownerErr
	}
	// A legacy target named "entrypoints" also stores resources.json here.
	// Keep namespace directories distinct from that target's state files.
	namespace, err := localCacheNamespace(base, name)
	if err != nil {
		return "", err
	}
	reserved, err := localCacheReserved(base, name)
	if err != nil {
		return "", err
	}
	if owner != name && !reserved {
		if err := checkAbandonedLocalCacheNamespaces(base, root, registrations); err != nil {
			return "", err
		}
	}
	candidates := localCacheCandidates(root, config.FileNames)
	if errors.Is(ownerErr, os.ErrNotExist) && !reserved && slices.Contains(candidates, name) && (yaml || len(candidates) == 1) {
		// A fresh sole JSON root owns the base too, so later YAML conversions
		// retain its recovery. Existing namespaces keep their recorded identity.
		owner, ownerErr = localCacheOwner(base, candidates)
		if ownerErr == nil {
			if err := registerLocalCache(registrations, owner); err != nil {
				return "", err
			}
		}
	}
	if ownerErr != nil && !errors.Is(ownerErr, os.ErrNotExist) {
		return "", ownerErr
	}
	ownerHere, ownerElsewhere, err := localCacheOwnerRegistrations(metadata, registrations, owner)
	if err != nil {
		return "", err
	}
	if owner != "" && (owner == name || defaultCache && !ownerElsewhere) {
		if err := registerLocalCache(registrations, owner); err != nil {
			return "", err
		}
		ownerHere = true
	}
	if ownerHere && slices.Contains(candidates, owner) {
		// Remember known siblings even before their first command, so removing
		// the owner cannot make an existing independent file look like a rename.
		for _, candidate := range candidates {
			if candidate != owner {
				if err := reserveLocalCache(base, candidate); err != nil {
					return "", err
				}
				if err := registerLocalCache(registrations, candidate); err != nil {
					return "", err
				}
			}
		}
	}
	if owner == name {
		return base, nil
	}
	if owner != "" && ownerHere {
		_, err := os.Stat(filepath.Join(root, owner))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		if errors.Is(err, os.ErrNotExist) {
			var unreserved []string
			for _, candidate := range candidates {
				known, err := localCacheReserved(base, candidate)
				if err != nil {
					return "", err
				}
				if !known {
					unreserved = append(unreserved, candidate)
				}
			}
			if !ownerElsewhere && !reserved && len(unreserved) == 1 && unreserved[0] == name {
				// An unambiguous rename or YAML/JSON conversion keeps the whole
				// cache, including state whose upload failed after WAL commit.
				// Known independent siblings have already reserved a namespace.
				if err := registerLocalCache(registrations, name); err != nil {
					return "", err
				}
				if err := os.Rename(filepath.Join(metadata, owner), filepath.Join(metadata, name)); err != nil {
					return "", err
				}
				return base, nil
			}
			pending, err := hasLegacyLocalCacheFiles(base, false)
			if err != nil {
				return "", err
			}
			if pending {
				if ownerElsewhere {
					return "", fmt.Errorf("local cache %s belongs to missing bundle root %s and is registered in multiple bundle directories; restore that filename to recover its state, or set DATABRICKS_BUNDLE_TMP to a separate empty directory", filepath.ToSlash(base), owner)
				}
				return "", fmt.Errorf("local cache %s belongs to missing bundle root %s; restore that filename to recover its state; if recovery is no longer needed, set DATABRICKS_BUNDLE_TMP to a separate empty directory", filepath.ToSlash(base), owner)
			}
		}
	} else if owner != "" && !ownerElsewhere {
		pending, err := hasLegacyLocalCacheFiles(base, false)
		if err != nil {
			return "", err
		}
		if pending {
			return "", fmt.Errorf("local cache %s has no recorded directory for bundle root %s; select that filename from its original directory to establish ownership, or set DATABRICKS_BUNDLE_TMP to a separate empty directory", filepath.ToSlash(base), owner)
		}
	} else if owner == "" && len(localCacheCandidates(root, config.YAMLFileNames)) == 0 {
		// Released CLIs did not record the YAML owner. Converting such a root
		// to JSON must not silently leave its local recovery behind either.
		pending, err := hasLegacyLocalCacheFiles(base, true)
		if err != nil {
			return "", err
		}
		if pending {
			return "", fmt.Errorf("local cache %s contains recovery without a YAML root; restore the original YAML filename to recover its state; if recovery is no longer needed, set DATABRICKS_BUNDLE_TMP to a separate empty directory", filepath.ToSlash(base))
		}
	}
	// Reserve before releasing the lock, even if the caller has not written state
	// yet. Otherwise a concurrent rename could give this file two cache paths.
	if err := reserveLocalCache(base, name); err != nil {
		return "", err
	}
	if err := registerLocalCache(registrations, name); err != nil {
		return "", err
	}
	return namespace, os.MkdirAll(namespace, 0o700)
}

func localCacheReserved(base, name string) (bool, error) {
	namespace, err := localCacheNamespace(base, name)
	if err != nil {
		return false, err
	}
	for _, path := range []string{
		filepath.Join(base, "entrypoints", localCacheOwnerDir, localCacheSiblingsDir, name),
		namespace,
	} {
		if _, err := os.Lstat(path); err == nil {
			return true, nil
		} else if !errors.Is(err, os.ErrNotExist) {
			return false, err
		}
	}
	return false, nil
}

func localCacheNamespace(base, name string) (string, error) {
	dir := filepath.Join(base, "entrypoints")
	raw := name + localCacheEntrypointSuffix
	if len(raw) <= 255 {
		return filepath.Join(dir, raw), nil
	}
	compact := fmt.Sprintf("%x%s", sha256.Sum256([]byte(name)), localCacheEntrypointSuffix)
	entries, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	// Listing supports existing raw names on filesystems with a larger limit,
	// without probing an overlength component on filesystems limited to 255 bytes.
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

func localCacheRootRegistrations(base, root string) (string, bool, error) {
	physicalBase, err := filepath.EvalSymlinks(base)
	if err != nil {
		return "", false, err
	}
	physicalBase, err = configPathWithActualCase(physicalBase)
	if err != nil {
		return "", false, err
	}
	root, err = filepath.Abs(root)
	if err != nil {
		return "", false, err
	}
	physicalRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", false, err
	}
	physicalRoot, err = configPathWithActualCase(physicalRoot)
	if err != nil {
		return "", false, err
	}
	location, err := localCacheRootLocation(physicalBase, physicalRoot)
	if err != nil {
		return "", false, err
	}
	key := fmt.Sprintf("%x", sha256.Sum256([]byte(filepath.ToSlash(location))))
	registrations := filepath.Join(base, "entrypoints", localCacheOwnerDir, localCacheRootsDir, key)
	baseInfo, err := os.Stat(base)
	if err != nil {
		return "", false, err
	}
	defaultInfo, defaultErr := os.Stat(filepath.Join(physicalRoot, ".databricks", "bundle"))
	defaultCache := location == filepath.Join("..", "..") && defaultErr == nil && os.SameFile(baseInfo, defaultInfo)
	return registrations, defaultCache, nil
}

func localCacheRootLocation(base, root string) (string, error) {
	if !strings.EqualFold(filepath.VolumeName(base), filepath.VolumeName(root)) {
		// A custom Windows TMP may be on another drive, which has no relative path.
		volume := filepath.VolumeName(root)
		return strings.ToLower(volume) + root[len(volume):], nil
	}
	return filepath.Rel(base, root)
}

func registerLocalCache(registrations, name string) error {
	if err := os.MkdirAll(registrations, 0o700); err != nil {
		return err
	}
	return createLocalCacheRecord(filepath.Join(registrations, name))
}

func registerExistingLocalCaches(base, registrations string) error {
	for _, dir := range []string{
		filepath.Join(base, "entrypoints"),
		filepath.Join(base, "entrypoints", localCacheOwnerDir, localCacheSiblingsDir),
	} {
		entries, err := os.ReadDir(dir)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		for _, entry := range entries {
			name := entry.Name()
			if dir == filepath.Join(base, "entrypoints") {
				var ok bool
				name, ok = strings.CutSuffix(name, localCacheEntrypointSuffix)
				if !ok {
					continue
				}
			}
			if config.IsConfigFile(name) {
				here, elsewhere, err := localCacheOwnerRegistrations(filepath.Join(base, "entrypoints", localCacheOwnerDir), registrations, name)
				if err != nil {
					return err
				}
				if !here && !elsewhere {
					if err := registerLocalCache(registrations, name); err != nil {
						return err
					}
				}
			}
		}
	}
	return nil
}

func localCacheOwnerRegistrations(metadata, registrations, owner string) (here, elsewhere bool, err error) {
	if owner == "" {
		return false, false, nil
	}
	dir := filepath.Join(metadata, localCacheRootsDir)
	entries, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return false, false, err
	}
	for _, entry := range entries {
		path := filepath.Join(dir, entry.Name())
		if _, err := os.Lstat(filepath.Join(path, owner)); errors.Is(err, os.ErrNotExist) {
			continue
		} else if err != nil {
			return false, false, err
		}
		if filepath.Base(registrations) == entry.Name() {
			here = true
		} else {
			elsewhere = true
		}
	}
	return here, elsewhere, nil
}

func reserveLocalCache(base, name string) error {
	path := filepath.Join(base, "entrypoints", localCacheOwnerDir, localCacheSiblingsDir)
	if err := os.MkdirAll(path, 0o700); err != nil {
		return err
	}
	// Empty namespace directories can be pruned by destroy's cleanup of a legacy
	// target named "entrypoints". Keep the reservation in protected metadata.
	return createLocalCacheRecord(filepath.Join(path, name))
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
		entries = slices.DeleteFunc(entries, func(entry os.DirEntry) bool {
			return entry.Name() == localCacheLockFile || (entry.Name() == localCacheSiblingsDir || entry.Name() == localCacheRootsDir) && entry.IsDir()
		})
		if len(entries) == 0 {
			// Initialization may have stopped after creating the metadata directory.
			return "", os.ErrNotExist
		}
		if len(entries) == 1 && entries[0].Type().IsRegular() && slices.Contains(config.FileNames, entries[0].Name()) {
			return entries[0].Name(), nil
		}
	}
	return "", fmt.Errorf("invalid local cache owner in %s; restore the file named for the bundle root filename that owns this cache", filepath.ToSlash(path))
}

func checkAbandonedLocalCacheNamespaces(base, root, registrations string) error {
	entries, err := os.ReadDir(registrations)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	for _, entry := range entries {
		name := entry.Name()
		if _, err := os.Stat(filepath.Join(root, name)); err == nil {
			continue
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		namespace, err := localCacheNamespace(base, name)
		if err != nil {
			return err
		}
		pending, err := hasLocalCacheFiles(namespace, namespace)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if pending {
			return fmt.Errorf("local cache %s belongs to missing bundle root %s; restore that filename to recover its state; if recovery is no longer needed, remove %s or set DATABRICKS_BUNDLE_TMP to a separate empty directory", filepath.ToSlash(namespace), name, filepath.ToSlash(namespace))
		}
	}
	return nil
}

// Only unmarked shared TMP bases can dismiss inaccessible unrelated entries.
// A recorded owner's recovery must remain protected when its config disappears.
func hasLegacyLocalCacheFiles(base string, skipUnreadable bool) (bool, error) {
	entries, err := os.ReadDir(base)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return false, err
	}
	for _, entry := range entries {
		dir := filepath.Join(base, entry.Name())
		info, err := os.Stat(dir)
		if errors.Is(err, os.ErrNotExist) || skipUnreadable && errors.Is(err, os.ErrPermission) {
			continue
		}
		if err != nil {
			return false, err
		}
		if !info.IsDir() {
			continue
		}
		// A shared TMP base can contain unrelated files and directories.
		// Only target-level recovery paths identify a legacy cache.
		for _, relative := range []string{
			ResourcesFilename,
			ResourcesFilename + ".wal",
			filepath.Join("terraform", TerraformStateFilename),
			filepath.Join("terraform", TerraformStateBackupFilename),
			"snapshots",
			"sync-snapshots",
		} {
			found, err := hasLocalCacheFiles(base, filepath.Join(dir, relative))
			if errors.Is(err, os.ErrNotExist) || skipUnreadable && errors.Is(err, os.ErrPermission) {
				continue
			}
			if found || err != nil {
				return found, err
			}
		}
	}
	return false, nil
}

func hasLocalCacheFiles(base, path string) (bool, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return false, err
	}
	if !info.IsDir() {
		if info.Mode().IsRegular() {
			// Python validation retains these subprocess files for inspection.
			if filepath.Dir(path) == filepath.Join(base, "default", "python") {
				switch info.Name() {
				case "input.json", "output.json", "diagnostics.json", "locations.json":
					return false, nil
				}
			}
			// Successful destroy leaves these two metadata files after removing
			// resources, WAL and sync snapshots. They need no recovery on their own.
			switch info.Name() {
			case "deployment.json", "released-deploy-locks.json":
				return false, nil
			}
		}
		return true, nil
	}
	entries, err := os.ReadDir(path)
	if err != nil {
		return false, err
	}
	for _, entry := range entries {
		if found, err := hasLocalCacheFiles(base, filepath.Join(path, entry.Name())); found || err != nil {
			return found, err
		}
	}
	return false, nil
}

func localCacheCandidates(root string, names config.ConfigFileNames) []string {
	var candidates []string
	for _, name := range names {
		if isRoot, err := config.IsBundleRootFile(filepath.Join(root, name)); isRoot || err != nil {
			candidates = append(candidates, name)
		}
	}
	return candidates
}

func localCacheOwner(base string, candidates []string) (string, error) {
	path := filepath.Join(base, "entrypoints", localCacheOwnerDir)
	owner, err := readLocalCacheOwner(path)
	if !errors.Is(err, os.ErrNotExist) {
		return owner, err
	}

	unmarked, err := hasLegacyLocalCacheFiles(base, true)
	if err != nil {
		return "", err
	}
	if unmarked {
		// Released CLIs only used the base for YAML. A new JSON root cannot
		// adopt recovery left by a YAML root whose filename is now missing.
		candidates = slices.DeleteFunc(slices.Clone(candidates), func(name string) bool {
			return !slices.Contains(config.YAMLFileNames, name)
		})
		if len(candidates) == 0 {
			return "", fmt.Errorf("local cache %s contains recovery without a YAML root; restore the original YAML filename to recover its state; if recovery is no longer needed, set DATABRICKS_BUNDLE_TMP to a separate empty directory", filepath.ToSlash(base))
		}
		if len(candidates) > 1 {
			return "", fmt.Errorf("multiple YAML roots could own existing local cache %s; keep only the original YAML root to initialize ownership, or set DATABRICKS_BUNDLE_TMP to a separate empty directory", filepath.ToSlash(base))
		}
	}
	// The filename is the complete record, published atomically without hard links.
	// A file also keeps destroy's empty-directory cleanup from removing ownership
	// when the legacy target is named "entrypoints".
	if err := createLocalCacheRecord(filepath.Join(path, candidates[0])); err != nil {
		return "", err
	}
	return readLocalCacheOwner(path)
}

func createLocalCacheRecord(path string) error {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err == nil {
		return file.Close()
	}
	if errors.Is(err, os.ErrExist) {
		return nil
	}
	return err
}
