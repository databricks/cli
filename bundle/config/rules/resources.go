package rules

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/cli/libs/utils"
	"github.com/databricks/databricks-sdk-go/service/compute"
	"github.com/databricks/databricks-sdk-go/service/jobs"
	"github.com/databricks/databricks-sdk-go/service/serving"
)

// The rules of resources that are not presets: fixups, and checks of keys and fields.

// clusterOverride is the cluster that every task with compute runs on: --cluster-id, or for
// historical reasons DATABRICKS_CLUSTER_ID in a development target. That variable is sometimes set
// by accident, so using it is logged; outside development it turns the override off, --cluster-id
// too (clusterOverrideWarnings). bundle.cluster_id keeps the value of the configuration.
//
//spec:arg clusterIdEnv env.DATABRICKS_CLUSTER_ID
func clusterOverride(ctx context.Context, bundleClusterId, clusterIdEnv string, bundleMode config.Mode) string {
	switch {
	case clusterIdEnv == "":
		return bundleClusterId
	case bundleMode != config.Development:
		return ""
	}
	cmdio.LogString(ctx, "Setting a cluster override because DATABRICKS_CLUSTER_ID is set. It is recommended to use --cluster-id instead, which works in any target mode.")
	return clusterIdEnv
}

//spec:check
//spec:arg clusterIdEnv env.DATABRICKS_CLUSTER_ID
func clusterOverrideWarnings(bundleClusterId, clusterIdEnv string, bundleMode config.Mode) diag.Diagnostics {
	if clusterIdEnv != "" && bundleMode != config.Development {
		return warning("The DATABRICKS_CLUSTER_ID variable is set but is ignored since the current target does not use 'mode: development'", "")
	}
	if bundleMode == config.Production && bundleClusterId != "" {
		// Overriding compute for production works, but is not recommended.
		return warning("Setting a cluster override for a target that uses 'mode: production' is not recommended", "It is recommended to always use the same compute for production target for consistency.")
	}
	return nil
}

//spec:rewrite resources.jobs.*.tasks[*]
func overrideTaskCompute(value *jobs.Task, clusterOverride string) {
	if clusterOverride == "" {
		return
	}
	task := value
	if task.ForEachTask != nil {
		task = &task.ForEachTask.Task
	}
	if task.NewCluster != nil || task.ExistingClusterId != "" || task.EnvironmentKey != "" || task.JobClusterKey != "" {
		task.NewCluster = nil
		task.JobClusterKey = ""
		task.EnvironmentKey = ""
		task.ExistingClusterId = clusterOverride
	}
}

// Copied from
// https://github.com/databricks/terraform-provider-databricks/blob/a8c92bb/clusters/resource_cluster.go
// https://github.com/databricks/terraform-provider-databricks/blob/a8c92bb/clusters/clusters_api.go#L440
//
//spec:rewrite resources.{jobs.*.tasks[*].new_cluster, clusters.*}
func instancePoolFixups(value *compute.ClusterSpec) {
	// Instance profile id does not exist or not set
	if value.InstancePoolId == "" {
		// Worker must use an instance pool if driver uses an instance pool,
		// therefore empty the computed value for driver instance pool.
		value.DriverInstancePoolId = ""
		return
	}
	if value.AwsAttributes != nil {
		// Reset AwsAttributes
		value.AwsAttributes = &compute.AwsAttributes{InstanceProfileArn: value.AwsAttributes.InstanceProfileArn}
	}
	if value.AzureAttributes != nil {
		value.AzureAttributes = &compute.AzureAttributes{}
	}
	if value.GcpAttributes != nil {
		value.GcpAttributes = &compute.GcpAttributes{GoogleServiceAccount: value.GcpAttributes.GoogleServiceAccount}
	}
	value.EnableElasticDisk = false
	value.NodeTypeId = ""
	value.DriverNodeTypeId = ""
}

// A job cluster without autoscale sends num_workers, also when it is 0. Copied from
// https://github.com/databricks/terraform-provider-databricks/blob/a8c92bb130def431b3fadd9fd533c463e8d4813b/jobs/resource_job.go#L1016
//
//spec:rewrite resources.jobs.*.job_clusters[*].new_cluster
func jobClusterFixups(value *compute.ClusterSpec) {
	instancePoolFixups(value)
	if value.Autoscale == nil && value.NumWorkers == 0 && !slices.Contains(value.ForceSendFields, "NumWorkers") {
		value.ForceSendFields = append(value.ForceSendFields, "NumWorkers")
	}
}

