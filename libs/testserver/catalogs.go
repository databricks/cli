package testserver

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/databricks/databricks-sdk-go/service/catalog"
)

// catalogNameManagedDefaults scopes the managed-property injection to the
// backend-default drift test, keeping unrelated tests free of it. Mirrors
// schemaNameManagedDefaults.
const catalogNameManagedDefaults = "catalog_managed_defaults"

func (s *FakeWorkspace) CatalogsCreate(req Request) Response {
	defer s.LockUnlock()()

	var createRequest catalog.CreateCatalog
	if err := json.Unmarshal(req.Body, &createRequest); err != nil {
		return Response{
			Body:       fmt.Sprintf("internal error: %s", err),
			StatusCode: http.StatusInternalServerError,
		}
	}

	// UC rejects an empty name; the fake would otherwise store a catalog under a key
	// nothing can look up. Message is UC's canned error, which names more than we check.
	if createRequest.Name == "" {
		return apiError(http.StatusBadRequest, "INVALID_PARAMETER_VALUE",
			`Invalid input: RPC CreateCatalog Field managedcatalog.CatalogInfo.name: name "" is not a valid name. Valid names cannot contain spaces, periods, forward slashes, or control characters.`)
	}

	if errResponse := validateCustomMaxRetentionHours(createRequest.CustomMaxRetentionHours); errResponse != nil {
		return *errResponse
	}

	if _, exists := s.Catalogs[createRequest.Name]; exists {
		return ucAlreadyExists("CATALOG_ALREADY_EXISTS", "Catalog", createRequest.Name)
	}

	// Echo back every field create accepts: a dropped one makes the next plan see a
	// phantom change.
	catalogInfo := catalog.CatalogInfo{
		Name:                      createRequest.Name,
		Comment:                   createRequest.Comment,
		ConnectionName:            createRequest.ConnectionName,
		CustomMaxRetentionHours:   createRequest.CustomMaxRetentionHours,
		ManagedEncryptionSettings: createRequest.ManagedEncryptionSettings,
		// Strip trailing slash to mimic UC API normalization behavior (see volumes.go).
		StorageRoot:  strings.TrimRight(createRequest.StorageRoot, "/"),
		ProviderName: createRequest.ProviderName,
		ShareName:    createRequest.ShareName,
		Options:      createRequest.Options,
		Properties:   createRequest.Properties,
		FullName:     createRequest.Name,
		CreatedAt:    nowMilli(),
		CreatedBy:    s.CurrentUser().UserName,
		UpdatedBy:    s.CurrentUser().UserName,
		MetastoreId:  TestMetastore.MetastoreId,
		Owner:        s.CurrentUser().UserName,
		CatalogType:  catalog.CatalogTypeManagedCatalog,
		// UC defaults a new catalog to OPEN; isolation_mode is only settable on update.
		IsolationMode: catalog.CatalogIsolationModeOpen,
	}
	catalogInfo.UpdatedAt = catalogInfo.CreatedAt
	catalogInfo.EffectivePredictiveOptimizationFlag = catalogPredictiveOptimization(catalogInfo)
	if catalogInfo.Properties == nil && createRequest.Name == catalogNameManagedDefaults {
		// Mirror UC: managed system defaults are populated when the user sets none.
		catalogInfo.Properties = map[string]string{
			"unity.catalog.managed.delta.defaults.delta.enableRowTracking":                   "true",
			"unity.catalog.managed.iceberg.defaults.delta.feature.catalogManaged":            "true",
			"unity.catalog.managed.delta.defaults.defaultClusterByAuto":                      "true",
			"unity.catalog.managed.delta.defaults.delta.checkpointPolicy":                    "v2",
			"unity.catalog.managed.delta.defaults.delta.parquet.format.version":              "2.12.0",
			"unity.catalog.managed.delta.defaults.delta.parquet.format.version.afe.internal": "2.12.0",
			"unity.catalog.managed.delta.defaults.delta.feature.catalogManaged":              "supported",
		}
	}

	s.Catalogs[createRequest.Name] = catalogInfo
	return Response{
		Body: catalogInfo,
	}
}

