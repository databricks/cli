package statemgmt

import (
	"encoding/json"
	"testing"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestReverseInterpolatePreservesBConfigValue(t *testing.T) {
	// This test verifies that reverse interpolating b.Config into a new
	// config.Root does NOT mutate b.Config

	root, diags := config.LoadFromBytes("databricks.yml", []byte(`
bundle:
  name: test

resources:
  jobs:
    my_job:
      name: My Job
      description: ${databricks_pipeline.my_pipeline.id}
      max_concurrent_runs: ${databricks_job.other.max_concurrent_runs}
`))
	require.NoError(t, diags.Error())
	b := &bundle.Bundle{Config: *root}

	output := func(cfg *config.Root) string {
		tree, err := cfg.OutputTree(cfg)
		require.NoError(t, err)
		out, err := json.Marshal(tree)
		require.NoError(t, err)
		return string(out)
	}
	originalJSON := output(&b.Config)

	uninterpolatedConfig, err := reverseInterpolate(&b.Config)
	require.NoError(t, err)

	job := uninterpolatedConfig.Resources.Jobs["my_job"]
	assert.Equal(t, "${resources.pipelines.my_pipeline.id}", job.Description, "should be bundle-style after reverse interpolation")
	// A field that is not a string keeps its reference outside the typed value.
	assert.Contains(t, output(uninterpolatedConfig), `"max_concurrent_runs":"${resources.jobs.other.max_concurrent_runs}"`)

	assert.Equal(t, originalJSON, output(&b.Config), "b.Config should not change")
	assert.Equal(t, "${databricks_pipeline.my_pipeline.id}", b.Config.Resources.Jobs["my_job"].Description, "terraform-style reference should be preserved in b.Config")
}

func TestReverseInterpolate(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		expected string
	}{
		{
			name:     "converts terraform-style job reference to bundle-style",
			input:    "${databricks_job.my_job.id}",
			expected: "${resources.jobs.my_job.id}",
		},
		{
			name:     "leaves bundle-style references unchanged",
			input:    "${resources.pipelines.my_pipeline.id}",
			expected: "${resources.pipelines.my_pipeline.id}",
		},
		{
			name:     "handles nested paths",
			input:    "${databricks_pipeline.my_pipeline.url}",
			expected: "${resources.pipelines.my_pipeline.url}",
		},
		{
			name:     "skips unknown terraform resource types",
			input:    "${unknown_resource.my_resource.id}",
			expected: "${unknown_resource.my_resource.id}",
		},
		{
			name:     "handles multiple references in one value",
			input:    "${databricks_job.job1.id}/${databricks_pipeline.pipeline1.id}",
			expected: "${resources.jobs.job1.id}/${resources.pipelines.pipeline1.id}",
		},
		{
			name:     "keeps an index",
			input:    "${databricks_job.job1.task[0].task_key}",
			expected: "${resources.jobs.job1.task[0].task_key}",
		},
		{
			name:     "skips a path of one component",
			input:    "${databricks_job}",
			expected: "${databricks_job}",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := &config.Root{Bundle: config.Bundle{Name: tt.input}}
			result, err := reverseInterpolate(root)
			require.NoError(t, err)
			assert.Equal(t, tt.expected, result.Bundle.Name)
		})
	}
}
