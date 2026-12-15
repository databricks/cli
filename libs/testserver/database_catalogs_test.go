package testserver_test

import (
	"testing"

	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/service/catalog"
	"github.com/databricks/databricks-sdk-go/service/database"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// newDatabaseWorkspace returns a client of a test server that holds database instance
// "instance".
func newDatabaseWorkspace(t *testing.T) *databricks.WorkspaceClient {
	t.Helper()
	w := newUCWorkspace(t)
	_, err := w.Database.CreateDatabaseInstance(t.Context(),
		database.CreateDatabaseInstanceRequest{
			DatabaseInstance: database.DatabaseInstance{Name: "instance", Capacity: "CU_1"},
		})
	require.NoError(t, err)
	return w
}

func createDatabaseCatalog(
	t *testing.T, w *databricks.WorkspaceClient, name string,
) (*database.DatabaseCatalog, error) {
	t.Helper()
	return w.Database.CreateDatabaseCatalog(t.Context(),
		database.CreateDatabaseCatalogRequest{
			Catalog: database.DatabaseCatalog{
				Name:                 name,
				DatabaseInstanceName: "instance",
				DatabaseName:         "db",
			},
		})
}

func getDatabaseCatalog(
	t *testing.T, w *databricks.WorkspaceClient, name string,
) (*database.DatabaseCatalog, error) {
	t.Helper()
	return w.Database.GetDatabaseCatalog(t.Context(),
		database.GetDatabaseCatalogRequest{Name: name})
}

func TestDatabaseCatalogCreateRejectsACatalogNameTakenInAnotherCase(t *testing.T) {
	w := newDatabaseWorkspace(t)
	ctx := t.Context()
	_, err := w.Catalogs.Create(ctx, catalog.CreateCatalog{Name: "taken", Comment: "first"})
	require.NoError(t, err)

	_, err = createDatabaseCatalog(t, w, "Taken")
	requireAlreadyExists(t, err, "CATALOG_ALREADY_EXISTS", "Catalog 'Taken' already exists")

	catalogs, err := w.Catalogs.ListAll(ctx, catalog.ListCatalogsRequest{})
	require.NoError(t, err)
	require.Len(t, catalogs, 1)
	assert.Equal(t, "taken", catalogs[0].Name)
	assert.Equal(t, "first", catalogs[0].Comment)

	_, err = getDatabaseCatalog(t, w, "Taken")
	assert.ErrorIs(t, err, apierr.ErrNotFound)
}

func TestDatabaseCatalogCreateRejectsADatabaseCatalogNameInAnotherCase(t *testing.T) {
	w := newDatabaseWorkspace(t)
	ctx := t.Context()
	created, err := createDatabaseCatalog(t, w, "taken")
	require.NoError(t, err)
	// A UC catalog delete leaves the database catalog behind, so only the database catalogs
	// still hold the name.
	require.NoError(t, w.Catalogs.Delete(ctx, catalog.DeleteCatalogRequest{Name: "taken"}))

	_, err = createDatabaseCatalog(t, w, "Taken")
	requireAlreadyExists(t, err, "CATALOG_ALREADY_EXISTS", "Catalog 'Taken' already exists")

	catalogs, err := w.Catalogs.ListAll(ctx, catalog.ListCatalogsRequest{})
	require.NoError(t, err)
	assert.Empty(t, catalogs)

	got, err := getDatabaseCatalog(t, w, "taken")
	require.NoError(t, err)
	assert.Equal(t, created.Uid, got.Uid)
	_, err = getDatabaseCatalog(t, w, "Taken")
	assert.ErrorIs(t, err, apierr.ErrNotFound)
}
