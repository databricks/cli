package config

import (
	"context"
	"fmt"
	"net/url"
	"strings"

	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/databricks-sdk-go"
)

// Resources defines Databricks resources associated with the bundle.
type Resources struct {
	Jobs      map[string]*resources.Job      `json:"jobs,omitempty"`
	JobRuns   map[string]*resources.JobRun   `json:"job_runs,omitempty"`
	Pipelines map[string]*resources.Pipeline `json:"pipelines,omitempty"`

	Features                  map[string]*resources.Feature                  `json:"features,omitempty"`
	MaterializationSets       map[string]*resources.MaterializationSet       `json:"materialization_sets,omitempty"`
	FeatureSpecs              map[string]*resources.FeatureSpec              `json:"feature_specs,omitempty"`
	Models                    map[string]*resources.MlflowModel              `json:"models,omitempty"`
	Experiments               map[string]*resources.MlflowExperiment         `json:"experiments,omitempty"`
	ModelServingEndpoints     map[string]*resources.ModelServingEndpoint     `json:"model_serving_endpoints,omitempty"`
	ModelServices             map[string]*resources.ModelService             `json:"model_services,omitempty"`
	McpServices               map[string]*resources.McpService               `json:"mcp_services,omitempty"`
	ModelProviderServices     map[string]*resources.ModelProviderService     `json:"model_provider_services,omitempty"`
	RegisteredModels          map[string]*resources.RegisteredModel          `json:"registered_models,omitempty"`
	QualityMonitors           map[string]*resources.QualityMonitor           `json:"quality_monitors,omitempty"`
	DataQualityMonitors       map[string]*resources.DataQualityMonitor       `json:"data_quality_monitors,omitempty"`
	Catalogs                  map[string]*resources.Catalog                  `json:"catalogs,omitempty"`
	Schemas                   map[string]*resources.Schema                   `json:"schemas,omitempty"`
	Volumes                   map[string]*resources.Volume                   `json:"volumes,omitempty"`
	ExternalLocations         map[string]*resources.ExternalLocation         `json:"external_locations,omitempty"`
	Clusters                  map[string]*resources.Cluster                  `json:"clusters,omitempty"`
	Dashboards                map[string]*resources.Dashboard                `json:"dashboards,omitempty"`
	GenieSpaces               map[string]*resources.GenieSpace               `json:"genie_spaces,omitempty"`
	GenieAgents               map[string]*resources.GenieAgent               `json:"genie_agents,omitempty"`
	ZeroOpsAgents             map[string]*resources.ZeroOpsAgent             `json:"zero_ops_agents,omitempty"`
	Apps                      map[string]*resources.App                      `json:"apps,omitempty"`
	SecretScopes              map[string]*resources.SecretScope              `json:"secret_scopes,omitempty"`
	Alerts                    map[string]*resources.Alert                    `json:"alerts,omitempty"`
	SqlWarehouses             map[string]*resources.SqlWarehouse             `json:"sql_warehouses,omitempty"`
	DatabaseInstances         map[string]*resources.DatabaseInstance         `json:"database_instances,omitempty"`
	DatabaseCatalogs          map[string]*resources.DatabaseCatalog          `json:"database_catalogs,omitempty"`
	SyncedDatabaseTables      map[string]*resources.SyncedDatabaseTable      `json:"synced_database_tables,omitempty"`
	PostgresProjects          map[string]*resources.PostgresProject          `json:"postgres_projects,omitempty"`
	PostgresBranches          map[string]*resources.PostgresBranch           `json:"postgres_branches,omitempty"`
	PostgresEndpoints         map[string]*resources.PostgresEndpoint         `json:"postgres_endpoints,omitempty"`
	PostgresCatalogs          map[string]*resources.PostgresCatalog          `json:"postgres_catalogs,omitempty"`
	PostgresDatabases         map[string]*resources.PostgresDatabase         `json:"postgres_databases,omitempty"`
	PostgresRoles             map[string]*resources.PostgresRole             `json:"postgres_roles,omitempty"`
	PostgresSyncedTables      map[string]*resources.PostgresSyncedTable      `json:"postgres_synced_tables,omitempty"`
	PostgresSnapshotSchedules map[string]*resources.PostgresSnapshotSchedule `json:"postgres_snapshot_schedules,omitempty"`
	PostgresDataApis          map[string]*resources.PostgresDataApi          `json:"postgres_data_apis,omitempty"`
	VectorSearchEndpoints     map[string]*resources.VectorSearchEndpoint     `json:"vector_search_endpoints,omitempty"`
	VectorSearchIndexes       map[string]*resources.VectorSearchIndex        `json:"vector_search_indexes,omitempty"`
	InstancePools             map[string]*resources.InstancePool             `json:"instance_pools,omitempty"`
	Secrets                   map[string]*resources.Secret                   `json:"secrets,omitempty"`
	ClusterPolicies           map[string]*resources.ClusterPolicy            `json:"cluster_policies,omitempty"`
	ServicePrincipals         map[string]*resources.ServicePrincipal         `json:"service_principals,omitempty"`

	// Internal resources
	Snapshots map[string]*resources.Snapshot `json:"internal_immutable_snapshots,omitempty" bundle:"internal"`
}

