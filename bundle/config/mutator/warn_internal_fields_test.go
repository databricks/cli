package mutator

import (
	"testing"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/libs/diag"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestWarnInternalFields(t *testing.T) {
	root, loadDiags := config.LoadFromBytes("databricks.yml", []byte(`definitions:
  tags: &tags
    team: data

workspace:
  host: https://example.com
  metadata_service_url: http://localhost:1234

resources:
  jobs:
    my_job:
      name: my_job
      url: https://example.com/jobs/1
      tags: *tags
  apps:
    my_app:
      name: my-app
      thumbnail: ./logo.png
      thumbnail_path: ./thumbnail.png
  job_runs:
    my_run:
      job_id: 1
      resolved_job_id: 2
`))
	require.NoError(t, loadDiags.Error())
	b := &bundle.Bundle{Config: *root}

	diags := bundle.Apply(t.Context(), b, WarnInternalFields())

	var got []string
	for _, d := range diags {
		assert.Equal(t, diag.Warning, d.Severity)
		require.Len(t, d.Paths, 1)
		got = append(got, d.Paths[0].String())
	}
	assert.ElementsMatch(t, []string{
		"workspace.metadata_service_url",
		"resources.jobs.my_job.url",
		"resources.apps.my_app.thumbnail",
		"resources.job_runs.my_run.resolved_job_id",
	}, got)

	assert.Empty(t, b.Config.Workspace.MetadataServiceURL)
	assert.Empty(t, b.Config.Resources.Jobs["my_job"].URL)
	assert.Empty(t, b.Config.Resources.Apps["my_app"].Thumbnail)
	assert.Equal(t, "./thumbnail.png", b.Config.Resources.Apps["my_app"].ThumbnailPath)
	assert.Zero(t, b.Config.Resources.JobRuns["my_run"].ResolvedJobID)
	assert.Equal(t, map[string]string{"team": "data"}, b.Config.Resources.Jobs["my_job"].Tags)
}

func TestWarnInternalFieldsNone(t *testing.T) {
	root, loadDiags := config.LoadFromBytes("databricks.yml", []byte(`resources:
  jobs:
    my_job:
      name: my_job
`))
	require.NoError(t, loadDiags.Error())
	b := &bundle.Bundle{Config: *root}

	diags := bundle.Apply(t.Context(), b, WarnInternalFields())
	assert.Empty(t, diags)
}
