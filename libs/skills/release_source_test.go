package skills

import (
	"context"
	"errors"
	"io/fs"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/databricks/cli/libs/retry"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// serveRelease points the release source at h, a server that answers as the
// release v1.2.0 under the base URL.
func serveRelease(t *testing.T, h http.Handler) {
	t.Helper()
	server := httptest.NewServer(h)
	t.Cleanup(server.Close)
	t.Setenv("DATABRICKS_SKILLS_BASE_URL", server.URL)
	t.Setenv("DATABRICKS_SKILLS_REF", "v1.2.0")
}

// serveReleaseFS serves fsys as the release v1.2.0.
func serveReleaseFS(t *testing.T, fsys fs.FS) {
	t.Helper()
	serveReleases(t, map[string]fs.FS{"v1.2.0": fsys})
	t.Setenv("DATABRICKS_SKILLS_REF", "v1.2.0")
}

func TestReleaseSourceCatalog(t *testing.T) {
	// The fixture manifest says 1.2.0, so a different tag shows the tag is used.
	serveReleases(t, map[string]fs.FS{"v3.4.5": os.DirFS("testdata/release")})
	t.Setenv("DATABRICKS_SKILLS_REF", "v3.4.5")

	catalog, err := NewReleaseSource().Catalog(t.Context())
	require.NoError(t, err)
	assert.Equal(t, "3.4.5", catalog.Version)
	assert.False(t, catalog.Stale)
	assert.Equal(t, "Use the catalog before you read a skill.\n", lf(catalog.Rules))
	require.Len(t, catalog.Skills, 2)
	assert.Equal(t, "alpha", catalog.Skills[0].Name)
	assert.Equal(t, []string{"SKILL.md", "references/guide.md"}, catalog.Skills[0].Files)
	assert.Equal(t, "beta", catalog.Skills[1].Name)
	assert.True(t, catalog.Skills[1].Experimental)
}

func TestReleaseSourceReadFile(t *testing.T) {
	serveReleaseFS(t, os.DirFS("testdata/release"))
	src := NewReleaseSource()

	data, err := src.ReadFile(t.Context(), "alpha", "references/guide.md")
	require.NoError(t, err)
	assert.Equal(t, "# Guide\n\nRead this for details.\n", lf(string(data)))

	// An experimental skill is read from its repo_dir.
	data, err = src.ReadFile(t.Context(), "beta", "SKILL.md")
	require.NoError(t, err)
	assert.Contains(t, string(data), "# Beta")
}

func TestReleaseSourceUnknownSkillAndFile(t *testing.T) {
	serveReleaseFS(t, os.DirFS("testdata/release"))
	src := NewReleaseSource()

	_, err := src.ReadFile(t.Context(), "missing", "SKILL.md")
	assert.ErrorIs(t, err, ErrUnknownSkill)

	_, err = src.ReadFile(t.Context(), "alpha", "missing.md")
	assert.ErrorIs(t, err, ErrUnknownFile)
}

func TestReleaseSourceReadsFileNamesWithReservedCharacters(t *testing.T) {
	serveReleaseFS(t, fstest.MapFS{
		"manifest.json":                       {Data: []byte(`{"version": "1.2.0", "skills": {"gamma": {"version": "1.0.0", "files": ["references/C#-guide.md", "what?.md"]}}}`)},
		"skills/gamma/references/C#-guide.md": {Data: []byte("# C#\n")},
		"skills/gamma/what?.md":               {Data: []byte("# Query\n")},
	})
	src := NewReleaseSource()

	data, err := src.ReadFile(t.Context(), "gamma", "references/C#-guide.md")
	require.NoError(t, err)
	assert.Equal(t, "# C#\n", string(data))

	data, err = src.ReadFile(t.Context(), "gamma", "what?.md")
	require.NoError(t, err)
	assert.Equal(t, "# Query\n", string(data))
}

func TestReleaseSourceServerErrorIsUnreachable(t *testing.T) {
	// The fetch client retries a 5xx; shorten its pauses.
	t.Setenv(retry.IntervalMsVariable, "1")
	serveRelease(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))

	_, err := NewReleaseSource().Catalog(t.Context())
	assert.ErrorIs(t, err, ErrSourceUnreachable)
	// The mark is added once, not once per layer that reports the failure.
	assert.Equal(t, 1, strings.Count(err.Error(), ErrSourceUnreachable.Error()), err.Error())
}

