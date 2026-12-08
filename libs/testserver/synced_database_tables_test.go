package testserver

import (
	"testing"

	"github.com/databricks/databricks-sdk-go/service/database"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSyncedDatabaseTableReturnsEffectiveDestinations(test *testing.T) {
	cases := []struct {
		name    string
		request string
	}{
		{
			name:    "explicit destination",
			request: `{"name":"standard.schema.table","database_instance_name":"instance","logical_database_name":"database"}`,
		},
		{
			name:    "registered catalog destination",
			request: `{"name":"registered.schema.table"}`,
		},
	}
	for _, item := range cases {
		test.Run(item.name, func(test *testing.T) {
			workspace := NewFakeWorkspace("https://workspace.test", "test-token")
			workspace.DatabaseInstances["instance"] = database.DatabaseInstance{Name: "instance"}
			workspace.DatabaseCatalogs["registered"] = database.DatabaseCatalog{
				Name:                 "registered",
				DatabaseInstanceName: "instance",
				DatabaseName:         "database",
			}
			response := workspace.SyncedDatabaseTableCreate(Request{Body: []byte(item.request)})
			require.Zero(test, response.StatusCode)
			result, ok := response.Body.(database.SyncedDatabaseTable)
			require.True(test, ok)
			assert.Equal(test, "instance", result.EffectiveDatabaseInstanceName)
			assert.Equal(test, "database", result.EffectiveLogicalDatabaseName)
			stored := workspace.SyncedDatabaseTables[result.Name]
			assert.Equal(test, result.EffectiveDatabaseInstanceName, stored.EffectiveDatabaseInstanceName)
			assert.Equal(test, result.EffectiveLogicalDatabaseName, stored.EffectiveLogicalDatabaseName)
		})
	}
}