// served_models is deprecated, and an endpoint must not set it with served_entities. The check
// reads the block as written, before servedModelsToEntities converts it.
//
//spec:check resources.model_serving_endpoints.*.config
//spec:arg config value@defaulted
func servedModels(config *serving.EndpointCoreConfigInput, path *structpath.PathNode) diag.Diagnostics {
	switch {
	case config == nil || len(config.ServedModels) == 0:
		return nil
	case len(config.ServedEntities) > 0:
		return failure("Cannot use both served_models and served_entities", "Model serving endpoint cannot specify both served_models and served_entities at the same time.")
	}
	d := warning("Using served_models is deprecated", "The served_models field is deprecated. Please use served_entities instead.")
	d[0].Paths = []*structpath.PathNode{structpath.NewPath(path, "served_models")}
	return d
}

// served_models is a deprecated field: its entries become served_entities, which the deployment
// plan reads instead. An endpoint that sets both is an error, and is left as it is.
//
//spec:rewrite resources.model_serving_endpoints.*.config
func servedModelsToEntities(value *serving.EndpointCoreConfigInput) {
	if len(value.ServedModels) == 0 || len(value.ServedEntities) > 0 {
		return
	}
	value.ServedEntities = make([]serving.ServedEntityInput, len(value.ServedModels))
	for i, model := range value.ServedModels {
		value.ServedEntities[i] = servedModelToServedEntity(model)
	}
	value.ServedModels = nil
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

// Runs after the Python mutators, to see the development values they set. Only a value a file or
// Python wrote has a location; the one "mode: development" sets has none.
//
//spec:check resources.pipelines.*.development
//spec:locations exact
func pipelineDevelopmentDeprecated(value, written bool, presetsPipelinesDevelopment *bool) diag.Diagnostics {
	if !written {
		return nil
	}
	diags := warning(`The "development" property of pipelines is deprecated. Use "mode: development" in your databricks.yml instead. See https://docs.databricks.com/dev-tools/bundles/deployment-modes.`, "")
	// The preset overwrites YAML values with true, so a false here was set by a Python mutator
	// after the preset ran. "bundle run" still sends development: true.
	if config.IsExplicitlyEnabled(presetsPipelinesDevelopment) && !value {
		diags = diags.Extend(warning(
			`The "development: false" set by a Python mutator is ignored when running the pipeline. "bundle run" uses development mode from "mode: development" instead.`,
			`To run this pipeline in production, set "presets.pipelines_development: false" on the target.`,
		))
	}
	return diags
}

// The CLI sets these fields itself: a value in the configuration is an error. The deployment
// blocks come from the CLI, and etags and the idempotency token from the state of the deployment.
//spec:reject resources.{dashboards.*.etag, genie_spaces.*.etag, jobs.*.deployment.deployment_id, jobs.*.deployment.version_id, pipelines.*.deployment.deployment_id, pipelines.*.deployment.version_id, job_runs.*.idempotency_token, internal_immutable_snapshots}

// The telemetry is recorded before the check below reports, as an error of the check ends the run.
//
//spec:output Telemetry.ResourceKeyHasStar resources.*.*
func resourceKeyHasStar(key string) (bool, bool) {
	return true, strings.Contains(key, "*")
}

// A resource key must not hold "." or "[": the direct engine cannot resolve such a key. Nor "*",
// which is how --select spells a pattern, and with which a reference to the key does not parse.
// The commands that only remove or read a deployment do not check, so that one with such a key
// can still be destroyed, unbound and bound again under a new key.
//
//spec:check resources.*.*
//spec:locations exact
//spec:disable destroy, unbind, summary
func resourceKey(key string) diag.Diagnostics {
	const rename = "Rename the key. Renaming a deployed resource deletes it and creates it again under the new key; to keep it, run `bundle deployment unbind` first, then bind it again under the new key."
	switch {
	case strings.ContainsAny(key, ".["):
		return failure(fmt.Sprintf(`resource key %q must not contain "." or "["`, key), rename)
	case strings.Contains(key, "*"):
		return failure(fmt.Sprintf(`resource key %q contains "*", which is not allowed`, key), rename)
	}
	return nil
}

// A library entry sets one of the library types; a typo such as "wheel" for "whl" sets none. The
// API rejects such an entry, and plan matches cluster libraries by their type. An entry written
// whole as a reference is checked where the referenced value is defined. Egg is a library type
// too, though deprecated and not suggested.
//
//spec:check resources.{cluster_policies.*.libraries[*], clusters.*.libraries[*], jobs.*.tasks[*].libraries[*], jobs.*.tasks[*].for_each_task.task.libraries[*]}
//spec:disable destroy, unbind, summary
func libraryType(value compute.Library, reference string) diag.Diagnostics {
	if reference != "" || value.Whl != "" || value.Jar != "" || value.Pypi != nil || value.Maven != nil || value.Cran != nil ||
		value.Requirements != "" || value.Egg != "" { //nolint:staticcheck // a deprecated type still sets the library type
		return nil
	}
	return failure("library type is required", "Set one of whl, jar, pypi, maven, cran or requirements")
}
