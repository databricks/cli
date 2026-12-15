package skills

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/log"
)

// catalogFreshFor is how long a cached catalog is served without asking the live source.
const catalogFreshFor = 10 * time.Minute

// catalogLongWaitAfter lets a slow but working connection eventually refresh
// a catalog instead of serving the same stale release indefinitely.
const catalogLongWaitAfter = 24 * time.Hour

// cacheLabel says where a catalog served from the cache came from.
const cacheLabel = "cached copy"

// chain serves skills from the live source, then the cache, then the bundled copy.
type chain struct {
	live    Source
	cache   *Cache
	bundled Source
	now     func() time.Time

	// mu guards last.
	mu sync.Mutex
	// last is what the latest Catalog or ReadFile call served. A command's
	// ReadFile reads at its release.
	last *catalogRead
}

// releasePinner is implemented by a live source that can read one release
// whatever the latest is by now.
type releasePinner interface {
	At(version string) Source
}

// NewChain returns a Source that prefers the live source and falls back to
// the cache and then to the bundled copy. A nil cache stores nothing.
//
// Catalog serves a cached catalog younger than catalogFreshFor without a live
// call. Otherwise it asks the live source and caches the result. When the live
// source is unreachable, it serves the newest cached catalog, or the bundled
// catalog when nothing is cached, both marked Stale.
//
// ReadFile reads a file at the release of the catalog the last Catalog call
// served, or of the catalog it serves itself when Catalog was not called. It
// serves the cached file when there is one, and otherwise reads the file from
// that release, never from a newer one, and caches it. A file the catalog does
// not list, and the files of a skill that is not portable to every OS, are read
// live each time and never cached. A cached catalog older
// than catalogFreshFor is checked against the live source first, so a command
// that reads a file should call Catalog before. When the live source is
// unreachable, ReadFile serves the bundled copy, even when it is another release
// than the catalog's, and the served catalog is then the bundled copy. A live source that cannot read one release
// reads its latest, so with a fresh cached catalog an uncached file may come
// from a newer release.
//
// Each live call is limited by planBudget. A catalog older than
// catalogLongWaitAfter gets the full liveBudget to receive its first answer.
// A call that runs out of its budget falls back, and the
// fallback is Stale with the reason "live source timed out after <budget>".
//
// Both fall back only for an error that wraps ErrSourceUnreachable, and not
// once the caller's context is canceled.
func NewChain(live Source, cache *Cache, bundled Source) Source {
	return newChain(live, cache, bundled, time.Now)
}

func newChain(live Source, cache *Cache, bundled Source, now func() time.Time) *chain {
	return &chain{live: live, cache: cache, bundled: bundled, now: now}
}

// catalogRead is the catalog a read serves, with what catalog() learned on the way.
type catalogRead struct {
	cat *Catalog
	// bundled is the bundled catalog when catalog() read it, else nil.
	bundled *Catalog
	// liveErr is the live failure behind a stale catalog, else nil.
	liveErr error
}

func (c *chain) Catalog(ctx context.Context) (*Catalog, error) {
	cached, _ := c.cache.Latest()
	read, err := c.catalog(ctx, cached)
	if err != nil {
		return nil, err
	}
	c.setLast(read)
	return read.cat, nil
}

func (c *chain) setLast(read *catalogRead) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.last = read
}

// served returns the catalog the chain served for the bytes it read last.
func (c *chain) served() *Catalog {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.last == nil {
		return nil
	}
	return c.last.cat
}

// Served returns the catalog that describes the bytes src served last: the
// catalog of its latest Catalog call, or the bundled copy once a file read fell
// back to it. It returns nil for a source that is not the chain, or before any
// call.
func Served(src Source) *Catalog {
	if s, ok := src.(interface{ served() *Catalog }); ok {
		return s.served()
	}
	return nil
}

