package rules_test

import (
	"testing"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/bundle/config/rules"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/databricks-sdk-go/service/compute"
	"github.com/databricks/databricks-sdk-go/service/jobs"
	"github.com/databricks/databricks-sdk-go/service/serving"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestInstancePoolFixupsClearNodeTypes(t *testing.T) {
	newCluster := func() *compute.ClusterSpec {
		return &compute.ClusterSpec{
			InstancePoolId:       "pool",
			DriverInstancePoolId: "driver-pool",
			NodeTypeId:           "i3.xlarge",
			DriverNodeTypeId:     "i3.2xlarge",
			EnableElasticDisk:    true,
			AwsAttributes:        &compute.AwsAttributes{InstanceProfileArn: "arn", ZoneId: "us-west-2a"},
			AzureAttributes:      &compute.AzureAttributes{Availability: compute.AzureAvailabilityOnDemandAzure},
			GcpAttributes:        &compute.GcpAttributes{GoogleServiceAccount: "sa", ZoneId: "us-central1-a"},
		}
	}
	b := &bundle.Bundle{
		Config: config.Root{
			Resources: config.Resources{
				Jobs: map[string]*resources.Job{
					"j": {JobSettings: jobs.JobSettings{
						Tasks:       []jobs.Task{{TaskKey: "t", NewCluster: newCluster()}, {TaskKey: "no_cluster"}},
						JobClusters: []jobs.JobCluster{{JobClusterKey: "jc", NewCluster: newCluster()}},
					}},
					"nil_job": nil,
				},
				Clusters: map[string]*resources.Cluster{
					"c": {ClusterSpec: *newCluster()},
				},
			},
		},
	}
	diags := rules.Fixups(t.Context(), b)
	require.Empty(t, diags)

	task := b.Config.Resources.Jobs["j"].Tasks[0].NewCluster
	assert.Equal(t, &compute.AwsAttributes{InstanceProfileArn: "arn"}, task.AwsAttributes)
	assert.Equal(t, &compute.AzureAttributes{}, task.AzureAttributes)
	assert.Equal(t, &compute.GcpAttributes{GoogleServiceAccount: "sa"}, task.GcpAttributes)
	assert.False(t, task.EnableElasticDisk)
	assert.Empty(t, task.NodeTypeId)
	assert.Empty(t, task.DriverNodeTypeId)
	assert.Equal(t, "driver-pool", task.DriverInstancePoolId)
	// Tasks do not get the workers fixup: only job clusters do.
	assert.NotContains(t, task.ForceSendFields, "NumWorkers")

	jobCluster := b.Config.Resources.Jobs["j"].JobClusters[0].NewCluster
	assert.Empty(t, jobCluster.NodeTypeId)
	assert.Equal(t, []string{"NumWorkers"}, jobCluster.ForceSendFields)

	cluster := b.Config.Resources.Clusters["c"].ClusterSpec
	assert.Empty(t, cluster.NodeTypeId)
	assert.Empty(t, cluster.DriverNodeTypeId)
}

func TestInstancePoolFixupsWithoutPoolClearDriverPool(t *testing.T) {
	b := &bundle.Bundle{
		Config: config.Root{
			Resources: config.Resources{
				Clusters: map[string]*resources.Cluster{
					"c": {ClusterSpec: compute.ClusterSpec{DriverInstancePoolId: "driver-pool", NodeTypeId: "i3.xlarge"}},
				},
			},
		},
	}
	require.Empty(t, rules.Fixups(t.Context(), b))
	cluster := b.Config.Resources.Clusters["c"].ClusterSpec
	assert.Empty(t, cluster.DriverInstancePoolId)
	assert.Equal(t, "i3.xlarge", cluster.NodeTypeId)
}

func TestInitializeNumWorkersKeepsAutoscaleAndExplicitWorkers(t *testing.T) {
	b := &bundle.Bundle{
		Config: config.Root{
			Resources: config.Resources{
				Jobs: map[string]*resources.Job{
					"j": {JobSettings: jobs.JobSettings{
						JobClusters: []jobs.JobCluster{
							{JobClusterKey: "autoscale", NewCluster: &compute.ClusterSpec{Autoscale: &compute.AutoScale{MinWorkers: 1}}},
							{JobClusterKey: "workers", NewCluster: &compute.ClusterSpec{NumWorkers: 2}},
						},
					}},
				},
			},
		},
	}
	require.Empty(t, rules.Fixups(t.Context(), b))
	clusters := b.Config.Resources.Jobs["j"].JobClusters
	assert.Empty(t, clusters[0].NewCluster.ForceSendFields)
	assert.Empty(t, clusters[1].NewCluster.ForceSendFields)
}

func servedSummaries(diags diag.Diagnostics) []string {
	var out []string
	for _, d := range diags {
		severity := "Warning"
		if d.Severity == diag.Error {
			severity = "Error"
		}
		out = append(out, severity+": "+d.Summary)
	}
	return out
}

func TestServedModelsAreConvertedToServedEntities(t *testing.T) {
	b := &bundle.Bundle{
		Config: config.Root{
			Resources: config.Resources{
				ModelServingEndpoints: map[string]*resources.ModelServingEndpoint{
					"e": {CreateServingEndpoint: serving.CreateServingEndpoint{Config: &serving.EndpointCoreConfigInput{
						ServedModels: []serving.ServedModelInput{
							{ModelName: "m1", ModelVersion: "1", WorkloadSize: "Medium", ScaleToZeroEnabled: true},
							{ModelName: "m2", ModelVersion: "2", ForceSendFields: []string{"ScaleToZeroEnabled"}},
						},
					}}},
					"no_config": {},
				},
			},
		},
	}
	diags := rules.Fixups(t.Context(), b)
	assert.Equal(t, []string{"Warning: Using served_models is deprecated"}, servedSummaries(diags))

	config := b.Config.Resources.ModelServingEndpoints["e"].Config
	assert.Nil(t, config.ServedModels)
	assert.Equal(t, []serving.ServedEntityInput{
		{EntityName: "m1", EntityVersion: "1", WorkloadSize: "Medium", ScaleToZeroEnabled: true},
		{EntityName: "m2", EntityVersion: "2", ForceSendFields: []string{"ScaleToZeroEnabled"}},
	}, config.ServedEntities)
}

func TestServedModelsAndServedEntitiesAreAnError(t *testing.T) {
	b := &bundle.Bundle{
		Config: config.Root{
			Resources: config.Resources{
				ModelServingEndpoints: map[string]*resources.ModelServingEndpoint{
					"both": {CreateServingEndpoint: serving.CreateServingEndpoint{Config: &serving.EndpointCoreConfigInput{
						ServedModels:   []serving.ServedModelInput{{ModelName: "m"}},
						ServedEntities: []serving.ServedEntityInput{{EntityName: "e"}},
					}}},
					"models": {CreateServingEndpoint: serving.CreateServingEndpoint{Config: &serving.EndpointCoreConfigInput{
						ServedModels: []serving.ServedModelInput{{ModelName: "m"}},
					}}},
				},
			},
		},
	}
	diags := rules.Fixups(t.Context(), b)
	assert.Equal(t, []string{
		"Warning: Using served_models is deprecated",
		"Error: Cannot use both served_models and served_entities",
	}, servedSummaries(diags))
	assert.True(t, diags.HasError())

	both := b.Config.Resources.ModelServingEndpoints["both"].Config
	assert.Len(t, both.ServedModels, 1)
	assert.Len(t, both.ServedEntities, 1)
}
