package generate

import (
	"slices"
	"testing"

	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/bundle/direct/dresources"
	"github.com/databricks/databricks-sdk-go/service/compute"
	"github.com/databricks/databricks-sdk-go/service/database"
	"github.com/databricks/databricks-sdk-go/service/dataquality"
	"github.com/databricks/databricks-sdk-go/service/postgres"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGenerationPolicyDefinition(test *testing.T) {
	tests := []struct {
		name     string
		remote   compute.Policy
		expected map[string]any
	}{
		{
			name: "family overrides and explicit zero values",
			remote: compute.Policy{
				Name:                            "example",
				PolicyFamilyId:                  "personal-vm",
				Definition:                      `{"spark_version":{"type":"unlimited"},"autotermination_minutes":{"type":"fixed","value":0}}`,
				PolicyFamilyDefinitionOverrides: `{"autotermination_minutes":{"type":"fixed","value":0}}`,
				ForceSendFields:                 []string{"Definition", "Description", "MaxClustersPerUser"},
			},
			expected: map[string]any{
				"name":                               "example",
				"policy_family_id":                   "personal-vm",
				"policy_family_definition_overrides": `{"autotermination_minutes":{"type":"fixed","value":0}}`,
				"description":                        "",
				"max_clusters_per_user":              int64(0),
			},
		},
		{
			name: "default family with empty overrides document",
			remote: compute.Policy{
				Name:                            "example",
				PolicyFamilyId:                  "personal-vm",
				IsDefault:                       true,
				Definition:                      `{"spark_version":{"type":"unlimited"}}`,
				PolicyFamilyDefinitionOverrides: `{}`,
			},
			expected: map[string]any{
				"name":                               "example",
				"policy_family_id":                   "personal-vm",
				"policy_family_definition_overrides": `{}`,
			},
		},
		{
			name: "family without overrides",
			remote: compute.Policy{
				Name:           "example",
				PolicyFamilyId: "personal-vm",
				Definition:     `{"spark_version":{"type":"unlimited"}}`,
			},
			expected: map[string]any{
				"name":             "example",
				"policy_family_id": "personal-vm",
			},
		},
		{
			name: "family with forced empty definition and overrides",
			remote: compute.Policy{
				Name:            "example",
				PolicyFamilyId:  "personal-vm",
				ForceSendFields: []string{"Definition", "PolicyFamilyDefinitionOverrides"},
			},
			expected: map[string]any{
				"name":                               "example",
				"policy_family_id":                   "personal-vm",
				"policy_family_definition_overrides": "",
			},
		},
		{
			name: "standalone definition",
			remote: compute.Policy{
				Name:       "example",
				Definition: `{"autotermination_minutes":{"type":"fixed","value":0}}`,
			},
			expected: map[string]any{
				"name":       "example",
				"definition": `{"autotermination_minutes":{"type":"fixed","value":0}}`,
			},
		},
		{
			name: "standalone forced empty definition",
			remote: compute.Policy{
				Name:            "example",
				ForceSendFields: []string{"Definition"},
			},
			expected: map[string]any{
				"name":       "example",
				"definition": "",
			},
		},
	}
	adapter, err := dresources.NewAdapter(dresources.SupportedResources["cluster_policies"], "cluster_policies", nil)
	require.NoError(test, err)
	for _, entry := range tests {
		test.Run(entry.name, func(test *testing.T) {
			state, err := adapter.RemapState(&entry.remote)
			require.NoError(test, err)
			original := *state.(*compute.CreatePolicy)
			original.ForceSendFields = slices.Clone(original.ForceSendFields)
			value, name, err := resourceToValue("cluster_policies", adapter, generationState(state, &entry.remote))
			require.NoError(test, err)
			assert.Equal(test, "example", name)
			assert.Equal(test, entry.expected, value.AsAny())
			assert.Equal(test, &original, state)
			assert.Equal(test, entry.remote.Definition, original.Definition)
			assert.Equal(test, entry.remote.ForceSendFields, original.ForceSendFields)
		})
	}
}

func TestDatabaseGenerationUsesEffectiveInputs(test *testing.T) {
	remote := &database.DatabaseInstance{
		Name:                               "instance",
		Capacity:                           "CU_2",
		EffectiveNodeCount:                 2,
		EffectiveRetentionWindowInDays:     14,
		EffectiveEnablePgNativeLogin:       true,
		EffectiveEnableReadableSecondaries: true,
		EffectiveStopped:                   false,
		EffectiveCustomTags:                []database.CustomTag{{Key: "team", Value: "test"}},
		EffectiveUsagePolicyId:             "policy",
	}
	actual := generationState(remote, remote).(*database.DatabaseInstance)
	assert.Equal(test, 2, actual.NodeCount)
	assert.Equal(test, 14, actual.RetentionWindowInDays)
	assert.True(test, actual.EnablePgNativeLogin)
	assert.True(test, actual.EnableReadableSecondaries)
	assert.Equal(test, remote.EffectiveCustomTags, actual.CustomTags)
	assert.Equal(test, "policy", actual.UsagePolicyId)
	assert.Contains(test, actual.ForceSendFields, "Stopped")
	assert.Zero(test, remote.NodeCount)
	assert.Empty(test, remote.ForceSendFields)

	remote.ParentInstanceRef = &database.DatabaseInstanceRef{Name: "parent", EffectiveLsn: "0/123"}
	actual = generationState(remote, remote).(*database.DatabaseInstance)
	require.NotNil(test, actual.ParentInstanceRef)
	assert.Equal(test, "0/123", actual.ParentInstanceRef.Lsn)
	assert.Empty(test, actual.CustomTags)
	assert.Empty(test, actual.UsagePolicyId)
	assert.Empty(test, remote.ParentInstanceRef.Lsn)
}

func TestGenerationUsesEffectiveDestinations(test *testing.T) {
	remote := &database.SyncedDatabaseTable{
		Name:                          "catalog.schema.table",
		EffectiveDatabaseInstanceName: "instance",
		EffectiveLogicalDatabaseName:  "db",
		Spec:                          &database.SyncedTableSpec{SourceTableFullName: "catalog.schema.source"},
	}
	actual := generationState(remote, remote).(*database.SyncedDatabaseTable)
	assert.Equal(test, "instance", actual.DatabaseInstanceName)
	assert.Equal(test, "db", actual.LogicalDatabaseName)
	assert.Equal(test, remote.Spec, actual.Spec)
	assert.Empty(test, remote.DatabaseInstanceName)

	monitor := &dataquality.Monitor{DataProfilingConfig: &dataquality.DataProfilingConfig{EffectiveWarehouseId: "warehouse"}}
	actualMonitor := generationState(monitor, monitor).(*dataquality.Monitor)
	assert.Equal(test, "warehouse", actualMonitor.DataProfilingConfig.WarehouseId)
	assert.Empty(test, monitor.DataProfilingConfig.WarehouseId)
}

func TestGenerationUsesPostgresCatalogStatus(test *testing.T) {
	state := &resources.PostgresCatalogConfig{CatalogId: "catalog"}
	remote := &dresources.PostgresCatalogRemote{Status: &postgres.CatalogCatalogStatus{Branch: "projects/project/branches/main", PostgresDatabase: "database"}}
	actual := generationState(state, remote).(*resources.PostgresCatalogConfig)
	assert.Equal(test, "catalog", actual.CatalogId)
	assert.Equal(test, remote.Status.Branch, actual.Branch)
	assert.Equal(test, "database", actual.PostgresDatabase)
	assert.Empty(test, state.Branch)
}

func TestGenerationUsesPostgresRoleStatus(test *testing.T) {
	state := &dresources.PostgresRoleState{RoleId: "role", Parent: "projects/project/branches/main"}
	remote := &dresources.PostgresRoleRemote{Status: &postgres.RoleRoleStatus{
		PostgresRole:    "app_role",
		AuthMethod:      postgres.RoleAuthMethodLakebaseOauthV1,
		IdentityType:    postgres.RoleIdentityTypeUser,
		MembershipRoles: []postgres.RoleMembershipRole{postgres.RoleMembershipRoleDatabricksSuperuser},
		Attributes:      &postgres.RoleAttributes{Createdb: true},
	}}
	actual := generationState(state, remote).(*dresources.PostgresRoleState)
	assert.Equal(test, "role", actual.RoleId)
	assert.Equal(test, state.Parent, actual.Parent)
	assert.Equal(test, remote.Status.PostgresRole, actual.PostgresRole)
	assert.Equal(test, remote.Status.AuthMethod, actual.AuthMethod)
	assert.Equal(test, remote.Status.IdentityType, actual.IdentityType)
	assert.Equal(test, remote.Status.MembershipRoles, actual.MembershipRoles)
	assert.Equal(test, remote.Status.Attributes, actual.Attributes)
	assert.Empty(test, state.PostgresRole)
}
