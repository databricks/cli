package testserver

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/databricks/databricks-sdk-go/service/database"
)

func (s *FakeWorkspace) SyncedDatabaseTableCreate(req Request) Response {
	defer s.LockUnlock()()

	syncedDatabaseTable := database.SyncedDatabaseTable{}
	err := json.Unmarshal(req.Body, &syncedDatabaseTable)
	if err != nil {
		return Response{
			Body:       fmt.Sprintf("cannot unmarshal request body: %v", err),
			StatusCode: 400,
		}
	}

	// check that the database instance exists if specified:
	if syncedDatabaseTable.DatabaseInstanceName != "" {
		found := false
		for _, instance := range s.DatabaseInstances {
			if instance.Name == syncedDatabaseTable.DatabaseInstanceName {
				found = true
				break
			}
		}
		if !found {
			return Response{
				Body:       fmt.Sprintf("database instance with name '%s' not found", syncedDatabaseTable.DatabaseInstanceName),
				StatusCode: 404,
			}
		}
	}

	s.SyncedDatabaseTables[syncedDatabaseTable.Name] = syncedDatabaseTable

	return Response{
		Body: syncedDatabaseTable,
	}
}

// SyncedDatabaseTableUpdate models the real Database API, which has no update
// endpoint: PATCH /api/2.0/database/synced_tables/{name} returns 501
// NOT_IMPLEMENTED. The direct engine recreates synced_database_tables on any
// change and never calls this; modeling the 501 guards against reintroducing an
// update path.
func (s *FakeWorkspace) SyncedDatabaseTableUpdate(req Request, name string) Response {
	return apiError(501, "NOT_IMPLEMENTED",
		"Update Synced Database Table is not yet implemented.")
}

func (s *FakeWorkspace) syncedDatabaseTableList(req Request) Response {
	defer s.LockUnlock()()

	instance := req.Vars["instance_name"]
	if _, ok := s.DatabaseInstances[instance]; !ok {
		return resourceNotFound[database.DatabaseInstance](instance)
	}
	var tables []database.SyncedDatabaseTable
	for _, table := range listChildren(s.SyncedDatabaseTables, "") {
		name := table.DatabaseInstanceName
		if name == "" {
			// The API requires the instance except for a table in a registered database
			// catalog, which belongs to that catalog's instance.
			catalog, _, _ := strings.Cut(table.Name, ".")
			name = s.DatabaseCatalogs[catalog].DatabaseInstanceName
		}
		if name == instance {
			tables = append(tables, table)
		}
	}
	page, next, invalid := pageByOffset(req, tables, "page_size")
	if invalid != nil {
		return *invalid
	}
	return Response{Body: database.ListSyncedDatabaseTablesResponse{
		SyncedTables:  page,
		NextPageToken: next,
	}}
}
