package dresources

import (
	"context"

	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/service/database"
)

type ResourceDatabaseCatalog struct {
	client *databricks.WorkspaceClient
}

func (*ResourceDatabaseCatalog) New(client *databricks.WorkspaceClient) *ResourceDatabaseCatalog {
	return &ResourceDatabaseCatalog{client: client}
}

func (*ResourceDatabaseCatalog) PrepareState(input *resources.DatabaseCatalog) *database.DatabaseCatalog {
	return &input.DatabaseCatalog
}

func (r *ResourceDatabaseCatalog) DoRead(ctx context.Context, id string) (*database.DatabaseCatalog, error) {
	return r.client.Database.GetDatabaseCatalogByName(ctx, id)
}

func (r *ResourceDatabaseCatalog) DoCreate(ctx context.Context, config *database.DatabaseCatalog) (string, *database.DatabaseCatalog, error) {
	result, err := r.client.Database.CreateDatabaseCatalog(ctx, database.CreateDatabaseCatalogRequest{
		Catalog: *config,
	})
	if err != nil {
		return "", nil, err
	}
	return result.Name, nil, nil
}

// IDFromState returns the name, which is the ID and unique in the metastore. Creates are answered
// with 504 DEADLINE_EXCEEDED now and then (observed on Azure, 2026-11), and the request may have
// created the catalog anyway; the name lets the framework find it.
func (*ResourceDatabaseCatalog) IDFromState(config *database.DatabaseCatalog) string {
	return config.Name
}

// FindCreated reads the database catalog a create of config makes, and the create time of the
// Unity Catalog catalog it registers: the database catalog's own read response has none. Both reads
// are repeated together on transient errors. The creator is not checked yet, unlike for postgres
// catalogs: a cloud test has not confirmed that the Unity Catalog catalog names the deployer for
// database catalogs.
func (r *ResourceDatabaseCatalog) FindCreated(ctx context.Context, config *database.DatabaseCatalog) (string, *database.DatabaseCatalog, Creation, error) {
	dbCatalog, err := r.client.Database.GetDatabaseCatalogByName(ctx, config.Name)
	if err != nil {
		return "", nil, unknownCreation, err
	}
	createdAt, _, err := onlineCatalogCreation(ctx, r.client, config.Name)
	if err != nil {
		return "", nil, unknownCreation, err
	}
	return dbCatalog.Name, dbCatalog, Creation{Time: unixMilliTime(createdAt), HasCreator: false, By: "", ThisDeploy: false}, nil
}

// onlineCatalogCreation returns the create time (Unix milliseconds) and creator of the Unity
// Catalog catalog name, which a database or postgres catalog registers; their own APIs return
// neither. A missing Unity Catalog catalog gives zero values: the online catalog exists, so
// repeating the create would only fail, and without a create time recovery reports that it is not
// known to be ours.
func onlineCatalogCreation(ctx context.Context, client *databricks.WorkspaceClient, name string) (int64, string, error) {
	ucCatalog, err := client.Catalogs.GetByName(ctx, name)
	if apierr.IsMissing(err) {
		return 0, "", nil
	}
	if err != nil {
		return 0, "", err
	}
	return ucCatalog.CreatedAt, ucCatalog.CreatedBy, nil
}

func (r *ResourceDatabaseCatalog) DoDelete(ctx context.Context, id string, _ *database.DatabaseCatalog) error {
	return r.client.Database.DeleteDatabaseCatalog(ctx, database.DeleteDatabaseCatalogRequest{
		Name: id,
	})
}
