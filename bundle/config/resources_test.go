package config

import (
	"encoding/json"
	"net/url"
	"reflect"
	"strings"
	"testing"

	"github.com/databricks/databricks-sdk-go/service/database"

	"github.com/databricks/databricks-sdk-go/service/sql"
	"github.com/databricks/databricks-sdk-go/service/workspace"

	"github.com/databricks/databricks-sdk-go/service/serving"

	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/cli/libs/structs/structtag"
	"github.com/databricks/cli/libs/structs/structwalk"
	"github.com/databricks/cli/libs/workspaceurls"
	"github.com/databricks/databricks-sdk-go/experimental/mocks"
	"github.com/databricks/databricks-sdk-go/service/apps"
	"github.com/databricks/databricks-sdk-go/service/catalog"
	"github.com/databricks/databricks-sdk-go/service/dataquality"
	"github.com/databricks/databricks-sdk-go/service/jobs"
	"github.com/databricks/databricks-sdk-go/service/ml"
	"github.com/databricks/databricks-sdk-go/service/pipelines"
	"github.com/databricks/databricks-sdk-go/service/postgres"
	"github.com/databricks/databricks-sdk-go/service/vectorsearch"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/stretchr/testify/assert"
)

// This test ensures that all resources have a custom marshaler and unmarshaler.
// This is required because DABs resources map to Databricks APIs, and they do so
// by embedding the corresponding Go SDK structs.
//
// Go SDK structs often implement custom marshaling and unmarshaling methods (based on the API specifics).
// If the Go SDK struct implements custom marshaling and unmarshaling and we do not
// for the resources at the top level, marshaling and unmarshaling operations will panic.
// Thus we will be overly cautious and ensure that all resources need a custom marshaler and unmarshaler.
//
// Why do we not assert this using an interface to assert MarshalJSON and UnmarshalJSON
// are implemented at the top level?
// If a method is implemented for an embedded struct, the top level struct will
// also have that method and satisfy the interface. This is why we cannot assert
// that the methods are implemented at the top level using an interface.
//
// Why don't we use reflection to assert that the methods are implemented at the
// top level?
// Same problem as above, the golang reflection package does not seem to provide
// a way to directly assert that MarshalJSON and UnmarshalJSON are implemented
// at the top level.
func TestCustomMarshalerIsImplemented(t *testing.T) {
	rt := reflect.TypeFor[Resources]()

	for field := range rt.Fields() {
		// Fields in Resources are expected be of the form map[string]*resourceStruct
		assert.Equal(t, reflect.Map, field.Type.Kind(), "Resource %s is not a map", field.Name)
		kt := field.Type.Key()
		assert.Equal(t, reflect.String, kt.Kind(), "Resource %s is not a map with string keys", field.Name)
		vt := field.Type.Elem()
		assert.Equal(t, reflect.Pointer, vt.Kind(), "Resource %s is not a map with pointer values", field.Name)

		// Marshaling a resourceStruct will panic if resourceStruct does not have a custom marshaler
		// This is because resourceStruct embeds a Go SDK struct that implements
		// a custom marshaler.
		// Eg: resource.Job implements MarshalJSON
		v := reflect.Zero(vt.Elem()).Interface()
		assert.NotPanics(t, func() {
			_, err := json.Marshal(v)
			assert.NoError(t, err)
		}, "Resource %s does not have a custom marshaler", field.Name)

		// Unmarshaling a *resourceStruct will panic if the resource does not have a custom unmarshaler
		// This is because resourceStruct embeds a Go SDK struct that implements
		// a custom unmarshaler.
		// Eg: *resource.Job implements UnmarshalJSON
		v = reflect.New(vt.Elem()).Interface()
		assert.NotPanics(t, func() {
			err := json.Unmarshal([]byte("{}"), v)
			assert.NoError(t, err)
		}, "Resource %s does not have a custom unmarshaler", field.Name)
	}
}

