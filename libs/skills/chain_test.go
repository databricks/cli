package skills

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/databricks/cli/libs/env"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var errLiveDown = fmt.Errorf("connection refused: %w", ErrSourceUnreachable)

// fakeSource serves a fixed catalog and files, or fails, and counts its calls.
type fakeSource struct {
	catalog *Catalog
	files   map[string]string
	err     error
	readErr error
	calls   int
}

func (f *fakeSource) Catalog(context.Context) (*Catalog, error) {
	f.calls++
	if f.err != nil {
		return nil, f.err
	}
	if f.catalog == nil {
		return nil, fmt.Errorf("%w: no catalog", ErrSourceUnreachable)
	}
	cat := *f.catalog
	return &cat, nil
}

func (f *fakeSource) ReadFile(_ context.Context, skill, file string) ([]byte, error) {
	f.calls++
	if f.err != nil {
		return nil, f.err
	}
	if f.readErr != nil {
		return nil, f.readErr
	}
	data, ok := f.files[skill+"/"+file]
	if !ok {
		return nil, ErrUnknownFile
	}
	return []byte(data), nil
}

// newTestChain returns a chain with a temporary cache and a clock the test moves
// by changing *now.
func newTestChain(t *testing.T, live, bundled Source) (*chain, *time.Time) {
	t.Helper()
	now := t0
	cache := &Cache{dir: t.TempDir()}
	return newChain(live, cache, bundled, func() time.Time { return now }), &now
}

func TestChainLiveReachableIsCachedAndNotStale(t *testing.T) {
	c, now := newTestChain(t, &fakeSource{catalog: release("1.0.0")}, &fakeSource{catalog: release("0.9.0")})

	cat, err := c.Catalog(t.Context())
	require.NoError(t, err)
	assert.Equal(t, "1.0.0", cat.Version)
	assert.False(t, cat.Stale)
	assert.Equal(t, *now, cat.FetchedAt)

	cached, ok := c.cache.Latest()
	require.True(t, ok)
	assert.Equal(t, "1.0.0", cached.Version)
}

func TestChainFreshCacheMakesNoLiveCall(t *testing.T) {
	live := &fakeSource{catalog: release("1.0.0")}
	c, now := newTestChain(t, live, &fakeSource{})

	_, err := c.Catalog(t.Context())
	require.NoError(t, err)
	*now = now.Add(catalogFreshFor - time.Second)
	_, err = c.Catalog(t.Context())
	require.NoError(t, err)
	assert.Equal(t, 1, live.calls)

	*now = now.Add(2 * time.Second)
	_, err = c.Catalog(t.Context())
	require.NoError(t, err)
	assert.Equal(t, 2, live.calls, "after the window the live source is asked again")
}

func TestChainFreshCacheIsServedAsCacheAndNotStale(t *testing.T) {
	c, _ := newTestChain(t, &fakeSource{catalog: release("1.0.0")}, &fakeSource{})

	_, err := c.Catalog(t.Context())
	require.NoError(t, err)
	cat, err := c.Catalog(t.Context())
	require.NoError(t, err)
	assert.False(t, cat.Stale, "a fresh cached copy is not a fallback")
	assert.Equal(t, cacheLabel, cat.Label)
}

func TestChainLiveUnreachableWithWarmCacheIsStale(t *testing.T) {
	live := &fakeSource{catalog: release("1.0.0")}
	c, now := newTestChain(t, live, &fakeSource{catalog: release("0.9.0")})

	_, err := c.Catalog(t.Context())
	require.NoError(t, err)
	firstFetch := *now

	live.catalog, live.err = nil, errLiveDown
	*now = now.Add(30 * time.Minute)
	cat, err := c.Catalog(t.Context())
	require.NoError(t, err)
	assert.Equal(t, "1.0.0", cat.Version)
	assert.True(t, cat.Stale)
	assert.Equal(t, cacheLabel, cat.Label)
	assert.Equal(t, firstFetch, cat.FetchedAt, "the age is the time the cached copy was fetched")
}

