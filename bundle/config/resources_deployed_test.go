package config

import (
	"testing"

	"github.com/databricks/cli/bundle/config/resources"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestResourcesDeployed(t *testing.T) {
	r := Resources{
		Jobs:      map[string]*resources.Job{"a": {ID: "1"}, "null": nil},
		Snapshots: map[string]*resources.Snapshot{"s": {}},
	}

	d, created, ok := r.Deployed("jobs", "a", false)
	require.True(t, ok)
	assert.False(t, created)
	*d.ID = "2"
	*d.ModifiedStatus = resources.ModifiedStatusCreated
	assert.Equal(t, "2", r.Jobs["a"].ID)
	assert.Equal(t, resources.ModifiedStatusCreated, r.Jobs["a"].ModifiedStatus)

	_, _, ok = r.Deployed("jobs", "b", false)
	assert.False(t, ok)
	_, _, ok = r.Deployed("no_such_group", "b", true)
	assert.False(t, ok)

	// A group that is nil gets its map.
	d, created, ok = r.Deployed("pipelines", "p", true)
	require.True(t, ok)
	assert.True(t, created)
	*d.ID = "3"
	assert.Equal(t, "3", r.Pipelines["p"].ID)

	d, created, ok = r.Deployed("jobs", "null", true)
	require.True(t, ok)
	assert.False(t, created)
	assert.Equal(t, DeployedResource{Null: true}, d)

	// The snapshot has neither field.
	d, _, ok = r.Deployed("internal_immutable_snapshots", "s", false)
	require.True(t, ok)
	assert.Equal(t, DeployedResource{}, d)

	seen := map[string]bool{}
	r.AllDeployed(func(group, name string, d DeployedResource) {
		seen[group+"."+name] = d.Null
	})
	assert.Equal(t, map[string]bool{"jobs.a": false, "jobs.null": true, "pipelines.p": false, "internal_immutable_snapshots.s": false}, seen)
}

// Every group of the configuration is reachable by its name.
func TestResourcesDeployedAllGroups(t *testing.T) {
	for group := range SupportedResources() {
		var r Resources
		_, created, ok := r.Deployed(group, "x", true)
		assert.True(t, ok, group)
		assert.True(t, created, group)
	}
}
