package testserver

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"

	"github.com/databricks/databricks-sdk-go/service/catalog"
	"github.com/databricks/databricks-sdk-go/service/ml"
)

const testMetastoreName = "deco-uc-prod-isolated-aws-us-east-1"

// schemaNameManagedDefaults is the schema name the backend-default drift test uses
// to opt into UC's managed-property simulation. Scoping the injection to this name
// keeps unrelated schema tests free of the property, which terraform would otherwise
// report as drift on redeploy.
const schemaNameManagedDefaults = "schema_managed_defaults"

// schemaKey is the key a schema is stored under: the schema part of its full name lowercased, as
// SchemasCreate stores it; the catalog part keeps its case, as the store does. UC resolves a name
// case-insensitively (volumeKey was checked on AWS; this follows it, unchecked for schemas).
func schemaKey(fullName string) string {
	catalogName, name, _ := strings.Cut(fullName, ".")
	return catalogName + "." + strings.ToLower(name)
}

func (s *FakeWorkspace) SchemasCreate(req Request) Response {
	defer s.LockUnlock()()

	var schema catalog.SchemaInfo

	if err := json.Unmarshal(req.Body, &schema); err != nil {
		return Response{
			Body:       fmt.Sprintf("internal error: %s", err),
			StatusCode: http.StatusInternalServerError,
		}
	}

	if errResponse := validateCustomMaxRetentionHours(schema.CustomMaxRetentionHours); errResponse != nil {
		return *errResponse
	}

	// UC normalizes schema names to lowercase.
	schema.Name = strings.ToLower(schema.Name)
	// Strip trailing slash to mimic UC API normalization behavior (see volumes.go).
	schema.StorageRoot = strings.TrimRight(schema.StorageRoot, "/")
	schema.FullName = schema.CatalogName + "." + schema.Name

	if _, exists := s.Schemas[schema.FullName]; exists {
		return apiError(http.StatusBadRequest, "SCHEMA_ALREADY_EXISTS",
			fmt.Sprintf("Schema '%s' already exists", schema.Name))
	}
	schema.ForceSendFields = []string{"BrowseOnly"}
	schema.CatalogType = "MANAGED_CATALOG"
	schema.CreatedAt = s.nowMilli()
	schema.UpdatedAt = schema.CreatedAt
	schema.CreatedBy = s.CurrentUser().UserName
	schema.UpdatedBy = s.CurrentUser().UserName
	schema.EnablePredictiveOptimization = catalog.EnablePredictiveOptimizationInherit
	schema.EffectivePredictiveOptimizationFlag = schemaPredictiveOptimization(schema, s.Catalogs[schema.CatalogName])
	schema.MetastoreId = TestMetastore.MetastoreId
	schema.Owner = s.CurrentUser().UserName
	schema.SchemaId = s.nextUUID()
	if schema.Properties == nil && schema.Name == schemaNameManagedDefaults {
		// Mirror UC behavior: managed system defaults are populated when the user
		// doesn't specify any properties. Required to cover backend-default drift.
		schema.Properties = map[string]string{
			"unity.catalog.managed.delta.defaults.delta.enableRowTracking":                   "true",
			"unity.catalog.managed.iceberg.defaults.delta.feature.catalogManaged":            "true",
			"unity.catalog.managed.delta.defaults.defaultClusterByAuto":                      "true",
			"unity.catalog.managed.delta.defaults.delta.checkpointPolicy":                    "v2",
			"unity.catalog.managed.delta.defaults.delta.parquet.format.version":              "2.12.0",
			"unity.catalog.managed.delta.defaults.delta.parquet.format.version.afe.internal": "2.12.0",
			"unity.catalog.managed.delta.defaults.delta.feature.catalogManaged":              "supported",
		}
	}
	s.Schemas[schema.FullName] = schema

	return Response{
		Body: schema,
	}
}

// setsPredictiveOptimization reports whether a securable's own setting overrides the one
// it would inherit. Its flag then has no inherited_from fields, which the field docs in
// .codegen/cli.json leave blank when there was no inheritance; this wasn't checked
// against a workspace.
func setsPredictiveOptimization(setting catalog.EnablePredictiveOptimization) bool {
	return setting == catalog.EnablePredictiveOptimizationEnable || setting == catalog.EnablePredictiveOptimizationDisable
}

// metastorePredictiveOptimization is the flag of a securable that inherits predictive
// optimization from the metastore.
func metastorePredictiveOptimization() *catalog.EffectivePredictiveOptimizationFlag {
	return &catalog.EffectivePredictiveOptimizationFlag{
		InheritedFromName: testMetastoreName,
		InheritedFromType: catalog.EffectivePredictiveOptimizationFlagInheritedFromType("METASTORE"),
		// Mirror the real test metastore, which inherits ENABLE, so a single
		// golden stays valid for both local and cloud runs.
		Value: catalog.EnablePredictiveOptimizationEnable,
	}
}

