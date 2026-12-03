package skills

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/databricks/cli/internal/build"
	"github.com/databricks/cli/libs/env"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var t0 = time.Date(2026, 11, 26, 9, 0, 0, 0, time.UTC)

func fetchedAt(cat *Catalog, at time.Time) *Catalog {
	cat.FetchedAt = at
	return cat
}

func release(version string) *Catalog {
	return &Catalog{Version: version, Label: "test", Skills: []Skill{{Name: "alpha", Files: []string{"SKILL.md"}}}}
}

func TestCacheLatestIsNewestAndSkipsCorruptEntries(t *testing.T) {
	cache := &Cache{dir: t.TempDir()}
	_, ok := cache.Latest()
	assert.False(t, ok)

	// Each corrupt entry is newer than 2.0.0, so it wins unless its own skip
	// condition holds. The version-is-not-a-name case also fails the folder
	// check, so it does not isolate isName on its own.
	const newer = `"FetchedAt":"2026-11-26T12:00:00Z"`
	for _, c := range []struct{ name, folder, body string }{
		{"does not unmarshal", "3.0.0", `{"Version":"3.0.0",` + newer + `,"Skills":"not a list"}`},
		{"truncated", "4.0.0", `{"Version":"4.0.0",` + newer},
		{"version is not a name", "5.0.0", `{"Version":"../5.0.0",` + newer + `}`},
		{"version differs from folder", "6.0.0", `{"Version":"7.0.0",` + newer + `}`},
	} {
		t.Run(c.name, func(t *testing.T) {
			cache := &Cache{dir: t.TempDir()}
			require.NoError(t, cache.putCatalog(fetchedAt(release("1.0.0"), t0)))
			require.NoError(t, cache.putCatalog(fetchedAt(release("2.0.0"), t0.Add(time.Hour))))
			require.NoError(t, os.MkdirAll(filepath.Join(cache.dir, c.folder), 0o700))
			require.NoError(t, os.WriteFile(filepath.Join(cache.dir, c.folder, catalogFile), []byte(c.body), 0o600))

			latest, ok := cache.Latest()
			require.True(t, ok)
			assert.Equal(t, "2.0.0", latest.Version)
		})
	}
}

func TestCacheLatestBreaksTiesByVersion(t *testing.T) {
	cache := &Cache{dir: t.TempDir()}
	require.NoError(t, cache.putCatalog(fetchedAt(release("1.0.0"), t0)))
	require.NoError(t, cache.putCatalog(fetchedAt(release("2.0.0"), t0)))

	latest, ok := cache.Latest()
	require.True(t, ok)
	assert.Equal(t, "2.0.0", latest.Version)

	// Text order would put 9.0.0 after 10.0.0; semver puts 10.0.0 first.
	cache = &Cache{dir: t.TempDir()}
	require.NoError(t, cache.putCatalog(fetchedAt(release("9.0.0"), t0)))
	require.NoError(t, cache.putCatalog(fetchedAt(release("10.0.0"), t0)))
	latest, ok = cache.Latest()
	require.True(t, ok)
	assert.Equal(t, "10.0.0", latest.Version)
}

func TestCacheDoesNotStoreStale(t *testing.T) {
	cache := &Cache{dir: t.TempDir()}
	stale := fetchedAt(release("1.0.0"), t0)
	stale.Stale = true
	require.NoError(t, cache.putCatalog(stale))

	latest, ok := cache.Latest()
	require.True(t, ok)
	assert.False(t, latest.Stale, "a stored catalog never reads back as stale")
}

func TestCacheKeepsStoredReleaseAndNewestOther(t *testing.T) {
	dir := t.TempDir()
	cache := &Cache{dir: dir}
	require.NoError(t, cache.putCatalog(fetchedAt(release("2.0.0"), t0.Add(time.Hour))))
	require.NoError(t, cache.putCatalog(fetchedAt(release("3.0.0"), t0.Add(2*time.Hour))))

	// An older release is stored last. It is kept, and the newest other release
	// is kept with it, so the store holds two folders, not three.
	require.NoError(t, cache.putCatalog(fetchedAt(release("1.0.0"), t0)))

	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	assert.ElementsMatch(t, []string{"1.0.0", "3.0.0"}, names)
}

