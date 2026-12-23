package testserver_test

import (
	"testing"

	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/service/postgres"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPostgresCdfStatusesFollowTablesInTheSourceSchema(t *testing.T) {
	ctx := t.Context()
	pg := newUCWorkspace(t).Postgres
	const (
		branch   = "projects/proj/branches/production"
		database = branch + "/databases/app"
		config   = database + "/cdf-configs/events"
	)
	_, err := pg.CreateProject(ctx, postgres.CreateProjectRequest{ProjectId: "proj"})
	require.NoError(t, err)
	_, err = pg.CreateDatabase(ctx, postgres.CreateDatabaseRequest{
		Parent:     branch,
		DatabaseId: "app",
		Database: postgres.Database{Spec: &postgres.DatabaseDatabaseSpec{
			PostgresDatabase: "app",
			Role:             branch + "/roles/owner",
		}},
	})
	require.NoError(t, err)

	create := postgres.CreateCdfConfigRequest{
		Parent: database,
		CdfConfig: postgres.CdfConfig{
			PostgresSchema: "events",
			Catalog:        "main",
			Schema:         "replica",
		},
	}
	_, err = pg.CreateCdfConfig(ctx, create)
	require.NoError(t, err)
	create.CdfConfigId = "another"
	_, err = pg.CreateCdfConfig(ctx, create)
	assert.ErrorIs(t, err, apierr.ErrAlreadyExists)

	for _, db := range []string{"app", "other"} {
		_, err = pg.CreateCatalog(ctx, postgres.CreateCatalogRequest{
			CatalogId: db,
			Catalog: postgres.Catalog{Spec: &postgres.CatalogCatalogSpec{
				Branch:           branch,
				PostgresDatabase: db,
			}},
		})
		require.NoError(t, err)
	}
	tables := []string{"app.events.orders", "app.logs.audit", "other.events.returns"}
	for _, table := range tables {
		_, err = pg.CreateSyncedTable(ctx, postgres.CreateSyncedTableRequest{
			SyncedTableId: table,
		})
		require.NoError(t, err)
	}

	list := postgres.ListCdfStatusesRequest{Parent: config}
	statuses, err := pg.ListCdfStatusesAll(ctx, list)
	require.NoError(t, err)
	require.Len(t, statuses, 1)
	assert.Equal(t, "main.replica.orders", statuses[0].UcTable)

	_, err = pg.DeleteSyncedTable(ctx, postgres.DeleteSyncedTableRequest{
		Name: "synced_tables/app.events.orders",
	})
	require.NoError(t, err)
	statuses, err = pg.ListCdfStatusesAll(ctx, list)
	require.NoError(t, err)
	assert.Empty(t, statuses)

	_, err = pg.DeleteDatabase(ctx, postgres.DeleteDatabaseRequest{Name: database})
	require.NoError(t, err)
	_, err = pg.GetCdfConfig(ctx, postgres.GetCdfConfigRequest{Name: config})
	assert.ErrorIs(t, err, apierr.ErrNotFound)
}
