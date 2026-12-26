package rules

import (
	"slices"

	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/utils"
	"github.com/databricks/databricks-sdk-go/service/compute"
	"github.com/databricks/databricks-sdk-go/service/serving"
)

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
