package engine

import (
	"testing"

	"github.com/databricks/cli/libs/diag"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// An internal field a file writes is warned about at its key and is not in the tree; one that a
// target writes is named by the path it is merged to.
func TestInternalFields(t *testing.T) {
	dir := writeBundle(t, map[string]string{
		"databricks.yml": `
bundle:
  name: internal
variables:
  run_id:
    default: 2
resources:
  jobs:
    foo:
      url: my_url
  job_runs:
    run:
      job_id: 1
      resolved_job_id: ${var.run_id}
targets:
  dev:
    resources:
      apps:
        app:
          name: app
          source_code_path: .
          thumbnail: ./logo.png
`,
	})
	se, _ := Open(t.Context(), dir, OpenInputs{})
	se.Select(SelectInputs{Target: "dev"})
	diags := se.Init(InitInputs{Command: "validate", Host: "https://acme.test", User: testUser})

	var got []string
	for _, d := range diags {
		if d.Severity == diag.Warning {
			require.Len(t, d.Locations, 1)
			got = append(got, d.Paths[0].String()+" "+d.Summary+" "+d.Detail+" "+d.Locations[0].String()[len(dir)+1:])
		}
	}
	assert.Equal(t, []string{
		"resources.jobs.foo.url internal field: url The CLI sets this field. The value in the configuration is ignored. databricks.yml:10:7",
		"resources.job_runs.run.resolved_job_id internal field: resolved_job_id The CLI sets this field. The value in the configuration is ignored. databricks.yml:14:7",
		"resources.apps.app.thumbnail internal field: thumbnail The CLI sets this field. The value in the configuration is ignored. Set thumbnail_path to a PNG or JPEG file instead. databricks.yml:22:11",
	}, got)
	cfg := se.Result().Config
	assert.Empty(t, cfg.Resources.Jobs["foo"].URL)
	assert.Zero(t, cfg.Resources.JobRuns["run"].ResolvedJobID)
	assert.Empty(t, cfg.Resources.Apps["app"].Thumbnail)
}

// A whole reference to an explicit null in a string is dropped with Go's warning; inside a string
// it is the text "<nil>".
func TestReferenceToNull(t *testing.T) {
	dir := writeBundle(t, map[string]string{
		"databricks.yml": `
bundle:
  name: nulls
variables:
  settings:
    type: complex
    default:
      owner: null
resources:
  jobs:
    job:
      description: "owner=${var.settings.owner}"
      tags:
        whole: ${var.settings.owner}
`,
	})
	se, _ := Open(t.Context(), dir, OpenInputs{})
	se.Select(SelectInputs{})
	diags := se.Init(InitInputs{Command: "validate", Host: "https://acme.test", User: testUser})
	require.Len(t, diags, 1)
	assert.Equal(t, "expected a string value, found null", diags[0].Summary)
	assert.Equal(t, "resources.jobs.job.tags.whole", diags[0].Paths[0].String())
	job := se.Result().Config.Resources.Jobs["job"]
	assert.Equal(t, "owner=<nil>", job.Description)
	assert.Empty(t, job.Tags)
}

// A resource written as one reference to a complex variable is the variable's value, with the
// places the variable's file gave what it holds.
func TestResourceWrittenAsReference(t *testing.T) {
	dir := writeBundle(t, map[string]string{
		"databricks.yml": `
bundle:
  name: whole
variables:
  app:
    type: complex
    default:
      name: from-variable
      source_code_path: ./app
      thumbnail: ./logo.png
resources:
  apps:
    a: ${var.app}
`,
		"app/app.py": "",
	})
	se, _ := Open(t.Context(), dir, OpenInputs{})
	se.Select(SelectInputs{})
	diags := se.Init(InitInputs{Command: "validate", Host: "https://acme.test", User: testUser})
	require.Len(t, diags, 1)
	assert.Equal(t, "internal field: thumbnail", diags[0].Summary)
	assert.Equal(t, 10, diags[0].Locations[0].Line)
	assert.Equal(t, 7, diags[0].Locations[0].Column)
	app := se.Result().Config.Resources.Apps["a"]
	require.NotNil(t, app)
	assert.Equal(t, "from-variable", app.Name)
	assert.Empty(t, app.Thumbnail)
}