// catalog returns the catalog to serve, given the newest cached catalog, which
// is nil when nothing is cached.
func (c *chain) catalog(ctx context.Context, cached *Catalog) (*catalogRead, error) {
	age := time.Duration(-1)
	if cached != nil {
		age = c.now().Sub(cached.FetchedAt)
	}
	recentCache := cached != nil && age >= 0 && age < catalogLongWaitAfter
	standIn := cached != nil
	if !standIn {
		standIn = c.hasBundled(ctx)
	}
	plan, err := planBudget(ctx, recentCache, standIn)
	if err != nil {
		return nil, err
	}
	// A negative age, from a clock that moved back, is not fresh.
	if cached != nil {
		if age >= 0 && age < catalogFreshFor {
			return &catalogRead{cat: fromCache(cached, false)}, nil
		}
	}
	live, liveErr := withLiveBudget(ctx, plan, c.live.Catalog)
	if liveErr == nil {
		// A live source that itself served stale data keeps its own fetch time
		// and is not cached, so it is not served as fresh later.
		if !live.Stale {
			live.FetchedAt = c.now()
			if err := c.cache.putCatalog(storedCopy(cached, live)); err != nil {
				log.Debugf(ctx, "[skills] cache catalog: %v", err)
			}
		}
		if live.Stale && cached != nil {
			// A live catalog that is itself a fallback (the latest release could
			// not be looked up) is no better than the cached copy, which may be a
			// newer release.
			cat := fromCache(cached, true)
			cat.Reason = live.Reason
			return &catalogRead{cat: cat}, nil
		}
		return &catalogRead{cat: live}, nil
	}
	if !fallsBack(ctx, liveErr) {
		return nil, liveErr
	}
	if cached != nil {
		cat := fromCache(cached, true)
		cat.Reason = staleReason(liveErr)
		return &catalogRead{cat: cat, liveErr: liveErr}, nil
	}
	bundled, err := c.bundled.Catalog(ctx)
	if err != nil {
		return nil, noSkillsError(liveErr, err)
	}
	bundled.Stale = true
	bundled.Reason = staleReason(liveErr)
	return &catalogRead{cat: bundled, bundled: bundled, liveErr: liveErr}, nil
}

// noSkillsError says that no source has skills. It names the live failure, and
// the bundled failure only when the bundled copy is broken rather than absent.
func noSkillsError(liveErr, bundledErr error) error {
	if errors.Is(bundledErr, ErrSourceUnreachable) {
		return fmt.Errorf("cannot get the skills: %w (there is no cached or bundled copy to use instead)", liveErr)
	}
	return fmt.Errorf("cannot get the skills: %w (the bundled copy failed too: %w)", liveErr, bundledErr)
}

// storedCopy returns the copy of live to cache. When a clock moved back has
// stamped the newest cached catalog after live, the copy is stamped one
// nanosecond after it, so Latest keeps the newest write. A tie on the stamp
// would be broken by release version, which would keep the older release if the
// live one were older than the cached one.
func storedCopy(newest, live *Catalog) *Catalog {
	cp := *live
	if newest != nil && !cp.FetchedAt.After(newest.FetchedAt) {
		cp.FetchedAt = newest.FetchedAt.Add(time.Nanosecond)
	}
	return &cp
}

// fallsBack reports whether err lets the chain fall back. Only an unreachable
// source does, and only while the caller still wants the answer: once the
// caller has canceled, the live error is returned instead.
func fallsBack(ctx context.Context, err error) bool {
	return errors.Is(err, ErrSourceUnreachable) && ctx.Err() == nil
}

// fromCache marks cat as served from the cache. It is stale when the live
// source could not refresh it.
func fromCache(cat *Catalog, stale bool) *Catalog {
	cat.Label = cacheLabel
	cat.Stale = stale
	return cat
}

func (c *chain) ReadFile(ctx context.Context, skill, file string) ([]byte, error) {
	read, err := c.readCatalog(ctx)
	if err != nil {
		return nil, err
	}
	version := read.cat.Version
	// A skill that is not portable to every OS is read live each time: on a
	// case-insensitive filesystem the cache could return another file's bytes.
	cacheFiles := cacheableFile(read.cat, skill, file)
	if cacheFiles {
		if data, ok := c.cache.readFile(version, skill, file); ok {
			return data, nil
		}
	}
	// The live source already failed while reading the catalog, so it is not asked again.
	// Stale alone does not mean that: a live source that is itself a cache can report Stale.
	// A catalog call that only ran out of time is the exception when a cached
	// release is served: the server may be slow rather than down, so the file is
	// tried live at that release under the file budget.
	if read.liveErr != nil && (!isTimeout(read.liveErr) || read.cat.Label != cacheLabel) {
		return c.fallBack(ctx, read, skill, file)
	}
	live := c.live
	// A pinned ref names the release for catalog and files alike.
	if p, ok := live.(releasePinner); ok && env.Get(ctx, refEnv) == "" {
		live = p.At(version)
	}
	// A newer catalog may list files absent from the bundled snapshot. Those
	// reads keep the longer budget because no local copy can stand in.
	bundled, bundledErr := c.bundled.Catalog(ctx)
	canStandIn := bundledErr == nil && cacheableFile(bundled, skill, file)
	plan, err := planBudget(ctx, false, canStandIn)
	if err != nil {
		return nil, err
	}
	data, liveErr := withLiveBudget(ctx, plan, func(ctx context.Context) ([]byte, error) {
		return live.ReadFile(ctx, skill, file)
	})
	if liveErr == nil {
		if cacheFiles {
			if err := c.cache.writeFile(version, skill, file, data); err != nil {
				log.Debugf(ctx, "[skills] cache file %q of skill %q: %v", file, skill, err)
			}
		}
		return data, nil
	}
	if !fallsBack(ctx, liveErr) {
		return nil, liveErr
	}
	read.liveErr = liveErr
	read.cat = withReason(read.cat, liveErr)
	return c.fallBack(ctx, read, skill, file)
}

