package testserver

import (
	"encoding/json"
	"testing"

	"github.com/databricks/databricks-sdk-go/service/database"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDatabaseCatalogGetOmitsInputOnlyFlag(test *testing.T) {
	workspace := NewFakeWorkspace("https://workspace.test", "test-token")
	workspace.DatabaseCatalogs["example"] = database.DatabaseCatalog{
		Name:                      "example",
		DatabaseInstanceName:      "instance",
		DatabaseName:              "database",
		CreateDatabaseIfNotExists: true,
		ForceSendFields:           []string{"CreateDatabaseIfNotExists"},
	}
	response := workspace.DatabaseCatalogGet("example")
	require.Zero(test, response.StatusCode)
	encoded, err := json.Marshal(response.Body)
	require.NoError(test, err)
	assert.JSONEq(test, `{"name":"example","database_instance_name":"instance","database_name":"database"}`, string(encoded))
	assert.True(test, workspace.DatabaseCatalogs["example"].CreateDatabaseIfNotExists)
	assert.Equal(test, []string{"CreateDatabaseIfNotExists"}, workspace.DatabaseCatalogs["example"].ForceSendFields)
}
