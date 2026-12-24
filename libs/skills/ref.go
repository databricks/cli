package skills

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/databricks/cli/internal/build"
	"github.com/databricks/cli/libs/clicompat"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/httptransport"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/versioncheck"
	"golang.org/x/mod/semver"
)

const (
	// RepoOwner and RepoName locate the skills repo on GitHub.
	RepoOwner = "databricks"
	RepoName  = "databricks-agent-skills"

	// latestReleasePointer is the file, on the skills repo's main branch, in
	// which its release workflow records the version it releases. The workflow
	// commits it before it pushes the tag, so it can name a release that has no
	// tag yet; the lookup checks the tag. It is read from GetSkillsBaseURL, the
	// host that serves the skill files, instead of the GitHub REST API: the API
	// limits unauthenticated requests per IP, and shared CI runners exhaust the
	// limit (HTTP 403).
	latestReleasePointer = "main/metaplugin/version.meta.json"
)

// refEnv and baseURLEnv pin the live source to one release and to a mirror.
const (
	refEnv     = "DATABRICKS_SKILLS_REF"
	baseURLEnv = "DATABRICKS_SKILLS_BASE_URL"
)

// FetchConcurrency caps the number of in-flight skill file fetches.
// Each file is one HTTPS GET to raw.githubusercontent.com; sequential
// fetches were latency-bound on TLS handshakes. 8 is enough to amortize
// the round-trip across a typical skill's files without overwhelming the
// upstream CDN.
const FetchConcurrency = 8

// HTTPClient is shared by the skill file fetches and the latest-release lookup
// so the underlying transport reuses TCP+TLS connections. The manifest fetch in
// libs/aitools/installer makes its own client and does not use it.
// MaxIdleConnsPerHost is raised above the default
// of 2 to leave headroom above FetchConcurrency, so a brief overlap between a
// closing and a new connection doesn't force a fresh handshake.
var HTTPClient = sync.OnceValue(func() *http.Client {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.MaxIdleConnsPerHost = FetchConcurrency * 2
	return &http.Client{
		Timeout:   30 * time.Second,
		Transport: httptransport.RetryPublicReads(t, MaxFetchBodySize),
	}
})

// LatestSkillsReleaseRefFn resolves the skills repo's latest release tag. Tests
// replace it so default ref resolution stays deterministic and offline.
var LatestSkillsReleaseRefFn = FetchLatestSkillsReleaseRef

// Release is the skills release a command works with.
type Release struct {
	// Ref is the git ref to read: a release tag such as "v0.2.57", or the
	// branch or commit that DATABRICKS_SKILLS_REF names.
	Ref string
	// Pinned reports whether Ref was chosen explicitly, by DATABRICKS_SKILLS_REF
	// or by a compatibility manifest entry that does not track latest. A release
	// pinned by DATABRICKS_SKILLS_REF, or by an entry that sets allow_downgrade,
	// is installed even when it is older than the installed one.
	Pinned bool
	// LookupErr is set when the CLI tracks the latest release but could not
	// resolve it. Ref is then the fallback: the newest of the compatibility
	// manifest's release, the embedded manifest's release, the release known
	// at build time and the installed one, so the fallback never downgrades
	// an installation.
	LookupErr error
}