// cacheableFile reports whether the file of the named skill in cat may be read
// from and written to the cache: the catalog lists the file, and UnportableSkill
// finds nothing wrong with the skill. A file it does not list always goes live,
// so on a case-insensitive filesystem a request for "skill.md" cannot return
// the cached bytes of "SKILL.md".
func cacheableFile(cat *Catalog, name, file string) bool {
	for _, s := range cat.Skills {
		if s.Name == name {
			return slices.Contains(s.Files, file) && UnportableSkill(name, s.Files) == ""
		}
	}
	return false
}

// hasBundled reports whether the bundled copy has skills to stand in for the
// live source. A run pinned to a release has none.
func (c *chain) hasBundled(ctx context.Context) bool {
	_, err := c.bundled.Catalog(ctx)
	return err == nil
}

// isTimeout reports whether err is a live call that ran out of its budget.
func isTimeout(err error) bool {
	_, ok := errors.AsType[*timeoutError](err)
	return ok
}

// readCatalog returns the catalog the next read is at: the one the last
// Catalog call served, or else a fresh one.
func (c *chain) readCatalog(ctx context.Context) (*catalogRead, error) {
	c.mu.Lock()
	last := c.last
	c.mu.Unlock()
	if last != nil {
		return &catalogRead{cat: last.cat, bundled: last.bundled, liveErr: last.liveErr}, nil
	}
	cached, _ := c.cache.Latest()
	read, err := c.catalog(ctx, cached)
	if err != nil {
		return nil, err
	}
	c.setLast(read)
	return read, nil
}

// withReason returns cat as a stale copy of the same release, with the reason
// the live source was not used.
func withReason(cat *Catalog, liveErr error) *Catalog {
	cp := *cat
	cp.Stale = true
	cp.Reason = staleReason(liveErr)
	return &cp
}

// fallBack serves a file from the bundled copy, which may be another release
// than the catalog's: the command prints the provenance of the bytes it got. The
// live failure stays in the error.
func (c *chain) fallBack(ctx context.Context, read *catalogRead, skill, file string) ([]byte, error) {
	data, bundled, err := c.readBundled(ctx, read.bundled, skill, file)
	if err != nil {
		return nil, fmt.Errorf("cannot read %q of skill %q: %w (%w)", file, skill, read.liveErr, err)
	}
	// The bytes are the bundled copy's, whatever catalog the command served.
	bundled = withReason(bundled, read.liveErr)
	c.setLast(&catalogRead{cat: bundled, bundled: bundled, liveErr: read.liveErr})
	return data, nil
}

// readBundled reads a file from the bundled copy, whatever its release.
// bundled is the bundled catalog when catalog() already read it, and nil when it
// has to be read here. It returns the bundled catalog.
func (c *chain) readBundled(ctx context.Context, bundled *Catalog, skill, file string) ([]byte, *Catalog, error) {
	if bundled == nil {
		var err error
		bundled, err = c.bundled.Catalog(ctx)
		if err != nil {
			return nil, nil, fmt.Errorf("bundled copy: %w", err)
		}
	}
	data, err := c.bundled.ReadFile(ctx, skill, file)
	if err != nil {
		return nil, nil, fmt.Errorf("bundled copy: %w", err)
	}
	return data, bundled, nil
}

// FileSize reports sizes only for the bundled copy. A release is read over
// HTTP and a cached file may not be on disk, so neither is sized, and
// list-files omits the sizes of a live or cached catalog on purpose.
func (c *chain) FileSize(ctx context.Context, skill, file string) (int64, error) {
	if served := c.served(); served != nil && served.Label == BundledLabel {
		if sizer, ok := c.bundled.(FileSizer); ok {
			return sizer.FileSize(ctx, skill, file)
		}
	}
	return 0, fmt.Errorf("%w: %q in skill %q", ErrNoSize, file, skill)
}
