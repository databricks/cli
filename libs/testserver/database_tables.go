package testserver

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/databricks/databricks-sdk-go/service/database"
)

func (s *FakeWorkspace) databaseTableCreate(req Request) Response {
	defer s.LockUnlock()()

	var table database.DatabaseTable
	if err := json.Unmarshal(req.Body, &table); err != nil {
		return apiError(http.StatusBadRequest, "INVALID_PARAMETER_VALUE", err.Error())
	}
	if strings.Count(table.Name, ".") != 2 || table.LogicalDatabaseName == "" ||
		table.DatabaseInstanceName == "" {
		return apiError(http.StatusBadRequest, "INVALID_PARAMETER_VALUE",
			"Provide a three-part table name, instance and logical database.")
	}
	if _, ok := s.DatabaseInstances[table.DatabaseInstanceName]; !ok {
		return resourceNotFound[database.DatabaseInstance](table.DatabaseInstanceName)
	}
	// The API documents that repeating the request for the same table succeeds, and that
	// the name fails when it is registered from another instance or logical database.
	if existing, ok := s.DatabaseTables[table.Name]; ok {
		if existing.DatabaseInstanceName == table.DatabaseInstanceName &&
			existing.LogicalDatabaseName == table.LogicalDatabaseName {
			return Response{Body: existing}
		}
		return apiError(http.StatusConflict, "RESOURCE_ALREADY_EXISTS",
			"Database table already exists: "+table.Name)
	}
	s.DatabaseTables[table.Name] = table
	return Response{Body: table}
}
