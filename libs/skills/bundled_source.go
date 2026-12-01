package skills

import (
	"context"
	"embed"
	"fmt"
	"io/fs"
	"strings"
	"time"
)

// bundledSnapshot is a skills release compiled into the binary. Resolve serves
// it today when no skills folder is set; once the live release and the cache
// exist it stays the last fallback. The repo holds only an empty manifest; the
// release build fills the snapshot with the latest skills release.
//
// The all: prefix embeds files whose names start with "." or "_" too. Without
// it the compiler drops them silently, and a skill file such as
// scripts/__init__.py would be listed in the catalog but missing from the copy.
//
//go:embed all:snapshot
var bundledSnapshot embed.FS

// BundledReleaseFile is the file of the snapshot that holds the release tag the
// snapshot was built from. The release build writes it, so the bundled copy's
// version is comparable with a live release's. A snapshot without it reports
// the manifest's version.
const BundledReleaseFile = "release.txt"

// BundledLabel says where a catalog from the bundled snapshot came from.
const BundledLabel = "bundled copy"

// bundledFS is the root of the compiled-in snapshot. Tests replace it through
// SetBundledFSForTest to serve a snapshot that has skills.
var bundledFS = subSnapshot()

func subSnapshot() fs.FS {
	sub, err := fs.Sub(bundledSnapshot, "snapshot")
	if err != nil {
		panic(err)
	}
	return sub
}

// SetBundledFSForTest makes the bundled source serve fsys, a release laid out
// like the snapshot folder. It returns a function that restores the compiled-in
// snapshot. It is for tests only, and tests that call it must not run in
// parallel.
func SetBundledFSForTest(fsys fs.FS) (restore func()) {
	prev := bundledFS
	bundledFS = fsys
	return func() { bundledFS = prev }
}

// NewBundledSource returns the source over the snapshot compiled into the
// binary. A snapshot with no skills reports ErrSourceUnreachable, so a
// development build behaves as if it had no bundled copy.
func NewBundledSource() Source {
	return newBundledSource(bundledFS)
}

// newBundledSource serves a snapshot rooted at fsys. NewBundledSource passes
// the package variable here; tests replace that through SetBundledFSForTest.
func newBundledSource(fsys fs.FS) Source {
	return &bundledSource{src: NewFSSource(fsys, BundledLabel), fsys: fsys}
}

type bundledSource struct {
	src  Source
	fsys fs.FS
}

// Catalog reports the snapshot as a stale copy with no fetch time. The binary
// does not record when the snapshot was built, so it is never reported as
// current.
func (s *bundledSource) Catalog(ctx context.Context) (*Catalog, error) {
	catalog, err := s.src.Catalog(ctx)
	if err != nil {
		return nil, err
	}
	if len(catalog.Skills) == 0 {
		return nil, fmt.Errorf("%w: the bundled copy has no skills", ErrSourceUnreachable)
	}
	if tag, err := fs.ReadFile(s.fsys, BundledReleaseFile); err == nil && strings.TrimSpace(string(tag)) != "" {
		catalog.Version = strings.TrimSpace(string(tag))
	}
	catalog.FetchedAt = time.Time{}
	catalog.Stale = true
	return catalog, nil
}

func (s *bundledSource) ReadFile(ctx context.Context, skill, file string) ([]byte, error) {
	if _, err := s.Catalog(ctx); err != nil {
		return nil, err
	}
	return s.src.ReadFile(ctx, skill, file)
}

// FileSize forwards to the snapshot, so list-files reports sizes for it too.
func (s *bundledSource) FileSize(ctx context.Context, skill, file string) (int64, error) {
	if _, err := s.Catalog(ctx); err != nil {
		return 0, err
	}
	sizer, ok := s.src.(FileSizer)
	if !ok {
		return 0, fmt.Errorf("%w: %q in skill %q", ErrNoSize, file, skill)
	}
	return sizer.FileSize(ctx, skill, file)
}
