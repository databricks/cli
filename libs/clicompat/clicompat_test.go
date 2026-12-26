package clicompat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/databricks/cli/internal/build"
	"github.com/databricks/cli/internal/testutil"
	"github.com/databricks/cli/libs/env"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/mod/semver"
)

// roundTripFunc adapts a function into an http.RoundTripper.
type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

// redirectToServer replaces the package-level httpClient with one whose
// transport rewrites every request URL to point at srv.
func redirectToServer(t *testing.T, srv *httptest.Server) {
	t.Helper()
	orig := httpClient
	httpClient = &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			target, _ := url.Parse(srv.URL)
			req.URL.Scheme = target.Scheme
			req.URL.Host = target.Host
			return http.DefaultTransport.RoundTrip(req)
		}),
	}
	t.Cleanup(func() { httpClient = orig })
}

// testContext returns a context with an isolated cache directory so tests don't
// share cached manifests. The cache switches are pinned to their defaults, so a
// developer's shell cannot change what the tests read.
func testContext(t *testing.T) context.Context {
	t.Helper()
	ctx := env.Set(t.Context(), "DATABRICKS_CACHE_DIR", t.TempDir())
	ctx = env.Set(ctx, "DATABRICKS_CACHE_ENABLED", "true")
	return env.Set(ctx, "DATABRICKS_FORCE_EMBEDDED_COMPAT", "false")
}

// --- Resolve tests ---

// TestResolve_Ranges verifies range-based resolution. Each versioned entry
// defines a range floor: it applies to that CLI version and all versions above
// it up to (but not including) the next entry. Dev builds use the highest
// versioned entry. The manifest uses distinct appkit values so assertions are
// unambiguous.
func TestResolve_Ranges(t *testing.T) {
	m := Manifest{
		"0.296.0": {AppKit: "0.27.0", AgentSkills: "0.1.5"},
		"0.290.0": {AppKit: "0.24.0", AgentSkills: "0.1.4"},
		"0.280.0": {AppKit: "0.20.0", AgentSkills: "0.1.0"},
	}

	tests := []struct {
		name       string
		cliVersion string
		wantAppKit string
		wantSkills string
	}{
		{"exact match at range floor", "0.280.0", "0.20.0", "0.1.0"},
		{"mid-range", "0.285.0", "0.20.0", "0.1.0"},
		{"just below next range", "0.289.9", "0.20.0", "0.1.0"},
		{"exact match mid entry", "0.290.0", "0.24.0", "0.1.4"},
		{"between mid and top", "0.293.0", "0.24.0", "0.1.4"},
		{"exact match highest", "0.296.0", "0.27.0", "0.1.5"},
		{"newer than all entries uses highest", "0.300.0", "0.27.0", "0.1.5"},
		{"older than all entries uses lowest", "0.270.0", "0.20.0", "0.1.0"},
		{"dev build uses highest", "0.0.0-dev+abc123", "0.27.0", "0.1.5"},
		{"bare dev uses highest", "0.0.0-dev", "0.27.0", "0.1.5"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			entry, err := Resolve(m, tc.cliVersion)
			require.NoError(t, err)
			assert.Equal(t, tc.wantAppKit, entry.AppKit)
			assert.Equal(t, tc.wantSkills, entry.AgentSkills)
		})
	}
}

func TestResolve_EmptyManifest(t *testing.T) {
	m := Manifest{}
	_, err := Resolve(m, "0.296.0")
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "empty compatibility manifest")
}

// --- FetchManifest tests ---

func TestFetchManifest_RemoteSuccess(t *testing.T) {
	ctx := testContext(t)
	want := Manifest{
		"0.296.0": {AppKit: "0.99.0", AgentSkills: "0.9.9"},
	}
	body, _ := json.Marshal(want)

	var called bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		_, _ = w.Write(body)
	}))
	defer srv.Close()
	redirectToServer(t, srv)

	result, err := FetchManifest(ctx)
	require.NoError(t, err)
	assert.True(t, called, "test server should have been called")
	assert.Equal(t, "0.99.0", result["0.296.0"].AppKit)
}

