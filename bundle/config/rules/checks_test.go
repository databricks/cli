package rules_test

import (
	"testing"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/bundle/config/rules"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/databricks-sdk-go/service/jobs"
	"github.com/databricks/databricks-sdk-go/service/pipelines"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const reservedFieldMsg = " must not be set in bundle configuration; it is managed by Declarative Automation Bundles"

func summariesAndPaths(diags diag.Diagnostics) []string {
	var out []string
	for _, d := range diags {
		out = append(out, d.Paths[0].String()+": "+d.Summary)
	}
	return out
}

func TestDeploymentIDsAreRejectedInPathOrder(t *testing.T) {
	b := &bundle.Bundle{
		Config: config.Root{
			Resources: config.Resources{
				Jobs: map[string]*resources.Job{
					"b": {JobSettings: jobs.JobSettings{Deployment: &jobs.JobDeployment{DeploymentId: "x", VersionId: "y"}}},
					"a": {JobSettings: jobs.JobSettings{Deployment: &jobs.JobDeployment{VersionId: "y"}}},
					"c": {JobSettings: jobs.JobSettings{Name: "no deployment block"}},
				},
				Pipelines: map[string]*resources.Pipeline{
					"p": {CreatePipeline: pipelines.CreatePipeline{Deployment: &pipelines.PipelineDeployment{DeploymentId: "x"}}},
				},
			},
		},
	}
	diags := bundle.Apply(t.Context(), b, rules.ManagedFields())
	assert.Equal(t, []string{
		"resources.jobs.a.deployment.version_id: version_id" + reservedFieldMsg,
		"resources.jobs.b.deployment.deployment_id: deployment_id" + reservedFieldMsg,
		"resources.jobs.b.deployment.version_id: version_id" + reservedFieldMsg,
		"resources.pipelines.p.deployment.deployment_id: deployment_id" + reservedFieldMsg,
	}, summariesAndPaths(diags))
}

func TestEtagEndsTheChecks(t *testing.T) {
	b := &bundle.Bundle{
		Config: config.Root{
			Resources: config.Resources{
				Dashboards: map[string]*resources.Dashboard{
					"d": {DashboardConfig: resources.DashboardConfig{DisplayName: "Sales", Etag: "1"}},
				},
				JobRuns: map[string]*resources.JobRun{
					"r": {RunNow: jobs.RunNow{IdempotencyToken: "t"}},
				},
			},
		},
	}
	diags := bundle.Apply(t.Context(), b, rules.ManagedFields())
	assert.Equal(t, []string{
		`resources.dashboards.d: dashboard "Sales" has an etag set. Etags must not be set in bundle configuration`,
	}, summariesAndPaths(diags))
}

func TestIdempotencyToken(t *testing.T) {
	b := &bundle.Bundle{
		Config: config.Root{
			Resources: config.Resources{
				JobRuns: map[string]*resources.JobRun{
					"with_token": {RunNow: jobs.RunNow{JobId: 456, IdempotencyToken: "t"}},
					"my_run":     {RunNow: jobs.RunNow{JobId: 456}},
					// An empty `job_runs.<name>:` entry loads as a present key with a nil value.
					"empty": nil,
				},
			},
		},
	}
	diags := bundle.Apply(t.Context(), b, rules.ManagedFields())
	assert.Equal(t, []string{
		"resources.job_runs.with_token.idempotency_token: idempotency_token must not be set in bundle configuration; the CLI sets it on each run-now request",
	}, summariesAndPaths(diags))
}

func TestInterpolationInAuthFields(t *testing.T) {
	b := &bundle.Bundle{
		Config: config.Root{
			Bundle:    config.Bundle{Name: "plain"},
			Workspace: config.Workspace{Host: "${var.host}", Profile: "default"},
		},
	}
	// A bool field keeps the reference written there apart from its typed value.
	require.NoError(t, b.Config.SetReference(structpath.NewPath(nil, "workspace", "azure_use_msi"), "${var.msi}"))
	diags := bundle.Apply(t.Context(), b, rules.Interpolation())
	require.Len(t, diags, 2)
	assert.Equal(t, "workspace.host", diags[0].Paths[0].String())
	assert.Equal(t, "workspace.azure_use_msi", diags[1].Paths[0].String())
	assert.Contains(t, diags[0].Detail, "Please set\nthe DATABRICKS_HOST environment variable")
}

func TestInterpolationInBundleName(t *testing.T) {
	b := &bundle.Bundle{Config: config.Root{Bundle: config.Bundle{Name: "${var.name}"}}}
	diags := bundle.Apply(t.Context(), b, rules.Interpolation())
	require.Len(t, diags, 1)
	assert.Equal(t, diag.Warning, diags[0].Severity)
	assert.Equal(t, "bundle.name", diags[0].Paths[0].String())
}
