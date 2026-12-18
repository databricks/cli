package testserver_test

import (
	"errors"
	"testing"

	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/service/catalog"
	"github.com/databricks/databricks-sdk-go/service/database"
	"github.com/databricks/databricks-sdk-go/service/postgres"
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
	created, err := createDatabaseCatalog(t, w, "taken")
	require.NoError(t, err)

	_, err = createDatabaseCatalog(t, w, "Taken")
	requireAlreadyExists(t, err, "CATALOG_ALREADY_EXISTS", "Catalog 'Taken' already exists")

	requireOnlyDatabaseCatalog(t, w, "taken", created.Uid)
	_, err = getDatabaseCatalog(t, w, "Taken")
	assert.ErrorIs(t, err, apierr.ErrNotFound)
}

func TestCatalogNamesStayTakenByADatabaseCatalogThatOutlivedItsCatalog(t *testing.T) {
	w := newDatabaseWorkspace(t)
	ctx := t.Context()
	// Once a postgres catalog's UC catalog moved away and a database catalog took its name,
	// the postgres catalog delete removes the database catalog's UC catalog.
	_, err := w.Postgres.CreateCatalog(ctx, postgres.CreateCatalogRequest{CatalogId: "taken"})
	require.NoError(t, err)
	_, err = w.Catalogs.Update(ctx, catalog.UpdateCatalog{Name: "taken", NewName: "moved"})
	require.NoError(t, err)
	created, err := createDatabaseCatalog(t, w, "taken")
	require.NoError(t, err)
	_, err = w.Postgres.DeleteCatalog(ctx, postgres.DeleteCatalogRequest{Name: "catalogs/taken"})
	require.NoError(t, err)
	catalogs, err := w.Catalogs.ListAll(ctx, catalog.ListCatalogsRequest{})
	require.NoError(t, err)
	require.Len(t, catalogs, 1)
	assert.Equal(t, "moved", catalogs[0].Name)

	_, err = w.Catalogs.Create(ctx, catalog.CreateCatalog{Name: "Taken"})
	requireAlreadyExists(t, err, "CATALOG_ALREADY_EXISTS", "Catalog 'Taken' already exists")
	_, err = w.Catalogs.Update(ctx, catalog.UpdateCatalog{Name: "moved", NewName: "Taken"})
	requireAlreadyExists(t, err, "CATALOG_ALREADY_EXISTS", "Catalog 'taken' already exists")
	_, err = createDatabaseCatalog(t, w, "Taken")
	requireAlreadyExists(t, err, "CATALOG_ALREADY_EXISTS", "Catalog 'Taken' already exists")

	got, err := getDatabaseCatalog(t, w, "taken")
	require.NoError(t, err)
	assert.Equal(t, created.Uid, got.Uid)
}

// requireOnlyDatabaseCatalog checks that the only catalog is database catalog name, with
// uid, and its UC catalog.
func requireOnlyDatabaseCatalog(t *testing.T, w *databricks.WorkspaceClient, name, uid string) {
	t.Helper()
	catalogs, err := w.Catalogs.ListAll(t.Context(), catalog.ListCatalogsRequest{})
	require.NoError(t, err)
	require.Len(t, catalogs, 1)
	assert.Equal(t, name, catalogs[0].Name)
	assert.Equal(t, catalog.CatalogTypeManagedOnlineCatalog, catalogs[0].CatalogType)

	got, err := getDatabaseCatalog(t, w, name)
	require.NoError(t, err)
	assert.Equal(t, uid, got.Uid)
}

func TestCatalogsCreateRejectsADatabaseCatalogNameInAnyCase(t *testing.T) {
	w := newDatabaseWorkspace(t)
	ctx := t.Context()
	created, err := createDatabaseCatalog(t, w, "taken")
	require.NoError(t, err)

	// UC's create error names the catalog as given.
	for _, name := range []string{"taken", "Taken"} {
		_, err := w.Catalogs.Create(ctx, catalog.CreateCatalog{Name: name})
		requireAlreadyExists(t, err, "CATALOG_ALREADY_EXISTS", "Catalog '"+name+"' already exists")
	}

	requireOnlyDatabaseCatalog(t, w, "taken", created.Uid)
}

func TestCatalogsUpdateRejectsARenameOntoADatabaseCatalogNameInAnyCase(t *testing.T) {
	w := newDatabaseWorkspace(t)
	ctx := t.Context()
	created, err := createDatabaseCatalog(t, w, "taken")
	require.NoError(t, err)
	_, err = w.Catalogs.Create(ctx, catalog.CreateCatalog{Name: "other", Comment: "other"})
	require.NoError(t, err)

	// UC's rename error names the catalog lowercased.
	for _, name := range []string{"taken", "Taken"} {
		_, err = w.Catalogs.Update(ctx, catalog.UpdateCatalog{Name: "other", NewName: name})
		requireAlreadyExists(t, err, "CATALOG_ALREADY_EXISTS", "Catalog 'taken' already exists")
	}

	other, err := w.Catalogs.GetByName(ctx, "other")
	require.NoError(t, err)
	assert.Equal(t, "other", other.Name)
	assert.Equal(t, "other", other.Comment)
	require.NoError(t, w.Catalogs.DeleteByName(ctx, "other"))
	requireOnlyDatabaseCatalog(t, w, "taken", created.Uid)
}

func TestCatalogsDeleteRejectsADatabaseCatalogsCatalog(t *testing.T) {
	w := newDatabaseWorkspace(t)
	ctx := t.Context()
	created, err := createDatabaseCatalog(t, w, "taken")
	require.NoError(t, err)
	grantSelect(t, w, "catalog", "taken")

	for _, force := range []bool{false, true} {
		err := w.Catalogs.Delete(ctx, catalog.DeleteCatalogRequest{Name: "taken", Force: force})
		apiErr, ok := errors.AsType[*apierr.APIError](err)
		require.True(t, ok, "want an API error with force %v, got %v", force, err)
		assert.Equal(t, 403, apiErr.StatusCode)
		assert.Equal(t, "PERMISSION_DENIED", apiErr.ErrorCode)
		assert.Equal(t, "CATALOG/CATALOG_MANAGED_POSTGRESQL cannot be deleted.", apiErr.Message)
	}

	requireOnlyDatabaseCatalog(t, w, "taken", created.Uid)
	assert.Equal(t, []string{"a"}, grantPrincipals(t, w, "catalog", "taken"))
}

func TestCatalogsUpdateMovesTheDatabaseCatalogOfARenamedCatalog(t *testing.T) {
	w := newDatabaseWorkspace(t)
	ctx := t.Context()
	created, err := createDatabaseCatalog(t, w, "own")
	require.NoError(t, err)

	// A rename to the catalog's own name in another case, one away and one back to the name
	// it left all succeed, since the database catalog moves with its UC catalog.
	from := "own"
	for _, to := range []string{"OWN", "other", "own"} {
		renamed, err := w.Catalogs.Update(ctx, catalog.UpdateCatalog{Name: from, NewName: to})
		require.NoError(t, err)
		assert.Equal(t, to, renamed.Name)

		got, err := getDatabaseCatalog(t, w, to)
		require.NoError(t, err)
		assert.Equal(t, created.Uid, got.Uid)
		assert.Equal(t, to, got.Name)
		_, err = getDatabaseCatalog(t, w, from)
		assert.ErrorIs(t, err, apierr.ErrNotFound)
		from = to
	}
}
