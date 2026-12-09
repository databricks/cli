package testserver

import (
	"testing"

	"github.com/databricks/databricks-sdk-go/service/catalog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSchemasUpdateRenamePreservesGrants(t *testing.T) {
	workspace := NewFakeWorkspace("https://workspace.test", "dbapi123")
	created := workspace.SchemasCreate(Request{Body: []byte(`{"catalog_name":"main","name":"original"}`)})
	require.Zero(t, created.StatusCode)
	original, ok := created.Body.(catalog.SchemaInfo)
	require.True(t, ok)
	assignments := []catalog.PrivilegeAssignment{{
		Principal:  "user@test.test",
		Privileges: []catalog.Privilege{catalog.PrivilegeCreateTable, catalog.PrivilegeUseSchema},
	}}
	workspace.Grants[grantsKey("schema", "main.original")] = assignments
	workspace.Grants[grantsKey("schema", "main.unrelated")] = assignments

	renamed := workspace.SchemasUpdate(Request{Body: []byte(`{"new_name":"RENAMED"}`)}, "main.original")
	require.Zero(t, renamed.StatusCode)
	info, ok := renamed.Body.(catalog.SchemaInfo)
	require.True(t, ok)
	assert.Equal(t, original.SchemaId, info.SchemaId)
	assert.Equal(t, "main.renamed", info.FullName)
	assert.NotContains(t, workspace.Grants, grantsKey("schema", "main.original"))
	assert.Equal(t, assignments, workspace.Grants[grantsKey("schema", "main.renamed")])
	assert.Equal(t, assignments, workspace.Grants[grantsKey("schema", "main.unrelated")])

	unchanged := workspace.SchemasUpdate(Request{Body: []byte(`{"new_name":"renamed"}`)}, "main.renamed")
	require.Zero(t, unchanged.StatusCode)
	assert.Equal(t, assignments, workspace.Grants[grantsKey("schema", "main.renamed")])
}
