package testserver_test

import (
	"testing"

	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/service/catalog"
	"github.com/databricks/databricks-sdk-go/service/database"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDatabaseCatalogCreateRejectsACatalogNameTakenInAnotherCase(t *testing.T) {
	w := newUCWorkspace(t)
	ctx := t.Context()
	_, err := w.Database.CreateDatabaseInstance(ctx, database.CreateDatabaseInstanceRequest{DatabaseInstance: database.DatabaseInstance{Name: "instance", Capacity: "CU_1"}})
	require.NoError(t, err)
	_, err = w.Catalogs.Create(ctx, catalog.CreateCatalog{Name: "taken", Comment: "first"})
	require.NoError(t, err)

	_, err = w.Database.CreateDatabaseCatalog(ctx, database.CreateDatabaseCatalogRequest{Catalog: database.DatabaseCatalog{Name: "Taken", DatabaseInstanceName: "instance", DatabaseName: "db"}})
	requireAlreadyExists(t, err, "CATALOG_ALREADY_EXISTS", "Catalog 'Taken' already exists")

	catalogs, err := w.Catalogs.ListAll(ctx, catalog.ListCatalogsRequest{})
	require.NoError(t, err)
	require.Len(t, catalogs, 1)
	assert.Equal(t, "taken", catalogs[0].Name)
	assert.Equal(t, "first", catalogs[0].Comment)

	_, err = w.Database.GetDatabaseCatalog(ctx, database.GetDatabaseCatalogRequest{Name: "Taken"})
	assert.ErrorIs(t, err, apierr.ErrNotFound)
}
