package skills

import (
	"context"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"
	"time"

	"github.com/databricks/cli/libs/env"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The folder is built with the host's separator, so on Windows the label is
// converted from a backslash path. On other hosts it is the same path.
func TestResolveWithDir(t *testing.T) {
	ctx := env.Set(t.Context(), "DATABRICKS_SKILLS_DIR", filepath.Join("testdata", "release"))
	src, err := Resolve(ctx)
	require.NoError(t, err)

	catalog, err := src.Catalog(ctx)
	require.NoError(t, err)
	assert.Equal(t, "1.2.0", catalog.Version)
	assert.Equal(t, "testdata/release", catalog.Label)
}

func TestLocalCatalogWithoutDirAndEmptyBundledCopy(t *testing.T) {
	t.Cleanup(SetBundledFSForTest(fstest.MapFS{}))
	catalog, err := LocalCatalog(env.Set(t.Context(), "DATABRICKS_SKILLS_DIR", ""))
	assert.NoError(t, err)
	assert.Nil(t, catalog)
}

// The acceptance fixture is the release that later acceptance tests point
// DATABRICKS_SKILLS_DIR at, so this checks that it stays a valid release.
func TestLocalCatalogFromAcceptanceFixture(t *testing.T) {
	dir := filepath.Join("..", "..", "acceptance", "cmd", "skills", "release")
	catalog, err := LocalCatalog(env.Set(t.Context(), "DATABRICKS_SKILLS_DIR", dir))
	require.NoError(t, err)
	require.Len(t, catalog.Skills, 4)
	assert.Equal(t, "demo-skill", catalog.Skills[0].Name)
	assert.Equal(t, "future-skill", catalog.Skills[1].Name)
	assert.Equal(t, "guide-skill", catalog.Skills[2].Name)
	assert.Equal(t, "preview-skill", catalog.Skills[3].Name)
}

func TestResolveWithoutDirServesBundledCopy(t *testing.T) {
	t.Cleanup(SetBundledFSForTest(os.DirFS("testdata/release")))
	ctx := offlineCtx(t)

	src, err := Resolve(ctx)
	require.NoError(t, err)

	catalog, err := src.Catalog(ctx)
	require.NoError(t, err)
	assert.Equal(t, BundledLabel, catalog.Label)
	assert.True(t, catalog.FetchedAt.IsZero())
}

func TestResolveDirWinsOverBundledCopy(t *testing.T) {
	t.Cleanup(SetBundledFSForTest(os.DirFS("testdata/release")))
	dir := filepath.Join("..", "..", "acceptance", "cmd", "skills", "release")
	ctx := env.Set(t.Context(), "DATABRICKS_SKILLS_DIR", dir)

	src, err := Resolve(ctx)
	require.NoError(t, err)

	catalog, err := src.Catalog(ctx)
	require.NoError(t, err)
	assert.NotEqual(t, BundledLabel, catalog.Label)
	assert.False(t, catalog.Stale)
}

func TestLocalCatalogWithoutDirReadsBundledCopy(t *testing.T) {
	t.Cleanup(SetBundledFSForTest(os.DirFS("testdata/release")))

	catalog, err := LocalCatalog(env.Set(t.Context(), "DATABRICKS_SKILLS_DIR", ""))
	require.NoError(t, err)
	require.NotNil(t, catalog)
	assert.Equal(t, BundledLabel, catalog.Label)
	assert.NotEmpty(t, catalog.Skills)
}

func offlineCtx(t *testing.T) context.Context {
	ctx := env.Set(t.Context(), dirEnv, "")
	ctx = env.Set(ctx, refEnv, "")
	ctx = env.Set(ctx, baseURLEnv, "http://127.0.0.1:1")
	ctx = env.Set(ctx, "DATABRICKS_FORCE_EMBEDDED_COMPAT", "true")
	return env.Set(ctx, "DATABRICKS_CACHE_DIR", t.TempDir())
}

func TestResolveServesTheReleaseAndFallsBackToTheBundledCopy(t *testing.T) {
	serveReleases(t, map[string]fs.FS{"v1.2.0": os.DirFS("testdata/release")})
	t.Setenv(refEnv, "v1.2.0")
	t.Setenv(dirEnv, "")
	// The bundled copy records its tag, so it can stand in for the live release.
	bundled := fstest.MapFS{
		"manifest.json":         {Data: []byte(`{"version": "2", "skills": {"alpha": {"version": "1", "files": ["SKILL.md"]}}}`)},
		"skills/alpha/SKILL.md": {Data: []byte("bundled")},
		BundledReleaseFile:      {Data: []byte("1.2.0\n")},
	}
	t.Cleanup(SetBundledFSForTest(bundled))

	src, err := Resolve(t.Context())
	require.NoError(t, err)
	cat, err := src.Catalog(t.Context())
	require.NoError(t, err)
	assert.False(t, cat.Stale)
	assert.Equal(t, "1.2.0", cat.Version)
}

// A run pinned to a release does not serve the bundled copy, which is another
// release, when the pinned one is unreachable.
func TestResolvePinnedRefDoesNotFallBackToBundledCopy(t *testing.T) {
	t.Cleanup(SetBundledFSForTest(os.DirFS("testdata/release")))
	ctx := env.Set(offlineCtx(t), refEnv, "v1.2.0")

	src, err := Resolve(ctx)
	require.NoError(t, err)
	_, err = src.Catalog(ctx)
	require.ErrorIs(t, err, ErrSourceUnreachable)
	assert.ErrorContains(t, err, "cannot get the skills")
}

func TestResolveUnreachableWithEmptyBundledCopyNamesTheCause(t *testing.T) {
	t.Cleanup(SetBundledFSForTest(fstest.MapFS{}))
	ctx := offlineCtx(t)
	src, err := Resolve(ctx)
	require.NoError(t, err)
	_, err = src.Catalog(ctx)
	require.ErrorIs(t, err, ErrSourceUnreachable)
	assert.ErrorContains(t, err, "cannot get the skills")
	assert.ErrorContains(t, err, "there is no cached or bundled copy to use instead")
	assert.NotContains(t, err.Error(), "bundled source")
}

// The bundled copy serves under a live-release catalog because its snapshot
// records the release tag, not the manifest's schema version.
func TestBundledSourceReportsRecordedReleaseTag(t *testing.T) {
	fsys := fstest.MapFS{
		"manifest.json":     {Data: []byte(`{"version": "2", "skills": {"a": {"version": "1", "files": ["SKILL.md"]}}}`)},
		"skills/a/SKILL.md": {Data: []byte("a")},
		BundledReleaseFile:  {Data: []byte("1.2.0\n")},
	}
	cat, err := newBundledSource(fsys).Catalog(t.Context())
	require.NoError(t, err)
	assert.Equal(t, "1.2.0", cat.Version)

	delete(fsys, BundledReleaseFile)
	cat, err = newBundledSource(fsys).Catalog(t.Context())
	require.NoError(t, err)
	assert.Equal(t, "2", cat.Version)
}

func TestLocalCatalogPrefersCacheThenBundledCopy(t *testing.T) {
	t.Cleanup(SetBundledFSForTest(os.DirFS("testdata/release")))
	ctx := env.Set(t.Context(), dirEnv, "")
	ctx = env.Set(ctx, refEnv, "")
	ctx = env.Set(ctx, baseURLEnv, "")
	ctx = env.Set(ctx, previewEnv, "1")
	ctx = env.Set(ctx, "DATABRICKS_CACHE_ENABLED", "true")
	ctx = env.Set(ctx, "DATABRICKS_CACHE_DIR", t.TempDir())

	cat, err := LocalCatalog(ctx)
	require.NoError(t, err)
	assert.Equal(t, BundledLabel, cat.Label)

	cached := NewCache(ctx)
	require.NoError(t, cached.putCatalog(fetchedAt(release("9.9.9"), t0)))
	cat, err = LocalCatalog(ctx)
	require.NoError(t, err)
	assert.Equal(t, "9.9.9", cat.Version)
	assert.Equal(t, cacheLabel, cat.Label)
}

func TestProvenanceLine(t *testing.T) {
	now := t0.Add(3 * time.Hour)
	cached := &Catalog{Label: cacheLabel, Version: "1.2.0", FetchedAt: t0, Stale: true, Reason: "the skills release could not be reached"}
	assert.Equal(t, "Skills come from cached copy (release 1.2.0, fetched 3h ago). "+
		"The live release was not used: the skills release could not be reached. The skills may be out of date.",
		ProvenanceLine(cached, now))

	// The bundled copy has no fetch time, so no age is named.
	bundled := &Catalog{Label: BundledLabel, Version: "1.2.0", Stale: true}
	assert.Equal(t, "Skills come from bundled copy (release 1.2.0). The skills may be out of date.", ProvenanceLine(bundled, now))
}

// A folder in DATABRICKS_SKILLS_DIR makes no network call.
func TestResolveDirMakesNoRequest(t *testing.T) {
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { requests++ }))
	t.Cleanup(server.Close)
	ctx := env.Set(t.Context(), baseURLEnv, server.URL)
	ctx = env.Set(ctx, dirEnv, filepath.Join("testdata", "release"))

	src, err := Resolve(ctx)
	require.NoError(t, err)
	_, err = src.Catalog(ctx)
	require.NoError(t, err)
	_, err = src.ReadFile(ctx, "alpha", "SKILL.md")
	require.NoError(t, err)
	assert.Zero(t, requests)
}