func TestChainLiveUnreachableWithNoCacheUsesBundledAsStale(t *testing.T) {
	c, _ := newTestChain(t, &fakeSource{err: errLiveDown}, &fakeSource{catalog: release("0.9.0")})

	cat, err := c.Catalog(t.Context())
	require.NoError(t, err)
	assert.Equal(t, "0.9.0", cat.Version)
	assert.True(t, cat.Stale)
	_, ok := c.cache.Latest()
	assert.False(t, ok, "the bundled catalog is not cached")
}

func TestChainNothingAvailableNamesLiveFailure(t *testing.T) {
	c, _ := newTestChain(t, &fakeSource{err: errLiveDown}, &fakeSource{err: errors.New("no bundle")})

	_, err := c.Catalog(t.Context())
	require.ErrorIs(t, err, errLiveDown)
}

func TestChainCachedFileReadMakesNoLiveCall(t *testing.T) {
	live := &fakeSource{catalog: release("1.0.0"), files: map[string]string{"alpha/SKILL.md": "live body"}}
	c, now := newTestChain(t, live, &fakeSource{})

	_, err := c.Catalog(t.Context())
	require.NoError(t, err)
	data, err := c.ReadFile(t.Context(), "alpha", "SKILL.md")
	require.NoError(t, err)
	assert.Equal(t, "live body", string(data))
	calls := live.calls

	// The command's catalog was read once, so the cached file needs no live call.
	*now = now.Add(catalogFreshFor + time.Minute)
	data, err = c.ReadFile(t.Context(), "alpha", "SKILL.md")
	require.NoError(t, err)
	assert.Equal(t, "live body", string(data))
	assert.Equal(t, calls, live.calls, "a cached file read asks the live source for nothing")
}

func TestChainDoesNotCacheFilesOfAnUnportableSkill(t *testing.T) {
	// SKILL.md and skill.md name one file on a case-insensitive filesystem, so
	// the cache could return the other file's bytes.
	cat := &Catalog{Version: "1.0.0", Skills: []Skill{{Name: "alpha", Files: []string{"SKILL.md", "skill.md"}}}}
	live := &fakeSource{catalog: cat, files: map[string]string{"alpha/SKILL.md": "upper", "alpha/skill.md": "lower"}}
	c, _ := newTestChain(t, live, &fakeSource{})

	_, err := c.Catalog(t.Context())
	require.NoError(t, err)
	for range 2 {
		data, err := c.ReadFile(t.Context(), "alpha", "SKILL.md")
		require.NoError(t, err)
		assert.Equal(t, "upper", string(data))
	}
	_, cached := c.cache.readFile("1.0.0", "alpha", "SKILL.md")
	assert.False(t, cached, "the file of an unportable skill is not stored")
	assert.Equal(t, 3, live.calls, "the catalog is read once and each file read goes live")
}

// A file read without a Catalog call first still checks a stale cache against
// the live source, so a cached file is never served for an old release.
func TestChainReadFileChecksStaleCacheAgainstLive(t *testing.T) {
	live := &fakeSource{catalog: release("1.0.0"), files: map[string]string{"alpha/SKILL.md": "1.0.0 body"}}
	c, now := newTestChain(t, live, &fakeSource{})
	_, err := c.Catalog(t.Context())
	require.NoError(t, err)
	_, err = c.ReadFile(t.Context(), "alpha", "SKILL.md")
	require.NoError(t, err)

	fresh := newChain(live, c.cache, &fakeSource{}, func() time.Time { return *now })
	*now = now.Add(catalogFreshFor + time.Minute)
	live.catalog = release("2.0.0")
	live.files = map[string]string{"alpha/SKILL.md": "2.0.0 body"}
	data, err := fresh.ReadFile(t.Context(), "alpha", "SKILL.md")
	require.NoError(t, err)
	assert.Equal(t, "2.0.0 body", string(data))
}

func TestChainReadFileUnknownFileIsNotBundled(t *testing.T) {
	live := &fakeSource{catalog: release("1.0.0"), files: map[string]string{}}
	bundled := &fakeSource{catalog: release("1.0.0"), files: map[string]string{"alpha/SKILL.md": "bundled body"}}
	c, _ := newTestChain(t, live, bundled)

	_, err := c.ReadFile(t.Context(), "alpha", "SKILL.md")
	require.ErrorIs(t, err, ErrUnknownFile, "the live release does not list the file, so the bundled copy is not used")
}

