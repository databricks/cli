package skills

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/databricks/cli/internal/build"
	"github.com/databricks/cli/libs/atomicfile"
	"github.com/databricks/cli/libs/cache"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/log"
	"golang.org/x/mod/semver"
)

const (
	catalogFile = "catalog.json"
	filesDir    = "files"

	// keptVersions is how many release versions are kept: the current and the previous one.
	keptVersions = 2
)

// Cache keeps skills releases on disk, one folder per release version. The key
// is Catalog.Version, so a source whose catalogs are cached must set it to the
// release tag. The manifest's own version is a schema version ("2" for every
// release), and two releases would then share a folder. A read of a file never
// asks the source again; a write replaces its file atomically, so a reader sees
// the old bytes or the new ones. A nil Cache stores nothing.
type Cache struct {
	dir string
	// pinned is set for a pinned source. Its catalogs are cached, but its files
	// are not: a pinned branch or mirror can change a file without changing the
	// version, so the file is read again.
	pinned bool
}

// pinnedCacheEnv turns the cache on for a pinned source, so a test that pins the
// source to a fake server has a cache to cover. Only tests set it. Unset, a
// pinned source stores nothing.
const pinnedCacheEnv = "DATABRICKS_SKILLS_TEST_PINNED_CACHE"

// releaseLayoutCache is the value of pinnedCacheEnv that gives a source pinned
// only by a base URL release-version folders with files cached. The source-keyed
// parent keeps test mirrors separate from published releases. A pinned ref
// still caches only catalogs.
const releaseLayoutCache = "release"

// pinnedDir is the folder, beside the release folder, with one folder in it for
// each pinned source.
const pinnedDir = "skills-pinned"

// NewCache returns the skills cache under the CLI's cache folder, beside the
// other caches of this CLI version (see libs/cache). It is off unless
// DATABRICKS_SKILLS_PREVIEW is set. DATABRICKS_CACHE_ENABLED=false turns it off,
// as it does for the other caches, and so does a cache folder that cannot be
// found. A local folder (DATABRICKS_SKILLS_DIR) always turns it off, since its
// files are not a release. A pinned source (a pinned ref or a custom base URL)
// stores nothing unless pinnedCacheEnv is set; then it stores catalogs in a
// folder keyed by the source, never in the published release folder. The
// returned nil Cache stores nothing. Tests that need file caching against a
// fake server set pinnedCacheEnv to releaseLayoutCache without pinning a ref.
func NewCache(ctx context.Context) *Cache {
	if !Enabled(ctx) {
		return nil
	}
	if enabled, ok := env.GetBool(ctx, "DATABRICKS_CACHE_ENABLED"); ok && !enabled {
		return nil
	}
	if env.Get(ctx, dirEnv) != "" {
		return nil
	}
	pinned := pinnedSource(ctx)
	testValue := env.Get(ctx, pinnedCacheEnv)
	releaseLayout := testValue == releaseLayoutCache && env.Get(ctx, refEnv) == ""
	if pinned && !envTrue(ctx, pinnedCacheEnv) && testValue != releaseLayoutCache {
		return nil
	}
	base, err := cache.BaseDir(ctx)
	if err != nil {
		log.Debugf(ctx, "[skills] cache disabled: %v", err)
		return nil
	}
	version := build.GetInfo().GetSanitizedVersion()
	if pinned {
		return &Cache{dir: filepath.Join(base, version, pinnedDir, sourceKey(ctx)), pinned: !releaseLayout}
	}
	return &Cache{dir: filepath.Join(base, version, "skills")}
}

// sourceKey names the folder of a pinned source: a hash of its ref and base
// URL, so two pinned sources never share a folder.
func sourceKey(ctx context.Context) string {
	key, _ := json.Marshal([]string{env.Get(ctx, refEnv), GetSkillsBaseURL(ctx)})
	sum := sha256.Sum256(key)
	return hex.EncodeToString(sum[:])
}

// Latest returns the cached catalog fetched most recently. It reads the disk only.
// It never sets Stale: the chain does, because only the chain knows whether a
// live read failed.
func (c *Cache) Latest() (*Catalog, bool) {
	if c == nil {
		return nil, false
	}
	cats := c.catalogs()
	if len(cats) == 0 {
		return nil, false
	}
	return cats[0], true
}