func TestReleaseSourceNotFoundIsNotUnreachable(t *testing.T) {
	// A missing manifest, such as a ref that names no release, is not a
	// source that cannot be reached: a caller that falls back must not hide it.
	serveRelease(t, http.NotFoundHandler())

	_, err := NewReleaseSource().Catalog(t.Context())
	assert.ErrorIs(t, err, fs.ErrNotExist)
	assert.NotErrorIs(t, err, ErrSourceUnreachable)
	// The message names the file, and so the ref, that is missing.
	assert.ErrorContains(t, err, "/v1.2.0/manifest.json")

	// A file the manifest lists but the release lacks is missing, too.
	serveReleaseFS(t, fstest.MapFS{
		"manifest.json":         {Data: []byte(`{"version": "1.2.0", "skills": {"alpha": {"version": "1.0.0", "files": ["SKILL.md", "references/gone.md"]}}}`)},
		"skills/alpha/SKILL.md": {Data: []byte("# Alpha\n")},
	})

	_, err = NewReleaseSource().ReadFile(t.Context(), "alpha", "references/gone.md")
	assert.ErrorIs(t, err, fs.ErrNotExist)
	assert.NotErrorIs(t, err, ErrSourceUnreachable)
	assert.ErrorContains(t, err, "/v1.2.0/skills/alpha/references/gone.md")
}

func TestReleaseSourceCallerCancelIsNotUnreachable(t *testing.T) {
	// A cancel by the caller, such as Ctrl-C, is not a source that cannot be
	// reached. A fallback caller that checks ErrSourceUnreachable must not move
	// on to another source after it.
	serveReleaseFS(t, os.DirFS("testdata/release"))
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	_, err := NewReleaseSource().Catalog(ctx)
	assert.ErrorIs(t, err, context.Canceled)
	assert.NotErrorIs(t, err, ErrSourceUnreachable)

	_, err = NewReleaseSource().ReadFile(ctx, "alpha", "SKILL.md")
	assert.ErrorIs(t, err, context.Canceled)
	assert.NotErrorIs(t, err, ErrSourceUnreachable)
}

func TestReleaseSourceLatestReleaseLookupFailureIsUnreachable(t *testing.T) {
	// Without a pinned ref, the release is the latest one, which is looked up.
	// A cached compatibility manifest that tracks latest keeps the test from
	// reading a pinned version, and so from the network.
	withCompatManifest(t, `{"appkit": "0.24.0", "skills": "latest"}`)
	// A failed lookup falls back to a release, read from a server that refuses
	// connections here, so the source is unreachable either way.
	server := httptest.NewServer(http.NotFoundHandler())
	t.Setenv("DATABRICKS_SKILLS_BASE_URL", server.URL)
	server.Close()

	tests := map[string]func(context.Context) (string, error){
		"lookup fails": func(context.Context) (string, error) {
			return "", errors.New("HTTP 403")
		},
		"lookup hangs": func(ctx context.Context) (string, error) {
			// Answer only once the source's timeout ends the call.
			<-ctx.Done()
			return "", ctx.Err()
		},
	}
	for name, lookup := range tests {
		t.Run(name, func(t *testing.T) {
			LatestSkillsReleaseRefFn = lookup

			ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
			defer cancel()
			_, err := NewReleaseSource().Catalog(ctx)
			assert.ErrorIs(t, err, ErrSourceUnreachable)
		})
	}
}

