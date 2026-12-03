package skills

import (
	"context"

	"github.com/databricks/cli/libs/env"
)

// Origin says which kind of source served a catalog. Its values are the names of the proto's SkillsSource enum.
type Origin string

const (
	OriginLive    Origin = "LIVE"
	OriginCache   Origin = "CACHE"
	OriginBundled Origin = "BUNDLED"
	OriginFolder  Origin = "FOLDER"
)

// Record is what a command read from its source, for its telemetry event. WithRecord installs one on a context.
type Record struct {
	Origin Origin

	// Version is the release version of the catalog read, empty when none was.
	Version string

	// SkillName is the skill a ReadFile read, when the catalog lists it and its names are published.
	SkillName string
}

type recordKey struct{}

// WithRecord returns ctx with a new Record for one command run, and that Record.
func WithRecord(ctx context.Context) (context.Context, *Record) {
	rec := &Record{}
	return context.WithValue(ctx, recordKey{}, rec), rec
}

// record wraps src so that reads through it fill in the Record of ctx. Without a Record, src is returned as it is.
func record(ctx context.Context, src Source, origin Origin) Source {
	rec, ok := ctx.Value(recordKey{}).(*Record)
	if !ok {
		return src
	}
	rec.Origin = origin
	r := &recordingSource{Source: src, rec: rec}
	if sizer, ok := src.(FileSizer); ok {
		return &recordingSizer{recordingSource: r, sizer: sizer}
	}
	return r
}

// recordingSource passes every call to the source it wraps, and records what was read.
type recordingSource struct {
	Source
	rec *Record

	// catalog is the last catalog read through this source.
	catalog *Catalog
}

func (r *recordingSource) Catalog(ctx context.Context) (*Catalog, error) {
	catalog, err := r.Source.Catalog(ctx)
	if err != nil {
		return nil, err
	}
	r.catalog = catalog
	r.rec.Version = catalog.Version
	r.rec.Origin = originOf(catalog, r.rec.Origin)
	return catalog, nil
}

// originOf says which kind of source served catalog. The chain serves from the
// cache or the bundled copy when the live release is not used, and labels the
// catalog; any other label keeps the origin the source was recorded with.
func originOf(catalog *Catalog, recorded Origin) Origin {
	switch catalog.Label {
	case cacheLabel:
		return OriginCache
	case BundledLabel:
		return OriginBundled
	}
	return recorded
}

// served returns the catalog the wrapped source served for the bytes it read
// last, so Served sees through the wrapper.
func (r *recordingSource) served() *Catalog {
	return Served(r.Source)
}

func (r *recordingSource) ReadFile(ctx context.Context, skill, file string) ([]byte, error) {
	data, err := r.Source.ReadFile(ctx, skill, file)
	// A read can fall back to the bundled copy, whatever catalog was served.
	if served := Served(r.Source); served != nil {
		r.rec.Origin = originOf(served, r.rec.Origin)
	}
	if err != nil {
		return data, err
	}
	// A source reads a file only for a skill its catalog lists, so a successful read names a listed skill. The catalog
	// still gives the version, which the source's read does not return.
	if _, cerr := r.catalogOnce(ctx); cerr == nil && r.namesArePublished(ctx) {
		r.rec.SkillName = skill
	}
	return data, nil
}

// namesArePublished reports whether the skill names are published. A folder's, or a ref's or base URL's, are the user's.
func (r *recordingSource) namesArePublished(ctx context.Context) bool {
	return r.rec.Origin != OriginFolder && env.Get(ctx, "DATABRICKS_SKILLS_REF") == "" && env.Get(ctx, "DATABRICKS_SKILLS_BASE_URL") == ""
}

// catalogOnce returns the catalog read through this source, reading it first if no call has made one. A read-file
// does not read the catalog itself, so this is where it is read.
func (r *recordingSource) catalogOnce(ctx context.Context) (*Catalog, error) {
	if r.catalog != nil {
		return r.catalog, nil
	}
	return r.Catalog(ctx)
}

// recordingSizer is a recordingSource over a source that sizes its files, so that list-files still finds a FileSizer.
type recordingSizer struct {
	*recordingSource
	sizer FileSizer
}

func (r *recordingSizer) FileSize(ctx context.Context, skill, file string) (int64, error) {
	return r.sizer.FileSize(ctx, skill, file)
}