type ConfigResource interface {
	// Exists returns true if the resource exists in the workspace configured in
	// the input workspace client.
	Exists(ctx context.Context, w *databricks.WorkspaceClient, id string) (bool, error)

	// ResourceDescription returns a struct containing strings describing a resource
	ResourceDescription() resources.ResourceDescription

	// GetName returns the in-product name of the resource.
	GetName() string

	// GetURL returns the resource's workspace URL and whether this resource type
	// has one at all. A supported type returns ("", true) before deployment or
	// when URL resolution fails; a type that never has a URL returns ("", false).
	GetURL() (string, bool)

	// InitializeURL initializes the URL field of the resource.
	InitializeURL(baseURL url.URL)

	// GetLifecycle returns the lifecycle settings for the resource.
	GetLifecycle() resources.LifecycleConfig
}

// ResourceGroup represents a group of resources of the same type.
// It includes a description of the resource type and a map of resources.
type ResourceGroup struct {
	Description resources.ResourceDescription
	Resources   map[string]ConfigResource
}

// collectResourceMap collects resources of a specific type into a ResourceGroup.
func collectResourceMap[T ConfigResource](
	description resources.ResourceDescription,
	input map[string]T,
) ResourceGroup {
	if description.PluralName == "" {
		panic("description of a resource group cannot be empty")
	}

	r := make(map[string]ConfigResource)
	for key, resource := range input {
		r[key] = resource
	}
	return ResourceGroup{
		Description: description,
		Resources:   r,
	}
}