// catalogPredictiveOptimization is the flag of c: its own setting when it sets one, which
// UC reports without inherited_from fields, and the metastore's otherwise.
func catalogPredictiveOptimization(c catalog.CatalogInfo) *catalog.EffectivePredictiveOptimizationFlag {
	if setsPredictiveOptimization(c.EnablePredictiveOptimization) {
		return &catalog.EffectivePredictiveOptimizationFlag{Value: c.EnablePredictiveOptimization}
	}
	return metastorePredictiveOptimization()
}

func (s *FakeWorkspace) CatalogsList(req Request) Response {
	defer s.LockUnlock()()

	page, nextPageToken, invalid := pageUC(req, s.Catalogs, nil)
	if invalid != nil {
		return *invalid
	}
	return Response{Body: catalog.ListCatalogsResponse{Catalogs: page, NextPageToken: nextPageToken}}
}

func (s *FakeWorkspace) CatalogsUpdate(req Request, name string) Response {
	defer s.LockUnlock()()

	existing, ok := s.Catalogs[name]
	if !ok {
		return Response{
			StatusCode: http.StatusNotFound,
			Body:       fmt.Sprintf("catalog %s not found", name),
		}
	}

	fields, errResponse := parseUCUpdate(req.Body, "UpdateCatalog")
	if errResponse != nil {
		return *errResponse
	}

	var updateRequest catalog.UpdateCatalog
	if err := json.Unmarshal(req.Body, &updateRequest); err != nil {
		return Response{
			Body:       fmt.Sprintf("internal error: %s", err),
			StatusCode: http.StatusInternalServerError,
		}
	}

	if errResponse := validateCustomMaxRetentionHours(updateRequest.CustomMaxRetentionHours); errResponse != nil {
		return *errResponse
	}

	applyUpdatedFields(&existing, updateRequest, fields)
	if updateRequest.NewName != "" {
		// UC's error is expected to name the catalog lowercased, as UC stores it; this is
		// taken from UC's server code and not checked on a workspace.
		if s.catalogExists(updateRequest.NewName, name) {
			return ucAlreadyExists("CATALOG_ALREADY_EXISTS", "Catalog", strings.ToLower(updateRequest.NewName))
		}
		existing.Name = updateRequest.NewName
		existing.FullName = updateRequest.NewName

		// Delete the old entry and create with new name
		delete(s.Catalogs, name)
		s.moveGrants("catalog", name, updateRequest.NewName)
		s.moveCatalogChildren(name, updateRequest.NewName)
		name = updateRequest.NewName
	}

	existing.UpdatedAt = nowMilli()
	existing.UpdatedBy = s.CurrentUser().UserName
	existing.EffectivePredictiveOptimizationFlag = catalogPredictiveOptimization(existing)

	// A schema that inherits predictive optimization follows its catalog's setting and name.
	for key, schema := range s.Schemas {
		if schema.CatalogName != name {
			continue
		}
		schema.EffectivePredictiveOptimizationFlag = schemaPredictiveOptimization(schema, existing)
		s.Schemas[key] = schema
	}

	s.Catalogs[name] = existing
	return Response{
		Body: existing,
	}
}

// catalogExists reports whether a catalog other than the one stored under except holds
// name in any case, since UC stores catalog names lowercased while the fake keeps them as
// given. Create still matches a name exactly, so the fake can hold both other and OTHER,
// and a rename of other to OTHER skips only its own key to still find the second one. The
// caller must hold the lock.
func (s *FakeWorkspace) catalogExists(name, except string) bool {
	for key := range s.Catalogs {
		if key != except && strings.EqualFold(key, name) {
			return true
		}
	}
	return false
}