func TestFetchManifest_RemoteFailFallsBackToEmbedded(t *testing.T) {
	ctx := testContext(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()
	redirectToServer(t, srv)

	// No local cache exists, so should fall back to embedded manifest.
	result, err := FetchManifest(ctx)
	require.NoError(t, err)

	// Verify it returned the embedded manifest values.
	embedded, _ := parseManifest(build.CLICompatManifestJSON)
	assert.Equal(t, embedded["0.300.0"].AppKit, result["0.300.0"].AppKit)
}

func TestFetchManifest_RemoteFailFallsBackToStaleCache(t *testing.T) {
	ctx := testContext(t)

	// Pre-populate the local cache with a manifest that is 2 hours old, so stale.
	writeCachedManifestFile(t, ctx, `{"0.296.0": {"appkit": "0.88.0", "skills": "0.8.8"}}`, time.Now().Add(-2*time.Hour))

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()
	redirectToServer(t, srv)

	result, err := FetchManifest(ctx)
	require.NoError(t, err)
	// Should return the stale cached manifest, not the embedded one.
	assert.Equal(t, "0.88.0", result["0.296.0"].AppKit)
}

func TestFetchManifest_RemoteSuccessWritesLocalCache(t *testing.T) {
	ctx := testContext(t)
	want := Manifest{
		"0.296.0": {AppKit: "0.99.0", AgentSkills: "0.9.9"},
	}
	body, _ := json.Marshal(want)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(body)
	}))
	defer srv.Close()
	redirectToServer(t, srv)

	_, err := FetchManifest(ctx)
	require.NoError(t, err)

	// Verify the local cache was written.
	localPath := manifestLocalPath(ctx)
	_, statErr := os.Stat(localPath)
	assert.NoError(t, statErr, "local cache file should exist after successful fetch")
}

func TestFetchManifest_CacheHit(t *testing.T) {
	ctx := testContext(t)
	want := Manifest{
		"0.296.0": {AppKit: "0.99.0", AgentSkills: "0.9.9"},
	}
	body, _ := json.Marshal(want)

	var callCount atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		callCount.Add(1)
		_, _ = w.Write(body)
	}))
	defer srv.Close()
	redirectToServer(t, srv)

	// First call: populates cache.
	result1, err := FetchManifest(ctx)
	require.NoError(t, err)
	assert.Equal(t, "0.99.0", result1["0.296.0"].AppKit)

	// Second call: should come from cache, not hitting the server again.
	result2, err := FetchManifest(ctx)
	require.NoError(t, err)
	assert.Equal(t, "0.99.0", result2["0.296.0"].AppKit)

	assert.Equal(t, int32(1), callCount.Load(), "server should only be called once; second call should be a cache hit")
}

func TestFetchManifest_FutureModTimeIsStale(t *testing.T) {
	// A cache file with a mod time in the future (clock skew, a restored
	// backup) has a negative age. It must not count as fresh, or the machine
	// does not see a manifest change until its clock passes that mod time.
	ctx := testContext(t)
	writeCachedManifestFile(t, ctx, `{"0.296.0": {"appkit": "0.88.0", "skills": "0.8.8"}}`, time.Now().Add(time.Hour))

	var callCount atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		callCount.Add(1)
		_, _ = w.Write([]byte(`{"0.296.0": {"appkit": "0.99.0", "skills": "0.9.9"}}`))
	}))
	defer srv.Close()
	redirectToServer(t, srv)

	result, err := FetchManifest(ctx)
	require.NoError(t, err)
	assert.Equal(t, "0.99.0", result["0.296.0"].AppKit)
	assert.Equal(t, int32(1), callCount.Load())

	// The fetch rewrote the cache with a current mod time, so the next call is a hit.
	result, err = FetchManifest(ctx)
	require.NoError(t, err)
	assert.Equal(t, "0.99.0", result["0.296.0"].AppKit)
	assert.Equal(t, int32(1), callCount.Load())
}

func TestFetchManifest_RetryOnTransientError(t *testing.T) {
	ctx := testContext(t)
	want := Manifest{
		"0.296.0": {AppKit: "0.99.0", AgentSkills: "0.9.9"},
	}
	body, _ := json.Marshal(want)

	var callCount atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := callCount.Add(1)
		if n == 1 {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		_, _ = w.Write(body)
	}))
	defer srv.Close()
	redirectToServer(t, srv)

	result, err := FetchManifest(ctx)
	require.NoError(t, err)
	assert.Equal(t, "0.99.0", result["0.296.0"].AppKit)
	assert.Equal(t, int32(2), callCount.Load(), "should have retried after first failure")
}