// AllResources returns all resources in the bundle grouped by their resource type.
func (r *Resources) AllResources() []ResourceGroup {
	descriptions := SupportedResources()
	return []ResourceGroup{
		collectResourceMap(descriptions["jobs"], r.Jobs),
		collectResourceMap(descriptions["job_runs"], r.JobRuns),
		collectResourceMap(descriptions["pipelines"], r.Pipelines),
		collectResourceMap(descriptions["models"], r.Models),
		collectResourceMap(descriptions["experiments"], r.Experiments),
		collectResourceMap(descriptions["features"], r.Features),
		collectResourceMap(descriptions["materialization_sets"], r.MaterializationSets),
		collectResourceMap(descriptions["feature_specs"], r.FeatureSpecs),
		collectResourceMap(descriptions["model_serving_endpoints"], r.ModelServingEndpoints),
		collectResourceMap(descriptions["model_services"], r.ModelServices),
		collectResourceMap(descriptions["mcp_services"], r.McpServices),
		collectResourceMap(descriptions["model_provider_services"], r.ModelProviderServices),
		collectResourceMap(descriptions["registered_models"], r.RegisteredModels),
		collectResourceMap(descriptions["quality_monitors"], r.QualityMonitors),
		collectResourceMap(descriptions["data_quality_monitors"], r.DataQualityMonitors),
		collectResourceMap(descriptions["catalogs"], r.Catalogs),
		collectResourceMap(descriptions["schemas"], r.Schemas),
		collectResourceMap(descriptions["external_locations"], r.ExternalLocations),
		collectResourceMap(descriptions["clusters"], r.Clusters),
		collectResourceMap(descriptions["dashboards"], r.Dashboards),
		collectResourceMap(descriptions["genie_spaces"], r.GenieSpaces),
		collectResourceMap(descriptions["genie_agents"], r.GenieAgents),
		collectResourceMap(descriptions["zero_ops_agents"], r.ZeroOpsAgents),
		collectResourceMap(descriptions["volumes"], r.Volumes),
		collectResourceMap(descriptions["apps"], r.Apps),
		collectResourceMap(descriptions["alerts"], r.Alerts),
		collectResourceMap(descriptions["secret_scopes"], r.SecretScopes),
		collectResourceMap(descriptions["sql_warehouses"], r.SqlWarehouses),
		collectResourceMap(descriptions["database_instances"], r.DatabaseInstances),
		collectResourceMap(descriptions["database_catalogs"], r.DatabaseCatalogs),
		collectResourceMap(descriptions["synced_database_tables"], r.SyncedDatabaseTables),
		collectResourceMap(descriptions["postgres_projects"], r.PostgresProjects),
		collectResourceMap(descriptions["postgres_branches"], r.PostgresBranches),
		collectResourceMap(descriptions["postgres_endpoints"], r.PostgresEndpoints),
		collectResourceMap(descriptions["postgres_catalogs"], r.PostgresCatalogs),
		collectResourceMap(descriptions["postgres_databases"], r.PostgresDatabases),
		collectResourceMap(descriptions["postgres_roles"], r.PostgresRoles),
		collectResourceMap(descriptions["postgres_synced_tables"], r.PostgresSyncedTables),
		collectResourceMap(descriptions["postgres_snapshot_schedules"], r.PostgresSnapshotSchedules),
		collectResourceMap(descriptions["postgres_data_apis"], r.PostgresDataApis),
		collectResourceMap(descriptions["vector_search_endpoints"], r.VectorSearchEndpoints),
		collectResourceMap(descriptions["vector_search_indexes"], r.VectorSearchIndexes),
		collectResourceMap(descriptions["instance_pools"], r.InstancePools),
		collectResourceMap(descriptions["internal_immutable_snapshots"], r.Snapshots),
		collectResourceMap(descriptions["secrets"], r.Secrets),
		collectResourceMap(descriptions["cluster_policies"], r.ClusterPolicies),
		collectResourceMap(descriptions["service_principals"], r.ServicePrincipals),
	}
}

// ResolveKey finds a resource by "key" or "type.key", e.g. "foo" or "jobs.foo", and returns it
// together with its key. A bare key must match exactly one resource across all types.
func (r *Resources) ResolveKey(ref string) (ConfigResource, string, error) {
	groups := r.AllResources()

	if typeName, key, ok := strings.Cut(ref, "."); ok {
		for _, group := range groups {
			if group.Description.PluralName != typeName {
				continue
			}
			if res, ok := group.Resources[key]; ok {
				return res, key, nil
			}
			break
		}
		return nil, "", fmt.Errorf("no such resource: %s", ref)
	}

	var found []ConfigResource
	var matches []string
	for _, group := range groups {
		if res, ok := group.Resources[ref]; ok {
			found = append(found, res)
			matches = append(matches, group.Description.PluralName+"."+ref)
		}
	}

	switch len(found) {
	case 0:
		return nil, "", fmt.Errorf("no such resource: %s", ref)
	case 1:
		return found[0], ref, nil
	default:
		return nil, "", fmt.Errorf("ambiguous resource: %s (can resolve to %s); use a qualified name to disambiguate", ref, strings.Join(matches, ", "))
	}
}

// ResolveDependsOn returns the key of the node that a lifecycle.depends_on entry refers to:
// "resources.jobs.foo" for "foo" or "jobs.foo", and "resources.schemas.foo.grants" for the
// grants or permissions of a qualified key, as "schemas.foo.grants".
func (r *Resources) ResolveDependsOn(ref string) (string, error) {
	resourceRef, sub := ref, ""
	if parts := strings.Split(ref, "."); len(parts) == 3 {
		if _, ok := ResourcesTypes()[parts[0]+"."+parts[2]]; !ok {
			return "", fmt.Errorf("no such resource: %s", ref)
		}
		resourceRef, sub = parts[0]+"."+parts[1], "."+parts[2]
	}

	res, key, err := r.ResolveKey(resourceRef)
	if err != nil {
		return "", err
	}
	return "resources." + res.ResourceDescription().PluralName + "." + key + sub, nil
}

func (r *Resources) HasInternalResources() bool {
	return len(r.Snapshots) > 0
}

