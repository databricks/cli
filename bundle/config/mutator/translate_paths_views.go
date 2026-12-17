package mutator

import (
	"context"

	"github.com/databricks/cli/bundle/config/mutator/paths"
	"github.com/databricks/cli/libs/dyn"
)

func (t *translateContext) applyViewTranslations(ctx context.Context, v dyn.Value) (dyn.Value, error) {
	// Rewrite the `file_path` field of views and metric views to a path relative
	// to the bundle sync root. ConfigureViewDefinitions loads the file at this
	// path into `query` or `spec`.
	return paths.VisitViewPaths(v, func(p dyn.Path, mode paths.TranslateMode, v dyn.Value) (dyn.Value, error) {
		opts := translateOptions{
			Mode: mode,
		}

		return t.rewriteValue(ctx, p, v, t.b.BundleRootPath, opts)
	})
}