// --- parseManifest tests ---

func TestParseManifest_Valid(t *testing.T) {
	data := `{"0.296.0":{"appkit":"0.27.0","skills":"0.1.5"}}`
	m, err := parseManifest([]byte(data))
	require.NoError(t, err)
	assert.Equal(t, "0.27.0", m["0.296.0"].AppKit)
}

func TestParseManifest_InvalidJSON(t *testing.T) {
	_, err := parseManifest([]byte("not json"))
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "invalid manifest JSON")
}

func TestParseManifest_Empty(t *testing.T) {
	_, err := parseManifest([]byte("{}"))
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "empty compatibility manifest")
}

// --- resolveEntry tests ---

func TestResolveEntry_RemoteSuccess(t *testing.T) {
	ctx := testContext(t)
	want := Manifest{
		"0.296.0": {AppKit: "0.99.0", AgentSkills: "0.9.9"},
	}
	body, _ := json.Marshal(want)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(body)
	}))
	defer srv.Close()
	redirectToServer(t, srv)

	entry, err := resolveEntry(ctx, "0.296.0")
	require.NoError(t, err)
	assert.Equal(t, "0.99.0", entry.AppKit)
	assert.Equal(t, "0.9.9", entry.AgentSkills)
}

func TestResolveEntry_RemoteFailUsesEmbedded(t *testing.T) {
	ctx := testContext(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()
	redirectToServer(t, srv)

	// Should succeed via the embedded manifest fallback.
	entry, err := resolveEntry(ctx, "0.0.0-dev+test")
	require.NoError(t, err)
	assert.NotEmpty(t, entry.AppKit)
}

func TestResolveAgentSkills(t *testing.T) {
	tests := []struct {
		name     string
		manifest string
		want     AgentSkills
	}{
		{name: "pinned", manifest: `{"0.0.0":{"appkit":"0.84.0","skills":"0.2.30"}}`, want: AgentSkills{Version: "0.2.30"}},
		{name: "latest sentinel", manifest: `{"0.0.0":{"appkit":"0.84.0","skills":"latest"}}`, want: AgentSkills{TrackLatest: true}},
		{name: "use_latest with a fallback pin", manifest: `{"0.0.0":{"appkit":"0.84.0","skills":"0.2.30","use_latest":true}}`, want: AgentSkills{Version: "0.2.30", TrackLatest: true}},
		{name: "pin that may downgrade", manifest: `{"0.0.0":{"appkit":"0.84.0","skills":"0.2.30","allow_downgrade":true}}`, want: AgentSkills{Version: "0.2.30", AllowDowngrade: true}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ctx := testContext(t)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write([]byte(tc.manifest))
			}))
			defer srv.Close()
			redirectToServer(t, srv)

			sel, err := ResolveAgentSkills(ctx)
			require.NoError(t, err)
			assert.Equal(t, tc.want, sel)
		})
	}
}

func TestNewestRelease(t *testing.T) {
	assert.Empty(t, NewestRelease())
	assert.Empty(t, NewestRelease("", "latest", "main"))
	assert.Equal(t, "v0.2.47", NewestRelease("0.2.30", "0.2.47", ""))
	assert.Equal(t, "v0.2.47", NewestRelease("v0.2.30", "0.2.47"), "releases may be given with or without the v")
	assert.Equal(t, "v9.9.8", NewestRelease("0.2.47", "latest", "v9.9.8"))
}

