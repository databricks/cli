package dresources

import (
	"fmt"
	"maps"
	"sync"

	"github.com/databricks/databricks-sdk-go"
)

var SupportedResources = map[string]any{
	"jobs":                        (*ResourceJob)(nil),
	"job_runs":                    (*ResourceJobRun)(nil),
	"pipelines":                   (*ResourcePipeline)(nil),
	"experiments":                 (*ResourceExperiment)(nil),
	"features":                    (*ResourceFeature)(nil),
	"materialization_sets":        (*ResourceMaterializationSet)(nil),
	"feature_specs":               (*ResourceFeatureSpec)(nil),
	"catalogs":                    (*ResourceCatalog)(nil),
	"schemas":                     (*ResourceSchema)(nil),
	"external_locations":          (*ResourceExternalLocation)(nil),
	"volumes":                     (*ResourceVolume)(nil),
	"models":                      (*ResourceMlflowModel)(nil),
	"apps":                        (*ResourceApp)(nil),
	"sql_warehouses":              (*ResourceSqlWarehouse)(nil),
	"database_instances":          (*ResourceDatabaseInstance)(nil),
	"database_catalogs":           (*ResourceDatabaseCatalog)(nil),
	"synced_database_tables":      (*ResourceSyncedDatabaseTable)(nil),
	"postgres_projects":           (*ResourcePostgresProject)(nil),
	"postgres_branches":           (*ResourcePostgresBranch)(nil),
	"postgres_endpoints":          (*ResourcePostgresEndpoint)(nil),
	"postgres_catalogs":           (*ResourcePostgresCatalog)(nil),
	"postgres_databases":          (*ResourcePostgresDatabase)(nil),
	"postgres_roles":              (*ResourcePostgresRole)(nil),
	"postgres_synced_tables":      (*ResourcePostgresSyncedTable)(nil),
	"postgres_snapshot_schedules": (*ResourcePostgresSnapshotSchedule)(nil),
	"postgres_data_apis":          (*ResourcePostgresDataApi)(nil),
	"alerts":                      (*ResourceAlert)(nil),
	"clusters":                    (*ResourceCluster)(nil),
	"registered_models":           (*ResourceRegisteredModel)(nil),
	"dashboards":                  (*ResourceDashboard)(nil),
	"genie_spaces":                (*ResourceGenieSpace)(nil),
	"genie_agents":                (*ResourceGenieAgent)(nil),
	"zero_ops_agents":             (*ResourceZeroOpsAgent)(nil),
	"secret_scopes":               (*ResourceSecretScope)(nil),
	"model_serving_endpoints":     (*ResourceModelServingEndpoint)(nil),
	"model_services":              (*ResourceModelService)(nil),
	"mcp_services":                (*ResourceMcpService)(nil),
	"model_provider_services":     (*ResourceModelProviderService)(nil),
	"quality_monitors":            (*ResourceQualityMonitor)(nil),
	"data_quality_monitors":       (*ResourceDataQualityMonitor)(nil),
	"vector_search_endpoints":     (*ResourceVectorSearchEndpoint)(nil),
	"vector_search_indexes":       (*ResourceVectorSearchIndex)(nil),
	"instance_pools":              (*ResourceInstancePool)(nil),
	"secrets":                     (*ResourceSecret)(nil),
	"cluster_policies":            (*ResourceClusterPolicy)(nil),
	"service_principals":          (*ResourceServicePrincipal)(nil),

	// Permissions
	"jobs.permissions":                    (*ResourcePermissions)(nil),
	"pipelines.permissions":               (*ResourcePermissions)(nil),
	"apps.permissions":                    (*ResourcePermissions)(nil),
	"alerts.permissions":                  (*ResourcePermissions)(nil),
	"clusters.permissions":                (*ResourcePermissions)(nil),
	"cluster_policies.permissions":        (*ResourcePermissions)(nil),
	"database_instances.permissions":      (*ResourcePermissions)(nil),
	"postgres_projects.permissions":       (*ResourcePermissions)(nil),
	"experiments.permissions":             (*ResourcePermissions)(nil),
	"models.permissions":                  (*ResourcePermissions)(nil),
	"sql_warehouses.permissions":          (*ResourcePermissions)(nil),
	"secret_scopes.permissions":           (*ResourceSecretScopeAcls)(nil),
	"service_principals.permissions":      (*ResourceServicePrincipalPermissions)(nil),
	"model_serving_endpoints.permissions": (*ResourcePermissions)(nil),
	"dashboards.permissions":              (*ResourcePermissions)(nil),
	"genie_spaces.permissions":            (*ResourcePermissions)(nil),
	"genie_agents.permissions":            (*ResourcePermissions)(nil),
	"zero_ops_agents.permissions":         (*ResourcePermissions)(nil),
	"vector_search_endpoints.permissions": (*ResourcePermissions)(nil),
	"instance_pools.permissions":          (*ResourcePermissions)(nil),

	// Grants
	"catalogs.grants":                (*ResourceGrants)(nil),
	"schemas.grants":                 (*ResourceGrants)(nil),
	"external_locations.grants":      (*ResourceGrants)(nil),
	"volumes.grants":                 (*ResourceGrants)(nil),
	"registered_models.grants":       (*ResourceGrants)(nil),
	"feature_specs.grants":           (*ResourceGrants)(nil),
	"vector_search_indexes.grants":   (*ResourceGrants)(nil),
	"secrets.grants":                 (*ResourceGrants)(nil),
	"model_services.grants":          (*ResourceGrants)(nil),
	"mcp_services.grants":            (*ResourceGrants)(nil),
	"model_provider_services.grants": (*ResourceGrants)(nil),

	// Internal resources
	"internal_immutable_snapshots": (*ResourceSnapshot)(nil),
}

// InitAll returns an adapter for each supported resource type, backed by client. With a nil client
// it returns a copy of a map built once per process, since a command asks for the offline adapters
// several times: the map belongs to the caller, but the adapters are shared and must not be
// modified (use WithResourceConfig for a changed copy).
func InitAll(client *databricks.WorkspaceClient) (map[string]*Adapter, error) {
	if client == nil {
		adapters, err := offlineAdapters()
		if err != nil {
			return nil, err
		}
		return maps.Clone(adapters), nil
	}
	return initAll(client)
}

var offlineAdapters = sync.OnceValues(func() (map[string]*Adapter, error) {
	return initAll(nil)
})

func initAll(client *databricks.WorkspaceClient) (map[string]*Adapter, error) {
	result := make(map[string]*Adapter)
	for resourceType, resource := range SupportedResources {
		adapter, err := NewAdapter(resource, resourceType, client)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", resourceType, err)
		}
		result[resourceType] = adapter
	}
	return result, nil
}
