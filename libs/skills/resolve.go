package skills

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/databricks/cli/libs/env"
)

// dirEnv names a folder that holds a skills release. It is read before any
// other source, so a developer can point the CLI at a local copy.
const dirEnv = "DATABRICKS_SKILLS_DIR"

// refEnv and baseURLEnv pin the live source to one release and to a mirror.
const (
	refEnv     = "DATABRICKS_SKILLS_REF"
	baseURLEnv = "DATABRICKS_SKILLS_BASE_URL"
)

// pinnedSource reports whether the live source is pinned to a release or a
// mirror. The cache, which is keyed by release version only, is off for it.
func pinnedSource(ctx context.Context) bool {
	return env.Get(ctx, refEnv) != "" || env.Get(ctx, baseURLEnv) != ""
}

// Resolve returns the source that serves skills. A folder in
// DATABRICKS_SKILLS_DIR wins when it is set, and no other source is read.
// Otherwise the chain serves them: the published release, then the disk cache,
// then the copy bundled into the binary (see NewChain). A run pinned to a
// release with DATABRICKS_SKILLS_REF never falls back to the bundled copy,
// which is another release.
//
// A command that reads files calls Catalog first and then ReadFile on the
// source Resolve returned, so it reads at the release of the catalog it served.
//
// On a context from WithRecord, the source records what it reads into the Record. Its skill names are recorded
// only when they are published: a folder's, or a pinned ref's or mirror's, are the user's own.
func Resolve(ctx context.Context) (Source, error) {
	dir := env.Get(ctx, dirEnv)
	if dir != "" {
		return record(ctx, NewFSSource(os.DirFS(dir), filepath.ToSlash(dir)), OriginFolder, false), nil
	}
	return record(ctx, NewChain(NewReleaseSource(), NewCache(ctx), bundledFallback(ctx)), OriginLive, !pinnedSource(ctx)), nil
}

// bundledFallback is the bundled copy, or a source with nothing in it when the
// run is pinned to a release.
func bundledFallback(ctx context.Context) Source {
	if env.Get(ctx, refEnv) != "" {
		return emptySource{}
	}
	return NewBundledSource()
}

// emptySource has no skills.
type emptySource struct{}

func (emptySource) Catalog(context.Context) (*Catalog, error) {
	return nil, fmt.Errorf("%w: no bundled copy is used for a pinned release", ErrSourceUnreachable)
}

func (emptySource) ReadFile(context.Context, string, string) ([]byte, error) {
	return nil, fmt.Errorf("%w: no bundled copy is used for a pinned release", ErrSourceUnreachable)
}

// LocalCatalog returns the catalog that needs no network call: the folder in
// DATABRICKS_SKILLS_DIR when it is set, otherwise the newest cached catalog,
// otherwise the bundled copy. It returns nil when none has skills. A catalog
// from the cache or the bundled copy is Stale, since it was not checked
// against the live source.
func LocalCatalog(ctx context.Context) (*Catalog, error) {
	if env.Get(ctx, dirEnv) != "" {
		src, err := Resolve(ctx)
		if err != nil {
			return nil, err
		}
		return src.Catalog(ctx)
	}
	if cached, ok := NewCache(ctx).Latest(); ok {
		return fromCache(cached, true), nil
	}
	catalog, err := bundledFallback(ctx).Catalog(ctx)
	if errors.Is(err, ErrSourceUnreachable) {
		return nil, nil
	}
	return catalog, err
}

// ProvenanceLine says where a stale catalog came from, for a command to print
// on stderr: the copy, its release, its age and why the live release was not
// used. A copy with no fetch time, the bundled one, names no age.
func ProvenanceLine(catalog *Catalog, now time.Time) string {
	line := fmt.Sprintf("Skills come from %s (release %s", filepath.ToSlash(catalog.Label), catalog.Version)
	if !catalog.FetchedAt.IsZero() {
		line += ", fetched " + age(now.Sub(catalog.FetchedAt))
	}
	line += ")."
	if catalog.Reason != "" {
		line += " The live release was not used: " + catalog.Reason + "."
	}
	return line + " The skills may be out of date."
}

// age renders a duration as a short "3h ago". A negative duration, from a clock
// that moved back, reads as just now.
func age(d time.Duration) string {
	switch {
	case d < time.Minute:
		return "less than a minute ago"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d/time.Minute))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh ago", int(d/time.Hour))
	default:
		return fmt.Sprintf("%dd ago", int(d/(24*time.Hour)))
	}
}
