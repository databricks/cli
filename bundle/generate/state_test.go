package generate

import (
	"testing"

	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/bundle/direct/dresources"
	"github.com/databricks/databricks-sdk-go/service/database"
	"github.com/databricks/databricks-sdk-go/service/dataquality"
	"github.com/databricks/databricks-sdk-go/service/postgres"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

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
