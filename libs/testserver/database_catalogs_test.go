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

// createLeftoverDatabaseCatalog creates database catalog name and deletes its UC catalog,
// which leaves the database catalog behind, so only the database catalogs hold the name.
func createLeftoverDatabaseCatalog(
	t *testing.T, w *databricks.WorkspaceClient, name string,
) *database.DatabaseCatalog {
	t.Helper()
	created, err := createDatabaseCatalog(t, w, name)
	require.NoError(t, err)
	require.NoError(t, w.Catalogs.Delete(t.Context(), catalog.DeleteCatalogRequest{Name: name}))
	return created
}

func TestCatalogsCreateRejectsADatabaseCatalogNameInAnyCase(t *testing.T) {
	w := newDatabaseWorkspace(t)
	ctx := t.Context()
	created := createLeftoverDatabaseCatalog(t, w, "taken")

	// UC's create error names the catalog as given.
	for _, name := range []string{"taken", "Taken"} {
		_, err := w.Catalogs.Create(ctx, catalog.CreateCatalog{Name: name})
		requireAlreadyExists(t, err, "CATALOG_ALREADY_EXISTS", "Catalog '"+name+"' already exists")
	}

	catalogs, err := w.Catalogs.ListAll(ctx, catalog.ListCatalogsRequest{})
	require.NoError(t, err)
	assert.Empty(t, catalogs)

	got, err := getDatabaseCatalog(t, w, "taken")
	require.NoError(t, err)
	assert.Equal(t, created.Uid, got.Uid)
}

func TestCatalogsUpdateRejectsARenameOntoADatabaseCatalogNameInAnyCase(t *testing.T) {
	w := newDatabaseWorkspace(t)
	ctx := t.Context()
	created := createLeftoverDatabaseCatalog(t, w, "taken")
	_, err := w.Catalogs.Create(ctx, catalog.CreateCatalog{Name: "other", Comment: "other"})
	require.NoError(t, err)

	// UC's rename error names the catalog lowercased.
	for _, name := range []string{"taken", "Taken"} {
		_, err = w.Catalogs.Update(ctx, catalog.UpdateCatalog{Name: "other", NewName: name})
		requireAlreadyExists(t, err, "CATALOG_ALREADY_EXISTS", "Catalog 'taken' already exists")
	}

	catalogs, err := w.Catalogs.ListAll(ctx, catalog.ListCatalogsRequest{})
	require.NoError(t, err)
	require.Len(t, catalogs, 1)
	assert.Equal(t, "other", catalogs[0].Name)
	assert.Equal(t, "other", catalogs[0].Comment)

	got, err := getDatabaseCatalog(t, w, "taken")
	require.NoError(t, err)
	assert.Equal(t, created.Uid, got.Uid)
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