// ResolveRelease returns the skills release to use.
//
// DATABRICKS_SKILLS_REF overrides everything, for evals and reproducibility.
// Otherwise cli-compat.json decides: an entry that pins a release is followed,
// and an entry that tracks latest resolves the skills repo's latest release
// tag. cli-compat.json is the remote control: if a skills release breaks older
// CLIs, their ranges can be pinned to the last compatible release with no CLI
// release, and an entry that also sets allow_downgrade rolls back machines that
// already installed the bad release. (AppKit version resolution is unaffected;
// cli-compat still manages it via its own field.)
//
// A failed latest-release lookup never fails the command on its own: with
// allowFallback, the fallback release is returned with LookupErr set.
// installedRef is the installed release, "v"-prefixed, or "" when nothing
// comparable is installed; it keeps the fallback from going below it. Without
// allowFallback the lookup error is returned, for callers that cannot tell
// whether the fallback would overwrite newer content.
func ResolveRelease(ctx context.Context, installedRef string, allowFallback bool) (Release, error) {
	if ref := env.Get(ctx, refEnv); ref != "" {
		return Release{Ref: ref, Pinned: true}, nil
	}
	sel, err := clicompat.ResolveAgentSkills(ctx)
	if err != nil {
		// Without compatibility data the CLI tracks latest, with the release
		// known at build time as the fallback.
		log.Debugf(ctx, "could not resolve skills compatibility, tracking the latest release: %v", err)
		sel = clicompat.AgentSkills{TrackLatest: true}
	}
	if !sel.TrackLatest {
		pin := "v" + sel.Version
		// A compatibility pin older than the installed release keeps the
		// installed one unless the entry sets allow_downgrade. CLIs up to
		// 1.28.0 share the manifest cache and drop use_latest when they rewrite
		// it, so a pin there can be the fallback of a range that tracks latest,
		// and following it would downgrade the skills each time an older CLI
		// refreshes the cache. Those CLIs drop allow_downgrade too, so a
		// rewritten cache keeps the installed release.
		if !sel.AllowDowngrade && semver.IsValid(installedRef) && semver.Compare(pin, installedRef) < 0 {
			log.Debugf(ctx, "keeping the installed skills %s, which are newer than the compatibility pin %s", installedRef, pin)
			return Release{Ref: installedRef}, nil
		}
		return Release{Ref: pin, Pinned: true}, nil
	}
	ref, lookupErr := lookupLatestRelease(ctx)
	if lookupErr == nil {
		return Release{Ref: ref}, nil
	}
	if !allowFallback {
		return Release{}, fmt.Errorf("resolve latest skills release: %w", lookupErr)
	}
	// The embedded manifest is compiled in, so resolving it only fails for a
	// broken binary; the other releases still stand.
	embedded, _ := clicompat.ResolveEmbeddedAgentSkillsVersion()
	fallback := clicompat.NewestRelease(sel.Version, embedded, build.AgentSkillsFallbackVersion(), installedRef)
	if fallback == "" {
		return Release{}, fmt.Errorf("resolve latest skills release: %w", lookupErr)
	}
	log.Debugf(ctx, "could not resolve the latest skills release (%v); using %s", lookupErr, fallback)
	return Release{Ref: fallback, LookupErr: lookupErr}, nil
}

// latestReleaseMemo holds the result of the first latest-release lookup made
// with a context from WithLatestReleaseMemo.
type latestReleaseMemo struct {
	mu   sync.Mutex
	done bool
	ref  string
	err  error
}

type latestReleaseMemoKey struct{}

// WithLatestReleaseMemo returns a context in which ResolveRelease looks the
// latest release up at most once, and answers later calls, failed lookups
// included, with that result. A command that resolves the release for several
// scopes uses it, so they agree on the latest release and an unreachable
// skills host costs one lookup timeout, not one per scope. It does not cover
// the compatibility manifest, which each call still reads, usually from its
// cache. A context that already has a memo is returned as is.
func WithLatestReleaseMemo(ctx context.Context) context.Context {
	if _, ok := ctx.Value(latestReleaseMemoKey{}).(*latestReleaseMemo); ok {
		return ctx
	}
	return context.WithValue(ctx, latestReleaseMemoKey{}, &latestReleaseMemo{})
}

// LatestReleaseLookedUp returns the latest release that a lookup made with ctx,
// a context from WithLatestReleaseMemo, resolved. It returns "" when no lookup
// ran in ctx, which is the case when DATABRICKS_SKILLS_REF or a compatibility
// pin chose the release, and when the lookup failed. It never looks the
// release up itself.
func LatestReleaseLookedUp(ctx context.Context) string {
	memo, ok := ctx.Value(latestReleaseMemoKey{}).(*latestReleaseMemo)
	if !ok {
		return ""
	}
	memo.mu.Lock()
	defer memo.mu.Unlock()
	if !memo.done || memo.err != nil {
		return ""
	}
	return memo.ref
}

func lookupLatestRelease(ctx context.Context) (string, error) {
	memo, ok := ctx.Value(latestReleaseMemoKey{}).(*latestReleaseMemo)
	if !ok {
		return LatestSkillsReleaseRefFn(ctx)
	}
	// A mutex, not sync.OnceValues: the lookup runs with the first caller's
	// context.
	memo.mu.Lock()
	defer memo.mu.Unlock()
	if !memo.done {
		memo.ref, memo.err = LatestSkillsReleaseRefFn(ctx)
		memo.done = true
	}
	return memo.ref, memo.err
}

