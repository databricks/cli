package testserver

import (
	"encoding/json"
	"fmt"

	"github.com/databricks/databricks-sdk-go/service/catalog"
	"github.com/databricks/databricks-sdk-go/service/database"
)

func (s *FakeWorkspace) DatabaseCatalogCreate(req Request) Response {
	defer s.LockUnlock()()

	databaseCatalog := database.DatabaseCatalog{}
	err := json.Unmarshal(req.Body, &databaseCatalog)
	if err != nil {
		return Response{
			Body:       fmt.Sprintf("cannot unmarshal request body: %v", err),
			StatusCode: 400,
		}
	}

	// check that the instance exists:
	found := false
	for _, instance := range s.DatabaseInstances {
		if instance.Name == databaseCatalog.DatabaseInstanceName {
			found = true
			break
		}
	}
	if !found {
		return Response{
			Body:       fmt.Sprintf("database instance with name '%s' not found", databaseCatalog.DatabaseInstanceName),
			StatusCode: 404,
		}
	}

	// The catalog name is unique in the metastore, whichever API created the catalog.
	_, dbExists := s.DatabaseCatalogs[databaseCatalog.Name]
	_, ucExists := s.Catalogs[databaseCatalog.Name]
	if dbExists || ucExists {
		return apiError(400, "CATALOG_ALREADY_EXISTS",
			fmt.Sprintf("Catalog '%s' already exists", databaseCatalog.Name))
	}

	// Assign uid like the real backend does
	databaseCatalog.Uid = nextUUID()

	s.DatabaseCatalogs[databaseCatalog.Name] = databaseCatalog

	s.registerOnlineCatalogLocked(databaseCatalog.Name)

	return Response{
		Body: databaseCatalog,
	}
}

func (s *FakeWorkspace) DatabaseCatalogGet(name string) Response {
	defer s.LockUnlock()()

	catalog, ok := s.DatabaseCatalogs[name]
	if !ok {
		return apiError(404, "CATALOG_DOES_NOT_EXIST",
			fmt.Sprintf("Catalog '%s' does not exist.", name))
	}

	// create_database_if_not_exists is a write-only field - the real API doesn't return it
	result := catalog
	result.CreateDatabaseIfNotExists = false

	return Response{Body: result}
}

// DatabaseCatalogUpdate models the real Database API, which has no update
// endpoint: PATCH /api/2.0/database/catalogs/{name} returns 501 NOT_IMPLEMENTED.
// The direct engine recreates database_catalogs on any change and never calls
// this; modeling the 501 guards against reintroducing an update path.
func (s *FakeWorkspace) DatabaseCatalogUpdate(req Request, name string) Response {
	return apiError(501, "NOT_IMPLEMENTED",
		"Update Database Catalog is not yet implemented")
}

func (s *FakeWorkspace) DatabaseCatalogDelete(name string) Response {
	defer s.LockUnlock()()

	if _, ok := s.DatabaseCatalogs[name]; !ok {
		return Response{StatusCode: 404}
	}
	delete(s.DatabaseCatalogs, name)
	delete(s.Catalogs, name)
	return Response{}
}

// registerOnlineCatalogLocked registers a catalog that the Database or Postgres API created in Unity
// Catalog, which is the only place its create time and creator show.
func (s *FakeWorkspace) registerOnlineCatalogLocked(name string) {
	now := nowMilli()
	s.Catalogs[name] = catalog.CatalogInfo{
		Name:        name,
		FullName:    name,
		CreatedAt:   now,
		UpdatedAt:   now,
		CreatedBy:   s.CurrentUser().UserName,
		UpdatedBy:   s.CurrentUser().UserName,
		Owner:       s.CurrentUser().UserName,
		MetastoreId: TestMetastore.MetastoreId,
		CatalogType: catalog.CatalogTypeManagedOnlineCatalog,
	}
}

func (s *FakeWorkspace) databaseCatalogList(req Request) Response {
	defer s.LockUnlock()()

	instance := req.Vars["instance_name"]
	if _, ok := s.DatabaseInstances[instance]; !ok {
		return resourceNotFound[database.DatabaseInstance](instance)
	}
	var catalogs []database.DatabaseCatalog
	for _, item := range listChildren(s.DatabaseCatalogs, "") {
		if item.DatabaseInstanceName == instance {
			item.CreateDatabaseIfNotExists = false
			catalogs = append(catalogs, item)
		}
	}
	page, next, invalid := pageByOffset(req, catalogs, "page_size")
	if invalid != nil {
		return *invalid
	}
	return Response{Body: database.ListDatabaseCatalogsResponse{
		DatabaseCatalogs: page,
		NextPageToken:    next,
	}}
}
