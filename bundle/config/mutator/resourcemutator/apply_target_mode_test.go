package resourcemutator

import (
	"reflect"
	"slices"
	"testing"

	"github.com/databricks/databricks-sdk-go/service/database"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/libs/tags"
	"github.com/databricks/cli/libs/vfs"
	sdkconfig "github.com/databricks/databricks-sdk-go/config"
	"github.com/databricks/databricks-sdk-go/service/apps"
	"github.com/databricks/databricks-sdk-go/service/catalog"
	"github.com/databricks/databricks-sdk-go/service/compute"
	"github.com/databricks/databricks-sdk-go/service/dataquality"
	"github.com/databricks/databricks-sdk-go/service/iam"
	"github.com/databricks/databricks-sdk-go/service/jobs"
	"github.com/databricks/databricks-sdk-go/service/ml"
	"github.com/databricks/databricks-sdk-go/service/pipelines"
	"github.com/databricks/databricks-sdk-go/service/postgres"
	"github.com/databricks/databricks-sdk-go/service/serving"
	"github.com/databricks/databricks-sdk-go/service/sql"
	"github.com/databricks/databricks-sdk-go/service/vectorsearch"
	"github.com/databricks/databricks-sdk-go/service/zeroops"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// FIXME apply_target_mode_test should be untied from apply_presets_test
// and apply_target_mode with validate_target_mode should be moved into mutators package.

func mockBundle(mode config.Mode) *bundle.Bundle {
	return &bundle.Bundle{
		Config: config.Root{
			Bundle: config.Bundle{
				Mode: mode,
				Git: config.Git{
					OriginURL: "http://origin",
					Branch:    "main",
				},
			},
			Workspace: config.Workspace{
				CurrentUser: &config.User{
					ShortName: "lennart",
					User: &iam.User{
						UserName: "lennart@company.com",
						Id:       "1",
					},
				},
				StatePath:    "/Users/lennart@company.com/.bundle/x/y/state",
				ArtifactPath: "/Users/lennart@company.com/.bundle/x/y/artifacts",
				FilePath:     "/Users/lennart@company.com/.bundle/x/y/files",
			},
			Resources: config.Resources{
				Jobs: map[string]*resources.Job{
					"job1": {
						JobSettings: jobs.JobSettings{
							Name: "job1",
							Schedule: &jobs.CronSchedule{
								QuartzCronExpression: "* * * * *",
							},
							Tags: map[string]string{"existing": "tag"},
						},
					},
					"job2": {
						JobSettings: jobs.JobSettings{
							Name: "job2",
							Schedule: &jobs.CronSchedule{
								QuartzCronExpression: "* * * * *",
								PauseStatus:          jobs.PauseStatusUnpaused,
							},
						},
					},
					"job3": {
						JobSettings: jobs.JobSettings{
							Name: "job3",
							Trigger: &jobs.TriggerSettings{
								FileArrival: &jobs.FileArrivalTriggerConfiguration{
									Url: "test.com",
								},
							},
						},
					},
					"job4": {
						JobSettings: jobs.JobSettings{
							Name: "job4",
							Continuous: &jobs.Continuous{
								PauseStatus: jobs.PauseStatusPaused,
							},
						},
					},
				},
				JobRuns: map[string]*resources.JobRun{
					"job_run1": {RunNow: jobs.RunNow{JobId: 1234}},
				},
				Pipelines: map[string]*resources.Pipeline{
					"pipeline1": {CreatePipeline: pipelines.CreatePipeline{Name: "pipeline1", Continuous: true}}, //nolint:staticcheck // SA1019: pipeline continuous is deprecated in the SDK but remains a supported bundle config field
				},
				Experiments: map[string]*resources.MlflowExperiment{
					"experiment1": {CreateExperiment: ml.CreateExperiment{Name: "/Users/lennart.kats@databricks.com/experiment1"}},
					"experiment2": {CreateExperiment: ml.CreateExperiment{Name: "experiment2"}},
				},
				Models: map[string]*resources.MlflowModel{
					"model1": {CreateModelRequest: ml.CreateModelRequest{Name: "model1"}},
				},
				ModelServingEndpoints: map[string]*resources.ModelServingEndpoint{
					"servingendpoint1": {CreateServingEndpoint: serving.CreateServingEndpoint{Name: "servingendpoint1"}},
				},
				ModelServices: map[string]*resources.ModelService{
					"modelservice1": {ModelServiceConfig: resources.ModelServiceConfig{Parent: "schemas/main.default", ModelServiceId: "modelservice1"}},
				},
				McpServices: map[string]*resources.McpService{
					"mcpservice1": {McpServiceConfig: resources.McpServiceConfig{Parent: "schemas/main.default", McpServiceId: "mcpservice1"}},
				},
				ModelProviderServices: map[string]*resources.ModelProviderService{
					"modelproviderservice1": {ModelProviderServiceConfig: resources.ModelProviderServiceConfig{Parent: "schemas/main.default", ModelProviderServiceId: "modelproviderservice1"}},
				},
				RegisteredModels: map[string]*resources.RegisteredModel{
					"registeredmodel1": {CreateRegisteredModelRequest: catalog.CreateRegisteredModelRequest{Name: "registeredmodel1"}},
				},
				QualityMonitors: map[string]*resources.QualityMonitor{
					"qualityMonitor1": {
						TableName: "qualityMonitor1",
						CreateMonitor: catalog.CreateMonitor{
							OutputSchemaName: "catalog.schema",
						},
					},
					"qualityMonitor2": {
						TableName: "qualityMonitor2",
						CreateMonitor: catalog.CreateMonitor{
							OutputSchemaName: "catalog.schema",
							Schedule:         &catalog.MonitorCronSchedule{},
						},
					},
					"qualityMonitor3": {
						TableName: "qualityMonitor3",
						CreateMonitor: catalog.CreateMonitor{
							OutputSchemaName: "catalog.schema",
							Schedule: &catalog.MonitorCronSchedule{
								PauseStatus: catalog.MonitorCronSchedulePauseStatusUnpaused,
							},
						},
					},
				},
				DataQualityMonitors: map[string]*resources.DataQualityMonitor{
					"dataQualityMonitor1": {Monitor: dataquality.Monitor{
						ObjectType:             "schema",
						ObjectId:               "dataQualityMonitor1",
						AnomalyDetectionConfig: &dataquality.AnomalyDetectionConfig{},
					}},
					"dataQualityMonitor2": {Monitor: dataquality.Monitor{
						ObjectType: "table",
						ObjectId:   "dataQualityMonitor2",
						DataProfilingConfig: &dataquality.DataProfilingConfig{
							Schedule: &dataquality.CronSchedule{QuartzCronExpression: "0 0 12 * * ?", TimezoneId: "UTC"},
						},
					}},
				},
				Catalogs: map[string]*resources.Catalog{
					"catalog1": {CreateCatalog: catalog.CreateCatalog{Name: "catalog1"}},
				},
				ExternalLocations: map[string]*resources.ExternalLocation{
					"externalLocation1": {CreateExternalLocation: catalog.CreateExternalLocation{Name: "externalLocation1"}},
				},
				Schemas: map[string]*resources.Schema{
					"schema1": {CreateSchema: catalog.CreateSchema{Name: "schema1"}},
				},
				Volumes: map[string]*resources.Volume{
					"volume1": {CreateVolumeRequestContent: catalog.CreateVolumeRequestContent{Name: "volume1"}},
				},
				Features: map[string]*resources.Feature{
					"feature1": {Feature: ml.Feature{FullName: "catalog1.schema1.feature1"}},
				},
				MaterializationSets: map[string]*resources.MaterializationSet{
					"materialization_set1": {MaterializationSet: ml.MaterializationSet{
						MaterializedFeatures: []ml.MaterializedFeature{
							{FeatureName: "catalog1.schema1.feature1"},
						},
					}},
				},
				FeatureSpecs: map[string]*resources.FeatureSpec{
					"feature_spec1": {FeatureSpec: ml.FeatureSpec{Name: "catalog1.schema1.feature_spec1"}},
				},
				Clusters: map[string]*resources.Cluster{
					"cluster1": {ClusterSpec: compute.ClusterSpec{ClusterName: "cluster1", SparkVersion: "13.2.x", NumWorkers: 1}},
				},
				InstancePools: map[string]*resources.InstancePool{
					"instance_pool1": {CreateInstancePool: compute.CreateInstancePool{InstancePoolName: "instance_pool1", NodeTypeId: "i3.xlarge"}},
				},
				ClusterPolicies: map[string]*resources.ClusterPolicy{
					"cluster_policy1": {CreatePolicy: compute.CreatePolicy{Name: "cluster_policy1"}},
				},
				ServicePrincipals: map[string]*resources.ServicePrincipal{
					"sp1": {ServicePrincipalConfig: resources.ServicePrincipalConfig{DisplayName: "sp1"}},
				},
				Dashboards: map[string]*resources.Dashboard{
					"dashboard1": {
						DashboardConfig: resources.DashboardConfig{
							DisplayName: "dashboard1",
						},
					},
				},
				GenieSpaces: map[string]*resources.GenieSpace{
					"geniespace1": {
						GenieSpaceConfig: resources.GenieSpaceConfig{
							Title: "geniespace1",
						},
					},
				},
				GenieAgents: map[string]*resources.GenieAgent{
					"genieagent1": {
						GenieAgentConfig: resources.GenieAgentConfig{
							DisplayName: "genieagent1",
						},
					},
				},
				ZeroOpsAgents: map[string]*resources.ZeroOpsAgent{
					"zeroopsagent1": {
						ZeroOpsAgent: zeroops.ZeroOpsAgent{
							DisplayName: "zeroopsagent1",
						},
					},
					"zeroopsagent2": {
						ZeroOpsAgent: zeroops.ZeroOpsAgent{
							DisplayName: "zeroopsagent2",
							PauseStatus: zeroops.ZeroOpsAgentPauseStatusUnpaused,
						},
					},
				},
				Apps: map[string]*resources.App{
					"app1": {
						App: apps.App{
							Name: "app1",
						},
					},
				},
				SecretScopes: map[string]*resources.SecretScope{
					"secretScope1": {
						Name: "secretScope1",
					},
				},
				Secrets: map[string]*resources.Secret{
					"secret1": {
						Secret: catalog.Secret{
							CatalogName: "main",
							SchemaName:  "default",
							Name:        "secret1",
						},
					},
				},
				SqlWarehouses: map[string]*resources.SqlWarehouse{
					"sql_warehouse1": {
						CreateWarehouseRequest: sql.CreateWarehouseRequest{
							Name: "sql_warehouse1",
						},
					},
				},
				DatabaseInstances: map[string]*resources.DatabaseInstance{
					"database_instance1": {
						DatabaseInstance: database.DatabaseInstance{
							Name: "database_instance1",
						},
					},
				},
				DatabaseCatalogs: map[string]*resources.DatabaseCatalog{
					"database_catalog1": {
						DatabaseCatalog: database.DatabaseCatalog{
							Name: "database_catalog1",
						},
					},
				},
				SyncedDatabaseTables: map[string]*resources.SyncedDatabaseTable{
					"synced_database_table1": {
						SyncedDatabaseTable: database.SyncedDatabaseTable{
							Name: "synced_database_table1",
						},
					},
				},
				Alerts: map[string]*resources.Alert{
					"alert1": {
						AlertV2: sql.AlertV2{
							DisplayName: "alert1",
							Schedule: sql.CronSchedule{
								QuartzCronSchedule: "0 0 12 * * ?",
							},
						},
					},
					"alert2": {
						AlertV2: sql.AlertV2{
							DisplayName: "alert2",
							Schedule: sql.CronSchedule{
								QuartzCronSchedule: "0 0 12 * * ?",
								PauseStatus:        sql.SchedulePauseStatusUnpaused,
							},
						},
					},
					"alert3": {
						AlertV2: sql.AlertV2{
							DisplayName: "alert3",
						},
					},
				},
				PostgresProjects: map[string]*resources.PostgresProject{
					"postgres_project1": {
						PostgresProjectConfig: resources.PostgresProjectConfig{
							ProjectId: "postgres-project-1",
							ProjectSpec: postgres.ProjectSpec{
								DisplayName: "postgres_project1",
							},
						},
					},
				},
				PostgresBranches: map[string]*resources.PostgresBranch{
					"postgres_branch1": {
						PostgresBranchConfig: resources.PostgresBranchConfig{
							BranchId: "postgres-branch-1",
							Parent:   "projects/postgres-project-1",
						},
					},
				},
				PostgresEndpoints: map[string]*resources.PostgresEndpoint{
					"postgres_endpoint1": {
						PostgresEndpointConfig: resources.PostgresEndpointConfig{
							EndpointId: "postgres-endpoint-1",
							Parent:     "projects/postgres-project-1/branches/postgres-branch-1",
							EndpointSpec: postgres.EndpointSpec{
								EndpointType: postgres.EndpointTypeEndpointTypeReadWrite,
							},
						},
					},
				},
				PostgresCatalogs: map[string]*resources.PostgresCatalog{
					"postgres_catalog1": {
						PostgresCatalogConfig: resources.PostgresCatalogConfig{
							CatalogId: "postgres_catalog_1",
						},
					},
				},
				PostgresDatabases: map[string]*resources.PostgresDatabase{
					"postgres_database1": {
						PostgresDatabaseConfig: resources.PostgresDatabaseConfig{
							DatabaseId: "postgres-database-1",
							Parent:     "projects/postgres-project-1/branches/postgres-branch-1",
						},
					},
				},
				PostgresRoles: map[string]*resources.PostgresRole{
					"postgres_role1": {
						PostgresRoleConfig: resources.PostgresRoleConfig{
							RoleId: "postgres-role-1",
							Parent: "projects/postgres-project-1/branches/postgres-branch-1",
							RoleRoleSpec: postgres.RoleRoleSpec{
								PostgresRole: "postgres_role_1",
							},
						},
					},
				},
				PostgresSyncedTables: map[string]*resources.PostgresSyncedTable{
					"postgres_synced_table1": {
						PostgresSyncedTableConfig: resources.PostgresSyncedTableConfig{
							SyncedTableId: "catalog.schema.table1",
						},
					},
				},
				PostgresSnapshotSchedules: map[string]*resources.PostgresSnapshotSchedule{
					"postgres_snapshot_schedule1": {
						PostgresSnapshotScheduleConfig: resources.PostgresSnapshotScheduleConfig{
							Branch: "projects/project1/branches/branch1",
						},
					},
				},
				PostgresDataApis: map[string]*resources.PostgresDataApi{
					"postgres_data_api1": {
						PostgresDataApiConfig: resources.PostgresDataApiConfig{
							Parent: "projects/project1/branches/branch1/databases/database1",
						},
					},
				},
				VectorSearchEndpoints: map[string]*resources.VectorSearchEndpoint{
					"vs_endpoint1": {
						CreateEndpoint: vectorsearch.CreateEndpoint{
							Name:         "vs_endpoint1",
							EndpointType: vectorsearch.EndpointTypeStandard,
						},
					},
				},
				VectorSearchIndexes: map[string]*resources.VectorSearchIndex{
					"vs_index1": {
						CreateVectorIndexRequest: vectorsearch.CreateVectorIndexRequest{
							Name:         "main.default.vs_index1",
							EndpointName: "vs_endpoint1",
							PrimaryKey:   "id",
							IndexType:    vectorsearch.VectorIndexTypeDeltaSync,
						},
					},
				},
				Snapshots: map[string]*resources.Snapshot{
					"snapshot1": {
						BundleID: "bundle1",
						ACL:      nil,
					},
				},
			},
		},
		SyncRoot: vfs.MustNew("/Users/lennart.kats@databricks.com"),
		// Use AWS implementation for testing.
		Tagging: tags.ForCloud(&sdkconfig.Config{
			Host: "https://company.cloud.databricks.com",
		}),
	}
}

func TestProcessTargetModeDevelopment(t *testing.T) {
	b := mockBundle(config.Development)

	diags := bundle.ApplySeq(t.Context(), b, ApplyTargetMode(), ApplyPresets())
	require.NoError(t, diags.Error())

	// Job 1
	assert.Equal(t, "[dev lennart] job1", b.Config.Resources.Jobs["job1"].Name)
	assert.Equal(t, "tag", b.Config.Resources.Jobs["job1"].Tags["existing"])
	assert.Equal(t, "lennart", b.Config.Resources.Jobs["job1"].Tags["dev"])
	assert.Equal(t, jobs.PauseStatusPaused, b.Config.Resources.Jobs["job1"].Schedule.PauseStatus)

	// Job 2
	assert.Equal(t, "[dev lennart] job2", b.Config.Resources.Jobs["job2"].Name)
	assert.Equal(t, "lennart", b.Config.Resources.Jobs["job2"].Tags["dev"])
	assert.Equal(t, jobs.PauseStatusUnpaused, b.Config.Resources.Jobs["job2"].Schedule.PauseStatus)

	// Pipeline 1
	assert.Equal(t, "[dev lennart] pipeline1", b.Config.Resources.Pipelines["pipeline1"].Name)
	assert.False(t, b.Config.Resources.Pipelines["pipeline1"].Continuous) //nolint:staticcheck // SA1019: pipeline continuous is deprecated in the SDK but remains a supported bundle config field
	assert.True(t, b.Config.Resources.Pipelines["pipeline1"].Development) //nolint:staticcheck // SA1019: pipeline development is deprecated in the SDK but remains a supported bundle config field

	// Experiment 1
	assert.Equal(t, "/Users/lennart.kats@databricks.com/[dev lennart] experiment1", b.Config.Resources.Experiments["experiment1"].Name)
	assert.Contains(t, b.Config.Resources.Experiments["experiment1"].Tags, ml.ExperimentTag{Key: "dev", Value: "lennart"})
	assert.Equal(t, "dev", b.Config.Resources.Experiments["experiment1"].CreateExperiment.Tags[0].Key)

	// Experiment 2
	assert.Equal(t, "[dev lennart] experiment2", b.Config.Resources.Experiments["experiment2"].Name)
	assert.Contains(t, b.Config.Resources.Experiments["experiment2"].Tags, ml.ExperimentTag{Key: "dev", Value: "lennart"})

	// Model 1
	assert.Equal(t, "[dev lennart] model1", b.Config.Resources.Models["model1"].Name)
	assert.Contains(t, b.Config.Resources.Models["model1"].Tags, ml.ModelTag{Key: "dev", Value: "lennart"})

	// Model serving endpoint 1
	assert.Equal(t, "dev_lennart_servingendpoint1", b.Config.Resources.ModelServingEndpoints["servingendpoint1"].Name)

	// Vector search endpoint 1: name is the primary key, so it must not be prefixed.
	assert.Equal(t, "vs_endpoint1", b.Config.Resources.VectorSearchEndpoints["vs_endpoint1"].Name)

	// Vector search index 1: name is the primary key, so it must not be prefixed.
	assert.Equal(t, "main.default.vs_index1", b.Config.Resources.VectorSearchIndexes["vs_index1"].Name)

	// Registered model 1
	assert.Equal(t, "dev_lennart_registeredmodel1", b.Config.Resources.RegisteredModels["registeredmodel1"].Name)

	// Quality Monitor 1
	assert.Equal(t, "qualityMonitor1", b.Config.Resources.QualityMonitors["qualityMonitor1"].TableName)
	assert.Nil(t, b.Config.Resources.QualityMonitors["qualityMonitor2"].Schedule)
	assert.Equal(t, catalog.MonitorCronSchedulePauseStatusUnpaused, b.Config.Resources.QualityMonitors["qualityMonitor3"].Schedule.PauseStatus)
	assert.Nil(t, b.Config.Resources.DataQualityMonitors["dataQualityMonitor2"].DataProfilingConfig.Schedule)

	// Schema 1
	assert.Equal(t, "dev_lennart_schema1", b.Config.Resources.Schemas["schema1"].Name)

	// Clusters
	assert.Equal(t, "[dev lennart] cluster1", b.Config.Resources.Clusters["cluster1"].ClusterName)

	// Instance pools
	assert.Equal(t, "[dev lennart] instance_pool1", b.Config.Resources.InstancePools["instance_pool1"].InstancePoolName)

	// Dashboards
	assert.Equal(t, "[dev lennart] dashboard1", b.Config.Resources.Dashboards["dashboard1"].DisplayName)

	// Genie Spaces
	assert.Equal(t, "[dev lennart] geniespace1", b.Config.Resources.GenieSpaces["geniespace1"].Title)

	// Genie Agents
	assert.Equal(t, "[dev lennart] genieagent1", b.Config.Resources.GenieAgents["genieagent1"].DisplayName)

	// ZeroOps Agent 1: no pause status set - should be paused
	assert.Equal(t, "[dev lennart] zeroopsagent1", b.Config.Resources.ZeroOpsAgents["zeroopsagent1"].DisplayName)
	assert.Equal(t, zeroops.ZeroOpsAgentPauseStatusPaused, b.Config.Resources.ZeroOpsAgents["zeroopsagent1"].PauseStatus)

	// ZeroOps Agent 2: explicitly unpaused - should remain unpaused
	assert.Equal(t, "[dev lennart] zeroopsagent2", b.Config.Resources.ZeroOpsAgents["zeroopsagent2"].DisplayName)
	assert.Equal(t, zeroops.ZeroOpsAgentPauseStatusUnpaused, b.Config.Resources.ZeroOpsAgents["zeroopsagent2"].PauseStatus)
	// Service principals
	assert.Equal(t, "[dev lennart] sp1", b.Config.Resources.ServicePrincipals["sp1"].DisplayName)

	// Alert 1: has schedule without pause status set - should be paused
	assert.Equal(t, "[dev lennart] alert1", b.Config.Resources.Alerts["alert1"].DisplayName)
	assert.Equal(t, sql.SchedulePauseStatusPaused, b.Config.Resources.Alerts["alert1"].Schedule.PauseStatus)

	// Alert 2: has schedule with pause status already set to unpaused - should remain unpaused
	assert.Equal(t, "[dev lennart] alert2", b.Config.Resources.Alerts["alert2"].DisplayName)
	assert.Equal(t, sql.SchedulePauseStatusUnpaused, b.Config.Resources.Alerts["alert2"].Schedule.PauseStatus)

	// Alert 3: no schedule - pause status should remain empty
	assert.Equal(t, "[dev lennart] alert3", b.Config.Resources.Alerts["alert3"].DisplayName)
	assert.Empty(t, b.Config.Resources.Alerts["alert3"].Schedule.PauseStatus)
}

func TestProcessTargetModeDevelopmentTagNormalizationForAws(t *testing.T) {
	b := mockBundle(config.Development)
	b.Tagging = tags.ForCloud(&sdkconfig.Config{
		Host: "https://dbc-XXXXXXXX-YYYY.cloud.databricks.com/",
	})

	b.Config.Workspace.CurrentUser.ShortName = "Héllö wörld?!"
	diags := bundle.ApplySeq(t.Context(), b, ApplyTargetMode(), ApplyPresets())
	require.NoError(t, diags.Error())

	// Assert that tag normalization took place.
	assert.Equal(t, "Hello world__", b.Config.Resources.Jobs["job1"].Tags["dev"])
}

func TestProcessTargetModeDevelopmentTagNormalizationForAzure(t *testing.T) {
	b := mockBundle(config.Development)
	b.Tagging = tags.ForCloud(&sdkconfig.Config{
		Host: "https://adb-xxx.y.azuredatabricks.net/",
	})

	b.Config.Workspace.CurrentUser.ShortName = "Héllö wörld?!"
	diags := bundle.ApplySeq(t.Context(), b, ApplyTargetMode(), ApplyPresets())
	require.NoError(t, diags.Error())

	// Assert that tag normalization took place (Azure allows more characters than AWS).
	assert.Equal(t, "Héllö wörld?!", b.Config.Resources.Jobs["job1"].Tags["dev"])
}

func TestProcessTargetModeDevelopmentTagNormalizationForGcp(t *testing.T) {
	b := mockBundle(config.Development)
	b.Tagging = tags.ForCloud(&sdkconfig.Config{
		Host: "https://123.4.gcp.databricks.com/",
	})

	b.Config.Workspace.CurrentUser.ShortName = "Héllö wörld?!"
	diags := bundle.ApplySeq(t.Context(), b, ApplyTargetMode(), ApplyPresets())
	require.NoError(t, diags.Error())

	// Assert that tag normalization took place.
	assert.Equal(t, "Hello_world", b.Config.Resources.Jobs["job1"].Tags["dev"])
}

func TestProcessTargetModeDefault(t *testing.T) {
	b := mockBundle("")

	diags := bundle.ApplySeq(t.Context(), b, ApplyTargetMode(), ApplyPresets())
	require.NoError(t, diags.Error())
	assert.Equal(t, "job1", b.Config.Resources.Jobs["job1"].Name)
	assert.Equal(t, "pipeline1", b.Config.Resources.Pipelines["pipeline1"].Name)
	assert.False(t, b.Config.Resources.Pipelines["pipeline1"].Development) //nolint:staticcheck // SA1019: pipeline development is deprecated in the SDK but remains a supported bundle config field
	assert.Equal(t, "servingendpoint1", b.Config.Resources.ModelServingEndpoints["servingendpoint1"].Name)
	assert.Equal(t, "registeredmodel1", b.Config.Resources.RegisteredModels["registeredmodel1"].Name)
	assert.Equal(t, "qualityMonitor1", b.Config.Resources.QualityMonitors["qualityMonitor1"].TableName)
	assert.Equal(t, "catalog1", b.Config.Resources.Catalogs["catalog1"].Name)
	assert.Equal(t, "schema1", b.Config.Resources.Schemas["schema1"].Name)
	assert.Equal(t, "volume1", b.Config.Resources.Volumes["volume1"].Name)
	assert.Equal(t, "catalog1.schema1.feature1", b.Config.Resources.Features["feature1"].FullName)
	assert.Equal(t, "catalog1.schema1.feature_spec1", b.Config.Resources.FeatureSpecs["feature_spec1"].Name)
	assert.Equal(t, "cluster1", b.Config.Resources.Clusters["cluster1"].ClusterName)
	assert.Equal(t, "instance_pool1", b.Config.Resources.InstancePools["instance_pool1"].InstancePoolName)
	assert.Equal(t, "sql_warehouse1", b.Config.Resources.SqlWarehouses["sql_warehouse1"].Name)
}

// Make sure that we have test coverage for all resource types
func TestAllResourcesMocked(t *testing.T) {
	b := mockBundle(config.Development)
	resources := reflect.ValueOf(b.Config.Resources)

	for i := range resources.NumField() {
		field := resources.Field(i)
		if field.Kind() == reflect.Map {
			assert.True(
				t,
				!field.IsNil() && field.Len() > 0,
				"apply_target_mode should support '%s' (please add it to apply_target_mode.go and extend the test suite)",
				resources.Type().Field(i).Name,
			)
		}
	}
}

// TestAppropriateResourcesAreRenamed checks that every resource with a user-facing
// Name field is renamed by dev-mode / presets.name_prefix, except for an
// explicit carve-out list. The carve-out applies to resources whose Name is
// the API primary key / object id (not a display name) — prefixing those
// would change the resource's identity rather than its label.
func TestAppropriateResourcesAreRenamed(t *testing.T) {
	b := mockBundle(config.Development)

	notRenamedFields := []reflect.Type{
		reflect.TypeFor[*resources.Catalog](),
		reflect.TypeFor[*resources.ExternalLocation](),
		reflect.TypeFor[*resources.Volume](),
		reflect.TypeFor[*resources.VectorSearchEndpoint](),
		reflect.TypeFor[*resources.VectorSearchIndex](),
	}

	// Resources whose Name is server-generated or otherwise not a user-facing
	// label, so the rename matrix doesn't apply. Reflection still finds a
	// Name field on these via embedded SDK types, hence the explicit skip.
	notUserNamed := []string{
		"Apps",
		"Features",
		"GenieAgents",
		"FeatureSpecs",
		"SecretScopes",
		"Secrets",
		"DatabaseInstances",
		"DatabaseCatalogs",
		"SyncedDatabaseTables",
		"PostgresProjects",
		"PostgresBranches",
		"PostgresEndpoints",
		"PostgresCatalogs",
		"PostgresDatabases",
		"PostgresSyncedTables",
		"ZeroOpsAgents",
	}

	diags := bundle.ApplySeq(t.Context(), b, ApplyTargetMode(), ApplyPresets())
	require.NoError(t, diags.Error())

	resources := reflect.ValueOf(b.Config.Resources)
	for i := range resources.NumField() {
		field := resources.Field(i)
		if field.Kind() != reflect.Map {
			continue
		}
		resourceType := resources.Type().Field(i).Name
		if slices.Contains(notUserNamed, resourceType) {
			continue
		}
		for _, key := range field.MapKeys() {
			resource := field.MapIndex(key)
			nameField := resource.Elem().FieldByName("Name")
			if !nameField.IsValid() || nameField.Kind() != reflect.String {
				continue
			}

			if slices.Contains(notRenamedFields, resource.Type()) {
				assert.NotContains(t, nameField.String(), "dev", "process_target_mode should not rename '%s' in '%s'", key, resourceType)
			} else {
				assert.Contains(t, nameField.String(), "dev", "process_target_mode should rename '%s' in '%s'", key, resourceType)
			}
		}
	}
}

func TestDisableLocking(t *testing.T) {
	ctx := t.Context()
	b := mockBundle(config.Development)

	diags := bundle.ApplySeq(ctx, b, ApplyTargetMode())
	require.NoError(t, diags.Error())

	assert.False(t, b.Config.Bundle.Deployment.Lock.IsEnabled())
}

func TestDisableLockingDisabled(t *testing.T) {
	ctx := t.Context()
	b := mockBundle(config.Development)
	explicitlyEnabled := true
	b.Config.Bundle.Deployment.Lock.Enabled = &explicitlyEnabled

	diags := bundle.ApplySeq(ctx, b, ApplyTargetMode())
	require.NoError(t, diags.Error())
	assert.True(t, b.Config.Bundle.Deployment.Lock.IsEnabled(), "Deployment lock should remain enabled in development mode when explicitly enabled")
}

func TestPrefixAlreadySet(t *testing.T) {
	b := mockBundle(config.Development)
	b.Config.Presets.NamePrefix = "custom_lennart_deploy_"

	diags := bundle.ApplySeq(t.Context(), b, ApplyTargetMode(), ApplyPresets())
	require.NoError(t, diags.Error())

	assert.Equal(t, "custom_lennart_deploy_job1", b.Config.Resources.Jobs["job1"].Name)
}

func TestTagsAlreadySet(t *testing.T) {
	b := mockBundle(config.Development)
	b.Config.Presets.Tags = map[string]string{
		"custom": "tag",
		"dev":    "foo",
	}

	diags := bundle.ApplySeq(t.Context(), b, ApplyTargetMode(), ApplyPresets())
	require.NoError(t, diags.Error())

	assert.Equal(t, "tag", b.Config.Resources.Jobs["job1"].Tags["custom"])
	assert.Equal(t, "foo", b.Config.Resources.Jobs["job1"].Tags["dev"])
}

func TestTagsNil(t *testing.T) {
	b := mockBundle(config.Development)
	b.Config.Presets.Tags = nil

	diags := bundle.ApplySeq(t.Context(), b, ApplyTargetMode(), ApplyPresets())
	require.NoError(t, diags.Error())

	assert.Equal(t, "lennart", b.Config.Resources.Jobs["job2"].Tags["dev"])
}

func TestTagsEmptySet(t *testing.T) {
	b := mockBundle(config.Development)
	b.Config.Presets.Tags = map[string]string{}

	diags := bundle.ApplySeq(t.Context(), b, ApplyTargetMode(), ApplyPresets())
	require.NoError(t, diags.Error())

	assert.Equal(t, "lennart", b.Config.Resources.Jobs["job2"].Tags["dev"])
}

func TestJobsMaxConcurrentRunsAlreadySet(t *testing.T) {
	b := mockBundle(config.Development)
	b.Config.Presets.JobsMaxConcurrentRuns = 10

	diags := bundle.ApplySeq(t.Context(), b, ApplyTargetMode(), ApplyPresets())
	require.NoError(t, diags.Error())

	assert.Equal(t, 10, b.Config.Resources.Jobs["job1"].MaxConcurrentRuns)
}

func TestJobsMaxConcurrentRunsDisabled(t *testing.T) {
	b := mockBundle(config.Development)
	b.Config.Presets.JobsMaxConcurrentRuns = 1

	diags := bundle.ApplySeq(t.Context(), b, ApplyTargetMode(), ApplyPresets())
	require.NoError(t, diags.Error())

	assert.Equal(t, 1, b.Config.Resources.Jobs["job1"].MaxConcurrentRuns)
}

func TestPipelinesDevelopmentDisabled(t *testing.T) {
	b := mockBundle(config.Development)
	notEnabled := false
	b.Config.Presets.PipelinesDevelopment = &notEnabled

	diags := bundle.ApplySeq(t.Context(), b, ApplyTargetMode(), ApplyPresets())
	require.NoError(t, diags.Error())

	assert.False(t, b.Config.Resources.Pipelines["pipeline1"].Development) //nolint:staticcheck // SA1019: pipeline development is deprecated in the SDK but remains a supported bundle config field
}
