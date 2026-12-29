package resourcemutator

import (
	"context"

	"github.com/databricks/cli/bundle/config/rules"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
)

// MergeKeyedLists returns a copy of cfg with the list merges that initialize runs
// (MergeJobClusters, MergeJobParameters, MergeJobTasks, MergePipelineClusters,
// MergeApps and MergeGrants) applied, in the same order. A target that overrides an
// element of a keyed list (e.g. a job task with the same task_key) is concatenated by
// target selection, and merged into one element only by these. It lets a caller see
// that result without running initialize.
func MergeKeyedLists(ctx context.Context, cfg *config.Root) (*config.Root, error) {
	b := &bundle.Bundle{}
	if err := b.Config.Assign(nil, cfg.View().Written()); err != nil {
		return nil, err
	}
	// Applied directly rather than through bundle.ApplyContext: their diagnostics are
	// the caller's to report, not the command's.
	for _, m := range []bundle.Mutator{
		bundle.RulesStep("rules.Merges", rules.Merges),
		MergeApps(),
		MergeGrants(),
	} {
		if err := m.Apply(ctx, b).Error(); err != nil {
			return nil, err
		}
	}
	return &b.Config, nil
}
