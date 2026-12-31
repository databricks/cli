package validate

import (
	"testing"

	"github.com/databricks/cli/bundle/config/resources"
	bundleenv "github.com/databricks/cli/bundle/env"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/databricks-sdk-go/service/compute"
	"github.com/databricks/databricks-sdk-go/service/jobs"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestContinuousJobClassicCompute(t *testing.T) {
	continuous := &jobs.Continuous{}

	for _, tc := range []struct {
		name string
		job  jobs.JobSettings
		want bool
	}{
		{
			name: "continuous with new_cluster",
			job: jobs.JobSettings{
				Continuous: continuous,
				Tasks:      []jobs.Task{{NewCluster: &compute.ClusterSpec{}}},
			},
			want: true,
		},
		{
			name: "continuous with job_cluster_key",
			job: jobs.JobSettings{
				Continuous: continuous,
				Tasks:      []jobs.Task{{JobClusterKey: "main"}},
			},
			want: true,
		},
		{
			name: "continuous with existing_cluster_id",
			job: jobs.JobSettings{
				Continuous: continuous,
				Tasks:      []jobs.Task{{ExistingClusterId: "1234-567890-abcde123"}},
			},
			want: true,
		},
		{
			name: "continuous with a cluster in for_each_task",
			job: jobs.JobSettings{
				Continuous: continuous,
				Tasks: []jobs.Task{{
					ForEachTask: &jobs.ForEachTask{
						Task: jobs.Task{JobClusterKey: "main"},
					},
				}},
			},
			want: true,
		},
		{
			name: "continuous with one of two tasks on a cluster",
			job: jobs.JobSettings{
				Continuous: continuous,
				Tasks: []jobs.Task{
					{EnvironmentKey: "default"},
					{JobClusterKey: "main"},
				},
			},
			want: true,
		},
		{
			name: "paused continuous with new_cluster",
			job: jobs.JobSettings{
				Continuous: &jobs.Continuous{PauseStatus: jobs.PauseStatusPaused},
				Tasks:      []jobs.Task{{NewCluster: &compute.ClusterSpec{}}},
			},
			want: true,
		},
		{
			name: "continuous on serverless compute",
			job: jobs.JobSettings{
				Continuous: continuous,
				Tasks:      []jobs.Task{{EnvironmentKey: "default"}},
			},
		},
		{
			name: "continuous with a pipeline task",
			job: jobs.JobSettings{
				Continuous: continuous,
				Tasks:      []jobs.Task{{PipelineTask: &jobs.PipelineTask{PipelineId: "abc"}}},
			},
		},
		{
			name: "continuous without tasks",
			job: jobs.JobSettings{
				Continuous: continuous,
			},
		},
		{
			name: "not continuous with new_cluster",
			job: jobs.JobSettings{
				Tasks: []jobs.Task{{NewCluster: &compute.ClusterSpec{}}},
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := env.Set(t.Context(), bundleenv.StreamingPipelineNoticeVariable, "true")
			b := createBundle(map[string]*resources.Job{"job1": {JobSettings: tc.job}})

			diags := ContinuousJobClassicCompute().Apply(ctx, b)
			if !tc.want {
				assert.Empty(t, diags)
				return
			}

			require.Len(t, diags, 1)
			assert.Equal(t, diag.Recommendation, diags[0].Severity)
			assert.Equal(t, ContinuousJobClassicComputeSummary, diags[0].Summary)
			require.Len(t, diags[0].Paths, 1)
			assert.Equal(t, "resources.jobs.job1.continuous", diags[0].Paths[0].String())
		})
	}
}

func TestContinuousJobClassicComputeOffUnlessVariableIsSet(t *testing.T) {
	job := jobs.JobSettings{
		Continuous: &jobs.Continuous{},
		Tasks:      []jobs.Task{{NewCluster: &compute.ClusterSpec{}}},
	}
	b := createBundle(map[string]*resources.Job{"job1": {JobSettings: job}})

	assert.Empty(t, ContinuousJobClassicCompute().Apply(t.Context(), b))

	ctx := env.Set(t.Context(), bundleenv.StreamingPipelineNoticeVariable, "false")
	assert.Empty(t, ContinuousJobClassicCompute().Apply(ctx, b))
}

func TestContinuousJobClassicComputeListsJobsInOneRecommendation(t *testing.T) {
	classic := jobs.JobSettings{
		Continuous: &jobs.Continuous{},
		Tasks:      []jobs.Task{{NewCluster: &compute.ClusterSpec{}}},
	}
	serverless := jobs.JobSettings{
		Continuous: &jobs.Continuous{},
		Tasks:      []jobs.Task{{EnvironmentKey: "default"}},
	}
	ctx := env.Set(t.Context(), bundleenv.StreamingPipelineNoticeVariable, "true")
	b := createBundle(map[string]*resources.Job{
		"c": {JobSettings: classic},
		"b": {JobSettings: serverless},
		"a": {JobSettings: classic},
	})

	diags := ContinuousJobClassicCompute().Apply(ctx, b)

	require.Len(t, diags, 1)
	require.Len(t, diags[0].Paths, 2)
	assert.Equal(t, "resources.jobs.a.continuous", diags[0].Paths[0].String())
	assert.Equal(t, "resources.jobs.c.continuous", diags[0].Paths[1].String())
}