// FetchLatestSkillsReleaseRef returns the skills repo's latest release tag as a
// v-prefixed semver string, read from the version file its release workflow
// publishes, once the release's manifest is served. A failed request, an
// unusable response, an invalid or prerelease version, or a release that is not
// published yet returns a *FetchError with stage release. A request that cannot
// be built, for example from a malformed DATABRICKS_SKILLS_BASE_URL, returns a
// plain error instead.
func FetchLatestSkillsReleaseRef(ctx context.Context) (string, error) {
	tag, err := fetchReleaseVersion(ctx, GetSkillsBaseURL(ctx)+"/"+latestReleasePointer, "", "current_version")
	if err != nil {
		return "", err
	}
	if err := checkReleasePublished(ctx, tag); err != nil {
		return "", err
	}
	return tag, nil
}

// FetchLatestSkillsReleaseRefWithToken returns the skills repo's latest GitHub
// release tag from the GitHub REST API, sending token as a bearer header when
// it is not empty. It is for the release build, which has a token: unlike the
// version file FetchLatestSkillsReleaseRef reads, the API only names releases
// whose tag exists, but its unauthenticated requests are rate-limited per IP,
// so the CLI itself does not use it.
func FetchLatestSkillsReleaseRefWithToken(ctx context.Context, token string) (string, error) {
	url := fmt.Sprintf("%s/repos/%s/%s/releases/latest", versioncheck.GitHubAPIURL(ctx), RepoOwner, RepoName)
	return fetchReleaseVersion(ctx, url, token, "tag_name")
}

// fetchReleaseVersion reads the JSON document at url and returns its field as a
// v-prefixed release version. Both lookups name the latest stable release, so
// a prerelease is rejected: tracking latest must never install one.
func fetchReleaseVersion(ctx context.Context, url, token, field string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", fmt.Errorf("failed to create request: %w", err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}

	resp, err := HTTPClient().Do(req)
	if err != nil {
		return "", &FetchError{Stage: FetchStageRelease, Err: err}
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", NewHTTPFetchError(FetchStageRelease, resp, fmt.Errorf("HTTP %d fetching latest skills release", resp.StatusCode))
	}

	var payload map[string]any
	// A response that arrived but names no usable release is still a failed
	// release lookup, so these errors carry the stage too.
	if err := json.NewDecoder(io.LimitReader(resp.Body, MaxFetchBodySize)).Decode(&payload); err != nil {
		return "", &FetchError{Stage: FetchStageRelease, StatusCode: resp.StatusCode, Err: fmt.Errorf("parse latest skills release: %w", err)}
	}
	raw, _ := payload[field].(string)
	tag := strings.TrimSpace(raw)
	if tag == "" {
		return "", &FetchError{Stage: FetchStageRelease, StatusCode: resp.StatusCode, Err: fmt.Errorf("latest skills release has empty %s", field)}
	}
	if !strings.HasPrefix(tag, "v") {
		tag = "v" + tag
	}
	if !semver.IsValid(tag) || semver.Prerelease(tag) != "" {
		return "", &FetchError{Stage: FetchStageRelease, StatusCode: resp.StatusCode, Err: fmt.Errorf("latest skills release has invalid %s %q", field, raw)}
	}
	return tag, nil
}

// checkReleasePublished reports, as a failed release lookup, a release whose
// manifest the skills host does not serve. The version file runs ahead of the
// tags while a release is being cut, and stays ahead when its tag push fails,
// so the release it names is used only once its tag exists. It sends HEAD, so
// the manifest is downloaded once, by the caller.
func checkReleasePublished(ctx context.Context, tag string) error {
	url := GetSkillsBaseURL(ctx) + "/" + tag + "/" + manifestFile
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, url, nil)
	if err != nil {
		return fmt.Errorf("failed to create request: %w", err)
	}
	resp, err := HTTPClient().Do(req)
	if err != nil {
		return &FetchError{Stage: FetchStageRelease, Err: err}
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return NewHTTPFetchError(FetchStageRelease, resp, fmt.Errorf("latest skills release %s is not published (HTTP %d)", tag, resp.StatusCode))
	}
	return nil
}

// GetSkillsBaseURL returns the manifest and skill fetch base URL.
// DATABRICKS_SKILLS_BASE_URL overrides GitHub raw URLs for acceptance tests.
func GetSkillsBaseURL(ctx context.Context) string {
	if base := env.Get(ctx, baseURLEnv); base != "" {
		return strings.TrimRight(base, "/")
	}
	return "https://raw.githubusercontent.com/" + RepoOwner + "/" + RepoName
}
