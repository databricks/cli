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
  host: https://myworkspace.test
  metadata_service_url: http://localhost:1234

resources:
  jobs:
    my_job:
      name: my_job
      url: https://myworkspace.test/jobs/1
      tags: *tags
  apps:
    my_app:
      name: my-app
      # App declares url itself and also embeds it from BaseResource: still one warning.
      url: https://myworkspace.test/apps/my-app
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
		if d.Summary == "internal field: thumbnail" {
			assert.Contains(t, d.Detail, "Set thumbnail_path to a PNG or JPEG file instead.")
		}
	}
	assert.ElementsMatch(t, []string{
		"resources.jobs.my_job.url",
		"resources.apps.my_app.url",
		"resources.apps.my_app.thumbnail",
		"resources.job_runs.my_run.resolved_job_id",
	}, got)

	assert.Equal(t, "http://localhost:1234", b.Config.Workspace.MetadataServiceURL)
	assert.Empty(t, b.Config.Resources.Jobs["my_job"].URL)
	assert.Empty(t, b.Config.Resources.Apps["my_app"].URL)
	assert.Empty(t, b.Config.Resources.Apps["my_app"].Thumbnail)
	assert.Equal(t, "./thumbnail.png", b.Config.Resources.Apps["my_app"].ThumbnailPath)
	assert.Zero(t, b.Config.Resources.JobRuns["my_run"].ResolvedJobID)
	assert.Equal(t, map[string]string{"team": "data"}, b.Config.Resources.Jobs["my_job"].Tags)
}

func TestWarnReadOnlyFields(t *testing.T) {
	root, loadDiags := config.LoadFromBytes("databricks.yml", []byte(`bundle:
  target: dev
  mode: development

resources:
  jobs:
    my_job:
      name: my_job
      id: "123"
  pipelines:
    my_pipeline:
      name: my_pipeline
      id: abc
  volumes:
    my_volume:
      name: my_volume
      volume_path: /Volumes/main/default/my_volume
`))
	require.NoError(t, loadDiags.Error())
	b := &bundle.Bundle{Config: *root}

	diags := bundle.Apply(t.Context(), b, WarnInternalFields())

	got := map[string]string{}
	for _, d := range diags {
		assert.Equal(t, diag.Warning, d.Severity)
		assert.Equal(t, "read-only field: id", d.Summary)
		require.Len(t, d.Paths, 1)
		got[d.Paths[0].String()] = d.Detail
	}
	assert.Equal(t, map[string]string{
		"resources.jobs.my_job.id":           "The CLI sets this field. The value in the configuration is ignored. To deploy to an existing resource instead of creating a new one, remove id and bind the resource: databricks bundle deployment bind -t dev jobs.my_job 123",
		"resources.pipelines.my_pipeline.id": "The CLI sets this field. The value in the configuration is ignored. To deploy to an existing resource instead of creating a new one, remove id and bind the resource: databricks bundle deployment bind -t dev pipelines.my_pipeline abc",
	}, got)

	assert.Empty(t, b.Config.Resources.Jobs["my_job"].ID)
	assert.Empty(t, b.Config.Resources.Pipelines["my_pipeline"].ID)
	// volume_path and fields outside resources have their own handling.
	assert.Equal(t, "/Volumes/main/default/my_volume", b.Config.Resources.Volumes["my_volume"].VolumePath)
	assert.Equal(t, "dev", b.Config.Bundle.Target)
	assert.Equal(t, config.Development, b.Config.Bundle.Mode)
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

func TestWarnInternalFieldsSkipsUnresolvedVariables(t *testing.T) {
	root, loadDiags := config.LoadFromBytes("databricks.yml", []byte(`variables:
  jobs:
    type: complex
  run:
    type: complex

resources:
  jobs: ${var.jobs}
  job_runs:
    r: ${var.run}
  apps:
    my_app:
      name: my-app
      config: ${var.app_config}
`))
	require.NoError(t, loadDiags.Error())
	b := &bundle.Bundle{Config: *root}

	diags := bundle.Apply(t.Context(), b, WarnInternalFields())
	assert.Empty(t, diags)
}