func TestChainReadFileFallsBackToBundledWhenUnreachable(t *testing.T) {
	live := &fakeSource{catalog: release("1.0.0"), readErr: ErrSourceUnreachable}
	bundled := &fakeSource{catalog: release("1.0.0"), files: map[string]string{"alpha/SKILL.md": "bundled body"}}
	c, _ := newTestChain(t, live, bundled)

	data, err := c.ReadFile(t.Context(), "alpha", "SKILL.md")
	require.NoError(t, err)
	assert.Equal(t, "bundled body", string(data))
}

func TestChainReadFileServesOtherBundledReleaseWhenLiveIsDown(t *testing.T) {
	// A cached 1.0.0 catalog, live down, and a skill never read before: the
	// bundled 0.9.0 copy has it, and Served says the bytes are the bundled copy's.
	live := &fakeSource{catalog: release("1.0.0")}
	bundled := &fakeSource{catalog: release("0.9.0"), files: map[string]string{"alpha/SKILL.md": "bundled body"}}
	c, now := newTestChain(t, live, bundled)

	_, err := c.Catalog(t.Context())
	require.NoError(t, err)
	live.catalog, live.err = nil, errLiveDown
	*now = now.Add(30 * time.Minute)

	data, err := c.ReadFile(t.Context(), "alpha", "SKILL.md")
	require.NoError(t, err)
	assert.Equal(t, "bundled body", string(data))
	served := Served(c)
	require.NotNil(t, served)
	assert.Equal(t, "0.9.0", served.Version)
	assert.True(t, served.Stale)

	_, err = c.ReadFile(t.Context(), "alpha", "missing.md")
	require.ErrorIs(t, err, ErrSourceUnreachable, "a file the bundled copy lacks fails and keeps the live failure")
}

func TestChainCanceledCallerIsNotFallenBack(t *testing.T) {
	live := &fakeSource{catalog: release("1.0.0")}
	c, now := newTestChain(t, live, &fakeSource{catalog: release("0.9.0")})

	_, err := c.Catalog(t.Context())
	require.NoError(t, err)
	live.catalog, live.err = nil, errLiveDown
	*now = now.Add(30 * time.Minute)

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = c.Catalog(ctx)
	require.ErrorIs(t, err, ErrSourceUnreachable, "a canceled caller gets the live error, not the stale cache")
}

func TestChainCatalogThenReadFileIsCachedForOfflineReads(t *testing.T) {
	live := &fakeSource{catalog: release("1.0.0"), files: map[string]string{"alpha/SKILL.md": "live body"}}
	c, now := newTestChain(t, live, &fakeSource{catalog: release("0.9.0")})

	_, err := c.Catalog(t.Context())
	require.NoError(t, err)
	data, err := c.ReadFile(t.Context(), "alpha", "SKILL.md")
	require.NoError(t, err)
	assert.Equal(t, "live body", string(data))
	_, ok := c.cache.readFile("1.0.0", "alpha", "SKILL.md")
	require.True(t, ok, "the file is cached under the release the catalog came from")

	live.catalog, live.err = nil, errLiveDown
	*now = now.Add(30 * time.Minute)
	data, err = c.ReadFile(t.Context(), "alpha", "SKILL.md")
	require.NoError(t, err)
	assert.Equal(t, "live body", string(data), "offline, the cached file is served")
}

func TestChainReadFileNothingCachedFallsBackToBundled(t *testing.T) {
	live := &fakeSource{err: errLiveDown}
	bundled := &fakeSource{catalog: release("0.9.0"), files: map[string]string{"alpha/SKILL.md": "bundled body"}}
	c, _ := newTestChain(t, live, bundled)

	data, err := c.ReadFile(t.Context(), "alpha", "SKILL.md")
	require.NoError(t, err)
	assert.Equal(t, "bundled body", string(data), "offline with nothing cached, the bundled copy is served")
}