func TestReleaseSourceReadsFallbackWhenLatestLookupFails(t *testing.T) {
	// The cached compatibility manifest tracks latest with v1.2.0 as the
	// release to fall back to.
	withCompatManifest(t, `{"appkit": "0.24.0", "skills": "1.2.0", "use_latest": true}`)
	LatestSkillsReleaseRefFn = func(context.Context) (string, error) {
		return "", errors.New("HTTP 403")
	}
	server := httptest.NewServer(http.StripPrefix("/v1.2.0/", http.FileServer(http.FS(os.DirFS("testdata/release")))))
	t.Cleanup(server.Close)
	t.Setenv("DATABRICKS_SKILLS_BASE_URL", server.URL)

	catalog, err := NewReleaseSource().Catalog(t.Context())
	require.NoError(t, err)
	assert.Equal(t, "1.2.0", catalog.Version)
	// The fallback can be older than the current release, so a chain must not
	// cache it as fresh.
	assert.True(t, catalog.Stale)
}

func TestReleaseSourceDeadlineIsUnreachable(t *testing.T) {
	serveRelease(t, http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		// Answer only once the client gives up, so the caller's deadline is what
		// ends the call.
		<-r.Context().Done()
	}))

	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	_, err := NewReleaseSource().ReadFile(ctx, "alpha", "SKILL.md")
	assert.ErrorIs(t, err, ErrSourceUnreachable)
}

func TestReleaseSourceRefusedConnectionIsUnreachable(t *testing.T) {
	server := httptest.NewServer(http.NotFoundHandler())
	url := server.URL
	server.Close()
	t.Setenv("DATABRICKS_SKILLS_BASE_URL", url)
	t.Setenv("DATABRICKS_SKILLS_REF", "v1.2.0")

	_, err := NewReleaseSource().Catalog(t.Context())
	assert.ErrorIs(t, err, ErrSourceUnreachable)
}

func TestReleaseSourceOversizedManifestIsTooLarge(t *testing.T) {
	// The body is past the cap and would parse as JSON if it were read whole, so
	// the refusal comes from the size check.
	body := strings.Repeat(" ", MaxFetchBodySize) + "{}"
	serveReleaseFS(t, fstest.MapFS{"manifest.json": {Data: []byte(body)}})

	_, err := NewReleaseSource().Catalog(t.Context())
	assert.ErrorIs(t, err, ErrManifestTooLarge)
	assert.NotErrorIs(t, err, ErrSourceUnreachable)

	_, err = NewReleaseSource().ReadFile(t.Context(), "alpha", "SKILL.md")
	assert.ErrorIs(t, err, ErrManifestTooLarge)
}

func TestReleaseSourceRejectsManifestPathsOutsideRelease(t *testing.T) {
	tests := []struct {
		name     string
		manifest string
	}{
		{
			name:     "file outside the skill directory",
			manifest: `{"version": "1.2.0", "skills": {"alpha": {"version": "1.0.0", "files": ["../../.bashrc"]}}}`,
		},
		{
			name:     "repo_dir outside the release",
			manifest: `{"version": "1.2.0", "skills": {"alpha": {"version": "1.0.0", "files": ["SKILL.md"], "repo_dir": "../skills"}}}`,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			serveReleaseFS(t, fstest.MapFS{"manifest.json": {Data: []byte(tc.manifest)}})

			_, err := NewReleaseSource().Catalog(t.Context())
			assert.ErrorIs(t, err, ErrUnsafeManifestPath)

			_, err = NewReleaseSource().ReadFile(t.Context(), "alpha", "SKILL.md")
			assert.ErrorIs(t, err, ErrUnsafeManifestPath)
		})
	}
}

// serveReleases serves one tree per release tag under the base URL.
func serveReleases(t *testing.T, releases map[string]fs.FS) {
	t.Helper()
	mux := http.NewServeMux()
	for tag, fsys := range releases {
		mux.Handle("/"+tag+"/", http.StripPrefix("/"+tag+"/", http.FileServer(http.FS(fsys))))
	}
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	t.Setenv("DATABRICKS_SKILLS_BASE_URL", server.URL)
}

func releaseWithSkillVersion(skillVersion string) fs.FS {
	return fstest.MapFS{
		"manifest.json":     {Data: []byte(`{"version": "2", "skills": {"a": {"version": "` + skillVersion + `", "files": ["SKILL.md"]}}}`)},
		"skills/a/SKILL.md": {Data: []byte("# A\n")},
	}
}

