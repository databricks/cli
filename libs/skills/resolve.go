package skills

import (
	"context"
	"errors"
	"os"
	"path/filepath"

	"github.com/databricks/cli/libs/env"
)

// dirEnv names a folder that holds a skills release. It is read before any
// other source, so a developer can point the CLI at a local copy.
const dirEnv = "DATABRICKS_SKILLS_DIR"

// ErrNoSource reports that this build has no skills source to read from.
var ErrNoSource = errors.New("no skills source is available in this build")

// Resolve returns the source that serves skills. A folder in
// DATABRICKS_SKILLS_DIR wins when it is set. Otherwise the copy bundled into the
// binary serves them. A build whose bundled copy has no skills has no source,
// and Resolve returns ErrNoSource.
//
// The live release and the cache come later. They will sit in front of the
// bundled copy, which stays the last fallback.
//
// On a context from WithRecord, the source records what it reads into the Record.
func Resolve(ctx context.Context) (Source, error) {
	dir := env.Get(ctx, dirEnv)
	if dir != "" {
		return record(ctx, NewFSSource(os.DirFS(dir), filepath.ToSlash(dir)), OriginFolder), nil
	}

	bundled := NewBundledSource()
	_, err := bundled.Catalog(ctx)
	if errors.Is(err, ErrSourceUnreachable) {
		return nil, ErrNoSource
	}
	if err != nil {
		return nil, err
	}
	return record(ctx, bundled, OriginBundled), nil
}

// LocalCatalog returns the freshest catalog that needs no network call: the
// folder in DATABRICKS_SKILLS_DIR when it is set, otherwise the bundled copy.
// It returns nil when no folder is set and the bundled copy has no skills. It
// follows Resolve, so the two agree on which source is read.
func LocalCatalog(ctx context.Context) (*Catalog, error) {
	src, err := Resolve(ctx)
	if errors.Is(err, ErrNoSource) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return src.Catalog(ctx)
}