func TestChainFreshCacheUnreachableFileReadFallsBackToBundled(t *testing.T) {
	live := &fakeSource{catalog: release("1.0.0")}
	bundled := &fakeSource{catalog: release("1.0.0"), files: map[string]string{"alpha/SKILL.md": "bundled body"}}
	c, _ := newTestChain(t, live, bundled)

	_, err := c.Catalog(t.Context())
	require.NoError(t, err)
	live.readErr = errLiveDown
	data, err := c.ReadFile(t.Context(), "alpha", "SKILL.md")
	require.NoError(t, err)
	assert.Equal(t, "bundled body", string(data), "a fresh cached catalog does not change the fallback")
}

func TestChainNonUnreachableLiveErrorIsNotFallenBack(t *testing.T) {
	live := &fakeSource{catalog: release("1.0.0")}
	c, now := newTestChain(t, live, &fakeSource{catalog: release("0.9.0")})

	_, err := c.Catalog(t.Context())
	require.NoError(t, err)
	live.catalog, live.err = nil, errors.New("bad manifest")
	*now = now.Add(time.Hour)
	_, err = c.Catalog(t.Context())
	require.ErrorContains(t, err, "bad manifest", "only an unreachable live source falls back")
}

func TestChainFutureFetchedAtIsNotFresh(t *testing.T) {
	live := &fakeSource{catalog: release("1.0.0")}
	c, now := newTestChain(t, live, &fakeSource{})

	_, err := c.Catalog(t.Context())
	require.NoError(t, err)
	// The clock moved back, so the cached catalog is in the future.
	*now = now.Add(-time.Hour)
	_, err = c.Catalog(t.Context())
	require.NoError(t, err)
	assert.Equal(t, 2, live.calls, "a catalog fetched in the future is not fresh")
}

// pinnableSource is a live source that can read one release, as the release
// source can.
type pinnableSource struct {
	releases map[string]map[string]string
	latest   string
}

func (p *pinnableSource) Catalog(context.Context) (*Catalog, error) { return release(p.latest), nil }

func (p *pinnableSource) ReadFile(ctx context.Context, skill, file string) ([]byte, error) {
	return p.At(p.latest).ReadFile(ctx, skill, file)
}

func (p *pinnableSource) At(version string) Source {
	return &fakeSource{catalog: release(version), files: p.releases[version]}
}

// A command reads its files at the release of the catalog it served, even when
// the live source has moved on and removed the file.
func TestChainReadFileReadsAtServedRelease(t *testing.T) {
	live := &pinnableSource{latest: "1.0.0", releases: map[string]map[string]string{
		"1.0.0": {"alpha/SKILL.md": "1.0.0 body"},
		"2.0.0": {},
	}}
	c, now := newTestChain(t, live, &fakeSource{})
	_, err := c.Catalog(t.Context())
	require.NoError(t, err)

	*now = now.Add(time.Minute)
	live.latest = "2.0.0"
	data, err := c.ReadFile(t.Context(), "alpha", "SKILL.md")
	require.NoError(t, err, "the file the newer release removed is still read at the served release")
	assert.Equal(t, "1.0.0 body", string(data))
	_, ok := c.cache.readFile("1.0.0", "alpha", "SKILL.md")
	assert.True(t, ok, "the file is cached under the release it was read at")
}

func TestChainFallsBackToBundledReadWhenLiveFileIsUnreachable(t *testing.T) {
	live := &fakeSource{catalog: release("1.0.0"), readErr: errLiveDown}
	bundled := &fakeSource{catalog: release("1.0.0"), files: map[string]string{"alpha/SKILL.md": "bundled body"}}
	c, _ := newTestChain(t, live, bundled)

	cat, err := c.Catalog(t.Context())
	require.NoError(t, err)
	assert.False(t, cat.Stale)
	data, err := c.ReadFile(t.Context(), "alpha", "SKILL.md")
	require.NoError(t, err)
	assert.Equal(t, "bundled body", string(data))
	served := Served(c)
	require.NotNil(t, served)
	assert.True(t, served.Stale, "the bytes came from a copy the command did not print")
	assert.NotEmpty(t, served.Reason)
}