func TestCacheSameSchemaVersionKeyedByRelease(t *testing.T) {
	// Two releases whose manifests both say version "2" are two releases: each
	// file is read from its own release, never from the other's folder.
	cache := &Cache{dir: t.TempDir()}
	require.NoError(t, cache.putCatalog(fetchedAt(release("v0.2.56"), t0)))
	require.NoError(t, cache.writeFile("v0.2.56", "alpha", "SKILL.md", []byte("old")))
	require.NoError(t, cache.putCatalog(fetchedAt(release("v0.2.57"), t0.Add(time.Hour))))

	_, ok := cache.readFile("v0.2.57", "alpha", "SKILL.md")
	assert.False(t, ok, "a release with no cached file is a miss, not the previous release's file")
	require.NoError(t, cache.writeFile("v0.2.57", "alpha", "SKILL.md", []byte("new")))

	data, ok := cache.readFile("v0.2.57", "alpha", "SKILL.md")
	require.True(t, ok)
	assert.Equal(t, "new", string(data))
}

func TestCacheInterruptedWriteLeavesNoEntry(t *testing.T) {
	dir := t.TempDir()
	cache := &Cache{dir: dir}
	require.NoError(t, cache.putCatalog(fetchedAt(release("1.0.0"), t0)))

	// The rename that publishes the new entry fails when its path is a non-empty folder.
	blocked := filepath.Join(dir, "2.0.0", catalogFile)
	require.NoError(t, os.MkdirAll(filepath.Join(blocked, "x"), 0o700))
	require.Error(t, cache.putCatalog(fetchedAt(release("2.0.0"), t0.Add(time.Hour))))

	entries, err := os.ReadDir(filepath.Dir(blocked))
	require.NoError(t, err)
	for _, e := range entries {
		assert.NotContains(t, e.Name(), ".tmp", "no temp file is left behind")
	}
	latest, ok := cache.Latest()
	require.True(t, ok)
	assert.Equal(t, "1.0.0", latest.Version)
}

func TestCacheRemovesOlderVersions(t *testing.T) {
	dir := t.TempDir()
	cache := &Cache{dir: dir}
	require.NoError(t, cache.putCatalog(fetchedAt(release("1.0.0"), t0)))
	require.NoError(t, cache.writeFile("1.0.0", "alpha", "SKILL.md", []byte("old")))
	require.NoError(t, cache.putCatalog(fetchedAt(release("2.0.0"), t0.Add(time.Hour))))
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "0.5.0", "files"), 0o700))
	require.NoError(t, cache.putCatalog(fetchedAt(release("3.0.0"), t0.Add(2*time.Hour))))

	_, err := os.Stat(filepath.Join(dir, "1.0.0"))
	assert.ErrorIs(t, err, os.ErrNotExist, "the release before the previous one is removed with its files")
	_, err = os.Stat(filepath.Join(dir, "0.5.0"))
	assert.ErrorIs(t, err, os.ErrNotExist, "a folder with no readable catalog is removed")
	_, err = os.Stat(filepath.Join(dir, "2.0.0", catalogFile))
	assert.NoError(t, err, "the previous release is kept")
}

func TestCacheFilesAreKeyedByVersionAndStayInside(t *testing.T) {
	cache := &Cache{dir: t.TempDir()}

	require.NoError(t, cache.writeFile("1.0.0", "alpha", "references/guide.md", []byte("guide")))
	data, ok := cache.readFile("1.0.0", "alpha", "references/guide.md")
	require.True(t, ok)
	assert.Equal(t, "guide", string(data))
	_, ok = cache.readFile("2.0.0", "alpha", "references/guide.md")
	assert.False(t, ok)

	for _, c := range []struct{ version, skill, file string }{
		{"1.0.0", "..", "SKILL.md"},
		{"1.0.0", "a/b", "SKILL.md"},
		{"1.0.0", "alpha", "../../secret"},
		{"1.0.0", "alpha", "./SKILL.md"},
		{"1.0.0", "alpha", "references/../SKILL.md"},
		{"1.0.0", "alpha", "."},
		{"1.0.0", "alpha", `references\..\SKILL.md`},
		{"1.0.0", "alpha", `.\SKILL.md`},
		{"../1.0.0", "alpha", "SKILL.md"},
	} {
		assert.Error(t, cache.writeFile(c.version, c.skill, c.file, []byte("x")), "%+v", c)
		_, ok := cache.readFile(c.version, c.skill, c.file)
		assert.False(t, ok, "%+v", c)
	}
}