func TestResolveAutoInstall(t *testing.T) {
	manifest := `{
		"1.20.0": {"appkit": "0.84.0", "skills": "0.2.30"},
		"1.30.0": {"appkit": "0.84.0", "skills": "0.2.30", "auto_install": true}
	}`
	tests := []struct {
		cliVersion string
		want       bool
	}{
		{cliVersion: "1.25.0", want: false},
		{cliVersion: "1.30.0", want: true},
		{cliVersion: "1.31.2", want: true},
	}
	for _, tc := range tests {
		t.Run(tc.cliVersion, func(t *testing.T) {
			ctx := testContext(t)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write([]byte(manifest))
			}))
			defer srv.Close()
			redirectToServer(t, srv)

			got, err := ResolveAutoInstall(ctx, tc.cliVersion)
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestResolveAutoInstallFailsOnTheEmbeddedFallback(t *testing.T) {
	ctx := testContext(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()
	redirectToServer(t, srv)

	// Neither the remote nor a cached manifest is there: the gate is unknown,
	// not off.
	_, err := ResolveAutoInstall(ctx, "1.30.0")
	assert.Error(t, err)
}

// TestManifestTurnsAutoInstallOnFrom1300 checks that auto_install is on from
// CLI 1.30.0, the first release whose automatic install has a time budget and
// resumes an interrupted attempt, and off for every older CLI. The remote
// manifest is this same file on main, so moving that boundary is a launch
// decision: change this test in the PR that makes it.
func TestManifestTurnsAutoInstallOnFrom1300(t *testing.T) {
	m, err := parseManifest(build.CLICompatManifestJSON)
	require.NoError(t, err)
	for version, entry := range m {
		on := semver.Compare("v"+version, "v1.30.0") >= 0
		assert.Equal(t, on, entry.AutoInstall, "auto_install for the %s entry", version)
	}
	for _, version := range []string{"1.29.0", "1.29.5"} {
		entry, err := Resolve(m, version)
		require.NoError(t, err)
		assert.False(t, entry.AutoInstall, "auto_install is on for CLI %s", version)
	}
	for _, version := range []string{"1.30.0", "1.31.2"} {
		entry, err := Resolve(m, version)
		require.NoError(t, err)
		assert.True(t, entry.AutoInstall, "auto_install is off for CLI %s", version)
	}
}

// --- ResolveEmbeddedAppKitVersion ---

func TestResolveEmbeddedAppKitVersion(t *testing.T) {
	v, err := ResolveEmbeddedAppKitVersion()
	require.NoError(t, err)
	assert.NotEmpty(t, v, "embedded manifest should resolve an appkit version")
	assert.True(t, semver.IsValid("v"+v), "embedded resolved version should be valid semver")
}

func TestResolveEmbeddedAgentSkillsVersion(t *testing.T) {
	var m Manifest
	require.NoError(t, json.Unmarshal(build.CLICompatManifestJSON, &m))
	// The newest range's fallback is its pin or, once it tracks latest, the
	// newer of its pin and the release known at build time. Read from the
	// manifest so routine bumps need no test changes.
	newest := m[sortedVersions(m)[0]]
	wantNewest := newest.AgentSkills
	if newest.UseLatest {
		wantNewest = strings.TrimPrefix(NewestRelease(newest.AgentSkills, build.AgentSkillsFallbackVersion()), "v")
	}
	for _, tc := range []struct {
		version string
		want    string
	}{
		{version: "1.0.0", want: "0.2.10"},
		{version: "1.22.0", want: "0.2.32"},
		{version: "1.22.1", want: "0.2.32"},
		{version: "1.23.0", want: wantNewest},
		{version: "1.26.0", want: wantNewest},
		{version: "0.0.0-dev+test", want: wantNewest},
	} {
		t.Run(tc.version, func(t *testing.T) {
			original := build.GetInfo().Version
			build.SetBuildVersion(tc.version)
			t.Cleanup(func() { build.SetBuildVersion(original) })

			v, err := ResolveEmbeddedAgentSkillsVersion()
			require.NoError(t, err)
			assert.Equal(t, tc.want, v)
		})
	}
}

// --- Embedded manifest validation (replaces AppKit TS validator) ---

func TestEmbeddedManifest_IsWellFormed(t *testing.T) {
	m, err := parseManifest(build.CLICompatManifestJSON)
	require.NoError(t, err, "embedded manifest must be valid JSON")
	require.NotEmpty(t, m, "embedded manifest must have at least one entry")

	// All keys must be valid semver.
	var keys []string
	for k := range m {
		assert.True(t, semver.IsValid("v"+k), "key %q must be valid semver", k)
		keys = append(keys, k)
	}

	// Sort to get deterministic order from map iteration.
	slices.SortFunc(keys, func(a, b string) int {
		return semver.Compare("v"+a, "v"+b)
	})

	// The published manifest must stay valid for every released CLI: CLIs
	// before 1.6.0 reject the whole manifest when any entry uses the "latest"
	// sentinel. A range tracks latest with "use_latest" next to its pin.
	for _, k := range keys {
		assert.True(t, semver.IsValid("v"+m[k].AgentSkills),
			"entry %q must pin a skills release, not %q", k, m[k].AgentSkills)
	}

	// The newest range covers current and future CLIs, which track the latest
	// skills release. A bump that adds a range must keep "use_latest" on it.
	// A rollback of a bad skills release pins the range with allow_downgrade
	// instead (internal/build/README.md), so it passes too.
	newest := keys[len(keys)-1]
	assert.True(t, m[newest].UseLatest || m[newest].AllowDowngrade,
		"the newest entry %q must set use_latest, or allow_downgrade to roll back a bad skills release", newest)

	// Keys must be in ascending semver order.
	for i := 1; i < len(keys); i++ {
		cmp := semver.Compare("v"+keys[i-1], "v"+keys[i])
		assert.LessOrEqual(t, cmp, 0,
			"keys must be in ascending order: %s should come before %s",
			keys[i-1], keys[i])
	}
}

// --- Local cache helpers ---

func TestManifestLocalPath(t *testing.T) {
	ctx := env.Set(t.Context(), "DATABRICKS_CACHE_DIR", "/tmp/test-cache")
	path := manifestLocalPath(ctx)
	assert.Equal(t, filepath.Join("/tmp/test-cache", localManifestFile), path)
}

func TestReadWriteLocalManifest(t *testing.T) {
	ctx := testContext(t)
	data := []byte(`{"0.300.0": {"appkit": "0.50.0", "skills": "0.5.0", "skills_hints": true, "field_of_a_newer_cli": true}}`)

	path := manifestLocalPath(ctx)
	writeLocalManifest(ctx, path, data)

	cached, err := readLocalManifest(path)
	require.NoError(t, err)
	assert.Equal(t, "0.50.0", cached.manifest["0.300.0"].AppKit)
	assert.True(t, cached.manifest["0.300.0"].SkillsHints)
	assert.True(t, cached.isFresh(cacheTTL), "just-written file should be fresh")
	// Every later CLI version on a machine shares this cache, so a field this
	// CLI does not know must survive for a newer CLI that reads it.
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, data, raw, "the cache keeps the manifest as fetched")
}

// --- IsNotFoundError tests ---

func TestIsNotFoundError(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{name: "nil", err: nil, want: false},
		{name: "unrelated error", err: errors.New("connection refused"), want: false},
		{name: "sentinel ErrNotFound", err: ErrNotFound, want: true},
		{name: "wrapped ErrNotFound", err: fmt.Errorf("fetching: %w", ErrNotFound), want: true},
		{name: "HTTPStatusError 404", err: &HTTPStatusError{StatusCode: 404}, want: true},
		{name: "wrapped HTTPStatusError 404", err: fmt.Errorf("fetch failed: %w", &HTTPStatusError{StatusCode: 404}), want: true},
		{name: "HTTPStatusError 500", err: &HTTPStatusError{StatusCode: 500}, want: false},
		{name: "HTTPStatusError 403", err: &HTTPStatusError{StatusCode: 403}, want: false},
		{name: "git not found", err: errors.New("Remote branch template-v99 not found in upstream origin"), want: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, IsNotFoundError(tc.err))
		})
	}
}

