package rules

import (
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/structs/structpath"
)

// Etags are internal state of the deployment.
//
//spec:check resources.dashboards.*
//spec:arg etag        value.etag
//spec:arg displayName value.display_name
func noDashboardEtag(etag, displayName string) diag.Diagnostics {
	if etag == "" {
		return nil
	}
	return diag.Errorf("dashboard %q has an etag set. Etags must not be set in bundle configuration", displayName)
}

//spec:check resources.genie_spaces.*
//spec:arg etag  value.etag
//spec:arg title value.title
func noGenieSpaceEtag(etag, title string) diag.Diagnostics {
	if etag == "" {
		return nil
	}
	return diag.Errorf("genie space %q has an etag set. Etags must not be set in bundle configuration", title)
}

// The CLI sets the ids of a deployment to track it. The check is on the block, so that its two
// fields are reported in the order of their paths.
//
//spec:check resources.{jobs, pipelines}.*.deployment
//spec:arg deploymentID value.deployment_id
//spec:arg versionID    value.version_id
func noDeploymentIDs(path *structpath.PathNode, deploymentID, versionID string) diag.Diagnostics {
	var diags diag.Diagnostics
	for _, field := range []struct{ name, value string }{{"deployment_id", deploymentID}, {"version_id", versionID}} {
		if field.value != "" {
			diags = diags.Append(diag.Diagnostic{
				Severity: diag.Error,
				Summary:  field.name + " must not be set in bundle configuration; it is managed by Declarative Automation Bundles",
				Paths:    []*structpath.PathNode{structpath.NewPath(path, field.name)},
			})
		}
	}
	return diags
}

//spec:check resources.job_runs.*.idempotency_token
func noIdempotencyToken(value string) diag.Diagnostics {
	if value == "" {
		return nil
	}
	return diag.Diagnostics{{
		Severity: diag.Error,
		Summary:  "idempotency_token must not be set in bundle configuration; the CLI sets it on each run-now request",
	}}
}
