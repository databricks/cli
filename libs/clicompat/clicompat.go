package clicompat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/databricks/cli/internal/build"
	"github.com/databricks/cli/libs/atomicfile"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/log"
	"golang.org/x/mod/semver"
)

// ErrNotFound indicates that a requested resource (tag, branch, manifest)
// does not exist at the remote.
var ErrNotFound = errors.New("not found")

// HTTPStatusError captures a non-200 HTTP status code from a manifest fetch.
type HTTPStatusError struct {
	StatusCode int
}

// Error implements the error interface.
func (e *HTTPStatusError) Error() string {
	return fmt.Sprintf("HTTP %d fetching manifest", e.StatusCode)
}

const (
	// manifestURL is the raw GitHub URL for the compatibility manifest.
	manifestURL = "https://raw.githubusercontent.com/databricks/cli/main/internal/build/cli-compat.json"

	// fetchTimeout is the HTTP timeout for fetching the manifest at runtime.
	fetchTimeout = 3 * time.Second

	// cacheTTL is how long a locally cached manifest is considered fresh.
	cacheTTL = 1 * time.Hour

	// localManifestFile is the filename for the locally cached manifest. CLIs up
	// to 1.30.0 cache compat-manifest.json in the same directory, and those up to
	// 1.28.0 rewrite it without the fields they don't know, such as use_latest. A
	// CLI that read that file would follow the range's fallback pin and install
	// skills that are many releases old, so newer CLIs cache under their own name.
	localManifestFile = "compat-manifest.v2.json"

	maxFetchAttempts  = 3
	fetchRetryBackoff = 300 * time.Millisecond
)

// Entry maps a CLI version to compatible AppKit and Agent Skills versions.
type Entry struct {
	AppKit      string `json:"appkit"`
	AgentSkills string `json:"skills"`

	// AutoInstall turns on automatic installation and updates of Databricks AI
	// tools for CLI versions in this range (checked at most once a day, or on
	// the first run of a new CLI version). Off when absent, so the feature
	// ships off and can be turned on (or off again) remotely; a change reaches
	// a machine on its next daily check or CLI upgrade after the change. CLIs
	// that predate the field ignore it.
	AutoInstall bool `json:"auto_install,omitempty"`

	// SkillsHints turns on the hints that point agents at the skills commands.
	// Off when absent, so the switch ships off and can be turned on (or off
	// again) remotely. It is read from a fresh local cache only; see
	// internal/build/README.md. CLIs that predate the field ignore it.
	SkillsHints bool `json:"skills_hints,omitempty"`

	// UseLatest makes the range track the latest published skills release;
	// AgentSkills is then the release to fall back to when the latest one cannot
	// be resolved. CLIs that predate the field ignore it and install AgentSkills,
	// which keeps the remote manifest valid for every released CLI, unlike the
	// AgentSkillsLatest sentinel.
	UseLatest bool `json:"use_latest,omitempty"`

	// AllowDowngrade lets the range's AgentSkills pin replace a newer installed
	// release, to roll back a bad skills release remotely. Without it, a pin
	// older than the installed release keeps the installed one: CLIs up to
	// 1.28.0 drop use_latest when they rewrite the compat-manifest.json cache
	// that CLIs up to 1.30.0 read, so for those an older pin can be the fallback
	// of a range that tracks latest. They drop this field the same way, so a
	// rewritten cache keeps the safe default. CLIs that predate the field ignore
	// it.
	AllowDowngrade bool `json:"allow_downgrade,omitempty"`
}

// AgentSkills is the skills selection of a manifest entry.
type AgentSkills struct {
	// Version is the pinned release or, when TrackLatest is set, the release to
	// fall back to when the latest one cannot be resolved. It is empty for an
	// entry that uses the AgentSkillsLatest sentinel.
	Version string
	// TrackLatest reports whether the entry tracks the latest published skills
	// release instead of pinning Version.
	TrackLatest bool
	// AllowDowngrade reports whether a pinned Version may replace a newer
	// installed release. See Entry.AllowDowngrade.
	AllowDowngrade bool
}

// agentSkills returns the entry's skills selection.
func (e Entry) agentSkills() AgentSkills {
	if e.AgentSkills == AgentSkillsLatest {
		return AgentSkills{TrackLatest: true}
	}
	return AgentSkills{Version: e.AgentSkills, TrackLatest: e.UseLatest, AllowDowngrade: e.AllowDowngrade}
}

