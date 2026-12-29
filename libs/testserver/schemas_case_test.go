package testserver_test

import (
	"testing"

	"github.com/databricks/cli/libs/testserver"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/service/catalog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A schema created with a mixed-case name is stored lowercased, and is still found at the name
// the config gives it, as UC resolves it.
func TestSchemaFoundAtMixedCaseName(t *testing.T) {
	server := testserver.New(t)
	testserver.AddDefaultHandlers(server)
	w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "testtoken"})
	require.NoError(t, err)
	ctx := t.Context()

	created, err := w.Schemas.Create(ctx, catalog.CreateSchema{CatalogName: "main", Name: "MySchema"})
	require.NoError(t, err)
	assert.Equal(t, "main.myschema", created.FullName)

	got, err := w.Schemas.GetByFullName(ctx, "main.MySchema")
	require.NoError(t, err)
	assert.Equal(t, "main.myschema", got.FullName)

	updated, err := w.Schemas.Update(ctx, catalog.UpdateSchema{FullName: "main.MySchema", Comment: "updated"})
	require.NoError(t, err)
	assert.Equal(t, "updated", updated.Comment)

	require.NoError(t, w.Schemas.DeleteByFullName(ctx, "main.MySchema"))
	_, err = w.Schemas.GetByFullName(ctx, "main.myschema")
	assert.True(t, apierr.IsMissing(err), "deleted: %v", err)
}
