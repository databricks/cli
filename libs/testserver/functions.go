package testserver

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/databricks/databricks-sdk-go/service/catalog"
)

func (s *FakeWorkspace) FunctionsCreate(req Request) Response {
	defer s.LockUnlock()()

	// Unmarshal into the stored (GET) type directly: CreateFunction and FunctionInfo
	// share JSON field names, so every field the request sets is carried over.
	var createRequest struct {
		FunctionInfo catalog.FunctionInfo `json:"function_info"`
	}
	if err := json.Unmarshal(req.Body, &createRequest); err != nil {
		return Response{
			Body:       fmt.Sprintf("internal error: %s", err),
			StatusCode: http.StatusInternalServerError,
		}
	}

	function := createRequest.FunctionInfo
	function.FullName = function.CatalogName + "." + function.SchemaName + "." + function.Name
	if s.routineOrModelExists(function.FullName) {
		return registeredModelAlreadyExists(function.Name)
	}
	function.FunctionId = nextUUID()
	function.MetastoreId = TestMetastore.MetastoreId
	function.Owner = s.CurrentUser().UserName
	function.CreatedAt = nowMilli()
	function.CreatedBy = s.CurrentUser().UserName
	function.UpdatedAt = function.CreatedAt
	function.UpdatedBy = s.CurrentUser().UserName

	s.Functions[strings.ToLower(function.FullName)] = function
	return Response{Body: function}
}

// routineOrModelExists reports whether a function or a registered model holds the full
// name, which UC keeps in one namespace: it rejects either onto the other's name with
// "Routine or Model '<name>' already exists". The caller must hold the lock.
func (s *FakeWorkspace) routineOrModelExists(fullName string) bool {
	_, isFunction := s.Functions[strings.ToLower(fullName)]
	_, isModel := s.RegisteredModels[modelKey(fullName)]
	return isFunction || isModel
}

func (s *FakeWorkspace) FunctionsList(req Request) Response {
	defer s.LockUnlock()()

	query := req.URL.Query()
	page, nextPageToken, invalid := pageUC(req, s.Functions, func(function catalog.FunctionInfo) bool {
		return inUCSchema(function.CatalogName, function.SchemaName, query.Get("catalog_name"), query.Get("schema_name"))
	})
	if invalid != nil {
		return *invalid
	}
	return Response{Body: catalog.ListFunctionsResponse{Functions: page, NextPageToken: nextPageToken}}
}