// putCatalog stores cat under its release version and keeps the release it
// stores plus the newest other release, which makes keptVersions in all. Every
// other folder is removed. Two processes may prune at once: a folder that one
// removes under a write by the other costs that write its entry, and the next
// read then misses. A miss is a live fetch, not a wrong answer.
func (c *Cache) putCatalog(cat *Catalog) error {
	if c == nil {
		return nil
	}
	if !isName(cat.Version) {
		return fmt.Errorf("cannot cache release version %q", cat.Version)
	}
	// A zero time sorts last, so the entry would never be the newest.
	if cat.FetchedAt.IsZero() {
		return errors.New("cannot cache a catalog with no fetch time")
	}
	data, err := json.Marshal(cat)
	if err != nil {
		return err
	}
	path := filepath.Join(c.dir, cat.Version, catalogFile)
	if err := atomicfile.Write(path, data, 0o600, atomicfile.MkDir(0o700)); err != nil {
		return err
	}
	// Keep the release just stored and the newest others with a readable
	// catalog, until keptVersions are kept. The stored release may be older than
	// others, so it is kept first, not counted among the newest ones.
	// One folder listing decides both what to keep and what to remove, so a
	// release another process stores meanwhile is not in it and is not removed.
	entries, _ := os.ReadDir(c.dir)
	keep := map[string]bool{cat.Version: true}
	for _, old := range readCatalogs(c.dir, entries) {
		if len(keep) == keptVersions {
			break
		}
		keep[old.Version] = true
	}
	for _, e := range entries {
		if !keep[e.Name()] {
			_ = os.RemoveAll(filepath.Join(c.dir, e.Name()))
		}
	}
	return nil
}

// catalogs returns the readable cached catalogs, newest first. An entry that
// does not parse, or whose release version is not the name of its folder, is
// skipped, so a corrupt entry is never served. Catalogs fetched at the same
// time are ordered by version, so the order does not depend on the folder scan.
func (c *Cache) catalogs() []*Catalog {
	entries, _ := os.ReadDir(c.dir)
	return readCatalogs(c.dir, entries)
}

// readCatalogs reads the catalogs of the release folders in entries. The order
// is by fetch time, not release version: a rollback to an older release must
// stay the newest entry. A clock that moved back is handled where a catalog is
// stored (storedCopy).
func readCatalogs(dir string, entries []os.DirEntry) []*Catalog {
	var cats []*Catalog
	for _, e := range entries {
		data, err := os.ReadFile(filepath.Join(dir, e.Name(), catalogFile))
		var cat Catalog
		if err != nil || json.Unmarshal(data, &cat) != nil || !isName(cat.Version) || cat.Version != e.Name() {
			continue
		}
		cats = append(cats, &cat)
	}
	slices.SortFunc(cats, func(a, b *Catalog) int {
		return cmp.Or(b.FetchedAt.Compare(a.FetchedAt), compareVersions(b.Version, a.Version))
	})
	return cats
}

// compareVersions orders release tags by semver, so 10.0.0 is newer than 9.0.0.
// semver ranks an invalid version below a valid one; only two invalid versions
// fall to text order.
func compareVersions(a, b string) int {
	va, vb := "v"+strings.TrimPrefix(a, "v"), "v"+strings.TrimPrefix(b, "v")
	return cmp.Or(semver.Compare(va, vb), strings.Compare(a, b))
}

// readFile returns the cached bytes of a file of a release version.
func (c *Cache) readFile(version, skill, file string) ([]byte, bool) {
	if c == nil || c.pinned || !cacheable(version, skill, file) {
		return nil, false
	}
	// writeFile publishes a file with a rename, so a process crash cannot leave
	// an empty file behind and an empty file is one the release ships (such as
	// __init__.py). The rename is not fsynced: a power loss right after a write
	// can still leave an empty file, which is then served for that release.
	data, err := os.ReadFile(c.filePath(version, skill, file))
	return data, err == nil
}

// writeFile stores the bytes of a file of a release version.
func (c *Cache) writeFile(version, skill, file string, data []byte) error {
	if c == nil || c.pinned {
		return nil
	}
	if !cacheable(version, skill, file) {
		return fmt.Errorf("cannot cache file %q of skill %q", file, skill)
	}
	return atomicfile.Write(c.filePath(version, skill, file), data, 0o600, atomicfile.MkDir(0o700))
}

func (c *Cache) filePath(version, skill, file string) string {
	return filepath.Join(c.dir, version, filesDir, skill, filepath.FromSlash(file))
}

// cacheable reports whether the names, which come from a source, stay inside
// the cache folder of their release. The file must be clean and slash-separated,
// and not ".", so that "./SKILL.md" is not cached under the name "SKILL.md" and
// "references\..\SKILL.md" does not share an entry with "SKILL.md" on Windows.
func cacheable(version, skill, file string) bool {
	return isName(version) && isName(skill) && !escapesDir(file) && path.Clean(file) == file &&
		file != "." && !strings.Contains(file, `\`)
}
