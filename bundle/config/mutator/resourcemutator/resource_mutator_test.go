package resourcemutator

import (
	"context"
	"errors"
	"testing"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/dyn/dynassert"
	"github.com/databricks/cli/libs/logdiag"
	"github.com/databricks/databricks-sdk-go/service/jobs"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type mergeResourcesTestCase struct {
	name     string
	src      dyn.Value
	dst      dyn.Value
	expected dyn.Value
}

func TestMergeResources(t *testing.T) {
	job1 := dyn.V("job_1")
	job2 := dyn.V("job_2")
	job3 := dyn.V("job_3")

	testCases := []mergeResourcesTestCase{
		{
			name:     "add resources to empty bundle (1)",
			src:      mapOf("resources", mapOf("jobs", mapOf("job_1", job1))),
			dst:      mapOf("resources", emptyMap()),
			expected: mapOf("resources", mapOf("jobs", mapOf("job_1", job1))),
		},
		{
			name:     "add resources to empty bundle (2)",
			src:      mapOf("resources", mapOf("jobs", mapOf("job_1", job1))),
			dst:      emptyMap(),
			expected: mapOf("resources", mapOf("jobs", mapOf("job_1", job1))),
		},
		{
			name:     "add new resource",
			src:      mapOf("resources", mapOf("jobs", mapOf("job_1", job1))),
			dst:      mapOf("resources", mapOf("jobs", mapOf("job_2", job2))),
			expected: mapOf("resources", mapOf("jobs", mapOf2("job_1", job1, "job_2", job2))),
		},
		{
			name:     "override resource",
			src:      mapOf("resources", mapOf("jobs", mapOf("job_1", job3))),
			dst:      mapOf("resources", mapOf("jobs", mapOf2("job_1", job1, "job_2", job2))),
			expected: mapOf("resources", mapOf("jobs", mapOf2("job_1", job3, "job_2", job2))),
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			actual, err := mergeResources(tc.src, tc.dst)

			assert.NoError(t, err)
			dynassert.Equal(t, tc.expected, actual)
		})
	}
}

type selectResourcesTestCase struct {
	name          string
	config        dyn.Value
	resourcePaths []ResourceKey
	expected      dyn.Value
}

func TestSelectResources(t *testing.T) {
	job1 := dyn.V("job_1")
	job2 := dyn.V("job_2")

	testCases := []selectResourcesTestCase{
		{
			name:   "extract resources",
			config: mapOf("resources", mapOf("jobs", mapOf2("job_1", job1, "job_2", job2))),
			resourcePaths: []ResourceKey{
				{
					Type: "jobs",
					Name: "job_1",
				},
			},
			expected: mapOf("resources", mapOf("jobs", mapOf("job_1", job1))),
		},
		{
			name:          "extract no resources",
			config:        mapOf("resources", mapOf("jobs", mapOf2("job_1", job1, "job_2", job2))),
			resourcePaths: []ResourceKey{},
			expected:      mapOf("resources", emptyMap()),
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			resourceKeySet := NewResourceKeySet()
			for _, key := range tc.resourcePaths {
				resourceKeySet.AddResourceKey(key)
			}

			actual, err := selectResources(tc.config, resourceKeySet)

			assert.NoError(t, err)
			assert.Equal(t, tc.expected, actual)
		})
	}
}

func mapOf(key string, value dyn.Value) dyn.Value {
	return dyn.V(map[string]dyn.Value{key: value})
}

func mapOf2(k0 string, v0 dyn.Value, k1 string, v1 dyn.Value) dyn.Value {
	return dyn.V(map[string]dyn.Value{k0: v0, k1: v1})
}

func emptyMap() dyn.Value {
	return dyn.V(map[string]dyn.Value{})
}

func TestApplyToSelectedResourcesKeepsResourcesOnError(t *testing.T) {
	b := &bundle.Bundle{
		Config: config.Root{
			Resources: config.Resources{
				Jobs: map[string]*resources.Job{
					"selected":   {JobSettings: jobs.JobSettings{Name: "selected"}},
					"unselected": {JobSettings: jobs.JobSettings{Name: "unselected"}},
				},
			},
		},
	}

	keys := NewResourceKeySet()
	keys.AddResourceKey(ResourceKey{Type: "jobs", Name: "selected"})

	ctx := logdiag.InitContext(t.Context())
	logdiag.SetCollect(ctx, true)

	// PythonMutator calls NormalizeResources from inside a mutator.
	bundle.ApplyFuncContext(ctx, b, func(ctx context.Context, b *bundle.Bundle) {
		applyToSelectedResources(ctx, b, keys, func() {
			// Like ModelServingEndpointFixups: a mutator that changes typed config
			// and logs an error for another resource.
			bundle.ApplyFuncContext(ctx, b, func(ctx context.Context, b *bundle.Bundle) {
				b.Config.Resources.Jobs["selected"].Name = "changed"
				logdiag.LogError(ctx, errors.New("failed"))
			})
		})
	})

	diags := logdiag.FlushCollected(ctx)
	require.Len(t, diags, 1)
	assert.Equal(t, "failed", diags[0].Summary)

	require.Contains(t, b.Config.Resources.Jobs, "unselected")
	assert.Equal(t, "changed", b.Config.Resources.Jobs["selected"].Name)
	name, err := dyn.Get(b.Config.Value(), "resources.jobs.selected.name")
	require.NoError(t, err)
	assert.Equal(t, "changed", name.MustString())
}
