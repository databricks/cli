package dresources

import (
	"testing"
	"time"

	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/retry"
	"github.com/databricks/cli/libs/testserver"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/service/catalog"
	"github.com/databricks/databricks-sdk-go/service/postgres"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const testPostgresCatalogDeployer = "deployer@example.com"

// createTestPostgresCatalog runs DoCreate against a server whose create request fails with
// createStatus while the catalog exists, with the UC catalog reporting ucCreatedAt (milliseconds)
// as its create time and ucCreatedBy as its creator. A negative ucCreatedAt makes the UC lookup
// fail with 404. Like the real API, the postgres catalog itself has no create time.
func createTestPostgresCatalog(t *testing.T, createStatus int, ucCreatedAt int64, ucCreatedBy string) (string, int, error) {
	t.Helper()
	creates := 0
	server := testserver.New(t)
	server.Handle("POST", "/api/2.0/postgres/catalogs", func(req testserver.Request) any {
		creates++
		if createStatus == 504 {
			return branchError(504, "DEADLINE_EXCEEDED", "")
		}
		return branchError(500, "INTERNAL_ERROR", "The request could not be processed.")
	})
	server.Handle("GET", "/api/2.0/postgres/catalogs/{id}", func(req testserver.Request) any {
		return postgres.Catalog{Name: "catalogs/cat", CatalogId: "cat"}
	})
	server.Handle("GET", "/api/2.1/unity-catalog/catalogs/{name}", func(req testserver.Request) any {
		if ucCreatedAt < 0 {
			return branchError(404, "CATALOG_DOES_NOT_EXIST", "Catalog 'cat' does not exist.")
		}
		return catalog.CatalogInfo{Name: "cat", CreatedAt: ucCreatedAt, CreatedBy: ucCreatedBy}
	})
	testserver.AddDefaultHandlers(server)
	client, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "testtoken"})
	require.NoError(t, err)

	ctx := env.Set(t.Context(), retry.IntervalMsVariable, "1")
	ctx = WithCurrentUser(ctx, testPostgresCatalogDeployer)
	id, _, err := (&ResourcePostgresCatalog{}).New(client).DoCreate(ctx, &PostgresCatalogState{CatalogId: "cat"})
	return id, creates, err
}

func TestPostgresCatalogCreateUsesCatalogCreatedDespiteError(t *testing.T) {
	id, creates, err := createTestPostgresCatalog(t, 500, time.Now().UnixMilli(), testPostgresCatalogDeployer)
	require.NoError(t, err)
	assert.Equal(t, "catalogs/cat", id)
	assert.Equal(t, 1, creates)
}

func TestPostgresCatalogCreateUsesCatalogCreatedDespiteTimeout(t *testing.T) {
	id, creates, err := createTestPostgresCatalog(t, 504, time.Now().UnixMilli(), testPostgresCatalogDeployer)
	require.NoError(t, err)
	assert.Equal(t, "catalogs/cat", id)
	assert.Equal(t, 1, creates)
}

func TestPostgresCatalogCreateRejectsCatalogThatPredatesRequest(t *testing.T) {
	_, creates, err := createTestPostgresCatalog(t, 500, time.Now().Add(-time.Hour).UnixMilli(), testPostgresCatalogDeployer)
	require.ErrorContains(t, err, "catalog catalogs/cat exists but was not created by this deployment")
	requireStatus(t, err, 500)
	assert.Equal(t, 1, creates)
}

func TestPostgresCatalogCreateDoesNotRepeatCreateWhenOnlyUCLookupMisses(t *testing.T) {
	_, creates, err := createTestPostgresCatalog(t, 504, -1, testPostgresCatalogDeployer)
	require.EqualError(t, err, "catalog catalogs/cat exists but has no create time, so it is not known to be created by this deployment")
	assert.Equal(t, 1, creates)
}

func TestPostgresCatalogCreateRejectsCatalogCreatedByAnotherUser(t *testing.T) {
	_, creates, err := createTestPostgresCatalog(t, 504, time.Now().UnixMilli(), "someone-else@example.com")
	require.EqualError(t, err, "catalog catalogs/cat exists but was created by another user")
	requireStatus(t, err, 504)
	assert.Equal(t, 1, creates)
}