// schemaPredictiveOptimization is the flag of schema, whose catalog is parent: its own
// setting when it sets one, which UC reports without inherited_from fields, then the
// catalog's setting, and the metastore's otherwise.
func schemaPredictiveOptimization(schema catalog.SchemaInfo, parent catalog.CatalogInfo) *catalog.EffectivePredictiveOptimizationFlag {
	if setsPredictiveOptimization(schema.EnablePredictiveOptimization) {
		return &catalog.EffectivePredictiveOptimizationFlag{Value: schema.EnablePredictiveOptimization}
	}
	if setsPredictiveOptimization(parent.EnablePredictiveOptimization) {
		return &catalog.EffectivePredictiveOptimizationFlag{
			InheritedFromName: parent.Name,
			InheritedFromType: catalog.EffectivePredictiveOptimizationFlagInheritedFromTypeCatalog,
			Value:             parent.EnablePredictiveOptimization,
		}
	}
	return metastorePredictiveOptimization()
}

func (s *FakeWorkspace) SchemasList(req Request) Response {
	defer s.LockUnlock()()

	catalogName := req.URL.Query().Get("catalog_name")
	page, nextPageToken, invalid := pageUC(req, s.Schemas, func(schema catalog.SchemaInfo) bool {
		return strings.EqualFold(schema.CatalogName, catalogName)
	})
	if invalid != nil {
		return *invalid
	}
	return Response{Body: catalog.ListSchemasResponse{Schemas: page, NextPageToken: nextPageToken}}
}

func (s *FakeWorkspace) SchemasUpdate(req Request, name string) Response {
	defer s.LockUnlock()()

	existing, ok := s.Schemas[name]
	if !ok {
		return Response{
			StatusCode: 404,
		}
	}

	fields, errResponse := parseUCUpdate(req.Body, "UpdateSchema")
	if errResponse != nil {
		return *errResponse
	}

	var schemaUpdate catalog.UpdateSchema

	if err := json.Unmarshal(req.Body, &schemaUpdate); err != nil {
		return Response{
			Body:       fmt.Sprintf("internal error: %s", err),
			StatusCode: http.StatusInternalServerError,
		}
	}

	if errResponse := validateCustomMaxRetentionHours(schemaUpdate.CustomMaxRetentionHours); errResponse != nil {
		return *errResponse
	}

	applyUpdatedFields(&existing, schemaUpdate, fields)

	if schemaUpdate.NewName != "" {
		delete(s.Schemas, name)
		oldName := existing.Name
		// UC normalizes schema names to lowercase.
		existing.Name = strings.ToLower(schemaUpdate.NewName)
		existing.FullName = existing.CatalogName + "." + existing.Name
		s.moveGrants("schema", existing.CatalogName+"."+oldName, existing.FullName)
		s.changeMetadata("schema", name, existing.FullName, true)
		s.moveSchemaChildren(existing.CatalogName, oldName, existing.Name)
	}

	existing.UpdatedAt = s.nowMilli()
	existing.UpdatedBy = s.CurrentUser().UserName
	existing.EffectivePredictiveOptimizationFlag = schemaPredictiveOptimization(existing, s.Catalogs[existing.CatalogName])

	s.Schemas[existing.FullName] = existing

	return Response{
		Body: existing,
	}
}

// moveSchemaChildren mirrors UC, where the tables, volumes, functions, connections, registered models, secrets, features, feature specs and MCP services of a renamed schema move with it.
func (s *FakeWorkspace) moveSchemaChildren(catalogName, oldSchemaName, newSchemaName string) {
	oldPrefix, newPrefix := catalogName+"."+oldSchemaName+".", catalogName+"."+newSchemaName+"."
	s.moveConnections(oldPrefix, newPrefix)
	s.moveGrantsUnder(oldPrefix, newPrefix)
	for key, feature := range s.Features {
		if hasFoldPrefix(key, oldPrefix) {
			delete(s.Features, key)
			feature.SchemaName = newSchemaName
			feature.FullName = strings.ToLower(newPrefix + key[len(oldPrefix):])
			s.Features[feature.FullName] = feature
		}
	}
	for key, spec := range s.FeatureSpecs {
		if hasFoldPrefix(key, oldPrefix) {
			delete(s.FeatureSpecs, key)
			spec.Name = strings.ToLower(newPrefix + key[len(oldPrefix):])
			s.FeatureSpecs[spec.Name] = spec
		}
	}
	for key, service := range s.McpServices {
		if hasFoldPrefix(key, oldPrefix) {
			delete(s.McpServices, key)
			newKey := newPrefix + key[len(oldPrefix):]
			service.Name = "mcp-services/" + newKey
			s.McpServices[newKey] = service
		}
	}
	for key, volume := range s.Volumes {
		if !inUCSchema(volume.CatalogName, volume.SchemaName, catalogName, oldSchemaName) {
			continue
		}
		delete(s.Volumes, key)
		oldRoot := volumeRootPath(volume)
		volume.SchemaName = newSchemaName
		volume.FullName = catalogName + "." + newSchemaName + "." + volume.Name
		s.Volumes[volumeKey(volume.FullName)] = volume
		s.moveVolumePaths(oldRoot, volumeRootPath(volume))
	}
	for key, table := range s.Tables {
		if !inUCSchema(table.CatalogName, table.SchemaName, catalogName, oldSchemaName) {
			continue
		}
		delete(s.Tables, key)
		table.SchemaName = newSchemaName
		table.FullName = catalogName + "." + newSchemaName + "." + table.Name
		s.putTable(table)
	}
	for key, function := range s.Functions {
		if !inUCSchema(function.CatalogName, function.SchemaName, catalogName, oldSchemaName) {
			continue
		}
		delete(s.Functions, key)
		function.SchemaName = newSchemaName
		function.FullName = catalogName + "." + newSchemaName + "." + function.Name
		s.Functions[strings.ToLower(function.FullName)] = function
	}
	for key, model := range s.RegisteredModels {
		if !inUCSchema(model.CatalogName, model.SchemaName, catalogName, oldSchemaName) {
			continue
		}
		model.SchemaName = newSchemaName
		s.moveRegisteredModel(key, model)
	}
	for key, secret := range s.UCSecrets {
		if !inUCSchema(secret.CatalogName, secret.SchemaName, catalogName, oldSchemaName) {
			continue
		}
		delete(s.UCSecrets, key)
		secret.SchemaName = newSchemaName
		secret.FullName = catalogName + "." + newSchemaName + "." + secret.Name
		s.UCSecrets[secret.FullName] = secret
	}
}

