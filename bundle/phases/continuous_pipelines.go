package phases

import (
	"context"
	"fmt"
	"maps"
	"slices"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/bundle/run/progress"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/databricks-sdk-go/service/pipelines"
)

var finishedUpdateStates = []pipelines.UpdateStateInfoState{
	pipelines.UpdateStateInfoStateCompleted,
	pipelines.UpdateStateInfoStateFailed,
	pipelines.UpdateStateInfoStateCanceled,
}

// logContinuousPipelineUpdates prints the active update of each continuous pipeline that the
// deploy created or changed. The backend starts or restarts an update on every create and edit
// of a continuous pipeline, so a following start-update fails with "An active update already
// exists" unless the user knows about it.
func logContinuousPipelineUpdates(ctx context.Context, b *bundle.Bundle, plan *deployplan.Plan) {
	if b.Quiet >= bundle.QuietAll {
		return
	}

	w := b.WorkspaceClient(ctx)
	for _, name := range slices.Sorted(maps.Keys(b.Config.Resources.Pipelines)) {
		p := b.Config.Resources.Pipelines[name]
		//nolint:staticcheck // SA1019: pipeline continuous is deprecated in the SDK but remains a supported bundle config field
		if p == nil || !p.Continuous || p.ID == "" {
			continue
		}

		key := "resources.pipelines." + name
		entry, ok := plan.Plan[key]
		if !ok || entry.StateOnly {
			continue
		}
		if entry.Action != deployplan.Create && entry.Action != deployplan.Recreate && entry.Action != deployplan.Update {
			continue
		}
		if _, applied := b.DeploymentBundle.DeployDurations.Load(key); !applied {
			continue
		}

		pipeline, err := w.Pipelines.GetByPipelineId(ctx, p.ID)
		if err != nil {
			log.Warnf(ctx, "Failed to read the active update of pipeline %s: %s", name, err)
			continue
		}
		if len(pipeline.LatestUpdates) == 0 {
			continue
		}
		update := pipeline.LatestUpdates[0]
		if slices.Contains(finishedUpdateStates, update.State) {
			continue
		}

		url := progress.NewPipelineUpdateUrlEvent(w.Config.Host, update.UpdateId, p.ID).Url
		cmdio.LogString(ctx, fmt.Sprintf("Continuous pipeline %s is running update %s: %s", name, update.UpdateId, url))
	}
}
