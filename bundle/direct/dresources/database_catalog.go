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

// Creation reads the create time of the Unity Catalog catalog the database catalog registers: the
// database catalog's own read response has none. Without that catalog, the database catalog is
// not known to be ours.
func (r *ResourceDatabaseCatalog) Creation(ctx context.Context, id string, _ *database.DatabaseCatalog) (Creation, error) {
	ucCatalog, err := r.client.Catalogs.GetByName(ctx, id)
	if apierr.IsMissing(err) {
		return unknownCreation, nil
	}
	if err != nil {
		return unknownCreation, err
	}
	return Creation{Time: unixMilliTime(ucCatalog.CreatedAt), HasCreator: false, By: ""}, nil
}

func (r *ResourceDatabaseCatalog) DoDelete(ctx context.Context, id string, _ *database.DatabaseCatalog) error {
	return r.client.Database.DeleteDatabaseCatalog(ctx, database.DeleteDatabaseCatalogRequest{
		Name: id,
	})
}