func TestNilCacheStoresNothing(t *testing.T) {
	var cache *Cache
	_, ok := cache.Latest()
	assert.False(t, ok)
	assert.NoError(t, cache.putCatalog(release("1.0.0")))
	assert.NoError(t, cache.writeFile("1.0.0", "alpha", "SKILL.md", []byte("x")))
	_, ok = cache.readFile("1.0.0", "alpha", "SKILL.md")
	assert.False(t, ok)
}

// newCacheTestCtx points the cache at a temporary folder, turns the feature on,
// and clears the pinned source variables, so a developer's shell cannot turn the cache off.
func newCacheTestCtx(t *testing.T) context.Context {
	ctx := env.Set(t.Context(), "DATABRICKS_CACHE_DIR", t.TempDir())
	ctx = env.Set(ctx, previewEnv, "1")
	ctx = env.Set(ctx, pinnedCacheEnv, "")
	ctx = env.Set(ctx, "DATABRICKS_CACHE_ENABLED", "true")
	ctx = env.Set(ctx, "DATABRICKS_SKILLS_PREVIEW", "true")
	ctx = env.Set(ctx, pinnedCacheEnv, "")
	ctx = env.Set(ctx, "DATABRICKS_SKILLS_REF", "")
	ctx = env.Set(ctx, "DATABRICKS_SKILLS_BASE_URL", "")
	return env.Set(ctx, "DATABRICKS_SKILLS_DIR", "")
}

func TestNewCacheOffWithoutPreview(t *testing.T) {
	ctx := env.Set(newCacheTestCtx(t), "DATABRICKS_SKILLS_PREVIEW", "")
	assert.Nil(t, NewCache(ctx), "the feature is off, so nothing is cached")
}

func TestNewCacheHonoursCacheEnabled(t *testing.T) {
	ctx := newCacheTestCtx(t)

	assert.Nil(t, NewCache(env.Set(ctx, "DATABRICKS_CACHE_ENABLED", "false")), "a disabled cache stores nothing")

	enabled := NewCache(env.Set(ctx, "DATABRICKS_CACHE_ENABLED", "true"))
	require.NotNil(t, enabled)
	assert.Equal(t, filepath.Join(env.Get(ctx, "DATABRICKS_CACHE_DIR"), build.GetInfo().GetSanitizedVersion(), "skills"), enabled.dir)
}

func TestNewCacheOffForPinnedSourceByDefault(t *testing.T) {
	ctx := newCacheTestCtx(t)
	assert.NotNil(t, NewCache(ctx))

	assert.Nil(t, NewCache(env.Set(ctx, "DATABRICKS_SKILLS_REF", "v1.0.0")), "a pinned ref stores nothing")
	assert.Nil(t, NewCache(env.Set(ctx, "DATABRICKS_SKILLS_BASE_URL", "http://localhost:8080")), "a custom base URL stores nothing")
	assert.Nil(t, NewCache(env.Set(ctx, "DATABRICKS_SKILLS_DIR", "testdata/release")), "a local folder stores nothing")
}