func TestChainFallsBackOnRefusedConnection(t *testing.T) {
	ctx := env.Set(t.Context(), baseURLEnv, "http://127.0.0.1:1")
	ctx = env.Set(ctx, refEnv, "v1.0.0")
	bundled := &fakeSource{catalog: release("1.0.0")}
	c, _ := newTestChain(t, NewReleaseSource(), bundled)

	cat, err := c.Catalog(ctx)
	require.NoError(t, err)
	assert.True(t, cat.Stale)
	assert.Contains(t, cat.Reason, "could not be reached")
}

func TestChainLiveStaleCatalogIsNotServedAsFresh(t *testing.T) {
	live := &fakeSource{catalog: release("1.0.0")}
	live.catalog.Stale = true
	c, _ := newTestChain(t, live, &fakeSource{})

	_, err := c.Catalog(t.Context())
	require.NoError(t, err)
	_, err = c.Catalog(t.Context())
	require.NoError(t, err)
	assert.Equal(t, 2, live.calls, "a stale live catalog is not cached, so the next call reaches live again")
}

func TestChainCacheWriteFailureIsIgnored(t *testing.T) {
	// A cache folder under a regular file cannot be created, so every write fails.
	blocker := filepath.Join(t.TempDir(), "file")
	require.NoError(t, os.WriteFile(blocker, nil, 0o600))
	live := &fakeSource{catalog: release("1.0.0"), files: map[string]string{"alpha/SKILL.md": "live body"}}
	c := newChain(live, &Cache{dir: filepath.Join(blocker, "skills")}, &fakeSource{}, func() time.Time { return t0 })

	cat, err := c.Catalog(t.Context())
	require.NoError(t, err)
	assert.Equal(t, "1.0.0", cat.Version)
	data, err := c.ReadFile(t.Context(), "alpha", "SKILL.md")
	require.NoError(t, err)
	assert.Equal(t, "live body", string(data))
}

func TestChainReadsLiveWhenCacheHoldsAnAliasedFile(t *testing.T) {
	// On a case-insensitive filesystem a cached SKILL.md also answers for
	// skill.md. Seed the cache the way that would leave it, and check the reads
	// go live.
	tests := map[string]struct {
		files []string
		file  string
		want  string
	}{
		"unportable skill":    {files: []string{"SKILL.md", "skill.md"}, file: "SKILL.md", want: "upper"},
		"unlisted file":       {files: []string{"SKILL.md"}, file: "SKILL.md.", want: ""},
		"unlisted case alias": {files: []string{"SKILL.md"}, file: "skill.md", want: ""},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			cat := &Catalog{Version: "1.0.0", Skills: []Skill{{Name: "alpha", Files: tc.files}}}
			live := &fakeSource{catalog: cat, files: map[string]string{"alpha/SKILL.md": "upper"}}
			c, _ := newTestChain(t, live, &fakeSource{})
			_, err := c.Catalog(t.Context())
			require.NoError(t, err)
			require.NoError(t, c.cache.writeFile("1.0.0", "alpha", tc.file, []byte("cached alias")))

			data, err := c.ReadFile(t.Context(), "alpha", tc.file)
			if tc.want == "" {
				require.ErrorIs(t, err, ErrUnknownFile)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, string(data))
		})
	}
}

func TestChainRolledBackReleaseIsServedAsLatest(t *testing.T) {
	// The compatibility data can roll the CLI back to an older release. The
	// release fetched last is the one to serve, even with a newer one cached.
	live := &fakeSource{catalog: release("2.0.0")}
	c, now := newTestChain(t, live, &fakeSource{})
	_, err := c.Catalog(t.Context())
	require.NoError(t, err)

	*now = now.Add(catalogFreshFor + time.Minute)
	live.catalog = release("1.0.0")
	cat, err := c.Catalog(t.Context())
	require.NoError(t, err)
	assert.Equal(t, "1.0.0", cat.Version)

	live.err = errLiveDown
	*now = now.Add(catalogFreshFor + time.Minute)
	cat, err = c.Catalog(t.Context())
	require.NoError(t, err)
	assert.Equal(t, "1.0.0", cat.Version, "the unreachable fallback is the rolled-back release")
	assert.True(t, cat.Stale)
}

