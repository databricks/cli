package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"

	"github.com/databricks/cli/libs/skills"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const testManifest = `{
  "version": "1.2.0",
  "catalog_rules": "RULES.md",
  "skills": {
    "alpha": {"version": "1.0.0", "files": ["SKILL.md", "references/guide.md"]},
    "beta": {"version": "0.1.0", "repo_dir": "experimental", "files": ["SKILL.md"]}
  }
}`

// newRelease serves the files under /<ref>/ the way raw.githubusercontent.com
// does, and the latest tag under the GitHub API path, which answers 404 for
// every other path.
func newRelease(t *testing.T, latestTag string, files map[string]string) *httptest.Server {
	t.Helper()
	return newReleaseWrapped(t, latestTag, files, nil)
}

// newReleaseWrapped is newRelease with the handler wrapped before the server
// starts, so a test can observe requests without racing the server.
func newReleaseWrapped(t *testing.T, latestTag string, files map[string]string, wrap func(http.Handler) http.Handler) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	for name, body := range files {
		mux.HandleFunc("/"+name, func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(body))
		})
	}
	mux.HandleFunc("/repos/databricks/databricks-agent-skills/releases/latest", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"tag_name": "` + latestTag + `"}`))
	})
	var handler http.Handler = mux
	if wrap != nil {
		handler = wrap(mux)
	}
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	t.Setenv("DATABRICKS_SKILLS_BASE_URL", srv.URL)
	t.Setenv("DATABRICKS_CLI_GITHUB_API_URL", srv.URL)
	return srv
}

// releaseV12 is a complete release: a manifest, the rules and both skills.
func releaseV12() map[string]string {
	return map[string]string{
		"v1.2.0/manifest.json":                    testManifest,
		"v1.2.0/RULES.md":                         "rules",
		"v1.2.0/skills/alpha/SKILL.md":            "alpha",
		"v1.2.0/skills/alpha/references/guide.md": "guide",
		"v1.2.0/experimental/beta/SKILL.md":       "beta",
	}
}

// placeholderDir is a snapshot folder holding only the empty placeholder manifest.
func placeholderDir(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "snapshot")
	require.NoError(t, os.Mkdir(dir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "manifest.json"), []byte(`{"skills": {}}`), 0o644))
	return dir
}

func TestFillSnapshotBundlesRelease(t *testing.T) {
	newRelease(t, "v1.2.0", releaseV12())
	dir := placeholderDir(t)

	ref, err := fillSnapshot(t.Context(), dir, "v1.2.0", "")
	require.NoError(t, err)
	assert.Equal(t, "v1.2.0", ref)

	catalog, err := skills.NewFSSource(os.DirFS(dir), skills.BundledLabel).Catalog(t.Context())
	require.NoError(t, err)
	assert.Equal(t, "1.2.0", catalog.Version)
	assert.Equal(t, "rules", catalog.Rules)
	require.Len(t, catalog.Skills, 2)
	assert.Equal(t, "alpha", catalog.Skills[0].Name)
	assert.Equal(t, "beta", catalog.Skills[1].Name)
	assert.True(t, catalog.Skills[1].Experimental)

	data, err := os.ReadFile(filepath.Join(dir, "skills", "alpha", "references", "guide.md"))
	require.NoError(t, err)
	assert.Equal(t, "guide", string(data))
	_, err = os.Stat(filepath.Join(dir, "experimental", "beta", "SKILL.md"))
	require.NoError(t, err)

	// The snapshot records the release tag, which the manifest's version is not.
	tag, err := os.ReadFile(filepath.Join(dir, skills.BundledReleaseFile))
	require.NoError(t, err)
	assert.Equal(t, "1.2.0\n", string(tag))
}

func TestFillSnapshotLatestRelease(t *testing.T) {
	newRelease(t, "v1.2.0", releaseV12())
	dir := placeholderDir(t)

	ref, err := fillSnapshot(t.Context(), dir, "", "")
	require.NoError(t, err)
	assert.Equal(t, "v1.2.0", ref)
}

func TestFillSnapshotFailedDownloadKeepsSnapshot(t *testing.T) {
	files := releaseV12()
	delete(files, "v1.2.0/skills/alpha/references/guide.md")
	newRelease(t, "v1.2.0", files)
	dir := placeholderDir(t)

	_, err := fillSnapshot(t.Context(), dir, "v1.2.0", "")
	require.ErrorContains(t, err, "references/guide.md")

	data, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
	require.NoError(t, err)
	assert.JSONEq(t, `{"skills": {}}`, string(data))
	entries, err := os.ReadDir(filepath.Dir(dir))
	require.NoError(t, err)
	require.Len(t, entries, 1, "no staging folder is left beside the snapshot")
}

func TestFillSnapshotRefusesReleaseWithoutSkills(t *testing.T) {
	newRelease(t, "v1.2.0", map[string]string{"v1.2.0/manifest.json": `{"skills": {}}`})
	dir := placeholderDir(t)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "marker"), []byte("keep"), 0o644))

	_, err := fillSnapshot(t.Context(), dir, "v1.2.0", "")
	require.ErrorContains(t, err, "lists no skills")

	assert.FileExists(t, filepath.Join(dir, "marker"))
	entries, err := os.ReadDir(filepath.Dir(dir))
	require.NoError(t, err)
	require.Len(t, entries, 1, "no staging folder is left beside the snapshot")
}

func TestFillSnapshotRefusesUnsafeManifest(t *testing.T) {
	cases := map[string]string{
		"file":          `{"skills": {"alpha": {"files": ["../../.bashrc"]}}}`,
		"repo_dir":      `{"skills": {"alpha": {"repo_dir": "../x", "files": ["SKILL.md"]}}}`,
		"catalog_rules": `{"catalog_rules": "../../RULES.md", "skills": {}}`,
	}
	for name, manifest := range cases {
		t.Run(name, func(t *testing.T) {
			files := map[string]string{"v1.2.0/manifest.json": manifest}
			newRelease(t, "v1.2.0", files)
			dir := placeholderDir(t)

			_, err := fillSnapshot(t.Context(), dir, "v1.2.0", "")
			require.ErrorIs(t, err, skills.ErrUnsafeManifestPath)

			data, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
			require.NoError(t, err)
			assert.JSONEq(t, `{"skills": {}}`, string(data))
		})
	}
}

func TestFillSnapshotBundlesUnderscoreAndDotFiles(t *testing.T) {
	files := releaseV12()
	files["v1.2.0/manifest.json"] = `{"skills": {"alpha": {"files": ["SKILL.md", "scripts/__init__.py", ".hidden/_draft.md"]}}}`
	files["v1.2.0/skills/alpha/SKILL.md"] = "alpha"
	files["v1.2.0/skills/alpha/scripts/__init__.py"] = "init"
	files["v1.2.0/skills/alpha/.hidden/_draft.md"] = "draft"
	newRelease(t, "v1.2.0", files)
	dir := placeholderDir(t)

	_, err := fillSnapshot(t.Context(), dir, "v1.2.0", "")
	require.NoError(t, err)

	// The embed uses all:, so the same names are bundled into the binary.
	bundled := skills.NewFSSource(os.DirFS(dir), skills.BundledLabel)
	catalog, err := bundled.Catalog(t.Context())
	require.NoError(t, err)
	require.Len(t, catalog.Skills, 1)
	for _, name := range []string{"scripts/__init__.py", ".hidden/_draft.md"} {
		data, err := os.ReadFile(filepath.Join(dir, "skills", "alpha", filepath.FromSlash(name)))
		require.NoError(t, err)
		assert.NotEmpty(t, data)
	}
}

func TestFillSnapshotEscapesFileNames(t *testing.T) {
	files := releaseV12()
	files["v1.2.0/manifest.json"] = `{"skills": {"alpha": {"files": ["SKILL.md", "a#b.md"]}}}`
	files["v1.2.0/skills/alpha/SKILL.md"] = "alpha"
	files["v1.2.0/skills/alpha/a%23b.md"] = "hash"
	newRelease(t, "v1.2.0", files)
	dir := placeholderDir(t)

	_, err := fillSnapshot(t.Context(), dir, "v1.2.0", "")
	require.NoError(t, err)
	data, err := os.ReadFile(filepath.Join(dir, "skills", "alpha", "a#b.md"))
	require.NoError(t, err)
	assert.Equal(t, "hash", string(data))
}

const latestReleasePath = "/repos/databricks/databricks-agent-skills/releases/latest"

// latestLookups records the requests that reach the latest-release endpoint.
type latestLookups struct {
	mu    sync.Mutex
	count int
	auth  string
}

func (l *latestLookups) wrap(inner http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == latestReleasePath {
			l.mu.Lock()
			l.count++
			l.auth = r.Header.Get("Authorization")
			l.mu.Unlock()
		}
		inner.ServeHTTP(w, r)
	})
}

func (l *latestLookups) lastAuth() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.auth
}

func (l *latestLookups) requests() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.count
}

func TestFillSnapshotSendsTokenToLatestLookup(t *testing.T) {
	var lookups latestLookups
	newReleaseWrapped(t, "v1.2.0", releaseV12(), lookups.wrap)

	_, err := fillSnapshot(t.Context(), placeholderDir(t), "", "secret")
	require.NoError(t, err)
	assert.Equal(t, "Bearer secret", lookups.lastAuth())

	_, err = fillSnapshot(t.Context(), placeholderDir(t), "", "")
	require.NoError(t, err)
	assert.Empty(t, lookups.lastAuth(), "no token, no Authorization header")
}

func TestRunUsesFallbackVersionVariableWithoutLatestLookup(t *testing.T) {
	var lookups latestLookups
	// The latest release is a different one; a lookup would bundle v9.9.9, which this server does not serve.
	newReleaseWrapped(t, "v9.9.9", releaseV12(), lookups.wrap)
	t.Setenv("DATABRICKS_SKILLS_FALLBACK_VERSION", "1.2.0")
	dir := placeholderDir(t)

	require.NoError(t, run(t.Context(), dir, "", "", false))

	assert.Equal(t, 0, lookups.requests())
	assert.FileExists(t, filepath.Join(dir, "skills", "alpha", "SKILL.md"))
}

func TestRunRefFlagWinsOverFallbackVersionVariable(t *testing.T) {
	var lookups latestLookups
	newReleaseWrapped(t, "v9.9.9", releaseV12(), lookups.wrap)
	t.Setenv("DATABRICKS_SKILLS_FALLBACK_VERSION", "9.9.9")

	require.NoError(t, run(t.Context(), placeholderDir(t), "v1.2.0", "", false))

	assert.Equal(t, 0, lookups.requests())
}

func TestRunEmptyFallbackVersionVariableLooksUpLatestRelease(t *testing.T) {
	var lookups latestLookups
	newReleaseWrapped(t, "v1.2.0", releaseV12(), lookups.wrap)
	t.Setenv("DATABRICKS_SKILLS_FALLBACK_VERSION", "")
	dir := placeholderDir(t)

	require.NoError(t, run(t.Context(), dir, "", "", false))

	assert.Equal(t, 1, lookups.requests())
	assert.FileExists(t, filepath.Join(dir, "skills", "alpha", "SKILL.md"))
}

func TestFillSnapshotRateLimitedLookupKeepsSnapshot(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/repos/databricks/databricks-agent-skills/releases/latest", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("X-RateLimit-Remaining", "0")
		w.WriteHeader(http.StatusForbidden)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	t.Setenv("DATABRICKS_CLI_GITHUB_API_URL", srv.URL)
	dir := placeholderDir(t)

	_, err := fillSnapshot(t.Context(), dir, "", "")
	var fetchErr *skills.FetchError
	require.ErrorAs(t, err, &fetchErr)
	assert.True(t, fetchErr.RateLimited)

	data, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
	require.NoError(t, err)
	assert.JSONEq(t, `{"skills": {}}`, string(data))
}

func TestFillSnapshotFailsWithoutManifest(t *testing.T) {
	newRelease(t, "v1.2.0", map[string]string{})
	dir := placeholderDir(t)

	_, err := fillSnapshot(t.Context(), dir, "v1.2.0", "")
	require.ErrorContains(t, err, "HTTP 404")
}

func TestRunSkipMakesNoRequestAndKeepsSnapshot(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected request to %s", r.URL.Path)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(srv.Close)
	t.Setenv("DATABRICKS_SKILLS_BASE_URL", srv.URL)
	t.Setenv("DATABRICKS_CLI_GITHUB_API_URL", srv.URL)
	dir := placeholderDir(t)

	require.NoError(t, run(t.Context(), dir, "", "token", true))

	data, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
	require.NoError(t, err)
	assert.Equal(t, `{"skills": {}}`, string(data))
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	assert.Len(t, entries, 1)
	siblings, err := os.ReadDir(filepath.Dir(dir))
	require.NoError(t, err)
	assert.Len(t, siblings, 1)
}

func TestRunWithoutSkipFillsSnapshot(t *testing.T) {
	newRelease(t, "v1.2.0", releaseV12())
	dir := placeholderDir(t)

	require.NoError(t, run(t.Context(), dir, "v1.2.0", "", false))

	assert.FileExists(t, filepath.Join(dir, "skills", "alpha", "SKILL.md"))
	if runtime.GOOS != "windows" {
		// Windows has no POSIX permission bits to check.
		info, err := os.Stat(dir)
		require.NoError(t, err)
		assert.Equal(t, os.FileMode(0o755), info.Mode().Perm())
	}
}

func TestFillSnapshotRefusesFilesGoEmbedWouldDrop(t *testing.T) {
	cases := map[string][2]string{
		"go.mod":         {"examples/go.mod", "go.mod"},
		"root go.mod":    {"go.mod", "go.mod"},
		"go.mod folder":  {"references/go.mod/readme.md", "go.mod"},
		"vcs folder":     {"refs/.git/config", ".git"},
		"bad characters": {"refs/a;b.md", "a;b.md"}, // not ":", which Windows reads as an alternate data stream
	}
	for name, c := range cases {
		file, named := c[0], c[1]
		t.Run(name, func(t *testing.T) {
			files := releaseV12()
			files["v1.2.0/skills/alpha/"+file] = "x"
			files["v1.2.0/manifest.json"] = `{
  "catalog_rules": "RULES.md",
  "skills": {"alpha": {"files": ["SKILL.md", "` + file + `"]}}
}`
			newRelease(t, "v1.2.0", files)
			dir := placeholderDir(t)
			require.NoError(t, os.WriteFile(filepath.Join(dir, "marker"), []byte("keep"), 0o644))

			_, err := fillSnapshot(t.Context(), dir, "v1.2.0", "")
			require.ErrorContains(t, err, "cannot be embedded")
			require.ErrorContains(t, err, named)

			assert.FileExists(t, filepath.Join(dir, "marker"))
			entries, err := os.ReadDir(filepath.Dir(dir))
			require.NoError(t, err)
			require.Len(t, entries, 1, "no staging folder is left beside the snapshot")
		})
	}
}
