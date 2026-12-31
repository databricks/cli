package validate

import (
	"context"
	"maps"
	"slices"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/env"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/databricks-sdk-go/service/jobs"
)

// ContinuousJobClassicComputeSummary is the recommendation shown for a continuous job
// that runs a task on classic compute.
const ContinuousJobClassicComputeSummary = "A continuous job on classic compute that runs a streaming workload can also run as a serverless pipeline in continuous mode. See https://docs.databricks.com/ldp/concepts/pipeline-mode"

// ContinuousJobClassicCompute recommends a serverless pipeline in continuous mode when
// the bundle has a continuous job that runs a task on classic compute.
func ContinuousJobClassicCompute() bundle.ReadOnlyMutator {
	return &continuousJobClassicCompute{}
}

type continuousJobClassicCompute struct{ bundle.RO }

func (v *continuousJobClassicCompute) Name() string {
	return "validate:continuous_job_classic_compute"
}

func (v *continuousJobClassicCompute) Apply(ctx context.Context, b *bundle.Bundle) diag.Diagnostics {
	var paths []*structpath.PathNode
	var locations []diag.Location

	// Map iteration order is randomized; sort by key for stable output.
	for _, key := range slices.Sorted(maps.Keys(b.Config.Resources.Jobs)) {
		if !ShowContinuousJobClassicComputeNotice(ctx, b.Config.Resources.Jobs[key].JobSettings) {
			continue
		}
		path := structpath.NewPath(nil, "resources", "jobs", key, "continuous")
		paths = append(paths, path)
		locations = append(locations, b.Config.GetLocationsOf(path)...)
	}
	if len(paths) == 0 {
		return nil
	}

	// One recommendation lists every job: deploy prints it on each run, so one per
	// job would repeat the same text.
	return diag.Diagnostics{{
		Severity:  diag.Recommendation,
		Summary:   ContinuousJobClassicComputeSummary,
		Locations: locations,
		Paths:     paths,
	}}
}

// ShowContinuousJobClassicComputeNotice reports whether to show the recommendation for
// job: it is continuous, one of its tasks names a cluster, and
// DATABRICKS_BUNDLE_STREAMING_PIPELINE_NOTICE turns the recommendation on.
func ShowContinuousJobClassicComputeNotice(ctx context.Context, job jobs.JobSettings) bool {
	return env.StreamingPipelineNotice(ctx) && job.Continuous != nil && slices.ContainsFunc(job.Tasks, runsOnClassicCompute)
}

// runsOnClassicCompute reports whether the task, or the task its for_each_task runs,
// names a cluster.
func runsOnClassicCompute(task jobs.Task) bool {
	if task.NewCluster != nil || task.JobClusterKey != "" || task.ExistingClusterId != "" {
		return true
	}
	return task.ForEachTask != nil && runsOnClassicCompute(task.ForEachTask.Task)
}