// Reading a file at a release looks up no latest release, so a command makes
// one lookup, for its catalog.
func TestReleaseSourceAtReadsWithoutLookingUpTheLatestRelease(t *testing.T) {
	serveReleases(t, map[string]fs.FS{"v1.2.0": os.DirFS("testdata/release")})
	t.Setenv(refEnv, "")
	lookups := 0
	prev := LatestSkillsReleaseRefFn
	LatestSkillsReleaseRefFn = func(context.Context) (string, error) { lookups++; return "v9.9.9", nil }
	t.Cleanup(func() { LatestSkillsReleaseRefFn = prev })

	data, err := NewReleaseSource().(releasePinner).At("1.2.0").ReadFile(t.Context(), "alpha", "SKILL.md")
	require.NoError(t, err)
	assert.NotEmpty(t, data)
	assert.Zero(t, lookups)
}

// A ref without the "v" names one directory for the catalog and the files, so
// a read must not look for the files under "v" + the version.
func TestResolveReadsFilesOfAPinnedRefWithoutV(t *testing.T) {
	serveReleases(t, map[string]fs.FS{"1.2.0": os.DirFS("testdata/release")})
	t.Setenv(refEnv, "1.2.0")
	t.Setenv(dirEnv, "")
	ctx := env.Set(t.Context(), "DATABRICKS_CACHE_DIR", t.TempDir())

	src, err := Resolve(ctx)
	require.NoError(t, err)
	_, err = src.Catalog(ctx)
	require.NoError(t, err)
	data, err := src.ReadFile(ctx, "alpha", "SKILL.md")
	require.NoError(t, err)
	assert.NotEmpty(t, data)
}

