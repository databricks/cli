package generate

import (
	"testing"

	"github.com/databricks/cli/bundle/direct/dresources"
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/databricks-sdk-go/service/catalog"
	"github.com/databricks/databricks-sdk-go/service/compute"
	"github.com/databricks/databricks-sdk-go/service/sql"
	"github.com/databricks/databricks-sdk-go/service/workspace"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestResourceToValue(t *testing.T) {
	tests := []struct {
		name     string
		group    string
		state    any
		expected map[string]any
	}{
		{
			name:  "catalog writable fields and literal references",
			group: "catalogs",
			state: &catalog.CatalogInfo{
				Name:      "example",
				Comment:   "${not.a.bundle.variable}",
				CreatedAt: 1234,
				CreatedBy: "creator@example.test",
				FullName:  "example",
			},
			expected: map[string]any{"name": "example", "comment": "$${not.a.bundle.variable}"},
		},
		{
			name:  "cluster internal ID and exact integer",
			group: "clusters",
			state: &compute.ClusterDetails{
				ClusterId:              "server-generated",
				ClusterName:            "example",
				AutoterminationMinutes: 9007199254740993,
			},
			expected: map[string]any{"cluster_name": "example", "autotermination_minutes": int64(9007199254740993)},
		},
		{
			name:  "explicit zero values",
			group: "sql_warehouses",
			state: &sql.GetWarehouseResponse{
				Name:            "example",
				AutoStopMins:    0,
				EnablePhoton:    false,
				ForceSendFields: []string{"AutoStopMins", "EnablePhoton"},
			},
			expected: map[string]any{"name": "example", "auto_stop_mins": int64(0), "enable_photon": false},
		},
		{
			name:  "secret scope inverse",
			group: "secret_scopes",
			state: &dresources.SecretScopeConfig{
				Scope:            "example",
				ScopeBackendType: workspace.ScopeBackendTypeDatabricks,
			},
			expected: map[string]any{"name": "example", "backend_type": "DATABRICKS"},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			adapter, err := dresources.NewAdapter(dresources.SupportedResources[test.group], test.group, nil)
			require.NoError(t, err)
			value, name, err := resourceToValue(test.group, adapter, test.state)
			require.NoError(t, err)
			assert.Equal(t, "example", name)
			assert.Equal(t, test.expected, value.AsAny())
		})
	}
}

func TestEscapeResourceValue(t *testing.T) {
	value, err := EscapeResourceValue(dyn.V(map[string]dyn.Value{
		"configuration": dyn.V([]dyn.Value{dyn.V("${var.literal}"), dyn.V("$${var.already_escaped}"), dyn.V("prefix ${resources.jobs.foo.id}")}),
	}))
	require.NoError(t, err)
	assert.Equal(t, map[string]any{
		"configuration": []any{"$${var.literal}", "$$${var.already_escaped}", "prefix $${resources.jobs.foo.id}"},
	}, value.AsAny())
}