func TestNewCachePinnedSourceUsesItsOwnFolder(t *testing.T) {
	ctx := env.Set(newCacheTestCtx(t), pinnedCacheEnv, "true")
	defaultCache := NewCache(ctx)
	require.NotNil(t, defaultCache)
	defaultDir := defaultCache.dir

	ref := NewCache(env.Set(ctx, "DATABRICKS_SKILLS_REF", "v1.0.0"))
	require.NotNil(t, ref)
	mirror := NewCache(env.Set(ctx, "DATABRICKS_SKILLS_BASE_URL", "http://localhost:8080"))
	require.NotNil(t, mirror)
	again := NewCache(env.Set(ctx, "DATABRICKS_SKILLS_BASE_URL", "http://localhost:8080"))
	require.NotNil(t, again)
	assert.Equal(t, mirror.dir, again.dir, "the same source keeps its folder")

	assert.NotEqual(t, defaultDir, ref.dir, "a pinned ref never shares the release folder")
	assert.NotEqual(t, defaultDir, mirror.dir, "a mirror never shares the release folder")
	assert.NotEqual(t, ref.dir, mirror.dir, "each source has its own folder")

	both := NewCache(env.Set(env.Set(ctx, "DATABRICKS_SKILLS_REF", "v1.0.0"), "DATABRICKS_SKILLS_BASE_URL", "http://localhost:8080"))
	require.NotNil(t, both)
	assert.NotEqual(t, ref.dir, both.dir, "the base URL is part of the key")
	assert.NotEqual(t, mirror.dir, both.dir, "the ref is part of the key")

	// Each value of the ref and of the base URL has its own folder, and the CLI
	// version is part of the path.
	ref2 := NewCache(env.Set(ctx, "DATABRICKS_SKILLS_REF", "v2.0.0"))
	require.NotNil(t, ref2)
	assert.NotEqual(t, ref.dir, ref2.dir, "the ref value is part of the key")
	mirror2 := NewCache(env.Set(ctx, "DATABRICKS_SKILLS_BASE_URL", "http://localhost:9090"))
	require.NotNil(t, mirror2)
	assert.NotEqual(t, mirror.dir, mirror2.dir, "the base URL value is part of the key")
	assert.Equal(t, filepath.Join(env.Get(ctx, "DATABRICKS_CACHE_DIR"), build.GetInfo().GetSanitizedVersion(), pinnedDir, sourceKey(env.Set(ctx, "DATABRICKS_SKILLS_REF", "v1.0.0"))), ref.dir)

	local := env.Set(env.Set(ctx, "DATABRICKS_SKILLS_REF", "v1.0.0"), "DATABRICKS_SKILLS_DIR", "testdata/release")
	assert.Nil(t, NewCache(local), "a local folder stores nothing even with the pinned cache switch")

	off := env.Set(env.Set(ctx, "DATABRICKS_SKILLS_REF", "v1.0.0"), "DATABRICKS_CACHE_ENABLED", "false")
	assert.Nil(t, NewCache(off), "DATABRICKS_CACHE_ENABLED=false wins over the pinned cache switch")

	require.NoError(t, mirror.putCatalog(fetchedAt(release("1.0.0"), t0)))
	_, err := os.Stat(defaultDir)
	assert.ErrorIs(t, err, os.ErrNotExist, "a catalog from a pinned source leaves the release folder alone")
	latest, ok := mirror.Latest()
	require.True(t, ok)
	assert.Equal(t, "1.0.0", latest.Version)
}

// A test can cache a pinned source. Its folder is keyed by the source, so two
// sources never share one, and it stores catalogs only, since a pinned branch
// can change a file without changing the version.
func TestNewCachePinnedForTests(t *testing.T) {
	ctx := env.Set(newCacheTestCtx(t), pinnedCacheEnv, "1")
	plain := NewCache(ctx)
	one := NewCache(env.Set(ctx, "DATABRICKS_SKILLS_REF", "v1.0.0"))
	two := NewCache(env.Set(ctx, "DATABRICKS_SKILLS_REF", "v2.0.0"))
	trailing := NewCache(env.Set(env.Set(ctx, "DATABRICKS_SKILLS_BASE_URL", "http://localhost:8080/"), "DATABRICKS_SKILLS_REF", "v1.0.0"))
	require.NotNil(t, one)
	require.NotNil(t, two)
	require.NotNil(t, trailing)
	assert.NotEqual(t, one.dir, two.dir)
	assert.NotEqual(t, plain.dir, one.dir)

	require.NoError(t, one.putCatalog(fetchedAt(release("1.0.0"), t0)))
	require.NoError(t, one.writeFile("1.0.0", "alpha", "SKILL.md", []byte("body")))
	_, ok := one.Latest()
	assert.True(t, ok)
	_, ok = one.readFile("1.0.0", "alpha", "SKILL.md")
	assert.False(t, ok, "a pinned source's files are read again")
}