func TestResourcesAllResourcesCompleteness(t *testing.T) {
	r := Resources{}
	rt := reflect.TypeFor[Resources]()

	// Collect set of includes resource types
	var types []string
	for _, group := range r.AllResources() {
		types = append(types, group.Description.PluralName)
	}

	for field := range rt.Fields() {
		jsonTag := field.Tag.Get("json")

		if idx := strings.Index(jsonTag, ","); idx != -1 {
			jsonTag = jsonTag[:idx]
		}

		assert.Contains(t, types, jsonTag, "Field %s is missing in AllResources", field.Name)
	}
}

func TestSupportedResources(t *testing.T) {
	// Please add your resource to the SupportedResources() function in resources.go if you add a new resource.
	actual := SupportedResources()

	typ := reflect.TypeFor[Resources]()
	for field := range typ.Fields() {
		jsonTags := strings.Split(field.Tag.Get("json"), ",")
		pluralName := jsonTags[0]
		assert.Equal(t, actual[pluralName].PluralName, pluralName)
	}
}

// All bundle resources must have a workspace URL, except those listed in noURL.
// When a pattern key or a bundle plural name drifts, ResourceURL returns "" and
// this test fails loudly instead of silently producing empty URLs in bundle summary.
// When adding a new resource, add a URL pattern in libs/workspaceurls or add the
// plural name to noURL with a comment explaining why no URL exists.
func TestBundleResourcePluralNamesResolveInWorkspaceURLs(t *testing.T) {
	// Resources that intentionally have no workspace URL.
	noURL := map[string]bool{
		// A monitor is addressed by the UUID of the object it monitors, which has
		// no Catalog Explorer URL.
		"data_quality_monitors": true,
		"external_locations":    true,
		// A materialization set has no standalone workspace page; its members
		// surface under their own features.
		"materialization_sets": true,
		// A job run does have a workspace URL, but it's addressed by two IDs
		// (job + run) so it can't be expressed as a single-ID pattern here; it's
		// built in JobRun.InitializeURL via workspaceurls.JobRunURL instead.
		"job_runs":                     true,
		"postgres_branches":            true,
		"postgres_data_apis":           true,
		"postgres_databases":           true,
		"postgres_endpoints":           true,
		"postgres_projects":            true,
		"postgres_roles":               true,
		"postgres_snapshot_schedules":  true,
		"secret_scopes":                true,
		"internal_immutable_snapshots": true,
		"internal_files":               true,
	}

	supported := SupportedResources()

	// Catch stale noURL entries when a resource is removed from SupportedResources.
	for name := range noURL {
		_, ok := supported[name]
		require.Truef(t, ok, "%q is in the noURL list but is not a supported bundle resource; remove it from noURL", name)
	}

	base := url.URL{Scheme: "https", Host: "example.com"}
	for name := range supported {
		got := workspaceurls.ResourceURL(base, name, "test-id")
		if noURL[name] {
			assert.Emptyf(t, got, "workspaceurls.ResourceURL(%q) returned non-empty; remove %q from noURL or remove its URL pattern", name, name)
		} else {
			assert.NotEmptyf(t, got, "workspaceurls.ResourceURL(%q) returned empty; add a URL pattern in libs/workspaceurls or add %q to noURL", name, name)
		}
	}
}