// Manifest is the compatibility manifest: a map of CLI version strings to entries.
type Manifest map[string]Entry

// cachedManifest holds a parsed manifest together with its on-disk mod time.
type cachedManifest struct {
	manifest Manifest
	modTime  time.Time
}

// isFresh reports whether the cached manifest is younger than maxAge. A mod
// time in the future (clock skew, a restored backup) is stale, or the cache
// would stay fresh until the clock caught up and hide manifest changes.
func (c cachedManifest) isFresh(maxAge time.Duration) bool {
	age := time.Since(c.modTime)
	return age >= 0 && age < maxAge
}

// httpClient is the HTTP client used for manifest fetches. Package-level var
// so tests can replace it. Not safe for parallel tests; the clicompat test
// suite does not use t.Parallel().
var httpClient = &http.Client{Timeout: fetchTimeout}

// FetchManifest returns the compatibility manifest using a 4-tier fallback:
//  1. Local cached file (if fresh, < 1 hour old)
//  2. Remote fetch from GitHub (with retry)
//  3. Stale local file (if remote fails but a previously cached file exists)
//  4. Embedded manifest compiled into the binary
//
// Set DATABRICKS_FORCE_EMBEDDED_COMPAT=true to skip all tiers and use only
// the embedded manifest. Useful for local development when testing with a
// locally compiled binary.
//
// Set DATABRICKS_CACHE_ENABLED=false to bypass the local cache (tiers 1 and 3a),
// which is useful to recover from a bad cached manifest.
func FetchManifest(ctx context.Context) (Manifest, error) {
	m, _, err := fetchManifest(ctx)
	return m, err
}

// fetchManifest is FetchManifest. fallback is set when the remote and the
// local cache both failed and the manifest is the embedded one, which may be
// older than either.
func fetchManifest(ctx context.Context) (m Manifest, fallback bool, err error) {
	if forceEmbedded(ctx) {
		log.Debugf(ctx, "Using embedded manifest (DATABRICKS_FORCE_EMBEDDED_COMPAT=true)")
		m, err := parseEmbeddedManifest()
		return m, false, err
	}

	localPath := manifestLocalPath(ctx)

	// Read local file once — reuse across tiers.
	local, localErr := readLocalCache(ctx)

	// Tier 1: local file is fresh.
	if localErr == nil && local.isFresh(cacheTTL) {
		log.Debugf(ctx, "Using cached manifest from %s", localPath)
		return local.manifest, false, nil
	}

	// Tier 2: fetch from remote (local file missing or stale).
	m, data, fetchErr := fetchRemoteWithRetry(ctx)
	if fetchErr == nil {
		if cacheEnabled(ctx) {
			writeLocalManifest(ctx, localPath, data)
		}
		return m, false, nil
	}

	// Tier 3a: local file exists but stale — use it anyway.
	if localErr == nil {
		log.Debugf(ctx, "Using stale cached manifest (remote failed: %v)", fetchErr)
		return local.manifest, false, nil
	}

	// Tier 3b: embedded manifest.
	m, embeddedErr := parseEmbeddedManifest()
	if embeddedErr == nil {
		log.Debugf(ctx, "Using embedded manifest (remote and local cache failed)")
		return m, true, nil
	}

	return nil, false, fmt.Errorf("all manifest sources failed (remote: %w, embedded: %w)", fetchErr, embeddedErr)
}

// parseEmbeddedManifest parses the embedded manifest once and caches the result.
var parseEmbeddedManifest = sync.OnceValues(func() (Manifest, error) {
	return parseManifest(build.CLICompatManifestJSON)
})

// ResolveEmbeddedAppKitVersion resolves the AppKit version from only the
// embedded manifest for the current CLI version. Used as a fallback when the
// primary version (from remote or cached manifest) points to a non-existent tag,
// and for help text defaults where a network call is not appropriate.
func ResolveEmbeddedAppKitVersion() (string, error) {
	m, err := parseEmbeddedManifest()
	if err != nil {
		return "", fmt.Errorf("embedded manifest: %w", err)
	}
	entry, err := Resolve(m, build.GetInfo().Version)
	if err != nil {
		return "", fmt.Errorf("embedded manifest resolve: %w", err)
	}
	return entry.AppKit, nil
}