// A ref or base URL the user chose makes the catalog's skill names their own, so a read through Resolve never records
// one.
func TestResolveRecordsNoSkillNameForPinnedSource(t *testing.T) {
	tests := []struct {
		name, ref, baseURL string
	}{
		{name: "non-default ref", ref: "v1.2.0"},
		{name: "non-default base URL", baseURL: "http://127.0.0.1:1"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Cleanup(SetBundledFSForTest(os.DirFS("testdata/release")))
			if tc.ref != "" {
				serveReleases(t, map[string]fs.FS{"v1.2.0": os.DirFS("testdata/release")})
				tc.baseURL = os.Getenv(baseURLEnv)
			}
			ctx := env.Set(offlineCtx(t), refEnv, tc.ref)
			ctx = env.Set(ctx, baseURLEnv, tc.baseURL)
			ctx, rec := WithRecord(ctx)

			src, err := Resolve(ctx)
			require.NoError(t, err)
			_, err = src.ReadFile(ctx, "alpha", "SKILL.md")
			require.NoError(t, err)
			assert.Empty(t, rec.SkillName)
		})
	}
}

func TestPinnedSource(t *testing.T) {
	for _, tc := range []struct {
		name    string
		ref     string
		baseURL string
		want    bool
	}{
		{name: "published"},
		{name: "ref only", ref: "v1.2.0", want: true},
		{name: "base URL only", baseURL: "https://skills.test", want: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := env.Set(t.Context(), refEnv, tc.ref)
			ctx = env.Set(ctx, baseURLEnv, tc.baseURL)
			assert.Equal(t, tc.want, pinnedSource(ctx))
		})
	}
}
