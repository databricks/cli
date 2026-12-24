package mutator

import (
	"context"

	"github.com/databricks/cli/bundle/config/mutator/paths"
	"github.com/databricks/cli/libs/dyn"
)

func (t *translateContext) applyClusterLibrariesTranslations(ctx context.Context, v dyn.Value) (dyn.Value, error) {
	return paths.VisitClusterLibrariesPaths(v, func(p dyn.Path, mode paths.TranslateMode, v dyn.Value) (dyn.Value, error) {
		// Like job task libraries, these are uploaded rather than synced, so they
		// may be outside the sync root.
		opts := translateOptions{
			Mode:                     mode,
			AllowPathOutsideSyncRoot: true,
		}
		return t.rewriteLibraryPathWithFallback(ctx, p, v, opts, true)
	})
}
