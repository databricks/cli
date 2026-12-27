package rules

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/cli/libs/utils"
	"github.com/databricks/databricks-sdk-go/service/compute"
	"github.com/databricks/databricks-sdk-go/service/serving"
)

// The rules of resources that are not presets: fixups, and checks of keys and fields.

//spec:group Fixups

//spec:rewrite resources.jobs.*.tasks[*].new_cluster
func jobTaskClusterFixups(value *compute.ClusterSpec) *compute.ClusterSpec {
	modifyRequestOnInstancePool(value)
	return value
}

// Copied from
// https://github.com/databricks/terraform-provider-databricks/blob/a8c92bb130def431b3fadd9fd533c463e8d4813b/jobs/resource_job.go#L1016
//
//spec:rewrite resources.jobs.*.job_clusters[*].new_cluster
func jobClusterFixups(value *compute.ClusterSpec) *compute.ClusterSpec {
	modifyRequestOnInstancePool(value)
	initializeNumWorkers(value)
	return value
}

// The fixup changes the cluster in place: the rule's entry is not written back to the map.
//
//spec:rewrite resources.clusters.*
func clusterFixups(value *resources.Cluster) *resources.Cluster {
	modifyRequestOnInstancePool(&value.ClusterSpec)
	return value
}

// Copied from
// https://github.com/databricks/terraform-provider-databricks/blob/a8c92bb/clusters/resource_cluster.go
// https://github.com/databricks/terraform-provider-databricks/blob/a8c92bb/clusters/clusters_api.go#L440
func modifyRequestOnInstancePool(c *compute.ClusterSpec) {
	// Instance profile id does not exist or not set
	if c.InstancePoolId == "" {
		// Worker must use an instance pool if driver uses an instance pool,
		// therefore empty the computed value for driver instance pool.
		c.DriverInstancePoolId = ""
		return
	}
	if c.AwsAttributes != nil {
		// Reset AwsAttributes
		awsAttributes := compute.AwsAttributes{
			InstanceProfileArn: c.AwsAttributes.InstanceProfileArn,
		}
		c.AwsAttributes = &awsAttributes
	}
	if c.AzureAttributes != nil {
		c.AzureAttributes = &compute.AzureAttributes{}
	}
	if c.GcpAttributes != nil {
		gcpAttributes := compute.GcpAttributes{
			GoogleServiceAccount: c.GcpAttributes.GoogleServiceAccount,
		}
		c.GcpAttributes = &gcpAttributes
	}
	c.EnableElasticDisk = false
	c.NodeTypeId = ""
	c.DriverNodeTypeId = ""
}

func initializeNumWorkers(c *compute.ClusterSpec) {
	if c.Autoscale != nil {
		return
	}
	if c.NumWorkers != 0 {
		return
	}
	if slices.Contains(c.ForceSendFields, "NumWorkers") {
		return
	}
	c.ForceSendFields = append(c.ForceSendFields, "NumWorkers")
}

// servedModelsDeprecated warns about served_models, unless the endpoint also sets served_entities:
// that is an error, reported by servedModelsAndEntities.
//
//spec:check resources.model_serving_endpoints.*.config.served_models
//spec:arg models   resources.model_serving_endpoints.*.config.served_models@defaulted
//spec:arg entities resources.model_serving_endpoints.*.config.served_entities@defaulted
func servedModelsDeprecated(models []serving.ServedModelInput, entities []serving.ServedEntityInput, location diag.Location) diag.Diagnostics {
	if len(models) == 0 || len(entities) > 0 {
		return nil
	}
	return diag.Diagnostics{{
		Severity:  diag.Warning,
		Summary:   "Using served_models is deprecated",
		Detail:    "The served_models field is deprecated. Please use served_entities instead.",
		Locations: []diag.Location{location},
	}}
}

// A check that reports an error ends the run after its rule, so this one comes last in the file:
// the warnings of the other endpoints are reported before it.
//
//spec:check resources.model_serving_endpoints.*
//spec:arg models   resources.model_serving_endpoints.*.config.served_models@defaulted
//spec:arg entities resources.model_serving_endpoints.*.config.served_entities@defaulted
func servedModelsAndEntities(models []serving.ServedModelInput, entities []serving.ServedEntityInput, location diag.Location) diag.Diagnostics {
	if len(models) == 0 || len(entities) == 0 {
		return nil
	}
	return diag.Diagnostics{{
		Severity:  diag.Error,
		Summary:   "Cannot use both served_models and served_entities",
		Detail:    "Model serving endpoint cannot specify both served_models and served_entities at the same time.",
		Locations: []diag.Location{location},
	}}
}