// --- parseManifest entry validation tests ---

func TestParseManifest_EmptyAppKit(t *testing.T) {
	data := `{"0.296.0":{"appkit":"","skills":"0.1.5"}}`
	_, err := parseManifest([]byte(data))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "empty appkit version")
}

func TestParseManifest_EmptySkills(t *testing.T) {
	data := `{"0.296.0":{"appkit":"0.27.0","skills":""}}`
	_, err := parseManifest([]byte(data))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "empty skills version")
}

func TestParseManifest_InvalidAppKitSemver(t *testing.T) {
	data := `{"0.296.0":{"appkit":"not-semver","skills":"0.1.5"}}`
	_, err := parseManifest([]byte(data))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "invalid appkit version")
}

func TestParseManifest_InvalidSkillsSemver(t *testing.T) {
	data := `{"0.296.0":{"appkit":"0.27.0","skills":"abc"}}`
	_, err := parseManifest([]byte(data))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "invalid skills version")
}

func TestParseManifest_InvalidKey(t *testing.T) {
	data := `{"not-semver":{"appkit":"0.27.0","skills":"0.1.5"}}`
	_, err := parseManifest([]byte(data))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "invalid semver key")
}

// --- FetchManifest no-retry-on-404 test ---

func TestFetchManifest_NoRetryOn404(t *testing.T) {
	ctx := testContext(t)
	var callCount atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		callCount.Add(1)
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()
	redirectToServer(t, srv)

	// Should fall back to embedded manifest (since 404 is not retried).
	result, err := FetchManifest(ctx)
	require.NoError(t, err)

	embedded, _ := parseEmbeddedManifest()
	assert.Equal(t, embedded["0.300.0"].AppKit, result["0.300.0"].AppKit)
	assert.Equal(t, int32(1), callCount.Load(), "404 should not be retried")
}

