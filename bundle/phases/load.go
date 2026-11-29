package phases

import (
	"context"
	"slices"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/bitmap"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/mutator"
	"github.com/databricks/cli/bundle/config/mutator/resourcemutator"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/logdiag"
	"github.com/databricks/cli/libs/structs/structpath"
)

// The load phase loads configuration from disk and performs
// lightweight preprocessing (anything that can be done without network I/O).
func Load(ctx context.Context, b *bundle.Bundle) {
	log.Info(ctx, "Phase: load")

	mutator.DefaultMutators(ctx, b)
}

func LoadDefaultTarget(ctx context.Context, b *bundle.Bundle) {
	log.Info(ctx, "Phase: load")

	mutator.DefaultMutators(ctx, b)
	if logdiag.HasError(ctx) {
		return
	}

	bundle.ApplyContext(ctx, b, mutator.SelectDefaultTarget())
	if logdiag.HasError(ctx) {
		return
	}
	recordConfig(ctx, b)
}

func LoadNamedTarget(ctx context.Context, b *bundle.Bundle, target string) {
	log.Info(ctx, "Phase: load")

	mutator.DefaultMutators(ctx, b)
	if logdiag.HasError(ctx) {
		return
	}

	bundle.ApplyContext(ctx, b, mutator.SelectTarget(target))
	if logdiag.HasError(ctx) {
		return
	}
	recordConfig(ctx, b)
}

// recordConfig starts the bundle bitmap from the config as the user wrote it: the
// files with the selected target merged in. It runs before command-line flags
// (--var, --profile, --force-lock, ...) and the initialize phase set any field.
func recordConfig(ctx context.Context, b *bundle.Bundle) {
	// Target selection concatenates keyed lists, so a target that overrides a
	// job task with the same task_key still has the base task next to it until
	// initialize merges them. Mark the merged result, or the base task's values
	// would be counted too. When the merge fails, initialize reports it; no
	// bitmap is sent rather than one that double counts.
	cfg, err := resourcemutator.MergeKeyedLists(ctx, &b.Config)
	if err != nil {
		log.Debugf(ctx, "bundle bitmap not recorded: %s", err)
		return
	}

	// Loading renamed the deprecated bundle.compute_id to cluster_id. Count the
	// name the user wrote: compute_id, and cluster_id only if it was written too.
	target := b.Config.Bundle.Target
	inScope := func(written []string) bool {
		return slices.Contains(written, "") || slices.Contains(written, target)
	}
	computeIdUsed := inScope(b.ComputeIdWrittenIn)
	if computeIdUsed && !inScope(b.ClusterIdWrittenIn) {
		if err := cfg.Delete(structpath.NewPath(nil, "bundle", "cluster_id")); err != nil {
			log.Debugf(ctx, "bundle bitmap not recorded: %s", err)
			return
		}
	}

	b.Bitmap = bitmap.NewBuilder(bitmap.EmbeddedSchema())
	b.Bitmap.Mark(cfg.View())
	if computeIdUsed {
		marked := config.Root{Bundle: config.Bundle{ComputeId: "set"}}
		b.Bitmap.Mark(marked.View())
	}

	// Include patterns were replaced by the files they match (none, for a glob
	// that matches nothing).
	if patterns := b.IncludePatterns(); len(patterns) > 0 {
		marked := config.Root{Include: patterns}
		b.Bitmap.Mark(marked.View())
	}
}
