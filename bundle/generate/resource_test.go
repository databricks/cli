package generate

import (
	"testing"

	"github.com/databricks/cli/bundle/direct/dresources"
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/databricks-sdk-go/service/catalog"
	"github.com/databricks/databricks-sdk-go/service/compute"
	"github.com/databricks/databricks-sdk-go/service/postgres"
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

func TestGenerationPostgresResourceName(test *testing.T) {
	tests := []struct {
		name     string
		group    string
		id       string
		remote   any
		expected string
	}{
		{
			name:  "production branch",
			group: "postgres_branches",
			id:    "projects/project/branches/production",
			remote: &dresources.PostgresBranchRemote{
				BranchId: "production",
				Parent:   "projects/project",
				Name:     "projects/project/branches/production",
			},
			expected: "projects/project/branches/production",
		},
		{
			name:  "custom branch",
			group: "postgres_branches",
			id:    "projects/project/branches/develop",
			remote: &dresources.PostgresBranchRemote{
				BranchId: "develop",
				Parent:   "projects/project",
				Name:     "projects/project/branches/develop",
			},
			expected: "projects/project/branches/develop",
		},
		{
			name:  "database",
			group: "postgres_databases",
			id:    "projects/project/branches/production/databases/app-database",
			remote: &dresources.PostgresDatabaseRemote{
				DatabaseId: "app-database",
				Parent:     "projects/project/branches/production",
				Name:       "projects/project/branches/production/databases/app-database",
				DatabaseDatabaseSpec: postgres.DatabaseDatabaseSpec{
					PostgresDatabase: "app",
					Role:             "projects/project/branches/production/roles/app-role",
				},
			},
			expected: "projects/project/branches/production/databases/app-database",
		},
		{
			name:  "primary endpoint",
			group: "postgres_endpoints",
			id:    "projects/project/branches/production/endpoints/primary",
			remote: &dresources.PostgresEndpointRemote{
				EndpointId: "primary",
				Parent:     "projects/project/branches/production",
				Name:       "projects/project/branches/production/endpoints/primary",
			},
			expected: "projects/project/branches/production/endpoints/primary",
		},
		{
			name:  "custom endpoint",
			group: "postgres_endpoints",
			id:    "projects/project/branches/production/endpoints/analytics",
			remote: &dresources.PostgresEndpointRemote{
				EndpointId: "analytics",
				Parent:     "projects/project/branches/production",
				Name:       "projects/project/branches/production/endpoints/analytics",
			},
			expected: "projects/project/branches/production/endpoints/analytics",
		},
		{
			name:  "role",
			group: "postgres_roles",
			id:    "projects/project/branches/production/roles/app-role",
			remote: &dresources.PostgresRoleRemote{
				RoleId: "app-role",
				Parent: "projects/project/branches/production",
				Name:   "projects/project/branches/production/roles/app-role",
				RoleRoleSpec: postgres.RoleRoleSpec{
					PostgresRole: "app_user",
				},
			},
			expected: "projects/project/branches/production/roles/app-role",
		},
		{
			name:  "data API",
			group: "postgres_data_apis",
			id:    "projects/project/branches/production/databases/app-database/data-api",
			remote: &dresources.PostgresDataApiRemote{
				Parent: "projects/project/branches/production/databases/app-database",
				Name:   "projects/project/branches/production/databases/app-database/data-api",
			},
			expected: "projects/project/branches/production/databases/app-database/data-api",
		},
		{
			name:  "snapshot schedule",
			group: "postgres_snapshot_schedules",
			id:    "projects/project/branches/production/snapshot-schedule",
			remote: &dresources.PostgresSnapshotScheduleRemote{
				Branch: "projects/project/branches/production",
				Name:   "projects/project/branches/production/snapshot-schedule",
			},
			expected: "projects/project/branches/production/snapshot-schedule",
		},
		{
			name:  "project display name",
			group: "postgres_projects",
			id:    "projects/project",
			remote: &dresources.PostgresProjectRemote{
				ProjectId: "project",
				Name:      "projects/project",
				ProjectSpec: postgres.ProjectSpec{
					DisplayName: "My Lakebase ${literal.name}",
				},
			},
			expected: "My Lakebase ${literal.name}",
		},
		{
			name:  "catalog name",
			group: "postgres_catalogs",
			id:    "catalogs/my_catalog",
			remote: &dresources.PostgresCatalogRemote{
				CatalogId: "my_catalog",
				Name:      "catalogs/my_catalog",
			},
			expected: "my_catalog",
		},
		{
			name:  "synced table name",
			group: "postgres_synced_tables",
			id:    "synced_tables/catalog.schema.table",
			remote: &dresources.PostgresSyncedTableRemote{
				SyncedTableId: "catalog.schema.table",
				Name:          "synced_tables/catalog.schema.table",
			},
			expected: "catalog.schema.table",
		},
	}
	for _, entry := range tests {
		test.Run(entry.name, func(test *testing.T) {
			adapter, err := dresources.NewAdapter(dresources.SupportedResources[entry.group], entry.group, nil)
			require.NoError(test, err)
			state, err := adapter.RemapState(entry.remote)
			require.NoError(test, err)
			value, name, err := resourceToValue(entry.group, adapter, generationState(state, entry.remote))
			require.NoError(test, err)
			assert.Equal(test, entry.expected, generationResourceName(entry.group, entry.id, name))
			assert.NotContains(test, value.AsAny(), "id")
			assert.NotContains(test, value.AsAny(), "name")
		})
	}
}

func TestGenerationResourceNamePreservesNames(test *testing.T) {
	for _, group := range []string{
		"postgres_branches", "postgres_databases", "postgres_endpoints", "postgres_roles",
		"postgres_data_apis", "postgres_snapshot_schedules", "postgres_projects",
		"postgres_catalogs", "postgres_synced_tables", "catalogs",
	} {
		assert.Equal(test, "Explicit ${literal.name}", generationResourceName(group, "remote-id", "Explicit ${literal.name}"), group)
	}
}

func TestGenerationResourceNameDoesNotInventNames(test *testing.T) {
	assert.Empty(test, generationResourceName("postgres_branches", "", ""))
	assert.Empty(test, generationResourceName("postgres_projects", "projects/project", ""))
	assert.Empty(test, generationResourceName("postgres_catalogs", "catalogs/my_catalog", ""))
	assert.Empty(test, generationResourceName("postgres_synced_tables", "synced_tables/catalog.schema.table", ""))
	assert.Empty(test, generationResourceName("catalogs", "my_catalog", ""))
}