func TestChainClockMovedBackKeepsNewestRelease(t *testing.T) {
	live := &fakeSource{catalog: release("1.0.0")}
	c, now := newTestChain(t, live, &fakeSource{})

	_, err := c.Catalog(t.Context())
	require.NoError(t, err)
	// The clock moved back an hour, and live now serves 2.0.0.
	*now = t0.Add(-time.Hour)
	live.catalog = release("2.0.0")
	cat, err := c.Catalog(t.Context())
	require.NoError(t, err)
	assert.Equal(t, "2.0.0", cat.Version)

	cached, ok := c.cache.Latest()
	require.True(t, ok)
	assert.Equal(t, "2.0.0", cached.Version, "the newer release stays the newest cached one")
}

func TestChainClockMovedBackKeepsNewestReleaseWhenVersionsSortAsStrings(t *testing.T) {
	// The write after the clock moved back must stay the newest entry, whichever release version sorts higher.
	live := &fakeSource{catalog: release("0.2.9")}
	c, now := newTestChain(t, live, &fakeSource{})

	_, err := c.Catalog(t.Context())
	require.NoError(t, err)
	*now = t0.Add(-time.Hour)
	live.catalog = release("0.2.10")
	_, err = c.Catalog(t.Context())
	require.NoError(t, err)

	cached, ok := c.cache.Latest()
	require.True(t, ok)
	assert.Equal(t, "0.2.10", cached.Version, "the newer release is stored after the older one, whatever the version order")
}

func TestChainLiveStaleCatalogStillReadsFileLive(t *testing.T) {
	// A live source that is itself a cache can report Stale with no error. Its files are still read live.
	live := &fakeSource{catalog: &Catalog{Version: "1.0.0", Stale: true}, files: map[string]string{"alpha/SKILL.md": "live body"}}
	c, _ := newTestChain(t, live, &fakeSource{catalog: release("0.9.0"), files: map[string]string{"alpha/SKILL.md": "bundled body"}})

	data, err := c.ReadFile(t.Context(), "alpha", "SKILL.md")
	require.NoError(t, err)
	assert.Equal(t, "live body", string(data))
}

func TestChainStaleLiveCatalogYieldsToTheCachedCopy(t *testing.T) {
	// The live source read a fallback release because the latest could not be
	// looked up. A cached copy, which may be a newer release, is served instead.
	live := &fakeSource{catalog: &Catalog{Version: "0.2.50", Stale: true, Reason: "lookup failed"}}
	c, now := newTestChain(t, live, &fakeSource{})
	require.NoError(t, c.cache.putCatalog(fetchedAt(release("0.2.58"), t0)))
	*now = t0.Add(catalogFreshFor + time.Minute)

	cat, err := c.Catalog(t.Context())
	require.NoError(t, err)
	assert.Equal(t, "0.2.58", cat.Version)
	assert.True(t, cat.Stale)
	assert.Equal(t, "lookup failed", cat.Reason)
	latest, _ := c.cache.Latest()
	assert.Equal(t, "0.2.58", latest.Version, "the fallback release is not cached")
}

func TestChainLiveStaleCatalogIsNotCached(t *testing.T) {
	live := &fakeSource{catalog: &Catalog{Version: "1.0.0", Stale: true}}
	c, _ := newTestChain(t, live, &fakeSource{})

	cat, err := c.Catalog(t.Context())
	require.NoError(t, err)
	assert.True(t, cat.Stale)
	assert.True(t, cat.FetchedAt.IsZero(), "a stale live catalog is not stamped as fetched now")
	cached, _ := c.cache.Latest()
	assert.Nil(t, cached, "a stale live catalog is not stored")

	_, err = c.Catalog(t.Context())
	require.NoError(t, err)
	assert.Equal(t, 2, live.calls, "a stale live catalog is not served as fresh from the cache")
}

func TestChainNilCacheReadsLive(t *testing.T) {
	live := &fakeSource{catalog: release("1.0.0"), files: map[string]string{"alpha/SKILL.md": "live body"}}
	c := newChain(live, nil, &fakeSource{}, func() time.Time { return t0 })

	cat, err := c.Catalog(t.Context())
	require.NoError(t, err)
	assert.False(t, cat.Stale)
	data, err := c.ReadFile(t.Context(), "alpha", "SKILL.md")
	require.NoError(t, err)
	assert.Equal(t, "live body", string(data))
}
