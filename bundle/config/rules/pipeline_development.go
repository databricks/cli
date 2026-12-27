package rules

import (
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/libs/diag"
)

// Runs after the Python mutators, to see the development values they set. Only a value a file or
// Python wrote has a location; the one "mode: development" sets has none.
//
//spec:check resources.pipelines.*.development
//spec:locations exact
func pipelineDevelopmentDeprecated(value, written bool, presetsPipelinesDevelopment *bool) diag.Diagnostics {
	if !written {
		return nil
	}
	diags := diag.Diagnostics{{
		Severity: diag.Warning,
		Summary:  `The "development" property of pipelines is deprecated. Use "mode: development" in your databricks.yml instead. See https://docs.databricks.com/dev-tools/bundles/deployment-modes.`,
	}}
	// The preset overwrites YAML values with true, so a false here was set by a Python mutator
	// after the preset ran. "bundle run" still sends development: true.
	if config.IsExplicitlyEnabled(presetsPipelinesDevelopment) && !value {
		diags = diags.Append(diag.Diagnostic{
			Severity: diag.Warning,
			Summary:  `The "development: false" set by a Python mutator is ignored when running the pipeline. "bundle run" uses development mode from "mode: development" instead.`,
			Detail:   `To run this pipeline in production, set "presets.pipelines_development: false" on the target.`,
		})
	}
	return diags
}