// SupportedResources returns a map which keys correspond to the resource key in the bundle configuration.
func SupportedResources() map[string]resources.ResourceDescription {
	return map[string]resources.ResourceDescription{
		"jobs":                         (&resources.Job{}).ResourceDescription(),
		"job_runs":                     (&resources.JobRun{}).ResourceDescription(),
		"pipelines":                    (&resources.Pipeline{}).ResourceDescription(),
		"models":                       (&resources.MlflowModel{}).ResourceDescription(),
		"experiments":                  (&resources.MlflowExperiment{}).ResourceDescription(),
		"features":                     (&resources.Feature{}).ResourceDescription(),
		"materialization_sets":         (&resources.MaterializationSet{}).ResourceDescription(),
		"feature_specs":                (&resources.FeatureSpec{}).ResourceDescription(),
		"instance_pools":               (&resources.InstancePool{}).ResourceDescription(),
		"model_serving_endpoints":      (&resources.ModelServingEndpoint{}).ResourceDescription(),
		"model_services":               (&resources.ModelService{}).ResourceDescription(),
		"mcp_services":                 (&resources.McpService{}).ResourceDescription(),
		"model_provider_services":      (&resources.ModelProviderService{}).ResourceDescription(),
		"registered_models":            (&resources.RegisteredModel{}).ResourceDescription(),
		"quality_monitors":             (&resources.QualityMonitor{}).ResourceDescription(),
		"data_quality_monitors":        (&resources.DataQualityMonitor{}).ResourceDescription(),
		"catalogs":                     (&resources.Catalog{}).ResourceDescription(),
		"schemas":                      (&resources.Schema{}).ResourceDescription(),
		"external_locations":           (&resources.ExternalLocation{}).ResourceDescription(),
		"clusters":                     (&resources.Cluster{}).ResourceDescription(),
		"dashboards":                   (&resources.Dashboard{}).ResourceDescription(),
		"genie_spaces":                 (&resources.GenieSpace{}).ResourceDescription(),
		"genie_agents":                 (&resources.GenieAgent{}).ResourceDescription(),
		"zero_ops_agents":              (&resources.ZeroOpsAgent{}).ResourceDescription(),
		"volumes":                      (&resources.Volume{}).ResourceDescription(),
		"apps":                         (&resources.App{}).ResourceDescription(),
		"secret_scopes":                (&resources.SecretScope{}).ResourceDescription(),
		"alerts":                       (&resources.Alert{}).ResourceDescription(),
		"sql_warehouses":               (&resources.SqlWarehouse{}).ResourceDescription(),
		"database_instances":           (&resources.DatabaseInstance{}).ResourceDescription(),
		"database_catalogs":            (&resources.DatabaseCatalog{}).ResourceDescription(),
		"synced_database_tables":       (&resources.SyncedDatabaseTable{}).ResourceDescription(),
		"postgres_projects":            (&resources.PostgresProject{}).ResourceDescription(),
		"postgres_branches":            (&resources.PostgresBranch{}).ResourceDescription(),
		"postgres_endpoints":           (&resources.PostgresEndpoint{}).ResourceDescription(),
		"postgres_catalogs":            (&resources.PostgresCatalog{}).ResourceDescription(),
		"postgres_databases":           (&resources.PostgresDatabase{}).ResourceDescription(),
		"postgres_roles":               (&resources.PostgresRole{}).ResourceDescription(),
		"postgres_synced_tables":       (&resources.PostgresSyncedTable{}).ResourceDescription(),
		"postgres_snapshot_schedules":  (&resources.PostgresSnapshotSchedule{}).ResourceDescription(),
		"postgres_data_apis":           (&resources.PostgresDataApi{}).ResourceDescription(),
		"vector_search_endpoints":      (&resources.VectorSearchEndpoint{}).ResourceDescription(),
		"vector_search_indexes":        (&resources.VectorSearchIndex{}).ResourceDescription(),
		"internal_immutable_snapshots": (&resources.Snapshot{}).ResourceDescription(),
		"secrets":                      (&resources.Secret{}).ResourceDescription(),
		"cluster_policies":             (&resources.ClusterPolicy{}).ResourceDescription(),
		"service_principals":           (&resources.ServicePrincipal{}).ResourceDescription(),
	}
}