func TestResourcesBindSupport(t *testing.T) {
	supportedResources := &Resources{
		Jobs: map[string]*resources.Job{
			"my_job": {
				JobSettings: jobs.JobSettings{},
			},
		},
		JobRuns: map[string]*resources.JobRun{
			"my_job_run": {
				RunNow: jobs.RunNow{},
			},
		},
		Pipelines: map[string]*resources.Pipeline{
			"my_pipeline": {
				CreatePipeline: pipelines.CreatePipeline{},
			},
		},
		Experiments: map[string]*resources.MlflowExperiment{
			"my_experiment": {
				CreateExperiment: ml.CreateExperiment{},
			},
		},
		RegisteredModels: map[string]*resources.RegisteredModel{
			"my_registered_model": {
				CreateRegisteredModelRequest: catalog.CreateRegisteredModelRequest{},
			},
		},
		Catalogs: map[string]*resources.Catalog{
			"my_catalog": {
				CreateCatalog: catalog.CreateCatalog{},
			},
		},
		ExternalLocations: map[string]*resources.ExternalLocation{
			"my_external_location": {
				CreateExternalLocation: catalog.CreateExternalLocation{},
			},
		},
		Schemas: map[string]*resources.Schema{
			"my_schema": {
				CreateSchema: catalog.CreateSchema{},
			},
		},
		Clusters: map[string]*resources.Cluster{
			"my_cluster": {},
		},
		InstancePools: map[string]*resources.InstancePool{
			"my_instance_pool": {},
		},
		ClusterPolicies: map[string]*resources.ClusterPolicy{
			"my_cluster_policy": {},
		},
		Dashboards: map[string]*resources.Dashboard{
			"my_dashboard": {},
		},
		GenieSpaces: map[string]*resources.GenieSpace{
			"my_genie_space": {},
		},
		GenieAgents: map[string]*resources.GenieAgent{
			"my_genie_agent": {},
		},
		Volumes: map[string]*resources.Volume{
			"my_volume": {
				CreateVolumeRequestContent: catalog.CreateVolumeRequestContent{},
			},
		},
		Apps: map[string]*resources.App{
			"my_app": {
				App: apps.App{},
			},
		},
		Alerts: map[string]*resources.Alert{
			"my_alert": {
				AlertV2: sql.AlertV2{},
			},
		},
		QualityMonitors: map[string]*resources.QualityMonitor{
			"my_quality_monitor": {
				CreateMonitor: catalog.CreateMonitor{},
			},
		},
		DataQualityMonitors: map[string]*resources.DataQualityMonitor{
			"my_data_quality_monitor": {
				Monitor: dataquality.Monitor{},
			},
		},
		ModelServingEndpoints: map[string]*resources.ModelServingEndpoint{
			"my_model_serving_endpoint": {
				CreateServingEndpoint: serving.CreateServingEndpoint{},
			},
		},
		ModelServices: map[string]*resources.ModelService{
			"my_model_service": {
				ModelServiceConfig: resources.ModelServiceConfig{},
			},
		},
		McpServices: map[string]*resources.McpService{
			"my_mcp_service": {
				McpServiceConfig: resources.McpServiceConfig{},
			},
		},
		ModelProviderServices: map[string]*resources.ModelProviderService{
			"my_model_provider_service": {
				ModelProviderServiceConfig: resources.ModelProviderServiceConfig{},
			},
		},
		SecretScopes: map[string]*resources.SecretScope{
			"my_secret_scope": {
				Name: "0",
			},
		},
		Secrets: map[string]*resources.Secret{
			"my_secret": {
				Secret: catalog.Secret{
					CatalogName: "main",
					SchemaName:  "default",
					Name:        "my_secret",
				},
			},
		},
		SqlWarehouses: map[string]*resources.SqlWarehouse{
			"my_sql_warehouse": {
				CreateWarehouseRequest: sql.CreateWarehouseRequest{},
			},
		},
		DatabaseInstances: map[string]*resources.DatabaseInstance{
			"my_database_instance": {
				DatabaseInstance: database.DatabaseInstance{},
			},
		},
		DatabaseCatalogs: map[string]*resources.DatabaseCatalog{
			"my_database_catalog": {
				DatabaseCatalog: database.DatabaseCatalog{},
			},
		},
		SyncedDatabaseTables: map[string]*resources.SyncedDatabaseTable{
			"my_synced_database_table": {
				SyncedDatabaseTable: database.SyncedDatabaseTable{},
			},
		},
		PostgresProjects: map[string]*resources.PostgresProject{
			"my_postgres_project": {
				PostgresProjectConfig: resources.PostgresProjectConfig{
					ProjectId: "my-postgres-project",
					ProjectSpec: postgres.ProjectSpec{
						DisplayName: "my_postgres_project",
					},
				},
			},
		},
		PostgresBranches: map[string]*resources.PostgresBranch{
			"my_postgres_branch": {
				PostgresBranchConfig: resources.PostgresBranchConfig{
					BranchId: "my-postgres-branch",
					Parent:   "projects/my-postgres-project",
				},
			},
		},
		PostgresEndpoints: map[string]*resources.PostgresEndpoint{
			"my_postgres_endpoint": {
				PostgresEndpointConfig: resources.PostgresEndpointConfig{
					EndpointId: "my-postgres-endpoint",
					Parent:     "projects/my-postgres-project/branches/my-postgres-branch",
					EndpointSpec: postgres.EndpointSpec{
						EndpointType: postgres.EndpointTypeEndpointTypeReadWrite,
					},
				},
			},
		},
		PostgresCatalogs: map[string]*resources.PostgresCatalog{
			"my_postgres_catalog": {
				PostgresCatalogConfig: resources.PostgresCatalogConfig{
					CatalogId: "my_postgres_catalog",
				},
			},
		},
		PostgresDatabases: map[string]*resources.PostgresDatabase{
			"my_postgres_database": {
				PostgresDatabaseConfig: resources.PostgresDatabaseConfig{
					DatabaseId: "my-postgres-database",
					Parent:     "projects/my-postgres-project/branches/my-postgres-branch",
				},
			},
		},
		PostgresRoles: map[string]*resources.PostgresRole{
			"my_postgres_role": {
				PostgresRoleConfig: resources.PostgresRoleConfig{
					RoleId: "my-postgres-role",
					Parent: "projects/my-postgres-project/branches/my-postgres-branch",
					RoleRoleSpec: postgres.RoleRoleSpec{
						PostgresRole: "my_postgres_role",
					},
				},
			},
		},
		PostgresSyncedTables: map[string]*resources.PostgresSyncedTable{
			"my_postgres_synced_table": {
				PostgresSyncedTableConfig: resources.PostgresSyncedTableConfig{
					SyncedTableId: "catalog.schema.my_postgres_synced_table",
				},
			},
		},
		PostgresSnapshotSchedules: map[string]*resources.PostgresSnapshotSchedule{
			"my_postgres_snapshot_schedule": {
				PostgresSnapshotScheduleConfig: resources.PostgresSnapshotScheduleConfig{
					Branch: "projects/my-postgres-project/branches/my-postgres-branch",
				},
			},
		},
		Features: map[string]*resources.Feature{
			"my_feature": {
				Feature: ml.Feature{
					FullName: "main.myschema.my_feature",
				},
			},
		},
		MaterializationSets: map[string]*resources.MaterializationSet{
			"my_materialization_set": {
				MaterializationSet: ml.MaterializationSet{
					MaterializedFeatures: []ml.MaterializedFeature{
						{FeatureName: "main.myschema.my_feature"},
					},
				},
			},
		},
		FeatureSpecs: map[string]*resources.FeatureSpec{
			"my_feature_spec": {
				FeatureSpec: ml.FeatureSpec{
					Name: "main.myschema.my_feature_spec",
				},
			},
		},
		PostgresDataApis: map[string]*resources.PostgresDataApi{
			"my_postgres_data_api": {
				PostgresDataApiConfig: resources.PostgresDataApiConfig{
					Parent: "projects/my-postgres-project/branches/my-postgres-branch/databases/my-postgres-database",
				},
			},
		},
		VectorSearchEndpoints: map[string]*resources.VectorSearchEndpoint{
			"my_vector_search_endpoint": {
				CreateEndpoint: vectorsearch.CreateEndpoint{
					Name:         "my_vector_search_endpoint",
					EndpointType: vectorsearch.EndpointTypeStandard,
				},
			},
		},
		VectorSearchIndexes: map[string]*resources.VectorSearchIndex{
			"my_vector_search_index": {
				CreateVectorIndexRequest: vectorsearch.CreateVectorIndexRequest{
					Name:         "my_vector_search_index",
					EndpointName: "my_vector_search_endpoint",
					PrimaryKey:   "id",
					IndexType:    vectorsearch.VectorIndexTypeDeltaSync,
				},
			},
		},
	}
	unbindableResources := map[string]bool{
		"model":                       true,
		"internal_immutable_snapshot": true,
		"internal_file":               true,
	}

	ctx := t.Context()
	m := mocks.NewMockWorkspaceClient(t)
	m.GetMockJobsAPI().EXPECT().Get(mock.Anything, mock.Anything).Return(nil, nil)
	m.GetMockJobsAPI().EXPECT().GetRun(mock.Anything, mock.Anything).Return(nil, nil)
	m.GetMockPipelinesAPI().EXPECT().Get(mock.Anything, mock.Anything).Return(nil, nil)
	m.GetMockExperimentsAPI().EXPECT().GetExperiment(mock.Anything, mock.Anything).Return(nil, nil)
	m.GetMockFeatureEngineeringAPI().EXPECT().GetFeature(mock.Anything, mock.Anything).Return(nil, nil)
	m.GetMockFeatureEngineeringAPI().EXPECT().GetMaterializationSet(mock.Anything, mock.Anything).Return(nil, nil)
	m.GetMockFeatureEngineeringAPI().EXPECT().GetFeatureSpec(mock.Anything, mock.Anything).Return(nil, nil)
	m.GetMockRegisteredModelsAPI().EXPECT().Get(mock.Anything, mock.Anything).Return(nil, nil)
	m.GetMockCatalogsAPI().EXPECT().GetByName(mock.Anything, mock.Anything).Return(nil, nil)
	m.GetMockExternalLocationsAPI().EXPECT().GetByName(mock.Anything, mock.Anything).Return(nil, nil)
	m.GetMockSchemasAPI().EXPECT().GetByFullName(mock.Anything, mock.Anything).Return(nil, nil)
	m.GetMockClustersAPI().EXPECT().GetByClusterId(mock.Anything, mock.Anything).Return(nil, nil)
	m.GetMockInstancePoolsAPI().EXPECT().GetByInstancePoolId(mock.Anything, mock.Anything).Return(nil, nil)
	m.GetMockClusterPoliciesAPI().EXPECT().GetByPolicyId(mock.Anything, mock.Anything).Return(nil, nil)
	m.GetMockLakeviewAPI().EXPECT().Get(mock.Anything, mock.Anything).Return(nil, nil)
	m.GetMockGenieAPI().EXPECT().GetSpace(mock.Anything, mock.Anything).Return(nil, nil)
	m.GetMockGenieAgentsAPI().EXPECT().GetGenieAgent(mock.Anything, mock.Anything).Return(nil, nil)
	m.GetMockVolumesAPI().EXPECT().Read(mock.Anything, mock.Anything).Return(nil, nil)
	m.GetMockAppsAPI().EXPECT().GetByName(mock.Anything, mock.Anything).Return(nil, nil)
	m.GetMockAlertsV2API().EXPECT().GetAlertById(mock.Anything, mock.Anything).Return(nil, nil)
	m.GetMockQualityMonitorsAPI().EXPECT().Get(mock.Anything, mock.Anything).Return(nil, nil)
	m.GetMockDataQualityAPI().EXPECT().GetMonitor(mock.Anything, mock.Anything).Return(nil, nil)
	m.GetMockServingEndpointsAPI().EXPECT().Get(mock.Anything, mock.Anything).Return(nil, nil)
	m.GetMockAiGatewayAPI().EXPECT().GetModelService(mock.Anything, mock.Anything).Return(nil, nil)
	m.GetMockAiGatewayAPI().EXPECT().GetMcpService(mock.Anything, mock.Anything).Return(nil, nil)
	m.GetMockAiGatewayAPI().EXPECT().GetModelProviderService(mock.Anything, mock.Anything).Return(nil, nil)
	m.GetMockSecretsAPI().EXPECT().ListScopesAll(mock.Anything).Return([]workspace.SecretScope{
		{Name: "0"},
	}, nil)
	m.GetMockWarehousesAPI().EXPECT().GetById(mock.Anything, mock.Anything).Return(nil, nil)
	m.GetMockDatabaseAPI().EXPECT().GetDatabaseInstance(mock.Anything, mock.Anything).Return(nil, nil)
	m.GetMockDatabaseAPI().EXPECT().GetDatabaseCatalog(mock.Anything, mock.Anything).Return(nil, nil)
	m.GetMockDatabaseAPI().EXPECT().GetSyncedDatabaseTable(mock.Anything, mock.Anything).Return(nil, nil)
	m.GetMockPostgresAPI().EXPECT().GetProject(mock.Anything, mock.Anything).Return(nil, nil)
	m.GetMockPostgresAPI().EXPECT().GetBranch(mock.Anything, mock.Anything).Return(nil, nil)
	m.GetMockPostgresAPI().EXPECT().GetEndpoint(mock.Anything, mock.Anything).Return(nil, nil)
	m.GetMockPostgresAPI().EXPECT().GetCatalog(mock.Anything, mock.Anything).Return(nil, nil)
	m.GetMockPostgresAPI().EXPECT().GetDatabase(mock.Anything, mock.Anything).Return(nil, nil)
	m.GetMockPostgresAPI().EXPECT().GetRole(mock.Anything, mock.Anything).Return(nil, nil)
	m.GetMockPostgresAPI().EXPECT().GetSyncedTable(mock.Anything, mock.Anything).Return(nil, nil)
	m.GetMockPostgresAPI().EXPECT().GetSnapshotSchedule(mock.Anything, mock.Anything).Return(nil, nil)
	m.GetMockPostgresAPI().EXPECT().GetDataApi(mock.Anything, mock.Anything).Return(nil, nil)
	m.GetMockPostgresAPI().EXPECT().GetRole(mock.Anything, mock.Anything).Return(nil, nil)
	m.GetMockVectorSearchEndpointsAPI().EXPECT().GetEndpoint(mock.Anything, mock.Anything).Return(nil, nil)
	m.GetMockVectorSearchIndexesAPI().EXPECT().GetIndexByIndexName(mock.Anything, mock.Anything).Return(nil, nil)
	m.GetMockSecretsUcAPI().EXPECT().GetSecret(mock.Anything, mock.Anything).Return(&catalog.Secret{FullName: "0"}, nil)

	// Resources whose ID has a structure that "0" does not satisfy.
	bindIDs := map[string]string{
		"data_quality_monitor": "table,0",
	}

	allResources := supportedResources.AllResources()
	for _, group := range allResources {
		if len(group.Resources) == 0 && !unbindableResources[group.Description.SingularName] {
			t.Fatalf("Expected at least one resource in group %s", group.Description)
		}
		for _, resource := range group.Resources {
			// bind operation requires resource to be returned from ResolveKey
			r, _, err := supportedResources.ResolveKey("my_" + resource.ResourceDescription().SingularName)
			assert.NoError(t, err)

			// bind operation requires Exists to return true
			id := "0"
			if v, ok := bindIDs[resource.ResourceDescription().SingularName]; ok {
				id = v
			}
			exists, err := r.Exists(ctx, m.WorkspaceClient, id)
			assert.NoError(t, err)
			assert.True(t, exists)
		}
	}
}