func TestCacheRejectsZeroFetchTime(t *testing.T) {
	c := &Cache{dir: t.TempDir()}
	require.Error(t, c.putCatalog(release("1.0.0")))
}

func TestCacheServesEmptyFile(t *testing.T) {
	// A release can ship an empty file, such as __init__.py. It is a hit, so it
	// is not fetched again on every read and still reads offline.
	c := &Cache{dir: t.TempDir()}
	require.NoError(t, c.writeFile("1.0.0", "alpha", "__init__.py", nil))
	data, ok := c.readFile("1.0.0", "alpha", "__init__.py")
	assert.True(t, ok)
	assert.Empty(t, data)
}

func TestNewCacheWithoutCacheFolderStoresNothing(t *testing.T) {
	// With no cache folder configured and no user cache dir, the cache is off
	// rather than an error, as in libs/cache.
	t.Setenv("HOME", "")
	t.Setenv("XDG_CACHE_HOME", "")
	t.Setenv("LOCALAPPDATA", "")
	ctx := env.Set(newCacheTestCtx(t), "DATABRICKS_CACHE_DIR", "")

	assert.Nil(t, NewCache(ctx))
}

func TestPutCatalogDoesNotStoreTheLabel(t *testing.T) {
	c := &Cache{dir: t.TempDir()}
	cat := fetchedAt(release("1.0.0"), t0)
	cat.Label = "http://user:secret@localhost:8080"
	require.NoError(t, c.putCatalog(cat))

	data, err := os.ReadFile(filepath.Join(c.dir, "1.0.0", catalogFile))
	require.NoError(t, err)
	assert.NotContains(t, string(data), "secret")
	assert.NotContains(t, string(data), "Label")
}

// Two releases whose manifests both say schema version "2" get two cache
// folders through the release source and the chain, named by their tags.
func TestChainSameSchemaVersionGetsOneFolderPerRelease(t *testing.T) {
	serveReleases(t, map[string]fs.FS{"v1.2.0": releaseWithSkillVersion("1.0.0"), "v1.3.0": releaseWithSkillVersion("1.0.0")})
	c := &Cache{dir: t.TempDir()}
	for i, ref := range []string{"v1.2.0", "v1.3.0"} {
		ctx := env.Set(t.Context(), "DATABRICKS_SKILLS_REF", ref)
		// An hour apart, so the first catalog is no longer fresh.
		at := t0.Add(time.Duration(i) * time.Hour)
		_, err := newChain(NewReleaseSource(), c, &fakeSource{}, func() time.Time { return at }).Catalog(ctx)
		require.NoError(t, err)
	}
	entries, err := os.ReadDir(c.dir)
	require.NoError(t, err)
	require.Len(t, entries, 2)
	assert.Equal(t, "1.2.0", entries[0].Name())
	assert.Equal(t, "1.3.0", entries[1].Name())
}

// With the release-layout value, a source pinned only by a base URL gets the
// release-version subfolders and file caching, isolated by source. A pinned ref does not.
func TestNewCacheReleaseLayoutForTests(t *testing.T) {
	ctx := env.Set(newCacheTestCtx(t), pinnedCacheEnv, releaseLayoutCache)
	plain := NewCache(ctx)
	require.NotNil(t, plain)

	mirror := NewCache(env.Set(ctx, "DATABRICKS_SKILLS_BASE_URL", "http://localhost:8080"))
	require.NotNil(t, mirror)
	assert.NotEqual(t, plain.dir, mirror.dir, "a mirror never shares the published release folder")
	require.NoError(t, mirror.writeFile("1.0.0", "alpha", "SKILL.md", []byte("body")))
	data, ok := mirror.readFile("1.0.0", "alpha", "SKILL.md")
	assert.True(t, ok)
	assert.Equal(t, "body", string(data), "files are cached")
	_, ok = plain.readFile("1.0.0", "alpha", "SKILL.md")
	assert.False(t, ok, "a published release never serves a test mirror's files")

	pinnedRef := NewCache(env.Set(ctx, "DATABRICKS_SKILLS_REF", "v1.0.0"))
	require.NotNil(t, pinnedRef)
	assert.NotEqual(t, plain.dir, pinnedRef.dir, "a pinned ref keeps its own folder")
	assert.True(t, pinnedRef.pinned)
}
