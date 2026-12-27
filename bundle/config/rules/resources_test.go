package rules

import (
	"testing"

	"github.com/databricks/databricks-sdk-go/service/compute"
	"github.com/databricks/databricks-sdk-go/service/serving"
	"github.com/stretchr/testify/assert"
)

// Without an instance pool, the driver pool is cleared: the driver uses a pool only with the workers.
func TestModifyRequestOnInstancePoolWithoutPoolClearsDriverPool(t *testing.T) {
	c := &compute.ClusterSpec{DriverInstancePoolId: "driver-pool", NodeTypeId: "i3.xlarge"}
	modifyRequestOnInstancePool(c)
	assert.Empty(t, c.DriverInstancePoolId)
	assert.Equal(t, "i3.xlarge", c.NodeTypeId)
}

// With a pool, the Azure and GCP attributes are reset to what the pool allows. Acceptance tests
// cover the AWS attributes and the node types only.
func TestModifyRequestOnInstancePoolResetsAzureAndGcpAttributes(t *testing.T) {
	c := &compute.ClusterSpec{
		InstancePoolId:    "pool",
		EnableElasticDisk: true,
		AzureAttributes:   &compute.AzureAttributes{Availability: compute.AzureAvailabilityOnDemandAzure},
		GcpAttributes:     &compute.GcpAttributes{GoogleServiceAccount: "sa", ZoneId: "us-central1-a"},
	}
	modifyRequestOnInstancePool(c)
	assert.Equal(t, &compute.AzureAttributes{}, c.AzureAttributes)
	assert.Equal(t, &compute.GcpAttributes{GoogleServiceAccount: "sa"}, c.GcpAttributes)
	assert.False(t, c.EnableElasticDisk)
}

// Only job clusters get the workers forced: a task's cluster is sent as it is written.
func TestTaskAndJobClusterFixupsDifferInNumWorkers(t *testing.T) {
	task := jobTaskClusterFixups(&compute.ClusterSpec{})
	assert.NotContains(t, task.ForceSendFields, "NumWorkers")

	jobCluster := jobClusterFixups(&compute.ClusterSpec{})
	assert.Equal(t, []string{"NumWorkers"}, jobCluster.ForceSendFields)
}

func TestInitializeNumWorkers(t *testing.T) {
	tcases := []struct {
		name   string
		spec   compute.ClusterSpec
		expect []string
	}{
		{name: "autoscale", spec: compute.ClusterSpec{Autoscale: &compute.AutoScale{MinWorkers: 1}}, expect: nil},
		{name: "explicit workers", spec: compute.ClusterSpec{NumWorkers: 2}, expect: nil},
		{name: "already forced", spec: compute.ClusterSpec{ForceSendFields: []string{"NumWorkers"}}, expect: []string{"NumWorkers"}},
		{name: "unset", spec: compute.ClusterSpec{}, expect: []string{"NumWorkers"}},
	}
	for _, tcase := range tcases {
		t.Run(tcase.name, func(t *testing.T) {
			c := tcase.spec
			initializeNumWorkers(&c)
			assert.Equal(t, tcase.expect, c.ForceSendFields)
		})
	}
}

// The field flags a served model sets are kept for the entity, so that a false value is still sent.
func TestServedModelToServedEntityKeepsForceSendFields(t *testing.T) {
	entity := servedModelToServedEntity(serving.ServedModelInput{
		ModelName:       "m",
		ModelVersion:    "1",
		ForceSendFields: []string{"ScaleToZeroEnabled"},
	})
	assert.Equal(t, []string{"ScaleToZeroEnabled"}, entity.ForceSendFields)
}

// An endpoint that sets both served_models and served_entities is left as written: the check
// reports the error.
func TestServedModelsToEntitiesLeavesBothSetUnchanged(t *testing.T) {
	value := &serving.EndpointCoreConfigInput{
		ServedModels:   []serving.ServedModelInput{{ModelName: "m"}},
		ServedEntities: []serving.ServedEntityInput{{EntityName: "e"}},
	}
	out := servedModelsToEntities(value)
	assert.Len(t, out.ServedModels, 1)
	assert.Len(t, out.ServedEntities, 1)
}