func TestAllInteralResourcesAreMarkedAsInternal(t *testing.T) {
	internalResourceKeys := map[string]reflect.Type{}
	err := structwalk.WalkType(reflect.TypeFor[Resources](), func(path *structpath.PatternNode, typ reflect.Type, field *reflect.StructField) bool {
		if path.Len() > 2 {
			return false
		}
		if field == nil {
			return true
		}
		tag := field.Tag.Get("bundle")
		if structtag.BundleTag(tag).Internal() {
			internalResourceKeys[field.Name] = typ
		}
		return true
	})
	assert.NoError(t, err)

	for key, typ := range internalResourceKeys {
		r := reflect.MakeMap(typ)
		r.SetMapIndex(reflect.ValueOf("my_resources"), reflect.New(typ.Elem()).Elem())

		resources := &Resources{}
		res := reflect.ValueOf(resources).Elem()
		field := res.FieldByName(key)
		if !field.IsValid() && !field.CanSet() {
			t.Fatalf("Field %s is not valid", key)
		}
		field.Set(r)
		assert.True(t, resources.HasInternalResources())
	}
}

func TestResolveKey(t *testing.T) {
	r := &Resources{
		Jobs:      map[string]*resources.Job{"foo": {}, "thing": {}},
		Pipelines: map[string]*resources.Pipeline{"bar": {}, "thing": {}},
	}

	tests := []struct {
		ref      string
		wantType string
		wantKey  string
		wantErr  string
	}{
		{ref: "foo", wantType: "jobs", wantKey: "foo"},
		{ref: "jobs.foo", wantType: "jobs", wantKey: "foo"},
		{ref: "pipelines.thing", wantType: "pipelines", wantKey: "thing"},
		{ref: "missing", wantErr: "no such resource: missing"},
		{ref: "jobs.bar", wantErr: "no such resource: jobs.bar"},
		{ref: "nosuchtype.foo", wantErr: "no such resource: nosuchtype.foo"},
		{ref: "thing", wantErr: "ambiguous resource: thing (can resolve to jobs.thing, pipelines.thing); use a qualified name to disambiguate"},
	}

	for _, tc := range tests {
		t.Run(tc.ref, func(t *testing.T) {
			res, key, err := r.ResolveKey(tc.ref)
			if tc.wantErr != "" {
				assert.EqualError(t, err, tc.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.wantType, res.ResourceDescription().PluralName)
			assert.Equal(t, tc.wantKey, key)
		})
	}
}

// Internal resources share keys with user resources ("bundle"), so they must not resolve.
func TestResolveKeySkipsInternalResources(t *testing.T) {
	r := &Resources{
		Jobs:  map[string]*resources.Job{resources.FilesResourceKey: {}},
		Files: map[string]*resources.Files{resources.FilesResourceKey: {}},
	}

	res, key, err := r.ResolveKey(resources.FilesResourceKey)
	require.NoError(t, err)
	assert.Equal(t, "jobs", res.ResourceDescription().PluralName)
	assert.Equal(t, resources.FilesResourceKey, key)

	_, _, err = r.ResolveKey("internal_files." + resources.FilesResourceKey)
	assert.EqualError(t, err, "no such resource: internal_files.bundle")
}

// deployplan can't import the resources package, so it keeps its own copy of the key.
func TestFilesKeyMatchesDeployplan(t *testing.T) {
	assert.Equal(t, resources.FilesKey, deployplan.FilesKey)
}

func TestResolveDependsOn(t *testing.T) {
	r := &Resources{
		Jobs:      map[string]*resources.Job{"foo": {}, "thing": {}},
		Pipelines: map[string]*resources.Pipeline{"thing": {}},
		Schemas:   map[string]*resources.Schema{"bar": {}},
	}

	tests := []struct {
		ref     string
		want    string
		wantErr string
	}{
		{ref: "foo", want: "resources.jobs.foo"},
		{ref: "jobs.foo", want: "resources.jobs.foo"},
		{ref: "schemas.bar.grants", want: "resources.schemas.bar.grants"},
		{ref: "jobs.foo.permissions", want: "resources.jobs.foo.permissions"},
		{ref: "missing", wantErr: "no such resource: missing"},
		{ref: "thing", wantErr: "ambiguous resource: thing (can resolve to jobs.thing, pipelines.thing); use a qualified name to disambiguate"},
		{ref: "jobs.foo.grants", wantErr: "no such resource: jobs.foo.grants"},
		{ref: "schemas.missing.grants", wantErr: "no such resource: schemas.missing"},
		{ref: "bar.grants", wantErr: "no such resource: bar.grants"},
		{ref: "a.b.c", wantErr: "no such resource: a.b.c"},
		{ref: "a.b.c.d", wantErr: "no such resource: a.b.c.d"},
	}

	for _, tc := range tests {
		t.Run(tc.ref, func(t *testing.T) {
			got, err := r.ResolveDependsOn(tc.ref)
			if tc.wantErr != "" {
				assert.EqualError(t, err, tc.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}
