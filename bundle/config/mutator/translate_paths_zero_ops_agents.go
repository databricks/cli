package mutator

import (
	"context"

	"github.com/databricks/cli/bundle/config/mutator/paths"
	"github.com/databricks/cli/libs/dyn"
)

func (t *translateContext) applyZeroOpsAgentTranslations(ctx context.Context, v dyn.Value) (dyn.Value, error) {
	return paths.VisitZeroOpsAgentPaths(v, func(p dyn.Path, mode paths.TranslateMode, v dyn.Value) (dyn.Value, error) {
		return t.rewriteValue(ctx, p, v, t.b.BundleRootPath, translateOptions{Mode: mode})
	})
}
