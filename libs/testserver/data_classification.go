package testserver

import (
	"encoding/json"
	"net/http"

	"github.com/databricks/databricks-sdk-go/service/dataclassification"
)

func (s *FakeWorkspace) CatalogConfigsCreate(req Request, catalog string) Response {
	var config dataclassification.CatalogConfig
	if err := json.Unmarshal(req.Body, &config); err != nil {
		return apiError(http.StatusBadRequest, "INVALID_PARAMETER_VALUE", err.Error())
	}
	if config.IncludedSchemas != nil && config.ExcludedSchemas != nil {
		return apiError(http.StatusBadRequest, "INVALID_PARAMETER_VALUE",
			"included_schemas and excluded_schemas are mutually exclusive.")
	}

	defer s.LockUnlock()()

	if _, ok := s.Catalogs[catalog]; !ok {
		return ucDoesNotExist("CATALOG_DOES_NOT_EXIST", "Catalog", catalog)
	}
	if _, ok := s.CatalogConfigs[catalog]; ok {
		return apiError(http.StatusConflict, "ALREADY_EXISTS",
			"Data classification is already enabled for catalog "+catalog+".")
	}
	config.Name = "catalogs/" + catalog + "/config"
	s.CatalogConfigs[catalog] = config
	return Response{Body: config}
}

func (s *FakeWorkspace) RescanCatalog(catalog string) Response {
	defer s.LockUnlock()()

	if _, ok := s.CatalogConfigs[catalog]; !ok {
		return apiError(http.StatusBadRequest, "FAILED_PRECONDITION",
			"Data classification is not enabled for catalog "+catalog+".")
	}
	// The API acknowledges scheduling without returning scan results.
	return Response{Body: dataclassification.RescanCatalogResponse{}}
}
