package dresources

import (
	"testing"

	"github.com/databricks/cli/libs/structs/structaccess"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/databricks-sdk-go/service/catalog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParentResourceID(t *testing.T) {
	model := &catalog.CreateRegisteredModelRequest{CatalogName: "MAIN", SchemaName: "Parent", Name: "Model"}
	rule := GetResourceConfig("registered_models").ParentResources[0]
	id, err := rule.ParentID("main.parent.model", model)
	require.NoError(t, err)
	assert.Equal(t, "main.parent", id)

	_, err = rule.ParentID("unqualified", model)
	assert.ErrorContains(t, err, "qualified resource ID")

	endpointRule := ParentResourceRule{Field: structpath.MustParsePath("endpoint_name")}
	index := &VectorSearchIndexState{EndpointName: "endpoint"}
	id, err = endpointRule.ParentID("main.parent.index", index)
	require.NoError(t, err)
	assert.Equal(t, "endpoint", id)

	index.EndpointName = ""
	id, err = endpointRule.ParentID("main.parent.index", index)
	require.NoError(t, err)
	assert.Empty(t, id)
}

func TestResourcesYMLParentResources(t *testing.T) {
	for resourceType, rc := range MustLoadConfig().Resources {
		adapter, err := NewAdapter(SupportedResources[resourceType], resourceType, nil)
		require.NoError(t, err)
		seen := map[string]bool{}
		for _, rule := range rc.ParentResources {
			assert.Contains(t, SupportedResources, rule.ResourceType)
			require.False(t, rule.Field.IsRoot(), "%s: parent resource needs a field", resourceType)
			assert.NoError(t, structaccess.ValidatePath(adapter.StateType(), rule.Field))
			key := rule.ResourceType + ":" + rule.Field.String()
			assert.False(t, seen[key], "%s: duplicate parent resource %s", resourceType, key)
			seen[key] = true
		}
	}
}
