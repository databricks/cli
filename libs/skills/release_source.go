package skills

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/databricks/cli/libs/log"
	"golang.org/x/mod/semver"
)

// releaseTimeout bounds one call to the published release, the release lookup
// included, so an interactive command falls back to another source promptly
// when GitHub does not answer. A variable so the tests can shorten it.
var releaseTimeout = 5 * time.Second

// releaseSource reads the published release. ref is empty to follow the
// release ResolveRelease resolves, and a release tag once At has pinned it.
type releaseSource struct {
	ref string
	// memo is shared by the sources At derives, so a command that read the
	// catalog does not fetch the manifest again for each file.
	memo *manifestMemo
}

// NewReleaseSource returns a Source over the published skills release: the
// release ResolveRelease resolves, read from GetSkillsBaseURL. Each Catalog call
// reads the release again, and a file read reuses the manifest the last Catalog
// call validated, so a command fetches the manifest once. A release that cannot be reached, by a timeout, a refused
// connection or a server error, fails with ErrSourceUnreachable.
func NewReleaseSource() Source {
	return releaseSource{memo: &manifestMemo{}}
}

// At returns the source that reads the release with the given Catalog.Version,
// whatever the latest release is by now, so a command reads its files at the
// release of the catalog it served. A version that is not a release tag (a
// pinned branch or commit) is already fixed by DATABRICKS_SKILLS_REF, so the
// source is returned as it is.
func (s releaseSource) At(version string) Source {
	if tag := "v" + version; semver.IsValid(tag) && ReleaseVersion(tag) == version {
		return releaseSource{ref: tag, memo: s.memo}
	}
	return s
}

func (s releaseSource) Catalog(ctx context.Context) (*Catalog, error) {
	ctx, cancel := context.WithTimeout(ctx, releaseTimeout)
	defer cancel()
	src, rel, err := openRelease(ctx, s.ref, s.memo)
	if err != nil {
		return nil, err
	}
	catalog, err := src.Catalog(ctx)
	if err != nil {
		return nil, err
	}
	// The manifest's version field is the manifest schema version, the same in
	// every release, so the release tag names the release instead.
	catalog.Version = ReleaseVersion(rel.Ref)
	// The fallback release may be older than the current one, so a chain must
	// not cache it as fresh.
	if rel.LookupErr != nil {
		catalog.Stale = true
		catalog.Reason = "the latest release could not be looked up, so an older one was read"
	}
	return catalog, nil
}

func (s releaseSource) ReadFile(ctx context.Context, skill, file string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, releaseTimeout)
	defer cancel()
	src, _, err := openRelease(ctx, s.ref, s.memo)
	if err != nil {
		return nil, err
	}
	return src.ReadFile(ctx, skill, file)
}

// openRelease reads the release ref, or resolves the release with ResolveRelease
// when ref is empty, and returns a Source that reads that release's files over
// HTTP. When the latest release cannot be resolved it reads the fallback
// release and sets LookupErr on the Release it returns; a release that cannot be
// resolved at all is ErrSourceUnreachable, and the caller decides what to serve
// instead.
func openRelease(ctx context.Context, ref string, memo *manifestMemo) (Source, Release, error) {
	rel := Release{Ref: ref, Pinned: true}
	if ref == "" {
		var err error
		rel, err = ResolveRelease(ctx, "", true)
		if err != nil {
			return nil, Release{}, unreachable(err)
		}
		if rel.LookupErr != nil {
			log.Debugf(ctx, "could not resolve the latest skills release (%v); reading %s", rel.LookupErr, rel.Ref)
		}
	}
	base := GetSkillsBaseURL(ctx) + "/" + rel.Ref
	return &fsSource{
		read: func(ctx context.Context, name string) ([]byte, error) {
			// Only the manifest is capped, as the installer caps it. Skill
			// files are read whole.
			return fetchRelease(ctx, releaseFileURL(base, name), name == manifestFile)
		},
		label: redactUserinfo(base),
		memo:  memo,
	}, rel, nil
}

// redactUserinfo drops the user and password from a URL, so a base URL that
// carries credentials does not reach the label that commands print. A value that
// is not a URL is returned as given.
func redactUserinfo(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.User == nil {
		return raw
	}
	u.User = nil
	return u.String()
}

// ReleaseVersion strips the leading "v" from a full vMAJOR.MINOR.PATCH tag,
// including one with +build metadata. Any other ref, such as a branch named
// vendor-fix or v2, is returned as given, so vendor-fix does not become
// endor-fix. The installer shows versions with it too.
func ReleaseVersion(ref string) string {
	// semver.Canonical drops build metadata, so compare without it.
	base, _, _ := strings.Cut(ref, "+")
	if semver.IsValid(ref) && semver.Canonical(base) == base {
		return strings.TrimPrefix(ref, "v")
	}
	return ref
}

// releaseFileURL returns the URL of the file name in the release at base.
func releaseFileURL(base, name string) string {
	return base + "/" + EscapeFilePath(name)
}

// EscapeFilePath escapes each slash-separated element of a skill file path, so
// a '#', '?' or '%' in a name stays part of the path instead of starting a
// fragment or a query. Ordinary names are unchanged.
func EscapeFilePath(name string) string {
	segments := strings.Split(name, "/")
	for i, segment := range segments {
		segments[i] = url.PathEscape(segment)
	}
	return strings.Join(segments, "/")
}

// unreachable marks err as ErrSourceUnreachable. It leaves err alone when err
// already carries the mark, so an error is not wrapped twice, and when the caller
// cancelled the call: a cancel is the caller's choice, not a source that cannot
// be reached, so a fallback caller must not try another source after it.
func unreachable(err error) error {
	if errors.Is(err, ErrSourceUnreachable) || errors.Is(err, context.Canceled) {
		return err
	}
	return fmt.Errorf("%w: %w", ErrSourceUnreachable, err)
}

// errReleaseNotFound reports a release file the server does not have (HTTP 404).
// It matches fs.ErrNotExist and not ErrSourceUnreachable, so a caller that falls
// back on unreachable sources does not serve other content for a missing file
// or for a ref that names no release. The error names the file's URL, which
// carries the ref.
var errReleaseNotFound = errors.New("release file not found")

// fetchRelease downloads one file of a release. A 404 is errReleaseNotFound.
// Every other failure to get the file is ErrSourceUnreachable, except a capped
// read of a body over MaxFetchBodySize, which is ErrManifestTooLarge. The capped
// read stops one byte past the cap, so an oversized body is told apart from one
// that fits exactly.
func fetchRelease(ctx context.Context, fileURL string, capped bool) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fileURL, nil)
	if err != nil {
		return nil, unreachable(err)
	}
	resp, err := HTTPClient().Do(req)
	if err != nil {
		return nil, unreachable(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return nil, fmt.Errorf("%w at %s: %w", errReleaseNotFound, fileURL, fs.ErrNotExist)
	}
	if resp.StatusCode != http.StatusOK {
		stage := FetchStageFile
		if capped {
			stage = FetchStageManifest
		}
		// A FetchError keeps the status, so a 403 or 429 can be told apart.
		return nil, unreachable(NewHTTPFetchError(stage, resp, fmt.Errorf("HTTP %d from %s", resp.StatusCode, fileURL)))
	}
	var body io.Reader = resp.Body
	if capped {
		body = io.LimitReader(resp.Body, MaxFetchBodySize+1)
	}
	data, err := io.ReadAll(body)
	if err != nil {
		return nil, unreachable(err)
	}
	if capped && len(data) > MaxFetchBodySize {
		return nil, ErrManifestTooLarge
	}
	return data, nil
}