// moveCatalogChildren mirrors UC, where the schemas, tables, volumes, functions, connections, registered models and secrets of a renamed catalog move with it.
func (s *FakeWorkspace) moveCatalogChildren(oldCatalogName, newCatalogName string) {
	s.moveConnections(oldCatalogName+".", newCatalogName+".")
	s.moveGrantsUnder(oldCatalogName+".", newCatalogName+".")
	for key, schema := range s.Schemas {
		if !strings.EqualFold(schema.CatalogName, oldCatalogName) {
			continue
		}
		delete(s.Schemas, key)
		schema.CatalogName = newCatalogName
		schema.FullName = newCatalogName + "." + schema.Name
		s.Schemas[schema.FullName] = schema
	}
	for key, volume := range s.Volumes {
		if !strings.EqualFold(volume.CatalogName, oldCatalogName) {
			continue
		}
		delete(s.Volumes, key)
		oldRoot := volumeRootPath(volume)
		volume.CatalogName = newCatalogName
		volume.FullName = newCatalogName + "." + volume.SchemaName + "." + volume.Name
		s.Volumes[volumeKey(volume.FullName)] = volume
		s.moveVolumePaths(oldRoot, volumeRootPath(volume))
	}
	for key, table := range s.Tables {
		if !strings.EqualFold(table.CatalogName, oldCatalogName) {
			continue
		}
		delete(s.Tables, key)
		table.CatalogName = newCatalogName
		table.FullName = newCatalogName + "." + table.SchemaName + "." + table.Name
		s.putTable(table)
	}
	for key, function := range s.Functions {
		if !strings.EqualFold(function.CatalogName, oldCatalogName) {
			continue
		}
		delete(s.Functions, key)
		function.CatalogName = newCatalogName
		function.FullName = newCatalogName + "." + function.SchemaName + "." + function.Name
		s.Functions[strings.ToLower(function.FullName)] = function
	}
	for key, model := range s.RegisteredModels {
		if !strings.EqualFold(model.CatalogName, oldCatalogName) {
			continue
		}
		model.CatalogName = newCatalogName
		s.moveRegisteredModel(key, model)
	}
	for key, secret := range s.UCSecrets {
		if !strings.EqualFold(secret.CatalogName, oldCatalogName) {
			continue
		}
		delete(s.UCSecrets, key)
		secret.CatalogName = newCatalogName
		secret.FullName = newCatalogName + "." + secret.SchemaName + "." + secret.Name
		s.UCSecrets[secret.FullName] = secret
	}
}

// CatalogsDelete mirrors UC, where deleting a catalog with force deletes its schemas, tables, volumes, functions, connections, registered models and secrets too.
func (s *FakeWorkspace) CatalogsDelete(req Request, name string) Response {
	defer s.LockUnlock()()

	if _, ok := s.Catalogs[name]; !ok {
		return Response{StatusCode: http.StatusNotFound}
	}
	delete(s.Catalogs, name)
	delete(s.Grants, grantsKey("catalog", name))
	if req.URL.Query().Get("force") == "true" {
		for key, schema := range s.Schemas {
			if strings.EqualFold(schema.CatalogName, name) {
				delete(s.Schemas, key)
			}
		}
		for key, volume := range s.Volumes {
			if strings.EqualFold(volume.CatalogName, name) {
				s.removeVolume(key)
			}
		}
		for key, table := range s.Tables {
			if strings.EqualFold(table.CatalogName, name) {
				delete(s.Tables, key)
			}
		}
		for key, function := range s.Functions {
			if strings.EqualFold(function.CatalogName, name) {
				delete(s.Functions, key)
			}
		}
		s.deleteConnections(name + ".")
		s.deleteGrantsUnder(name + ".")
		for key, model := range s.RegisteredModels {
			if strings.EqualFold(model.CatalogName, name) {
				delete(s.RegisteredModels, key)
				delete(s.RegisteredModelVersions, key)
			}
		}
		for key, secret := range s.UCSecrets {
			if strings.EqualFold(secret.CatalogName, name) {
				delete(s.UCSecrets, key)
			}
		}
	}
	return Response{}
}