// ResolveEmbeddedAgentSkillsVersion resolves the skills release to fall back to
// for the current CLI without fetching compatibility data: the embedded
// manifest's pin or, for a range that tracks latest, the newer of that pin and
// the release known at build time.
func ResolveEmbeddedAgentSkillsVersion() (string, error) {
	m, err := parseEmbeddedManifest()
	if err != nil {
		return "", fmt.Errorf("embedded manifest: %w", err)
	}
	entry, err := Resolve(m, build.GetInfo().Version)
	if err != nil {
		return "", fmt.Errorf("embedded manifest resolve: %w", err)
	}
	sel := entry.agentSkills()
	if !sel.TrackLatest {
		return sel.Version, nil
	}
	return strings.TrimPrefix(NewestRelease(sel.Version, build.AgentSkillsFallbackVersion()), "v"), nil
}

// NewestRelease returns the newest of the given releases by semver as a
// "v"-prefixed ref, ignoring empty and invalid ones. A release may be given
// with or without the leading "v". It returns "" when no release is valid.
func NewestRelease(releases ...string) string {
	newest := ""
	for _, r := range releases {
		if r != "" && !strings.HasPrefix(r, "v") {
			r = "v" + r
		}
		if !semver.IsValid(r) {
			continue
		}
		if newest == "" || semver.Compare(r, newest) > 0 {
			newest = r
		}
	}
	return newest
}

// IsNotFoundError reports whether the error indicates a "not found" condition
// (e.g. HTTP 404, missing git branch/tag). Used by consumers to decide whether
// to fall back to the embedded manifest.
func IsNotFoundError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, ErrNotFound) {
		return true
	}
	if httpErr, ok := errors.AsType[*HTTPStatusError](err); ok && httpErr.StatusCode == http.StatusNotFound {
		return true
	}
	// Git clone errors include "not found" in stderr when a branch/tag does not
	// exist (e.g. "Remote branch X not found in upstream origin"). This is a
	// pragmatic fallback until git.Clone wraps a typed error.
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "not found")
}

// Resolve returns the manifest entry for the given CLI version.
//
// Each versioned entry defines a range floor: it applies to that CLI version
// and all versions above it, up to (but not including) the next entry.
//
// Resolution order:
//  1. Dev builds (a -dev prerelease) use the highest versioned entry.
//  2. Exact match on CLI version.
//  3. Nearest lower version (semver-sorted). This also handles CLI versions
//     newer than all entries, returning the highest known entry.
//  4. If CLI is older than all entries, use the lowest (oldest) entry.
func Resolve(m Manifest, cliVersion string) (Entry, error) {
	if len(m) == 0 {
		return Entry{}, errors.New("empty compatibility manifest")
	}

	// Collect and sort versioned keys descending.
	versions := sortedVersions(m)
	if len(versions) == 0 {
		return Entry{}, errors.New("compatibility manifest has no versioned entries")
	}

	// Dev builds are built from main and may carry changes that no released
	// version has, so resolving them by semver would pick the entry for the
	// previous release. Use the highest versioned entry instead, since dev
	// builds represent the bleeding edge.
	if build.IsDevelopmentVersion(cliVersion) {
		return m[versions[0]], nil
	}

	// Exact match.
	if entry, ok := m[cliVersion]; ok {
		return entry, nil
	}

	// Find the nearest lower version.
	vCLI := "v" + cliVersion
	for _, v := range versions {
		if semver.Compare("v"+v, vCLI) <= 0 {
			return m[v], nil
		}
	}

	// CLI is older than all entries — use the lowest (oldest) entry.
	return m[versions[len(versions)-1]], nil
}

// sortedVersions returns manifest keys sorted descending by semver.
func sortedVersions(m Manifest) []string {
	versions := make([]string, 0, len(m))
	for k := range m {
		versions = append(versions, k)
	}
	slices.SortFunc(versions, func(a, b string) int {
		return semver.Compare("v"+b, "v"+a)
	})
	return versions
}

// resolveEntry fetches the manifest, resolves for the given CLI version.
func resolveEntry(ctx context.Context, cliVersion string) (Entry, error) {
	m, err := FetchManifest(ctx)
	if err != nil {
		return Entry{}, err
	}
	return Resolve(m, cliVersion)
}

// ResolveAppKitVersion resolves the AppKit template version for the current CLI.
func ResolveAppKitVersion(ctx context.Context) (string, error) {
	entry, err := resolveEntry(ctx, build.GetInfo().Version)
	if err != nil {
		return "", err
	}
	return entry.AppKit, nil
}