// served_models is a deprecated field: its entries become served_entities, which the deployment
// plan reads instead. An endpoint that sets both is an error, and is left as it is.
//
//spec:rewrite resources.model_serving_endpoints.*.config
func servedModelsToEntities(value *serving.EndpointCoreConfigInput) *serving.EndpointCoreConfigInput {
	if len(value.ServedModels) == 0 || len(value.ServedEntities) > 0 {
		return value
	}
	value.ServedEntities = make([]serving.ServedEntityInput, len(value.ServedModels))
	for i, model := range value.ServedModels {
		value.ServedEntities[i] = servedModelToServedEntity(model)
	}
	value.ServedModels = nil
	return value
}

func servedModelToServedEntity(model serving.ServedModelInput) serving.ServedEntityInput {
	return serving.ServedEntityInput{
		// served_models does not support ExternalModel, so we set ExternalModel to nil
		ExternalModel: nil,

		EntityName:                model.ModelName,
		EntityVersion:             model.ModelVersion,
		EnvironmentVars:           model.EnvironmentVars,
		InstanceProfileArn:        model.InstanceProfileArn,
		MaxProvisionedThroughput:  model.MaxProvisionedThroughput,
		MinProvisionedThroughput:  model.MinProvisionedThroughput,
		Name:                      model.Name,
		ProvisionedModelUnits:     model.ProvisionedModelUnits,
		ScaleToZeroEnabled:        model.ScaleToZeroEnabled,
		WorkloadSize:              model.WorkloadSize,
		WorkloadType:              serving.ServingModelWorkloadType(model.WorkloadType),
		MaxProvisionedConcurrency: model.MaxProvisionedConcurrency,
		MinProvisionedConcurrency: model.MinProvisionedConcurrency,
		ForceSendFields:           utils.FilterFields[serving.ServedEntityInput](model.ForceSendFields),
	}
}

//spec:group ResourceKeys

// renameResourceKeyDetail tells the user how to rename a resource key that is not allowed.
const renameResourceKeyDetail = "Rename the key. Renaming a deployed resource deletes it and creates it again under the new key; to keep it, run `bundle deployment unbind` first, then bind it again under the new key."

// The direct engine cannot resolve a resource key with "." or "[". The commands that only read a
// deployment (destroy, summary, unbind) warn instead, so that such a deployment can be removed.
// Runs after the Python mutators so resources defined in Python are checked too.
//
//spec:check resources
//spec:locations exact
//spec:arg allowStar b.AllowStarInResourceKey
func noPathSyntaxInResourceKey(value config.Resources, allowStar bool) diag.Diagnostics {
	return resourceKeyDiagnostics(value, allowStar, ".[", `resource key %q must not contain "." or "["`)
}

// resourceKeyDiagnostics reports each resource key that holds one of chars, in the order of the
// keys' paths (a key is unique across the resource types).
func resourceKeyDiagnostics(resources config.Resources, allowStar bool, chars, summary string) diag.Diagnostics {
	severity := diag.Error
	if allowStar {
		severity = diag.Warning
	}
	var diags diag.Diagnostics
	for _, group := range resources.AllResources() {
		for key := range group.Resources {
			if !strings.ContainsAny(key, chars) {
				continue
			}
			diags = append(diags, diag.Diagnostic{
				Severity: severity,
				Summary:  fmt.Sprintf(summary, key),
				Detail:   renameResourceKeyDetail,
				Paths:    []*structpath.PathNode{structpath.NewPath(nil, "resources", group.Description.PluralName, key)},
			})
		}
	}
	slices.SortFunc(diags, func(a, b diag.Diagnostic) int {
		return cmp.Compare(a.Paths[0].String(), b.Paths[0].String())
	})
	return diags
}

//spec:group PipelineDevelopment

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

//spec:group ManagedFields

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

//spec:group ManagedFields

// The telemetry is recorded before the check below reports, as an error of the check ends the run.
//
//spec:output Telemetry.ResourceKeyHasStar
func resourceKeyHasStar(resources config.Resources) (bool, bool) {
	for _, group := range resources.AllResources() {
		for key := range group.Resources {
			if strings.Contains(key, "*") {
				return true, true
			}
		}
	}
	return false, false
}

// A resource key with "*" is unusable already: a reference to it (${resources.jobs.foo*bar.id})
// does not parse, so nothing can point at it, and it cannot have permissions or grants. "*" is
// also how --select spells a pattern. The commands that only read a deployment warn instead.
//
//spec:check resources
//spec:locations exact
//spec:arg allowStar b.AllowStarInResourceKey
func noStarInResourceKey(value config.Resources, allowStar bool) diag.Diagnostics {
	return resourceKeyDiagnostics(value, allowStar, "*", `resource key %q contains "*", which is not allowed`)
}