// SchemasDelete mirrors UC, where deleting a schema with force deletes the tables, volumes, functions (feature specs among them), connections, registered models, secrets, features, model, MCP and model provider services and vector search indexes in it too.
func (s *FakeWorkspace) SchemasDelete(req Request, fullName string) Response {
	defer s.LockUnlock()()

	schema, ok := s.Schemas[fullName]
	if !ok {
		return Response{StatusCode: http.StatusNotFound}
	}
	delete(s.Schemas, fullName)
	delete(s.Grants, grantsKey("schema", fullName))
	force := req.URL.Query().Get("force") == "true"
	s.changeMetadata("schema", fullName, "", force)
	if force {
		for key, volume := range s.Volumes {
			if inUCSchema(volume.CatalogName, volume.SchemaName, schema.CatalogName, schema.Name) {
				s.removeVolume(key)
			}
		}
		for key, table := range s.Tables {
			if inUCSchema(table.CatalogName, table.SchemaName, schema.CatalogName, schema.Name) {
				delete(s.Tables, key)
			}
		}
		for key, function := range s.Functions {
			if inUCSchema(function.CatalogName, function.SchemaName, schema.CatalogName, schema.Name) {
				delete(s.Functions, key)
			}
		}
		s.deleteConnections(fullName + ".")
		s.deleteGrantsUnder(fullName + ".")
		for key, model := range s.RegisteredModels {
			if inUCSchema(model.CatalogName, model.SchemaName, schema.CatalogName, schema.Name) {
				delete(s.RegisteredModels, key)
				delete(s.RegisteredModelVersions, key)
			}
		}
		for key, secret := range s.UCSecrets {
			if inUCSchema(secret.CatalogName, secret.SchemaName, schema.CatalogName, schema.Name) {
				delete(s.UCSecrets, key)
			}
		}
		for key := range s.Features {
			if hasFoldPrefix(key, fullName+".") {
				delete(s.Features, key)
			}
		}
		s.deleteUCServicesUnder(fullName + ".")
	}
	return Response{}
}

// deleteUCServicesUnder deletes the feature specs, model, MCP and model provider services and
// vector search indexes whose full name starts with prefix, for a force delete of their schema or
// catalog, and the services' grants. deleteGrantsUnder drops the others' grants: a feature spec is
// a function and an index a table. Of the services, only MCP services are in childSecurableTypes,
// because only they move with a rename of their schema here. The caller must hold the lock.
func (s *FakeWorkspace) deleteUCServicesUnder(prefix string) {
	under := func(name string) bool { return strings.HasPrefix(strings.ToLower(name), strings.ToLower(prefix)) }
	for key := range s.Grants {
		securableType, name, _ := strings.Cut(key, ":")
		if slices.Contains([]string{"MODEL_SERVICE", "MCP_SERVICE", "MODEL_PROVIDER_SERVICE"}, securableType) && under(name) {
			delete(s.Grants, key)
		}
	}
	maps.DeleteFunc(s.FeatureSpecs, func(name string, _ ml.FeatureSpec) bool { return under(name) })
	maps.DeleteFunc(s.ModelServices, func(name string, _ catalog.ModelService) bool { return under(name) })
	maps.DeleteFunc(s.McpServices, func(name string, _ catalog.McpService) bool { return under(name) })
	maps.DeleteFunc(s.ModelProviderServices, func(name string, _ catalog.ModelProviderService) bool { return under(name) })
	maps.DeleteFunc(s.VectorSearchIndexes, func(name string, _ fakeVectorSearchIndex) bool { return under(name) })
}

// hasFoldPrefix reports whether name starts with prefix, ignoring case, as UC full names do.
func hasFoldPrefix(name, prefix string) bool {
	return len(name) >= len(prefix) && strings.EqualFold(name[:len(prefix)], prefix)
}