// --- FetchManifest cache-disabled test ---

func TestFetchManifest_CacheDisabled(t *testing.T) {
	ctx := testContext(t)
	ctx = env.Set(ctx, "DATABRICKS_CACHE_ENABLED", "false")

	want := Manifest{
		"0.296.0": {AppKit: "0.99.0", AgentSkills: "0.9.9"},
	}
	body, _ := json.Marshal(want)

	var callCount atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		callCount.Add(1)
		_, _ = w.Write(body)
	}))
	defer srv.Close()
	redirectToServer(t, srv)

	// First call fetches from remote.
	result1, err := FetchManifest(ctx)
	require.NoError(t, err)
	assert.Equal(t, "0.99.0", result1["0.296.0"].AppKit)

	// Second call should also fetch from remote (cache is disabled).
	result2, err := FetchManifest(ctx)
	require.NoError(t, err)
	assert.Equal(t, "0.99.0", result2["0.296.0"].AppKit)

	assert.Equal(t, int32(2), callCount.Load(), "with cache disabled, both calls should hit the server")

	// Verify no cache file was written.
	localPath := manifestLocalPath(ctx)
	_, statErr := os.Stat(localPath)
	assert.ErrorIs(t, statErr, fs.ErrNotExist, "cache file should not exist when cache is disabled")
}

func TestFetchManifest_ForceEmbedded(t *testing.T) {
	ctx := testContext(t)
	ctx = env.Set(ctx, "DATABRICKS_FORCE_EMBEDDED_COMPAT", "true")

	var called bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	redirectToServer(t, srv)

	result, err := FetchManifest(ctx)
	require.NoError(t, err)
	assert.False(t, called, "server should not be called when DATABRICKS_FORCE_EMBEDDED_COMPAT=true")

	embedded, _ := parseManifest(build.CLICompatManifestJSON)
	assert.Equal(t, embedded["0.300.0"].AppKit, result["0.300.0"].AppKit)
}

// writeCachedManifestFile writes manifest to the local cache of ctx and sets its
// mod time, so tests control whether the cache counts as fresh.
func writeCachedManifestFile(t *testing.T, ctx context.Context, manifest string, modTime time.Time) {
	t.Helper()
	path := manifestLocalPath(ctx)
	testutil.WriteFile(t, path, manifest)
	require.NoError(t, os.Chtimes(path, modTime, modTime))
}