func TestReleaseSourceVersionIsReleaseTagNotManifestVersion(t *testing.T) {
	serveReleases(t, map[string]fs.FS{"v1.2.0": releaseWithSkillVersion("1.0.0"), "v1.3.0": releaseWithSkillVersion("1.1.0")})

	t.Setenv("DATABRICKS_SKILLS_REF", "v1.2.0")
	first, err := NewReleaseSource().Catalog(t.Context())
	require.NoError(t, err)

	t.Setenv("DATABRICKS_SKILLS_REF", "v1.3.0")
	second, err := NewReleaseSource().Catalog(t.Context())
	require.NoError(t, err)

	assert.Equal(t, "1.2.0", first.Version)
	assert.Equal(t, "1.3.0", second.Version)
}

func TestReleaseSourceVersionDropsLeadingV(t *testing.T) {
	release := releaseWithSkillVersion("1.0.0")
	tests := map[string]string{
		"v1.2.0":         "1.2.0",
		"v1.2.3+build.1": "1.2.3+build.1",
		"v1.2.3-rc.1":    "1.2.3-rc.1",
		"v1.2.3+":        "v1.2.3+",
		"1.2.0":          "1.2.0",
		"vendor-fix":     "vendor-fix",
		"v2":             "v2",
	}
	releases := map[string]fs.FS{}
	for ref := range tests {
		releases[ref] = release
	}
	serveReleases(t, releases)

	for ref, want := range tests {
		t.Run(ref, func(t *testing.T) {
			t.Setenv("DATABRICKS_SKILLS_REF", ref)
			catalog, err := NewReleaseSource().Catalog(t.Context())
			require.NoError(t, err)
			assert.Equal(t, want, catalog.Version)
		})
	}
}

func TestRedactUserinfo(t *testing.T) {
	assert.Equal(t, "https://mirror.test/v1.2.3", redactUserinfo("https://user:secret@mirror.test/v1.2.3"))
	assert.Equal(t, "https://mirror.test/v1.2.3", redactUserinfo("https://user@mirror.test/v1.2.3"))
	assert.Equal(t, "https://mirror.test/v1.2.3", redactUserinfo("https://mirror.test/v1.2.3"))
	assert.Equal(t, "not a url\x7f", redactUserinfo("not a url\x7f"))
}

// A command that reads the catalog and then a file fetches the manifest once:
// the file read reuses the manifest the catalog call validated.
func TestReleaseSourceFileReadReusesTheCatalogManifest(t *testing.T) {
	manifests := 0
	files := http.StripPrefix("/v1.2.0/", http.FileServer(http.FS(os.DirFS("testdata/release"))))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/manifest.json") {
			manifests++
		}
		files.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	t.Setenv("DATABRICKS_SKILLS_BASE_URL", server.URL)
	t.Setenv("DATABRICKS_SKILLS_REF", "v1.2.0")

	src := NewReleaseSource()
	cat, err := src.Catalog(t.Context())
	require.NoError(t, err)
	require.NotEmpty(t, cat.Skills)
	name := cat.Skills[0].Name

	_, err = src.(releasePinner).At(cat.Version).ReadFile(t.Context(), name, "SKILL.md")
	require.NoError(t, err)
	_, err = src.ReadFile(t.Context(), name, "SKILL.md")
	require.NoError(t, err)
	assert.Equal(t, 1, manifests, "the catalog call fetched the manifest and the file reads reused it")

	// A new source, as for the next command, reads the manifest again.
	_, err = NewReleaseSource().ReadFile(t.Context(), name, "SKILL.md")
	require.NoError(t, err)
	assert.Equal(t, 2, manifests)
}

func TestReleaseSourceRetriesA503(t *testing.T) {
	t.Setenv(retry.IntervalMsVariable, "1")
	files := http.StripPrefix("/v1.2.0/", http.FileServer(http.FS(os.DirFS("testdata/release"))))
	requests := 0
	serveRelease(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/manifest.json") {
			requests++
		}
		if requests == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		files.ServeHTTP(w, r)
	}))

	_, err := NewReleaseSource().Catalog(t.Context())
	require.NoError(t, err)
	assert.Equal(t, 2, requests, "the manifest is fetched again after the 503")
}

