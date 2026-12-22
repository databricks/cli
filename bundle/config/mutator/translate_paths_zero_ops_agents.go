package mutator

import (
	"context"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/mutator/paths"
	"github.com/databricks/cli/libs/structs/structpath"
)

func (t *translateContext) applyZeroOpsAgentTranslations(ctx context.Context, r *config.Root) error {
	return paths.VisitZeroOpsAgentPaths(r, func(p *structpath.PathNode, mode paths.TranslateMode, s *string) error {
		return t.rewriteAt(ctx, p, s, translateOptions{Mode: mode})
	})
}