func TestResolveSkillsHints(t *testing.T) {
	manifest := `{
		"1.20.0": {"appkit": "0.84.0", "skills": "0.2.30"},
		"1.30.0": {"appkit": "0.84.0", "skills": "0.2.30", "skills_hints": true}
	}`
	tests := []struct {
		cliVersion string
		want       bool
	}{
		{cliVersion: "1.25.0", want: false},
		{cliVersion: "1.30.0", want: true},
		{cliVersion: "1.31.2", want: true},
	}
	for _, tc := range tests {
		t.Run(tc.cliVersion, func(t *testing.T) {
			ctx := testContext(t)
			writeCachedManifestFile(t, ctx, manifest, time.Now())

			got, err := ResolveSkillsHints(ctx, tc.cliVersion)
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}

// TestResolveSkillsHintsNeverFetches checks that hints resolve from a fresh
// local cache without calling the remote fetcher, even when the remote would
// turn them on or fails. Without a fresh cache they fail, and the embedded
// manifest is not consulted.
func TestResolveSkillsHintsNeverFetches(t *testing.T) {
	manifest := `{"1.0.0": {"appkit": "0.84.0", "skills": "0.2.30", "skills_hints": true}}`
	tests := []struct {
		name    string
		cached  bool
		age     time.Duration
		status  int
		want    bool
		wantErr bool
	}{
		{name: "no cache, remote on", status: http.StatusOK, wantErr: true},
		{name: "no cache, remote fails", status: http.StatusInternalServerError, wantErr: true},
		{name: "fresh cache", cached: true, status: http.StatusOK, want: true},
		{name: "stale cache, remote fails", cached: true, age: 2 * cacheTTL, status: http.StatusInternalServerError, wantErr: true},
		{name: "stale cache, remote on", cached: true, age: 2 * cacheTTL, status: http.StatusOK, wantErr: true},
		{name: "future cache", cached: true, age: -time.Hour, status: http.StatusOK, wantErr: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ctx := testContext(t)
			var calls atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(manifest))
			}))
			defer srv.Close()
			redirectToServer(t, srv)
			if tc.cached {
				writeCachedManifestFile(t, ctx, manifest, time.Now().Add(-tc.age))
			}

			got, err := ResolveSkillsHints(ctx, "1.0.0")
			if tc.wantErr {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
			assert.Equal(t, tc.want, got)
			assert.Zero(t, calls.Load(), "ResolveSkillsHints fetched the manifest")
		})
	}
}

// TestResolveSkillsHintsForceEmbedded checks that DATABRICKS_FORCE_EMBEDDED_COMPAT
// keeps hints off even with a fresh cache that turns them on.
func TestResolveSkillsHintsForceEmbedded(t *testing.T) {
	ctx := env.Set(testContext(t), "DATABRICKS_FORCE_EMBEDDED_COMPAT", "true")
	writeCachedManifestFile(t, ctx, `{"1.0.0": {"appkit": "0.84.0", "skills": "0.2.30", "skills_hints": true}}`, time.Now())

	got, err := ResolveSkillsHints(ctx, "1.0.0")
	require.Error(t, err)
	assert.False(t, got)
}

// TestManifestLeavesSkillsHintsOff checks that no entry of the embedded
// manifest turns skills_hints on. The remote manifest is this same file on
// main, so turning it on is a launch decision: change this test in that PR.
func TestManifestLeavesSkillsHintsOff(t *testing.T) {
	m, err := parseManifest(build.CLICompatManifestJSON)
	require.NoError(t, err)
	for version, entry := range m {
		assert.False(t, entry.SkillsHints, "skills_hints is on for %s", version)
	}
}

// CLIs up to 1.30.0 cache the manifest as compat-manifest.json, and those up to
// 1.28.0 rewrite it without use_latest. A fresh file of theirs must not stand in for this CLI's
// cache, or a range that tracks the latest skills release would follow its pin.
func TestFetchManifest_IgnoresLegacyCache(t *testing.T) {
	ctx := testContext(t)
	dir := env.Get(ctx, "DATABRICKS_CACHE_DIR")
	legacy := `{"0.296.0":{"appkit":"0.84.0","skills":"0.2.47"}}`
	require.NoError(t, os.WriteFile(filepath.Join(dir, "compat-manifest.json"), []byte(legacy), 0o600))

	var called bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		_, _ = w.Write([]byte(`{"0.296.0":{"appkit":"0.84.0","skills":"0.2.47","use_latest":true}}`))
	}))
	defer srv.Close()
	redirectToServer(t, srv)

	m, err := FetchManifest(ctx)
	require.NoError(t, err)
	assert.True(t, called, "a fresh legacy cache must not skip the remote fetch")
	assert.True(t, m["0.296.0"].UseLatest)

	// The legacy file is left for the older CLIs that read it.
	got, err := os.ReadFile(filepath.Join(dir, "compat-manifest.json"))
	require.NoError(t, err)
	assert.Equal(t, legacy, string(got))
}