func TestChainReportsRepeated503sWithinTheBudget(t *testing.T) {
	// Real pauses of 1s and 2s: the budget leaves room for the first with a wide margin for a
	// stalled runner, and never for the second, so the chain gets the 503.
	setLiveBudget(t, 2500*time.Millisecond, 2500*time.Millisecond)
	serveRelease(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	c, _ := newTestChain(t, NewReleaseSource(), &fakeSource{catalog: release("1.0.0")})

	start := time.Now()
	cat, err := c.Catalog(t.Context())
	require.NoError(t, err)
	assert.True(t, cat.Stale)
	assert.Equal(t, "HTTP 503 from the skills release", cat.Reason)
	assert.Less(t, time.Since(start), liveBudget)
}

// warmChain returns a chain whose cache holds the release served by the files of testdata/release,
// fetched long enough ago that the next call tries live again. Storing a handler in fail makes the
// server answer with it instead. The handler runs on the server's goroutines, so both are atomic.
func warmChain(t *testing.T) (c *chain, manifestRequests *atomic.Int32, fail *atomic.Pointer[http.HandlerFunc]) {
	t.Helper()
	files := http.StripPrefix("/v1.2.0/", http.FileServer(http.FS(os.DirFS("testdata/release"))))
	manifestRequests = new(atomic.Int32)
	fail = new(atomic.Pointer[http.HandlerFunc])
	serveRelease(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/manifest.json") {
			manifestRequests.Add(1)
		}
		if h := fail.Load(); h != nil {
			(*h)(w, r)
			return
		}
		files.ServeHTTP(w, r)
	}))
	c, now := newTestChain(t, NewReleaseSource(), &fakeSource{catalog: release("1.0.0")})
	_, err := c.Catalog(t.Context())
	require.NoError(t, err)
	*now = now.Add(30 * time.Minute)
	manifestRequests.Store(0)
	return c, manifestRequests, fail
}

func failWith(fail *atomic.Pointer[http.HandlerFunc], h http.HandlerFunc) { fail.Store(&h) }

func TestChainWithWarmCacheRetriesA503OnceWithinTheBudget(t *testing.T) {
	// Real pauses of 1s and 2s. Once the server has answered, the budget leaves room for the first
	// with a wide margin for a stalled runner, and never for the second.
	setLiveBudget(t, 900*time.Millisecond, 2500*time.Millisecond)
	c, manifestRequests, fail := warmChain(t)
	failWith(fail, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusServiceUnavailable) })

	start := time.Now()
	cat, err := c.Catalog(t.Context())
	require.NoError(t, err)
	assert.True(t, cat.Stale)
	assert.Equal(t, cacheLabel, cat.Label)
	assert.Equal(t, "HTTP 503 from the skills release", cat.Reason)
	assert.Equal(t, int32(2), manifestRequests.Load())
	assert.Less(t, time.Since(start), liveBudget)
}

func TestChainWithWarmCacheReportsAResetBeforeTheFirstByte(t *testing.T) {
	// The server never answers, so the 1s pause would outlast the first-answer wait: no retry. The
	// wait is widened from 300ms so that a stalled runner doesn't hit it first.
	setLiveBudget(t, 900*time.Millisecond, 5*time.Second)
	c, manifestRequests, fail := warmChain(t)
	failWith(fail, func(w http.ResponseWriter, _ *http.Request) {
		conn, _, err := w.(http.Hijacker).Hijack()
		if err == nil {
			_ = conn.(*net.TCPConn).SetLinger(0)
			conn.Close()
		}
	})

	start := time.Now()
	cat, err := c.Catalog(t.Context())
	require.NoError(t, err)
	assert.True(t, cat.Stale)
	assert.Equal(t, cacheLabel, cat.Label)
	assert.Equal(t, "the skills release could not be reached", cat.Reason)
	// net/http resends a GET once by itself when a reused keep-alive connection breaks before the
	// answer; RetryPublicReads adds no attempt of its own.
	assert.Equal(t, int32(2), manifestRequests.Load())
	assert.Less(t, time.Since(start), liveFirstAnswerWait)
}