// ResolveAgentSkills resolves the skills selection for the current CLI.
func ResolveAgentSkills(ctx context.Context) (AgentSkills, error) {
	entry, err := resolveEntry(ctx, build.GetInfo().Version)
	if err != nil {
		return AgentSkills{}, err
	}
	return entry.agentSkills(), nil
}

// ResolveAutoInstall reports whether the manifest entry for cliVersion turns on
// the automatic installation of Databricks AI tools. It fails when only the
// embedded manifest is available: that one predates any remote change of the
// gate, so it cannot tell off from not known yet.
func ResolveAutoInstall(ctx context.Context, cliVersion string) (bool, error) {
	m, fallback, err := fetchManifest(ctx)
	if err != nil {
		return false, err
	}
	if fallback {
		return false, errors.New("the compatibility manifest could not be fetched")
	}
	entry, err := Resolve(m, cliVersion)
	if err != nil {
		return false, err
	}
	return entry.AutoInstall, nil
}

// ResolveSkillsHints reports whether the manifest entry for cliVersion turns on
// skill hints. It never fetches and never uses the embedded manifest, so it
// fails without a fresh cache; see internal/build/README.md.
func ResolveSkillsHints(ctx context.Context, cliVersion string) (bool, error) {
	m, err := freshLocalManifest(ctx)
	if err != nil {
		return false, err
	}
	entry, err := Resolve(m, cliVersion)
	if err != nil {
		return false, err
	}
	return entry.SkillsHints, nil
}

// freshLocalManifest returns the local cache when it is fresh (tier 1 of
// FetchManifest). A stale cache is not used, because only a fetch can refresh it.
func freshLocalManifest(ctx context.Context) (Manifest, error) {
	if forceEmbedded(ctx) {
		return nil, errors.New("DATABRICKS_FORCE_EMBEDDED_COMPAT is set")
	}
	local, err := readLocalCache(ctx)
	if err != nil {
		return nil, err
	}
	if !local.isFresh(cacheTTL) {
		return nil, errors.New("the cached compatibility manifest is stale")
	}
	return local.manifest, nil
}

// forceEmbedded reports whether DATABRICKS_FORCE_EMBEDDED_COMPAT is a true value.
func forceEmbedded(ctx context.Context) bool {
	force, ok := env.GetBool(ctx, "DATABRICKS_FORCE_EMBEDDED_COMPAT")
	return ok && force
}

// cacheEnabled is true unless DATABRICKS_CACHE_ENABLED is a false value.
func cacheEnabled(ctx context.Context) bool {
	enabled, ok := env.GetBool(ctx, "DATABRICKS_CACHE_ENABLED")
	return !ok || enabled
}

// readLocalCache reads the locally cached manifest, fresh or stale. It fails
// when the cache is disabled or there is no cached file.
func readLocalCache(ctx context.Context) (cachedManifest, error) {
	if !cacheEnabled(ctx) {
		return cachedManifest{}, errors.New("cache disabled")
	}
	return readLocalManifest(manifestLocalPath(ctx))
}

// --- Local manifest cache ---

// LocalManifestPath returns the path to the locally cached manifest file. Tests
// in other packages use it to write the cache.
func LocalManifestPath(ctx context.Context) string {
	return manifestLocalPath(ctx)
}

// manifestLocalPath returns the path to the locally cached manifest file.
func manifestLocalPath(ctx context.Context) string {
	if dir := env.Get(ctx, "DATABRICKS_CACHE_DIR"); dir != "" {
		return filepath.Join(dir, localManifestFile)
	}
	home, err := os.UserCacheDir()
	if err != nil {
		log.Debugf(ctx, "Could not determine user cache directory: %v", err)
		return ""
	}
	return filepath.Join(home, "databricks", localManifestFile)
}

// readLocalManifest reads and parses the locally cached manifest file.
func readLocalManifest(path string) (cachedManifest, error) {
	if path == "" {
		return cachedManifest{}, errors.New("no cache path")
	}
	info, err := os.Stat(path)
	if err != nil {
		return cachedManifest{}, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return cachedManifest{}, err
	}
	m, err := parseManifest(data)
	if err != nil {
		return cachedManifest{}, err
	}
	return cachedManifest{manifest: m, modTime: info.ModTime()}, nil
}

// writeLocalManifest writes the manifest as fetched to the local cache path
// atomically. Every later CLI version on a machine shares this cache, so the
// bytes are kept as they are: a field this CLI does not know survives for a
// newer CLI that reads the cache. CLIs up to 1.28.0 re-encoded the manifest and
// dropped such fields, which is why this cache has its own filename; see
// internal/build/README.md.
func writeLocalManifest(ctx context.Context, path string, data []byte) {
	if path == "" {
		return
	}
	if err := atomicfile.Write(path, data, 0o600, atomicfile.MkDir(0o700)); err != nil {
		log.Warnf(ctx, "Failed to write cache file: %v", err)
		return
	}
	// isFresh measures the age against this machine's clock, so stamp the mod
	// time from it too. A network file server whose clock runs ahead would
	// otherwise stamp a future mod time, and the cache would never be fresh.
	now := time.Now()
	if err := os.Chtimes(path, now, now); err != nil {
		log.Debugf(ctx, "Failed to set the mod time of the cache file: %v", err)
	}
}

// --- Remote fetch ---

// fetchRemoteWithRetry wraps fetchRemote with retries on transient errors.
// Client errors (4xx) are not retried since they will not recover.
func fetchRemoteWithRetry(ctx context.Context) (Manifest, []byte, error) {
	var lastErr error
	for attempt := range maxFetchAttempts {
		if attempt > 0 {
			log.Debugf(ctx, "Retrying manifest fetch (attempt %d/%d)", attempt+1, maxFetchAttempts)
			select {
			case <-ctx.Done():
				return nil, nil, ctx.Err()
			case <-time.After(fetchRetryBackoff):
			}
		}
		m, data, err := fetchRemote(ctx)
		if err == nil {
			return m, data, nil
		}
		lastErr = err

		// Do not retry client errors (4xx) — they won't resolve on retry.
		if httpErr, ok := errors.AsType[*HTTPStatusError](err); ok && httpErr.StatusCode >= 400 && httpErr.StatusCode < 500 {
			return nil, nil, lastErr
		}
	}
	return nil, nil, lastErr
}

// fetchRemote fetches and parses the manifest, returning the parsed manifest
// together with the bytes as fetched, for the cache.
func fetchRemote(ctx context.Context) (Manifest, []byte, error) {
	log.Debugf(ctx, "Fetching compatibility manifest from %s", manifestURL)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, manifestURL, nil)
	if err != nil {
		return nil, nil, err
	}
	req.Header.Set("User-Agent", "databricks-cli/"+build.GetInfo().Version)

	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, nil, &HTTPStatusError{StatusCode: resp.StatusCode}
	}

	// Cap response size to guard against corrupted or malicious responses.
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, nil, err
	}

	m, err := parseManifest(body)
	if err != nil {
		return nil, nil, err
	}
	return m, body, nil
}

// AgentSkillsLatest is the sentinel value the skills field may take instead of a
// concrete version, meaning "track the latest skills" rather than pinning a
// release. It is kept for manifests cached before Entry.UseLatest existed; the
// published manifest must not use it, since CLIs before 1.6.0 reject the whole
// manifest when any entry does. Set "use_latest": true next to a pin instead.
const AgentSkillsLatest = "latest"

func parseManifest(data []byte) (Manifest, error) {
	var m Manifest
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, fmt.Errorf("invalid manifest JSON: %w", err)
	}
	if len(m) == 0 {
		return nil, errors.New("empty compatibility manifest")
	}
	for k := range m {
		if !semver.IsValid("v" + k) {
			return nil, fmt.Errorf("invalid semver key %q in compatibility manifest", k)
		}
	}
	for k, entry := range m {
		if entry.AppKit == "" {
			return nil, fmt.Errorf("manifest entry %q has empty appkit version", k)
		}
		if entry.AgentSkills == "" {
			return nil, fmt.Errorf("manifest entry %q has empty skills version", k)
		}
		if !semver.IsValid("v" + entry.AppKit) {
			return nil, fmt.Errorf("manifest entry %q has invalid appkit version %q", k, entry.AppKit)
		}
		if entry.AgentSkills != AgentSkillsLatest && !semver.IsValid("v"+entry.AgentSkills) {
			return nil, fmt.Errorf("manifest entry %q has invalid skills version %q", k, entry.AgentSkills)
		}
	}
	return m, nil
}
