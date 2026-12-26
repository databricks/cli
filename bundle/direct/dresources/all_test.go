package dresources

import (
	"context"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/libs/snapshot"
	"github.com/databricks/cli/libs/structs/structaccess"
	"github.com/databricks/cli/libs/structs/structdiff"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/cli/libs/structs/structwalk"
	"github.com/databricks/cli/libs/testserver"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/common/types/duration"
	"github.com/databricks/databricks-sdk-go/service/apps"
	"github.com/databricks/databricks-sdk-go/service/catalog"
	"github.com/databricks/databricks-sdk-go/service/compute"
	"github.com/databricks/databricks-sdk-go/service/dashboards"
	"github.com/databricks/databricks-sdk-go/service/database"
	"github.com/databricks/databricks-sdk-go/service/dataquality"
	"github.com/databricks/databricks-sdk-go/service/genieagents"
	"github.com/databricks/databricks-sdk-go/service/jobs"
	"github.com/databricks/databricks-sdk-go/service/ml"
	"github.com/databricks/databricks-sdk-go/service/pipelines"
	"github.com/databricks/databricks-sdk-go/service/postgres"
	"github.com/databricks/databricks-sdk-go/service/serving"
	"github.com/databricks/databricks-sdk-go/service/sql"
	"github.com/databricks/databricks-sdk-go/service/vectorsearch"
	"github.com/databricks/databricks-sdk-go/service/workspace"
	"github.com/databricks/databricks-sdk-go/service/zeroops"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var testConfig map[string]any = map[string]any{
	// Deployment history stamps every job and pipeline with its deployment and version, which
	// create recovery looks for.
	"jobs": &resources.Job{
		Name: "myjob",
		Deployment: &jobs.JobDeployment{
			Kind:         jobs.JobDeploymentKindBundle,
			DeploymentId: "1001",
			VersionId:    "7",
		},
	},

	"pipelines": &resources.Pipeline{
		Name: "mypipeline",
		Deployment: &pipelines.PipelineDeployment{
			Kind:         pipelines.DeploymentKindBundle,
			DeploymentId: "1001",
			VersionId:    "7",
		},
	},

	"apps": &resources.App{
		Name: "myapp",
	},

	"catalogs": &resources.Catalog{
		Name:    "mycatalog",
		Comment: "Test catalog",
		// Note: EnablePredictiveOptimization cannot be set during creation,
		// only during updates. It is not included in the test config.
		// IsolationMode has the same restriction but is applied by DoCreate with a
		// follow-up update, so it is set here to cover that path.
		IsolationMode: catalog.CatalogIsolationModeIsolated,
	},

	"external_locations": &resources.ExternalLocation{
		Name:           "myexternallocation",
		Url:            "s3://mybucket/mypath",
		CredentialName: "mycredential",
		Comment:        "Test external location",
	},

	"schemas": &resources.Schema{
		CatalogName: "main",
		Name:        "myschema",
		Comment:     "Test schema",
	},

	"volumes": &resources.Volume{
		CatalogName: "main",
		SchemaName:  "myschema",
		Name:        "myvolume",
		Comment:     "Test volume",
	},

	"cluster_policies": &resources.ClusterPolicy{
		Name: "my-cluster-policy",
	},

	"database_instances": &resources.DatabaseInstance{
		Name: "mydbinstance",
	},

	"instance_pools": &resources.InstancePool{
		InstancePoolName: "my-instance-pool",
		NodeTypeId:       "i3.xlarge",
	},

	"synced_database_tables": &resources.SyncedDatabaseTable{
		Name: "main.myschema.my_synced_table",
	},

	"model_services": &resources.ModelService{
		Parent:         "schemas/main.default",
		ModelServiceId: "my_model_service",
		Comment:        "Test model service",
	},

	"mcp_services": &resources.McpService{
		Parent:       "schemas/main.default",
		McpServiceId: "my_mcp_service",
		Comment:      "Test mcp service",
	},

	"model_provider_services": &resources.ModelProviderService{
		Parent:                 "schemas/main.default",
		ModelProviderServiceId: "my_model_provider_service",
		Comment:                "Test model provider service",
	},

	"registered_models": &resources.RegisteredModel{
		Name:            "my_registered_model",
		Comment:         "Test registered model",
		CatalogName:     "main",
		SchemaName:      "default",
		StorageLocation: "s3://my-bucket/my-path",
	},

	"features": &resources.Feature{
		FullName:    "main.default.my_feature",
		Description: "Test feature",
		Source: ml.DataSource{
			DeltaTableSource: &ml.DeltaTableSource{
				FullName: "main.default.my_source",
			},
		},
		Function: ml.Function{
			ColumnSelection: &ml.ColumnSelection{Column: "amount"},
		},
		Entities:         []ml.EntityColumn{{Name: "id"}},
		TimeseriesColumn: &ml.TimeseriesColumn{Name: "ts"},
	},

	// A feature materialized to both an offline table and one online store: the two members
	// share a feature name, so they exercise the member key's online-store discriminator.
	"materialization_sets": &resources.MaterializationSet{
		MaterializedFeatures: []ml.MaterializedFeature{
			{
				FeatureName:         "main.default.my_feature",
				CronScheduleTrigger: &ml.CronSchedule{CronExpression: "0 0 * * * ?"},
				OfflineStoreConfig: &ml.OfflineStoreConfig{
					CatalogName:     "main",
					SchemaName:      "default",
					TableNamePrefix: "offline",
				},
			},
			{
				FeatureName:         "main.default.my_feature",
				CronScheduleTrigger: &ml.CronSchedule{CronExpression: "0 0 * * * ?"},
				OnlineStoreConfig: &ml.OnlineStoreConfig{
					CatalogName:     "main",
					SchemaName:      "default",
					OnlineStoreName: "my_store",
				},
			},
		},
	},

	// The fake accepts a declarative feature alongside lookups and functions, which the real API
	// rejects.
	"feature_specs": &resources.FeatureSpec{
		Name: "main.default.my_feature_spec",
		Features: []ml.Features{
			{FeatureLookup: &ml.FeatureLookup{
				Table:               "main.default.my_table",
				LookupKeys:          []string{"id"},
				TimestampLookupKeys: []string{"ts"},
				LookbackWindow:      duration.New(time.Hour),
				FeatureNames:        []string{"amount", "country"},
				RenameOutputs:       []ml.RenameOutput{{Feature: "amount", Output: "total_amount"}},
				DefaultValues:       []ml.DefaultValue{{Feature: "country", DefaultValue: "unknown"}},
			}},
			{FeatureFunction: &ml.FeatureFunction{
				Udf:           "main.default.my_udf",
				Output:        "score",
				InputBindings: []ml.FeatureFunctionInputBinding{{Parameter: "x", BoundFeature: "amount"}},
			}},
			{DeclarativeFeature: &ml.DeclarativeFeature{Feature: "main.default.my_feature"}},
		},
		ExcludeColumns:       []string{"country"},
		ExtraPipRequirements: &ml.PipRequirements{Requirements: []string{"numpy==2.1.0"}},
	},

	"experiments": &resources.MlflowExperiment{
		Name: "my-experiment",
		Tags: []ml.ExperimentTag{
			{
				Key:   "my-tag",
				Value: "my-value",
			},
		},
		ArtifactLocation: "s3://my-bucket/my-experiment",
	},

	"models": &resources.MlflowModel{
		Name:        "my_mlflow_model",
		Description: "my_mlflow_model_description",
		Tags: []ml.ModelTag{
			{
				Key:   "k1",
				Value: "v1",
			},
		},
	},

	"secrets": &resources.Secret{
		CatalogName: "main",
		SchemaName:  "default",
		Name:        "my_secret",
		Value:       "my_secret_value",
		Comment:     "Test secret",
	},

	"secret_scopes": &resources.SecretScope{
		Name:        "my_secret_scope",
		BackendType: workspace.ScopeBackendTypeAzureKeyvault,
		Permissions: []resources.SecretScopePermission{
			{
				Level:    resources.SecretScopePermissionLevelManage,
				UserName: "user@example.com",
			},
		},
		KeyvaultMetadata: &workspace.AzureKeyVaultSecretScopeMetadata{
			DnsName:    "https://my-keyvault.vault.azure.net/",
			ResourceId: "my-keyvault-resource-id",
		},
	},

	"model_serving_endpoints": &resources.ModelServingEndpoint{
		Name: "my-endpoint",
		Config: &serving.EndpointCoreConfigInput{
			Name: "my-endpoint",
			//nolint:staticcheck // SA1019: deprecated AutoCaptureConfigInput kept for bundle config compatibility
			AutoCaptureConfig: &serving.AutoCaptureConfigInput{
				CatalogName:     "main",
				SchemaName:      "myschema",
				TableNamePrefix: "my_table",
				Enabled:         true,
				ForceSendFields: nil,
			},
			ServedModels: nil,
			ServedEntities: []serving.ServedEntityInput{
				{
					EntityName:                "entity-name",
					EntityVersion:             "1",
					WorkloadSize:              "Small",
					ScaleToZeroEnabled:        true,
					WorkloadType:              serving.ServingModelWorkloadTypeCpu,
					EnvironmentVars:           map[string]string{"key": "value"},
					InstanceProfileArn:        "arn:aws:iam::123456789012:instance-profile/my-instance-profile",
					MaxProvisionedConcurrency: 10,
					MaxProvisionedThroughput:  100,
					MinProvisionedConcurrency: 1,
					MinProvisionedThroughput:  10,
					Name:                      "entity-name",
					ProvisionedModelUnits:     100,
					ExternalModel:             nil,
					ForceSendFields:           nil,
				},
			},
			TrafficConfig: &serving.TrafficConfig{
				Routes: []serving.Route{
					{
						ServedModelName:   "model-name-1",
						TrafficPercentage: 100,
					},
				},
			},
		},
	},

	"postgres_projects": &resources.PostgresProject{
		ProjectId:   "test-project",
		DisplayName: "Test Project",
		PgVersion:   16,
	},

	"postgres_catalogs": &resources.PostgresCatalog{
		CatalogId: "test_catalog",
	},

	"postgres_synced_tables": &resources.PostgresSyncedTable{
		SyncedTableId: "main.public.trips_synced",
	},

	"alerts": &resources.Alert{
		DisplayName: "my-alert",
		QueryText:   "SELECT 1",
		WarehouseId: "test-warehouse-id",
		Schedule: sql.CronSchedule{
			QuartzCronSchedule: "0 0 12 * * ?",
			TimezoneId:         "UTC",
		},
		Evaluation: sql.AlertV2Evaluation{
			ComparisonOperator: sql.ComparisonOperatorGreaterThan,
			Source: sql.AlertV2OperandColumn{
				Name: "column1",
			},
			Threshold: &sql.AlertV2Operand{
				Column: &sql.AlertV2OperandColumn{
					Name: "column2",
				},
			},
		},
	},

	"quality_monitors": &resources.QualityMonitor{
		TableName:        "main.myschema.mytable",
		AssetsDir:        "/Workspace/Users/user@example.com/assets",
		OutputSchemaName: "main.myschema",
	},

	"data_quality_monitors": &resources.DataQualityMonitor{
		ObjectType: "table",
		ObjectId:   "11111111-2222-3333-4444-555555555555",
		DataProfilingConfig: &dataquality.DataProfilingConfig{
			AssetsDir:      "/Workspace/Users/user@example.com/assets",
			OutputSchemaId: "66666666-7777-8888-9999-000000000000",
			Snapshot:       &dataquality.SnapshotConfig{},
		},
	},

	"dashboards": &resources.Dashboard{
		DisplayName:         "my-dashboard",
		ParentPath:          "/Workspace/Users/user@example.com",
		WarehouseId:         "test-warehouse-id",
		SerializedDashboard: `{"pages":[{"name":"page1","displayName":"Page 1","pageType":"PAGE_TYPE_CANVAS"}]}`,

		DatasetCatalog: "main",
		DatasetSchema:  "myschema",
	},

	"genie_spaces": &resources.GenieSpace{
		Title:           "my-genie-space",
		WarehouseId:     "test-warehouse-id",
		ParentPath:      "/Workspace/Users/user@example.com",
		SerializedSpace: "{}",
	},

	"genie_agents": &resources.GenieAgent{
		GenieAgentId: "01f0a1b2c3d4e5f60718293a4b5c6d7e",
		DisplayName:  "my-genie-agent",
		Description:  "Test genie agent",
		WarehouseId:  "test-warehouse-id",
		ParentPath:   "/Workspace/Users/user@example.com",
		Definition: genieagents.GenieAgentDefinition{
			Config: &genieagents.GenieAgentConfig{
				SampleQuestions: []genieagents.GenieAgentSampleQuestion{
					{Id: "01f0a1b2c3d4e5f60718293a4b5c6d7e", Question: "What was the average trip distance last month?"},
				},
			},
			Resources: &genieagents.GenieAgentResources{
				Tables: []genieagents.GenieAgentTable{
					{Identifier: "samples.nyctaxi.trips", Description: "NYC taxi trip records"},
				},
				SqlFunctions: []genieagents.GenieAgentSqlFunction{
					{Id: "01f0a1b2c3d4e5f60718293a4b5c6d70", Identifier: "main.default.trip_distance"},
				},
			},
			Instructions: &genieagents.GenieAgentInstructions{
				TextInstruction: &genieagents.GenieAgentTextInstruction{
					Id: "01f0a1b2c3d4e5f60718293a4b5c6d7f", Content: "Report average trip distance.",
				},
			},
		},
	},

	"zero_ops_agents": &resources.ZeroOpsAgent{
		ZeroOpsAgentId: "my-zero-ops-agent",
		DisplayName:    "my-zero-ops-agent",
		Description:    "Test ZeroOps agent",
		AutomaticMaintenance: &zeroops.ZeroOpsAgentAutomaticMaintenance{
			Mode: zeroops.ZeroOpsAgentAutomaticMaintenanceModeNoAutomaticMaintenance,
		},
		RunAs:       &zeroops.ExecutionIdentity{UserName: testserver.TestUser.UserName},
		PauseStatus: zeroops.ZeroOpsAgentPauseStatusPaused,
		Scope: &zeroops.ZeroOpsAgentScope{
			Include: []zeroops.IncludeAssetSelector{
				{JobId: "123"},
				{Tag: &zeroops.TagSelector{Key: "team", Value: "data"}},
				{Owner: &zeroops.OwnerSelector{UserName: "owner@example.com"}},
				{RunAs: &zeroops.RunAsSelector{UserName: "runner@example.com"}},
				{AllAccessible: &zeroops.AllAccessibleSelector{ResourceTypes: []zeroops.AllAccessibleSelectorResourceType{zeroops.AllAccessibleSelectorResourceTypeJob}}},
				{Schema: "main.default"},
			},
			Exclude: []zeroops.ExcludeAssetSelector{{JobId: "456"}},
		},
		CustomInstructionsPath: "/Workspace/Users/user@example.com/instructions.md",
		Notifications: []zeroops.EventSubscription{{
			EventType: zeroops.NotificationEventTypeZeroOpsNewInsight,
			Receivers: []zeroops.Receiver{{DestinationId: "11111111-1111-4111-8111-111111111111"}},
		}},
	},

	"vector_search_endpoints": &resources.VectorSearchEndpoint{
		Name:         "my-endpoint",
		EndpointType: vectorsearch.EndpointTypeStandard,
	},

	"vector_search_indexes": &resources.VectorSearchIndex{
		Name:         "main.default.my_index",
		EndpointName: "my-index-endpoint",
		PrimaryKey:   "id",
		IndexType:    vectorsearch.VectorIndexTypeDeltaSync,
		DeltaSyncIndexSpec: &vectorsearch.DeltaSyncVectorIndexSpecRequest{
			SourceTable:  "main.default.source_table",
			PipelineType: vectorsearch.PipelineTypeTriggered,
		},
		Grants: []catalog.PrivilegeAssignment{{
			Principal:  "user@example.com",
			Privileges: []catalog.Privilege{catalog.PrivilegeSelect},
		}},
	},

	"internal_immutable_snapshots": &resources.Snapshot{
		RemoteRoot: "/Workspace/Users/" + testserver.SnapshotRootUUID + "/.snapshots",
		BundleID:   "test-bundle-id",
		ACL:        []snapshot.ACLEntry{{UserName: "user@example.com", PermissionLevel: "CAN_READ"}},
	},
}

type prepareWorkspace func(ctx context.Context, client *databricks.WorkspaceClient) (any, error)

// some resource require other resources to exist
var testDeps = map[string]prepareWorkspace{
	"database_catalogs": func(ctx context.Context, client *databricks.WorkspaceClient) (any, error) {
		_, err := client.Database.CreateDatabaseInstance(ctx, database.CreateDatabaseInstanceRequest{
			DatabaseInstance: database.DatabaseInstance{
				Name: "mydbinstance1",
			},
		})

		return &resources.DatabaseCatalog{
			Name:                 "mydbcatalog",
			DatabaseInstanceName: "mydbinstance1",
		}, err
	},

	"vector_search_indexes": func(ctx context.Context, client *databricks.WorkspaceClient) (any, error) {
		_, err := client.VectorSearchEndpoints.CreateEndpoint(ctx, vectorsearch.CreateEndpoint{
			Name:         "my-index-endpoint",
			EndpointType: vectorsearch.EndpointTypeStandard,
		})
		if err != nil {
			return nil, err
		}

		return testConfig["vector_search_indexes"], nil
	},

	"job_runs": func(ctx context.Context, client *databricks.WorkspaceClient) (any, error) {
		// A run can only be triggered against an existing job, so create one first.
		resp, err := client.Jobs.Create(ctx, jobs.CreateJob{
			Name: "job-for-run",
			Tasks: []jobs.Task{
				{
					TaskKey: "t",
					NotebookTask: &jobs.NotebookTask{
						NotebookPath: "/Workspace/Users/user@example.com/notebook",
					},
				},
			},
		})
		if err != nil {
			return nil, err
		}

		return &resources.JobRun{
			JobId: resp.JobId,
		}, nil
	},

	"jobs.permissions": func(ctx context.Context, client *databricks.WorkspaceClient) (any, error) {
		resp, err := client.Jobs.Create(ctx, jobs.CreateJob{
			Name: "job-permissions",
			Tasks: []jobs.Task{
				{
					TaskKey: "t",
					NotebookTask: &jobs.NotebookTask{
						NotebookPath: "/Workspace/Users/user@example.com/notebook",
					},
				},
			},
		})
		if err != nil {
			return nil, err
		}

		return &PermissionsState{
			ObjectID: "/jobs/" + strconv.FormatInt(resp.JobId, 10),
			EmbeddedSlice: []StatePermission{{
				Level:    "IS_OWNER",
				UserName: "user@example.com",
			}},
		}, nil
	},

	"pipelines.permissions": func(ctx context.Context, client *databricks.WorkspaceClient) (any, error) {
		resp, err := client.Pipelines.Create(ctx, pipelines.CreatePipeline{
			Name: "pipeline-permissions",
		})
		if err != nil {
			return nil, err
		}

		return &PermissionsState{
			ObjectID: "/pipelines/" + resp.PipelineId,
			EmbeddedSlice: []StatePermission{{
				// Pipelines require exactly one owner, like jobs.
				Level:    "IS_OWNER",
				UserName: "user@example.com",
			}},
		}, nil
	},

	"models.permissions": func(ctx context.Context, client *databricks.WorkspaceClient) (any, error) {
		resp, err := client.ModelRegistry.CreateModel(ctx, ml.CreateModelRequest{
			Name:        "model-permissions",
			Description: "model for permissions testing",
		})
		if err != nil {
			return nil, err
		}

		return &PermissionsState{
			ObjectID: "/registered-models/" + resp.RegisteredModel.Name,
			EmbeddedSlice: []StatePermission{{
				Level:    "CAN_MANAGE",
				UserName: "user@example.com",
			}},
		}, nil
	},

	"experiments.permissions": func(ctx context.Context, client *databricks.WorkspaceClient) (any, error) {
		resp, err := client.Experiments.CreateExperiment(ctx, ml.CreateExperiment{
			Name: "experiment-permissions",
		})
		if err != nil {
			return nil, err
		}

		return &PermissionsState{
			ObjectID: "/experiments/" + resp.ExperimentId,
			EmbeddedSlice: []StatePermission{{
				Level:    "CAN_MANAGE",
				UserName: "user@example.com",
			}},
		}, nil
	},

	"clusters.permissions": func(ctx context.Context, client *databricks.WorkspaceClient) (any, error) {
		return &PermissionsState{
			ObjectID: "/clusters/cluster-permissions",
			EmbeddedSlice: []StatePermission{{
				Level:    "CAN_MANAGE",
				UserName: "user@example.com",
			}},
		}, nil
	},

	"cluster_policies.permissions": func(ctx context.Context, client *databricks.WorkspaceClient) (any, error) {
		return &PermissionsState{
			ObjectID: "/cluster-policies/cluster-policy-permissions",
			EmbeddedSlice: []StatePermission{{
				Level:    "CAN_USE",
				UserName: "user@example.com",
			}},
		}, nil
	},

	"instance_pools.permissions": func(ctx context.Context, client *databricks.WorkspaceClient) (any, error) {
		pool, err := client.InstancePools.Create(ctx, compute.CreateInstancePool{
			InstancePoolName: "pool-permissions",
			NodeTypeId:       "i3.xlarge",
		})
		if err != nil {
			return nil, err
		}

		return &PermissionsState{
			ObjectID: "/instance-pools/" + pool.InstancePoolId,
			EmbeddedSlice: []StatePermission{{
				Level:    "CAN_MANAGE",
				UserName: "user@example.com",
			}},
		}, nil
	},

	"apps.permissions": func(ctx context.Context, client *databricks.WorkspaceClient) (any, error) {
		waiter, err := client.Apps.Create(ctx, apps.CreateAppRequest{
			App: apps.App{
				Name: "app-permissions",
			},
		})
		if err != nil {
			return nil, err
		}

		return &PermissionsState{
			ObjectID: "/apps/" + waiter.Response.Name,
			EmbeddedSlice: []StatePermission{{
				Level:    "CAN_MANAGE",
				UserName: "user@example.com",
			}},
		}, nil
	},

	"sql_warehouses.permissions": func(ctx context.Context, client *databricks.WorkspaceClient) (any, error) {
		waiter, err := client.Warehouses.Create(ctx, sql.CreateWarehouseRequest{
			Name: "warehouse-permissions",
		})
		if err != nil {
			return nil, err
		}

		return &PermissionsState{
			ObjectID: "/sql/warehouses/" + waiter.Id,
			EmbeddedSlice: []StatePermission{{
				Level:    "CAN_MANAGE",
				UserName: "user@example.com",
			}},
		}, nil
	},

	"database_instances.permissions": func(ctx context.Context, client *databricks.WorkspaceClient) (any, error) {
		waiter, err := client.Database.CreateDatabaseInstance(ctx, database.CreateDatabaseInstanceRequest{
			DatabaseInstance: database.DatabaseInstance{
				Name: "dbinstance-permissions",
			},
		})
		if err != nil {
			return nil, err
		}

		return &PermissionsState{
			ObjectID: "/database-instances/" + waiter.Response.Name,
			EmbeddedSlice: []StatePermission{{
				Level:    "CAN_MANAGE",
				UserName: "user@example.com",
			}},
		}, nil
	},

	"postgres_projects.permissions": func(ctx context.Context, client *databricks.WorkspaceClient) (any, error) {
		const projectID = "permissions-project"
		waiter, err := client.Postgres.CreateProject(ctx, postgres.CreateProjectRequest{
			ProjectId: projectID,
		})
		if err != nil {
			return nil, err
		}
		if _, err := waiter.Wait(ctx); err != nil {
			return nil, err
		}

		return &PermissionsState{
			ObjectID: "/database-projects/" + projectID,
			EmbeddedSlice: []StatePermission{{
				Level:    "CAN_MANAGE",
				UserName: "user@example.com",
			}},
		}, nil
	},

	"dashboards.permissions": func(ctx context.Context, client *databricks.WorkspaceClient) (any, error) {
		parentPath := "/Workspace/Users/user@example.com"

		// Create parent directory if it doesn't exist
		err := client.Workspace.MkdirsByPath(ctx, parentPath)
		if err != nil {
			return nil, err
		}

		resp, err := client.Lakeview.Create(ctx, dashboards.CreateDashboardRequest{
			Dashboard: dashboards.Dashboard{
				DisplayName:         "dashboard-permissions",
				ParentPath:          parentPath,
				SerializedDashboard: `{"pages":[{"name":"page1","displayName":"Page 1"}]}`,
			},
		})
		if err != nil {
			return nil, err
		}

		return &PermissionsState{
			ObjectID: "/dashboards/" + resp.DashboardId,
			EmbeddedSlice: []StatePermission{{
				Level:    "CAN_MANAGE",
				UserName: "user@example.com",
			}},
		}, nil
	},

	"genie_spaces.permissions": func(ctx context.Context, client *databricks.WorkspaceClient) (any, error) {
		resp, err := client.Genie.CreateSpace(ctx, dashboards.GenieCreateSpaceRequest{
			Title:           "genie-space-permissions",
			WarehouseId:     "test-warehouse-id",
			SerializedSpace: "{}",
		})
		if err != nil {
			return nil, err
		}

		return &PermissionsState{
			ObjectID: "/genie/" + resp.SpaceId,
			EmbeddedSlice: []StatePermission{{
				Level:    "CAN_MANAGE",
				UserName: "user@example.com",
			}},
		}, nil
	},

	"genie_agents.permissions": func(ctx context.Context, client *databricks.WorkspaceClient) (any, error) {
		resp, err := client.GenieAgents.CreateGenieAgent(ctx, genieagents.CreateGenieAgentRequest{
			GenieAgent: genieagents.GenieAgent{
				DisplayName: "genie-agent-permissions",
				WarehouseId: "test-warehouse-id",
				Definition: genieagents.GenieAgentDefinition{
					Config: &genieagents.GenieAgentConfig{
						SampleQuestions: []genieagents.GenieAgentSampleQuestion{
							{Id: "01f0a1b2c3d4e5f60718293a4b5c6d7e", Question: "What were total sales?"},
						},
					},
				},
			},
		})
		if err != nil {
			return nil, err
		}

		return &PermissionsState{
			ObjectID: "/genie/" + strings.TrimPrefix(resp.Name, "agents/"),
			EmbeddedSlice: []StatePermission{{
				Level:    "CAN_MANAGE",
				UserName: "user@example.com",
			}},
		}, nil
	},

	"zero_ops_agents.permissions": func(ctx context.Context, client *databricks.WorkspaceClient) (any, error) {
		resp, err := client.ZeroOps.CreateZeroOpsAgent(ctx, zeroops.CreateZeroOpsAgentRequest{
			ZeroOpsAgent: zeroops.ZeroOpsAgent{
				DisplayName:          "zero-ops-agent-permissions",
				AutomaticMaintenance: &zeroops.ZeroOpsAgentAutomaticMaintenance{Mode: zeroops.ZeroOpsAgentAutomaticMaintenanceModeNoAutomaticMaintenance},
				RunAs:                &zeroops.ExecutionIdentity{UserName: testserver.TestUser.UserName},
			},
		})
		if err != nil {
			return nil, err
		}

		return &PermissionsState{
			ObjectID: "/zero-ops-agents/" + strings.TrimPrefix(resp.Name, resources.ZeroOpsAgentNamePrefix),
			EmbeddedSlice: []StatePermission{{
				Level:    "CAN_MANAGE_INSIGHTS",
				UserName: "user@example.com",
			}},
		}, nil
	},

	"model_serving_endpoints.permissions": func(ctx context.Context, client *databricks.WorkspaceClient) (any, error) {
		waiter, err := client.ServingEndpoints.Create(ctx, serving.CreateServingEndpoint{
			Name: "endpoint-permissions",
			Config: &serving.EndpointCoreConfigInput{
				ServedModels: []serving.ServedModelInput{
					{
						ModelName:          "model-name",
						ModelVersion:       "1",
						WorkloadSize:       "Small",
						ScaleToZeroEnabled: true,
					},
				},
			},
		})
		if err != nil {
			return nil, err
		}

		return &PermissionsState{
			ObjectID: "/serving-endpoints/" + waiter.Response.Name,
			EmbeddedSlice: []StatePermission{{
				Level:    "CAN_MANAGE",
				UserName: "user@example.com",
			}},
		}, nil
	},

	"vector_search_endpoints.permissions": func(ctx context.Context, client *databricks.WorkspaceClient) (any, error) {
		waiter, err := client.VectorSearchEndpoints.CreateEndpoint(ctx, vectorsearch.CreateEndpoint{
			Name:         "vs-endpoint-permissions",
			EndpointType: vectorsearch.EndpointTypeStandard,
		})
		if err != nil {
			return nil, err
		}

		return &PermissionsState{
			ObjectID: "/vector-search-endpoints/" + waiter.Response.Id,
			EmbeddedSlice: []StatePermission{{
				Level:    "CAN_MANAGE",
				UserName: "user@example.com",
			}},
		}, nil
	},

	"alerts.permissions": func(ctx context.Context, client *databricks.WorkspaceClient) (any, error) {
		resp, err := client.AlertsV2.CreateAlert(ctx, sql.CreateAlertV2Request{
			Alert: sql.AlertV2{
				DisplayName: "alert-permissions",
				QueryText:   "SELECT 1",
				WarehouseId: "test-warehouse-id",
				Schedule: sql.CronSchedule{
					QuartzCronSchedule: "0 0 12 * * ?",
					TimezoneId:         "UTC",
				},
				Evaluation: sql.AlertV2Evaluation{
					ComparisonOperator: sql.ComparisonOperatorGreaterThan,
					Source: sql.AlertV2OperandColumn{
						Name: "column1",
					},
				},
			},
		})
		if err != nil {
			return nil, err
		}

		return &PermissionsState{
			ObjectID: "/alertsv2/" + resp.Id,
			EmbeddedSlice: []StatePermission{{
				Level:    "CAN_MANAGE",
				UserName: "user@example.com",
			}},
		}, nil
	},

	"catalogs.grants": func(ctx context.Context, client *databricks.WorkspaceClient) (any, error) {
		return &GrantsState{
			SecurableType: "catalog",
			FullName:      "mycatalog",
			EmbeddedSlice: []catalog.PrivilegeAssignment{{
				Privileges: []catalog.Privilege{catalog.PrivilegeUseCatalog},
				Principal:  "user@example.com",
			}},
		}, nil
	},

	"external_locations.grants": func(ctx context.Context, client *databricks.WorkspaceClient) (any, error) {
		return &GrantsState{
			SecurableType: "external_location",
			FullName:      "myexternallocation",
			EmbeddedSlice: []catalog.PrivilegeAssignment{{
				Privileges: []catalog.Privilege{catalog.PrivilegeReadFiles},
				Principal:  "user@example.com",
			}},
		}, nil
	},

	"schemas.grants": func(ctx context.Context, client *databricks.WorkspaceClient) (any, error) {
		return &GrantsState{
			SecurableType: "schema",
			FullName:      "main.myschema",
			EmbeddedSlice: []catalog.PrivilegeAssignment{{
				Privileges: []catalog.Privilege{catalog.PrivilegeCreateView},
				Principal:  "user@example.com",
			}},
		}, nil
	},

	"volumes.grants": func(ctx context.Context, client *databricks.WorkspaceClient) (any, error) {
		return &GrantsState{
			SecurableType: "volume",
			FullName:      "main.myschema.myvolume",
			EmbeddedSlice: []catalog.PrivilegeAssignment{{
				Privileges: []catalog.Privilege{catalog.PrivilegeCreateView},
				Principal:  "user@example.com",
			}},
		}, nil
	},

	"registered_models.grants": func(ctx context.Context, client *databricks.WorkspaceClient) (any, error) {
		return &GrantsState{
			SecurableType: "registered-model",
			FullName:      "modelid",
			EmbeddedSlice: []catalog.PrivilegeAssignment{{
				Privileges: []catalog.Privilege{catalog.PrivilegeCreateView},
				Principal:  "user@example.com",
			}},
		}, nil
	},

	"feature_specs.grants": func(ctx context.Context, client *databricks.WorkspaceClient) (any, error) {
		return &GrantsState{
			SecurableType: "function",
			FullName:      "main.default.my_feature_spec",
			EmbeddedSlice: []catalog.PrivilegeAssignment{{
				Privileges: []catalog.Privilege{catalog.PrivilegeExecute},
				Principal:  "user@example.com",
			}},
		}, nil
	},

	"vector_search_indexes.grants": func(ctx context.Context, client *databricks.WorkspaceClient) (any, error) {
		return &GrantsState{
			SecurableType: "table",
			FullName:      "main.default.my_index",
			EmbeddedSlice: []catalog.PrivilegeAssignment{{
				Privileges: []catalog.Privilege{catalog.PrivilegeSelect},
				Principal:  "user@example.com",
			}},
		}, nil
	},

	"secrets.grants": func(ctx context.Context, client *databricks.WorkspaceClient) (any, error) {
		return &GrantsState{
			SecurableType: "secret",
			FullName:      "main.default.my_secret",
			EmbeddedSlice: []catalog.PrivilegeAssignment{{
				Privileges: []catalog.Privilege{catalog.PrivilegeSelect},
				Principal:  "user@example.com",
			}},
		}, nil
	},

	"model_services.grants": func(ctx context.Context, client *databricks.WorkspaceClient) (any, error) {
		return &GrantsState{
			SecurableType: "model_service",
			FullName:      "main.myschema.mymodelservice",
			EmbeddedSlice: []catalog.PrivilegeAssignment{{
				Privileges: []catalog.Privilege{catalog.PrivilegeApplyTag},
				Principal:  "user@example.com",
			}},
		}, nil
	},

	"mcp_services.grants": func(ctx context.Context, client *databricks.WorkspaceClient) (any, error) {
		return &GrantsState{
			SecurableType: "mcp_service",
			FullName:      "main.myschema.mymcpservice",
			EmbeddedSlice: []catalog.PrivilegeAssignment{{
				Privileges: []catalog.Privilege{catalog.PrivilegeApplyTag},
				Principal:  "user@example.com",
			}},
		}, nil
	},

	"model_provider_services.grants": func(ctx context.Context, client *databricks.WorkspaceClient) (any, error) {
		return &GrantsState{
			SecurableType: "model_provider_service",
			FullName:      "main.myschema.myproviderservice",
			EmbeddedSlice: []catalog.PrivilegeAssignment{{
				Privileges: []catalog.Privilege{catalog.PrivilegeApplyTag},
				Principal:  "user@example.com",
			}},
		}, nil
	},

	"secret_scopes.permissions": func(ctx context.Context, client *databricks.WorkspaceClient) (any, error) {
		err := client.Secrets.CreateScope(ctx, workspace.CreateScope{
			Scope:            "permissions_test_scope",
			ScopeBackendType: workspace.ScopeBackendTypeAzureKeyvault,
			BackendAzureKeyvault: &workspace.AzureKeyVaultSecretScopeMetadata{
				DnsName:    "https://my-keyvault.vault.azure.net/",
				ResourceId: "my-keyvault-resource-id",
			},
		})
		if err != nil {
			return nil, err
		}

		return &SecretScopeAclsState{
			ScopeName: "permissions_test_scope",
			Acls: []workspace.AclItem{
				{
					Principal:  "user@example.com",
					Permission: workspace.AclPermissionManage,
				},
			},
		}, nil
	},

	"postgres_branches": func(ctx context.Context, client *databricks.WorkspaceClient) (any, error) {
		// Create parent project first
		_, err := client.Postgres.CreateProject(ctx, postgres.CreateProjectRequest{
			ProjectId: "test-project-for-branch",
			Project: postgres.Project{
				Spec: &postgres.ProjectSpec{
					DisplayName: "Test Project for Branch",
					PgVersion:   16,
				},
			},
		})
		if err != nil {
			return nil, err
		}

		return &resources.PostgresBranch{
			Parent:     "projects/test-project-for-branch",
			BranchId:   "test-branch",
			BranchSpec: postgres.BranchSpec{},
		}, nil
	},

	"postgres_snapshot_schedules": func(ctx context.Context, client *databricks.WorkspaceClient) (any, error) {
		// Creating the project implicitly provisions the root "production"
		// branch, the only branch a snapshot schedule may target.
		_, err := client.Postgres.CreateProject(ctx, postgres.CreateProjectRequest{
			ProjectId: "test-project-for-snapshot-schedule",
			Project: postgres.Project{
				Spec: &postgres.ProjectSpec{
					DisplayName: "Test Project for Snapshot Schedule",
					PgVersion:   16,
				},
			},
		})
		if err != nil {
			return nil, err
		}

		return &resources.PostgresSnapshotSchedule{
			Branch: "projects/test-project-for-snapshot-schedule/branches/production",
		}, nil
	},

	"postgres_endpoints": func(ctx context.Context, client *databricks.WorkspaceClient) (any, error) {
		// Create parent project first
		_, err := client.Postgres.CreateProject(ctx, postgres.CreateProjectRequest{
			ProjectId: "test-project-for-endpoint",
			Project: postgres.Project{
				Spec: &postgres.ProjectSpec{
					DisplayName: "Test Project for Endpoint",
					PgVersion:   16,
				},
			},
		})
		if err != nil {
			return nil, err
		}

		// Create parent branch
		_, err = client.Postgres.CreateBranch(ctx, postgres.CreateBranchRequest{
			Parent:   "projects/test-project-for-endpoint",
			BranchId: "test-branch-for-endpoint",
			Branch:   postgres.Branch{},
		})
		if err != nil {
			return nil, err
		}

		return &resources.PostgresEndpoint{
			Parent:       "projects/test-project-for-endpoint/branches/test-branch-for-endpoint",
			EndpointId:   "test-endpoint",
			EndpointType: postgres.EndpointTypeEndpointTypeReadWrite,
		}, nil
	},

	"postgres_databases": func(ctx context.Context, client *databricks.WorkspaceClient) (any, error) {
		// Create parent project first
		_, err := client.Postgres.CreateProject(ctx, postgres.CreateProjectRequest{
			ProjectId: "test-project-for-database",
			Project: postgres.Project{
				Spec: &postgres.ProjectSpec{
					DisplayName: "Test Project for Database",
					PgVersion:   16,
				},
			},
		})
		if err != nil {
			return nil, err
		}

		// Create parent branch
		_, err = client.Postgres.CreateBranch(ctx, postgres.CreateBranchRequest{
			Parent:   "projects/test-project-for-database",
			BranchId: "test-branch-for-database",
			Branch:   postgres.Branch{},
		})
		if err != nil {
			return nil, err
		}

		return &resources.PostgresDatabase{
			Parent:           "projects/test-project-for-database/branches/test-branch-for-database",
			DatabaseId:       "test-database",
			PostgresDatabase: "app_db",
			Role:             "projects/test-project-for-database/branches/test-branch-for-database/roles/owner",
		}, nil
	},

	"postgres_data_apis": func(ctx context.Context, client *databricks.WorkspaceClient) (any, error) {
		// Creating the project implicitly provisions the "production" branch and
		// its primary read-write endpoint, which the Data API requires.
		_, err := client.Postgres.CreateProject(ctx, postgres.CreateProjectRequest{
			ProjectId: "test-project-for-data-api",
			Project: postgres.Project{
				Spec: &postgres.ProjectSpec{
					DisplayName: "Test Project for Data API",
					PgVersion:   16,
				},
			},
		})
		if err != nil {
			return nil, err
		}

		waiter, err := client.Postgres.CreateDatabase(ctx, postgres.CreateDatabaseRequest{
			Parent:     "projects/test-project-for-data-api/branches/production",
			DatabaseId: "test-database",
			Database: postgres.Database{
				Spec: &postgres.DatabaseDatabaseSpec{
					PostgresDatabase: "app_db",
					Role:             "projects/test-project-for-data-api/branches/production/roles/owner",
				},
			},
		})
		if err != nil {
			return nil, err
		}
		database, err := waiter.Wait(ctx)
		if err != nil {
			return nil, err
		}

		return &resources.PostgresDataApi{
			Parent:    database.Name,
			DbSchemas: []string{"public"},
		}, nil
	},

	"postgres_roles": func(ctx context.Context, client *databricks.WorkspaceClient) (any, error) {
		// Create parent project first
		_, err := client.Postgres.CreateProject(ctx, postgres.CreateProjectRequest{
			ProjectId: "test-project-for-role",
			Project: postgres.Project{
				Spec: &postgres.ProjectSpec{
					DisplayName: "Test Project for Role",
					PgVersion:   16,
				},
			},
		})
		if err != nil {
			return nil, err
		}

		// Create parent branch
		_, err = client.Postgres.CreateBranch(ctx, postgres.CreateBranchRequest{
			Parent:   "projects/test-project-for-role",
			BranchId: "test-branch-for-role",
			Branch:   postgres.Branch{},
		})
		if err != nil {
			return nil, err
		}

		return &resources.PostgresRole{
			Parent:       "projects/test-project-for-role/branches/test-branch-for-role",
			RoleId:       "test-role",
			PostgresRole: "test_role",
		}, nil
	},
}

func TestAll(t *testing.T) {
	_, client := setupTestServerClient(t)

	for resourceType, resource := range SupportedResources {
		t.Run(resourceType, func(t *testing.T) {
			adapter, err := NewAdapter(resource, resourceType, client)
			require.NoError(t, err)
			require.NotNil(t, adapter)

			testCRUD(t, resourceType, adapter, client)
		})
	}

	m, err := InitAll(client)
	require.NoError(t, err)
	require.Len(t, m, len(SupportedResources))
}

func TestRequireEtagRequiresEtagReader(t *testing.T) {
	_, err := NewAdapter((*ResourceJob)(nil), "dashboards", nil)
	assert.EqualError(t, err, "require_etag: DoReadEtag method not found")
}

// testIgnoreFilter encapsulates the logic for filtering fields based on ignore_remote_changes config.
type testIgnoreFilter struct {
	ignoreFields   map[string]bool
	ignorePatterns []*structpath.PatternNode
	adapter        *Adapter
}

// newTestIgnoreFilter creates a filter from the adapter's resource configs.
// It also ignores fields that exist in StateType but not in RemoteType, because
// those are automatically suppressed by the planner (reason: missing_in_remote)
// and RemapState cannot populate them from remote state.
func newTestIgnoreFilter(adapter *Adapter, group string) *testIgnoreFilter {
	ignoreFields := make(map[string]bool)
	var ignorePatterns []*structpath.PatternNode
	for _, cfg := range []*ResourceLifecycleConfig{adapter.ResourceConfig(), adapter.GeneratedResourceConfig()} {
		if cfg == nil {
			continue
		}
		for _, p := range cfg.IgnoreRemoteChanges {
			ignoreFields[p.Field.String()] = true
			if group == "materialization_sets" {
				ignorePatterns = append(ignorePatterns, p.Field)
			}
		}
	}
	// Auto-include fields present in StateType but absent from RemoteType.
	_ = structwalk.WalkType(adapter.StateType(), func(path *structpath.PatternNode, typ reflect.Type, field *reflect.StructField) bool {
		if path.IsRoot() {
			return true
		}
		if structaccess.ValidatePattern(adapter.RemoteType(), path) != nil {
			ignoreFields[path.String()] = true
			return false
		}
		return true
	})
	return &testIgnoreFilter{ignoreFields: ignoreFields, ignorePatterns: ignorePatterns, adapter: adapter}
}

// shouldIgnore returns true if the field at the given path should be ignored.
func (f *testIgnoreFilter) shouldIgnore(path string) bool {
	if f.ignoreFields[path] {
		return true
	}
	// Check if this is a nested field under an ignored top-level field
	topLevelField := path
	if prefix, _, ok := strings.Cut(path, "."); ok {
		topLevelField = prefix
	}

	parts := strings.Split(topLevelField, "[")
	if len(parts) > 1 {
		topLevelField = parts[0]
	}

	if f.ignoreFields[topLevelField] {
		return true
	}

	// Pattern rules are collected for materialization_sets alone, so this loop is empty for every
	// other resource. A rule inside a slice (foo[*].bar) never matches the indexed path a walk
	// produces (foo[0].bar); jobs, apps and database_instances carry such rules too, so widening
	// the comparison to them is its own change.
	parsed, err := structpath.ParsePath(path)
	if err != nil {
		return false
	}
	return slices.ContainsFunc(f.ignorePatterns, parsed.HasPatternPrefix)
}

// filterChanges returns only the changes that should not be ignored.
// It also filters out the "updated_at" timestamp field.
func (f *testIgnoreFilter) filterChanges(changes []structdiff.Change) []structdiff.Change {
	var relevantChanges []structdiff.Change
	for _, change := range changes {
		fieldName := change.Path.String()
		if !f.shouldIgnore(fieldName) {
			relevantChanges = append(relevantChanges, change)
		}
	}
	return relevantChanges
}

// requireEqual compares two structs and fails the test if there are differences
// that are not in the ignore_remote_changes list.
func (f *testIgnoreFilter) requireEqual(t *testing.T, expected, actual any, msgAndArgs ...any) {
	changes, err := structdiff.GetStructDiff(expected, actual, nil)
	require.NoError(t, err)
	relevantChanges := f.filterChanges(changes)
	require.Empty(t, relevantChanges, msgAndArgs...)
}

// prepareTestState creates the resources group depends on and returns the state DoCreate takes,
// built from the group's fixture in testDeps or testConfig.
func prepareTestState(t *testing.T, group string, adapter *Adapter, client *databricks.WorkspaceClient) any {
	var inputConfig any
	var err error

	prepDeps, hasDeps := testDeps[group]
	if hasDeps {
		inputConfig, err = prepDeps(t.Context(), client)
		require.NoError(t, err)
	} else {
		var ok bool
		inputConfig, ok = testConfig[group]

		if ok {
			// For permissions, PrepareState accepts any, so skip strict type check
			if adapter.InputConfigType().String() != "interface {}" {
				require.Equal(t, adapter.InputConfigType().String(), reflect.TypeOf(inputConfig).String())
			}
		} else {
			inputConfig = reflect.New(adapter.InputConfigType().Elem()).Interface()
		}
	}

	newState, err := adapter.PrepareState(inputConfig)
	require.NoError(t, err, "PrepareState failed")

	// The snapshot is content-addressed: DoCreate reads a zip from disk and the server
	// returns a path derived from that zip's hash. The generic fixture has no ZipPath, so
	// stage a real zip and align RelativePath/FullPath with its hash; otherwise the
	// create→read round-trip compares a fixture path against a hash-derived remote path
	// and fails. This is inherent to content-addressed resources, not a missing hook.
	if ss, ok := newState.(*SnapshotState); ok {
		snap := inputConfig.(*resources.Snapshot)
		content := []byte("test snapshot content")
		hash := snapshot.HashFromContent(content)
		zipPath := filepath.Join(t.TempDir(), hash+".zip")
		require.NoError(t, os.WriteFile(zipPath, content, 0o600))
		ss.ZipPath = filepath.ToSlash(zipPath)
		ss.RelativePath = ss.BundleID + "/" + hash
		ss.FullPath = snap.RemoteRoot + "/" + ss.RelativePath + "/" + snapshot.ContentSubdir
	}

	return newState
}

func testCRUD(t *testing.T, group string, adapter *Adapter, client *databricks.WorkspaceClient) {
	newState := prepareTestState(t, group, adapter, client)

	ctx := t.Context()

	// initial DoRead() cannot find the resource
	remote, err := adapter.DoRead(ctx, "1234")
	require.Nil(t, remote)
	require.Error(t, err)
	// TODO: if errors.Is(err, databricks.ErrResourceDoesNotExist) {... }

	createdID, remoteStateFromCreate, err := adapter.DoCreate(ctx, newState)
	require.NoError(t, err, "DoCreate failed state=%v", newState)
	require.NotEmpty(t, createdID, "ID returned from DoCreate was empty")

	remote, err = adapter.DoRead(ctx, createdID)
	require.NoError(t, err)
	require.NotNil(t, remote)

	// RemoteType is included verbatim in the JSON plan's "remote_state" field,
	// so it must survive a JSON round-trip without losing fields.
	assertJSONRoundTrip(t, reflect.ValueOf(remote).Elem().Interface(), "RemoteType "+group)

	remappedState, err := adapter.RemapState(remote)
	require.NoError(t, err)
	require.NotNil(t, remappedState)

	// Create filter for fields that should be ignored based on ignore_remote_changes config.
	ignoreFilter := newTestIgnoreFilter(adapter, group)

	if remoteStateFromCreate != nil {
		remappedRemoteStateFromCreate, err := adapter.RemapState(remoteStateFromCreate)
		require.NoError(t, err)
		ignoreFilter.requireEqual(t, remappedState, remappedRemoteStateFromCreate,
			"unexpected differences between remappedState and remappedRemoteStateFromCreate")
	}

	remoteStateFromWaitCreate, err := adapter.WaitAfterCreate(ctx, createdID, newState)
	require.NoError(t, err)
	if remoteStateFromWaitCreate != nil {
		// Re-read after the wait: the earlier remote can be stale for resources
		// whose state settles while WaitAfterCreate blocks (e.g. job_runs).
		remote, err = adapter.DoRead(ctx, createdID)
		require.NoError(t, err)
		require.Equal(t, remote, remoteStateFromWaitCreate)

		remappedState, err = adapter.RemapState(remote)
		require.NoError(t, err)
	}
	if adapter.Settles() {
		remote = settleForTest(t, ctx, adapter, createdID)
		remappedState, err = adapter.RemapState(remote)
		require.NoError(t, err)
	}

	if adapter.HasDoUpdate() {
		remoteStateFromUpdate, err := adapter.DoUpdate(ctx, createdID, newState, &deployplan.PlanEntry{RemoteState: remote})
		require.NoError(t, err, "DoUpdate failed")
		if remoteStateFromUpdate != nil {
			remappedStateFromUpdate, err := adapter.RemapState(remoteStateFromUpdate)
			require.NoError(t, err)
			// Compare DoUpdate's result against a fresh DoRead: server-generated
			// fields (e.g. etag) may change on any write, so DoUpdate's return
			// value must match what DoRead returns right after.
			remotePostUpdate, err := adapter.DoRead(ctx, createdID)
			require.NoError(t, err)
			remappedPostUpdate, err := adapter.RemapState(remotePostUpdate)
			require.NoError(t, err)
			ignoreFilter.requireEqual(t, remappedPostUpdate, remappedStateFromUpdate,
				"unexpected differences between remappedState and remappedStateFromUpdate")
			// DoUpdate may mutate newState in place (e.g. etag), so update remappedState
			// to match the post-update server state for the field checks below.
			remappedState = remappedStateFromUpdate
		}

		remoteStateFromWaitUpdate, err := adapter.WaitAfterUpdate(ctx, createdID, newState, &deployplan.PlanEntry{})
		require.NoError(t, err)
		if remoteStateFromWaitUpdate != nil {
			remappedStateFromWaitUpdate, err := adapter.RemapState(remoteStateFromWaitUpdate)
			require.NoError(t, err)
			ignoreFilter.requireEqual(t, remappedState, remappedStateFromWaitUpdate,
				"unexpected differences between remappedState and remappedStateFromWaitUpdate")
		}
		if adapter.Settles() {
			settleForTest(t, ctx, adapter, createdID)
		}
	}

	require.NoError(t, structwalk.Walk(newState, func(path *structpath.PathNode, val any, field *reflect.StructField) {
		// Skip fields configured in ignore_remote_changes.
		if ignoreFilter.shouldIgnore(path.String()) {
			return
		}
		remoteValue, err := structaccess.Get(remappedState, path)
		if err != nil {
			t.Errorf("Failed to read %s from remapped remote state %#v", path.String(), remappedState)
		}
		if val == nil {
			// t.Logf("Ignoring %s nil, remoteValue=%#v", path.String(), remoteValue)
			return
		}
		v := reflect.ValueOf(val)
		if v.IsZero() {
			// t.Logf("Ignoring %s zero (%#v), remoteValue=%#v", path.String(), val, remoteValue)
			// testserver can set field to backend-generated value
			return
		}
		// t.Logf("Testing %s v=%#v, remoteValue=%#v", path.String(), val, remoteValue)
		// We expect fields set explicitly to be preserved by testserver, which is true for all resources as of today.
		// If not true for your resource, add exception here:
		assert.Equal(t, val, remoteValue, "path=%q\nnewState=%s\nremappedState=%s", path.String(), jsonDump(newState), jsonDump(remappedState))
	}))

	err = adapter.DoDelete(ctx, createdID, newState)
	require.NoError(t, err)

	// WaitAfterDelete polls until the resource reads back gone; a NotFound is that
	// success and the caller (DeploymentUnit.waitDeleted) maps it to nil, so accept it here too.
	err = adapter.WaitAfterDelete(ctx, createdID)
	if !apierr.IsMissing(err) {
		require.NoError(t, err)
	}

	p, err := structpath.ParsePath("name")
	require.NoError(t, err)

	if adapter.HasOverrideChangeDesc() {
		err = adapter.OverrideChangeDesc(ctx, p, &deployplan.ChangeDesc{}, nil)
		require.NoError(t, err)
	}

	// A resource that implements no DoDelete (permissions, grants, job_runs, snapshots)
	// leaves the resource in place, so DoRead still succeeds afterwards.
	// postgres_snapshot_schedules does implement DoDelete but has no delete
	// endpoint: it disables the schedule by setting an empty cadence set, and the
	// schedule remains readable (it is intrinsic to the branch).
	deleteIsNoop := !adapter.HasDoDelete() || group == "postgres_snapshot_schedules"
	// Apps DoDelete is fire-and-forget: the API returns success while the app
	// sits in DELETING state for up to ~20 minutes before the record is removed.
	// A GET on the DELETING app returns the app, not 404 -- the testserver
	// mirrors that in libs/testserver/apps.go. DoRead therefore still succeeds
	// here; the planner treats this transient state as gone via ResourceApp.Status
	// so delete/destroy stay idempotent (acceptance/bundle/invariant/{delete,destroy}_idempotent).
	deleteLeavesDeleting := group == "apps"

	remoteAfterDelete, err := adapter.DoRead(ctx, createdID)
	switch {
	case deleteIsNoop:
		require.NoError(t, err)
		// The resource genuinely still exists, so it must not report as gone.
		status, _ := adapter.Status(ctx, remoteAfterDelete)
		assert.NotEqual(t, StatusDeleting, status)
	case deleteLeavesDeleting:
		require.NoError(t, err)
		require.NotNil(t, remoteAfterDelete)
		// StatusDeleting lets the planner short-circuit the second delete on this
		// transient DELETING state; this is what keeps the delete/destroy
		// invariant tests idempotent, so assert the contract directly.
		status, err := adapter.Status(ctx, remoteAfterDelete)
		require.NoError(t, err)
		assert.Equal(t, StatusDeleting, status)
	default:
		require.Error(t, err)
		require.Nil(t, remoteAfterDelete)
	}
}

// TestResourceConfig validates that all field patterns in resource config
// exist in the corresponding StateType for each resource.
func TestResourceConfig(t *testing.T) {
	for resourceType, resource := range SupportedResources {
		adapter, err := NewAdapter(resource, resourceType, nil)
		require.NoError(t, err)

		cfg := adapter.ResourceConfig()
		if cfg == nil {
			continue
		}

		t.Run(resourceType, func(t *testing.T) {
			validateResourceConfig(t, adapter.StateType(), adapter.RemoteType(), cfg)
		})
	}
}

// TestGeneratedResourceConfig validates that all field patterns in generated resource config
// exist in the corresponding StateType for each resource.
func TestGeneratedResourceConfig(t *testing.T) {
	for resourceType, resource := range SupportedResources {
		adapter, err := NewAdapter(resource, resourceType, nil)
		require.NoError(t, err)

		cfg := adapter.GeneratedResourceConfig()
		if cfg == nil {
			continue
		}

		t.Run(resourceType, func(t *testing.T) {
			validateResourceConfig(t, adapter.StateType(), adapter.RemoteType(), cfg)
		})
	}
}

func validateResourceConfig(t *testing.T, stateType, remoteType reflect.Type, cfg *ResourceLifecycleConfig) {
	for _, p := range cfg.RecreateOnChanges {
		assert.NoError(t, structaccess.ValidatePattern(stateType, p.Field), "RecreateOnChanges: %s", p.Field)
	}
	for _, p := range cfg.ProvidedIDFields {
		assert.NoError(t, structaccess.ValidatePattern(stateType, p.Field), "ProvidedIDFields: %s", p.Field)
	}
	for _, p := range cfg.UpdatableIDFields {
		assert.NoError(t, structaccess.ValidatePattern(stateType, p.Field), "UpdatableIDFields: %s", p.Field)
	}
	for _, p := range cfg.ParentIDFields {
		assert.NoError(t, structaccess.ValidatePattern(stateType, p.Field), "ParentIDFields: %s", p.Field)
	}
	for _, p := range cfg.IgnoreRemoteChanges {
		assert.NoError(t, structaccess.ValidatePattern(stateType, p.Field), "IgnoreRemoteChanges: %s", p.Field)
	}
	for _, p := range cfg.BackendDefaults {
		assert.NoError(t, structaccess.ValidatePattern(stateType, p.Field), "BackendDefaults: %s", p.Field)
	}
	for _, p := range cfg.NormalizeSlash {
		assert.NoError(t, structaccess.ValidatePattern(stateType, p.Field), "NormalizeSlash: %s", p.Field)
	}
	for _, p := range cfg.NormalizeCase {
		assert.NoError(t, structaccess.ValidatePattern(stateType, p.Field), "NormalizeCase: %s", p.Field)
	}
	// stable_output_fields must be valid paths in RemoteType: the reference
	// resolver reads their value from the remote cache. The backend owns the
	// value, but the field may or may not also appear in StateType, so we only
	// require presence in RemoteType.
	for _, p := range cfg.StableOutputFields {
		assert.NoError(t, structaccess.ValidatePattern(remoteType, p.Field), "StableOutputFields %s: must be a valid RemoteType path", p.Field)
		assert.NotEqual(t, cfg.InternalIDField, p.Field.String(), "StableOutputFields %s: the internal_id_field is stable already", p.Field)
	}
}

// TestOverrideChangeDescNilRemote: the planner passes a nil remote state when a resource in
// state was deleted out of band, so no OverrideChangeDesc may dereference it (#8258). Every
// field reachable without a wildcard is classified as an update with no remote.
func TestOverrideChangeDescNilRemote(t *testing.T) {
	for resourceType, resource := range SupportedResources {
		adapter, err := NewAdapter(resource, resourceType, nil)
		require.NoError(t, err)
		if !adapter.HasOverrideChangeDesc() {
			continue
		}

		t.Run(resourceType, func(t *testing.T) {
			err := structwalk.WalkType(adapter.StateType(), func(pattern *structpath.PatternNode, _ reflect.Type, _ *reflect.StructField) bool {
				if pattern.IsRoot() {
					return true
				}
				path, err := structpath.ParsePath(pattern.String())
				if err != nil {
					// A wildcard segment (slice element, map key) has no single path to classify.
					return false
				}
				change := &deployplan.ChangeDesc{Action: deployplan.Update}
				assert.NoError(t, adapter.OverrideChangeDesc(t.Context(), path, change, nil), "path=%s", path)
				return true
			})
			require.NoError(t, err)
		})
	}
}

// TestNoUpdateResourcesCoverAllFields ensures that resources which do not
// implement DoUpdate classify every settable field. Without DoUpdate the
// planner rejects any "update" action ("resource does not support update
// action but plan produced update"), so a field a user can change must be
// declared recreate_on_changes (or ignore_local_changes) to recreate instead.
// A provided_id_field also recreates on change (classifyIDField), so it counts
// as covered too. An output-only field is fine under ignore_remote_changes
// because the user never sets it, so it can never produce a user-driven change.
//
// The check walks the state type and fails on any uncovered scalar leaf. This
// keeps the recreate_on_changes lists exhaustive as the SDK adds fields.
func TestNoUpdateResourcesCoverAllFields(t *testing.T) {
	for resourceType, resource := range SupportedResources {
		adapter, err := NewAdapter(resource, resourceType, nil)
		require.NoError(t, err)
		if adapter.HasDoUpdate() {
			continue
		}
		if adapter.HasOverrideChangeDesc() {
			// OverrideChangeDesc classifies changes programmatically (e.g.
			// vector_search_indexes handles endpoint_uuid there), which this
			// static walk can't see into.
			continue
		}

		// A user change is only neutralized by recreate_on_changes,
		// provided_id_fields, or ignore_local_changes; output-only fields are
		// covered by ignore_remote_changes since the user never sets them. A
		// root rule (omitted field) records the empty path "", which stops the
		// walk below at the root node and thus covers every field at once.
		covered := map[string]bool{}
		for _, cfg := range []*ResourceLifecycleConfig{adapter.ResourceConfig(), adapter.GeneratedResourceConfig()} {
			if cfg == nil {
				continue
			}
			for _, r := range cfg.RecreateOnChanges {
				covered[r.Field.String()] = true
			}
			for _, r := range cfg.ProvidedIDFields {
				covered[r.Field.String()] = true
			}
			for _, r := range cfg.IgnoreLocalChanges {
				covered[r.Field.String()] = true
			}
			for _, r := range cfg.IgnoreRemoteChanges {
				if strings.HasSuffix(r.Reason, "output_only") {
					covered[r.Field.String()] = true
				}
			}
		}

		t.Run(resourceType, func(t *testing.T) {
			err := structwalk.WalkType(adapter.StateType(), func(path *structpath.PatternNode, typ reflect.Type, _ *reflect.StructField) bool {
				if covered[path.String()] {
					// This field (or its enclosing object) is classified; the
					// whole subtree is covered, so stop descending.
					return false
				}
				for typ.Kind() == reflect.Pointer {
					typ = typ.Elem()
				}
				switch typ.Kind() {
				case reflect.Struct, reflect.Slice, reflect.Array, reflect.Map:
					// Intermediate node: descend and check its children.
					return true
				default:
					t.Errorf("field %q is not classified; a change to it would plan an unsupported update. Add it to recreate_on_changes.", path)
					return false
				}
			})
			require.NoError(t, err)
		})
	}
}

// stableNameOptOut is the explicit escape hatch for TestNameStableOrOptedOut: a
// resource whose `name` is backend-owned (so not auto-exempt) yet must still NOT
// be declared stable_output_fields — e.g. the backend recomputes the name on
// update, so its remote value is not stable. Empty today.
var stableNameOptOut = map[string]string{}

// nameIsUserProvided reports whether `name` is a plain user-set field: present in
// StateType and touched by no ignore rule (so not output_only or otherwise
// backend-owned). Such a name resolves from local config, so a ${...name}
// reference is never delayed — and it must not be pinned stable, since a rename
// must change the reference.
func nameIsUserProvided(adapter *Adapter, path *structpath.PathNode) bool {
	if structaccess.ValidatePath(adapter.StateType(), path) != nil {
		return false
	}
	for _, cfg := range []*ResourceLifecycleConfig{adapter.ResourceConfig(), adapter.GeneratedResourceConfig()} {
		if cfg == nil {
			continue
		}
		for _, rules := range [][]FieldRule{cfg.IgnoreRemoteChanges, cfg.IgnoreLocalChanges} {
			for _, r := range rules {
				if path.HasPatternPrefix(r.Field) {
					return false
				}
			}
		}
	}
	return true
}

// TestNameStableOrOptedOut guards against silently reintroducing ES-2202624: a
// ${resources.X.name} reference delayed during X's in-place update recreates
// every dependent that uses it as an immutable parent. To prevent that, a
// backend-assigned `name` that can be referenced must be declared under
// stable_output_fields so the reference resolves from the remote cache.
//
// For every resource that supports in-place update and has a `name` in RemoteType,
// the name must be either auto-exempt (a plain user-provided field, which resolves
// from local config), declared stable, or listed in stableNameOptOut. Resources
// with no DoUpdate are skipped: they never take an in-place-update action, so the
// reference is never delayed.
func TestNameStableOrOptedOut(t *testing.T) {
	namePath := structpath.MustParsePath("name")
	for resourceType, resource := range SupportedResources {
		adapter, err := NewAdapter(resource, resourceType, nil)
		require.NoError(t, err)

		if !adapter.HasDoUpdate() {
			continue
		}
		if structaccess.ValidatePath(adapter.RemoteType(), namePath) != nil {
			continue
		}

		if nameIsUserProvided(adapter, namePath) {
			t.Logf("%s: auto-exempt — name is user-provided (in StateType, not output_only or ignored); resolves from local config", resourceType)
			continue
		}

		if reason, ok := stableNameOptOut[resourceType]; ok {
			t.Logf("%s: exempt from the stable-name check: %s", resourceType, reason)
			continue
		}

		t.Run(resourceType, func(t *testing.T) {
			assert.True(t, adapter.FieldIsStableOutput(namePath),
				"backend-assigned `name` must be declared under stable_output_fields in configs/%[1]s.yml, or listed in stableNameOptOut; otherwise ${resources.%[1]s.<key>.name} references recreate dependents on an in-place update (ES-2202624)", resourceType)
		})
	}
}

func setupTestServerClient(t *testing.T) (*testserver.Server, *databricks.WorkspaceClient) {
	server := testserver.New(t)
	testserver.AddDefaultHandlers(server)
	client, err := databricks.NewWorkspaceClient(&databricks.Config{
		Host:               server.URL,
		Token:              "testtoken",
		RateLimitPerSecond: math.MaxInt,
	})
	require.NoError(t, err)
	return server, client
}

func jsonDump(obj any) string {
	bytes, err := json.MarshalIndent(obj, "", "  ")
	if err != nil {
		return err.Error()
	}
	return string(bytes)
}

// A permissions object_id that references a backend-assigned parent field must
// resolve during the parent's in-place update; otherwise the unchanged
// permissions plan an update (a PUT of the same ACL) on every parent update.
func TestPermissionIDFieldsStable(t *testing.T) {
	for parentType, idField := range permissionIDFields {
		resource, ok := SupportedResources[parentType]
		require.True(t, ok, parentType)
		adapter, err := NewAdapter(resource, parentType, nil)
		require.NoError(t, err)

		idPath := structpath.MustParsePath(idField)
		if structaccess.ValidatePath(adapter.StateType(), idPath) == nil {
			// In the config: resolves locally.
			continue
		}

		t.Run(parentType, func(t *testing.T) {
			assert.True(t, adapter.FieldIsStableOutput(idPath),
				"%s is not in the config; declare it under stable_output_fields in configs/%s.yml", idField, parentType)
		})
	}
}

// TestNoAnonymousPointerEmbedsInStateAndRemote is bundle/config's TestNoAnonymousPointerEmbeds
// for the state and remote types, which structaccess reads too.
func TestNoAnonymousPointerEmbedsInStateAndRemote(t *testing.T) {
	var offenders []string
	for resourceType, resource := range SupportedResources {
		adapter, err := NewAdapter(resource, resourceType, nil)
		require.NoError(t, err)
		for _, typ := range []reflect.Type{adapter.StateType(), adapter.RemoteType()} {
			found, err := structwalk.PointerEmbeds(typ)
			require.NoError(t, err)
			for _, f := range found {
				offenders = append(offenders, resourceType+": "+typ.String()+": "+f)
			}
		}
	}
	slices.Sort(offenders)
	assert.Empty(t, offenders, "embed by value instead")
}

// creationFieldNames are the names the APIs give fields they set once at creation.
var creationFieldNames = []string{
	"create_time",
	"created_at",
	"created_at_timestamp",
	"created_by",
	"created_time",
	"creation_time",
	"creation_timestamp",
	"creator",
	"creator_name",
	"creator_user_name",
	"uid",
}

// ownIDFields are remote-only fields holding the resource's own ID. Other
// fields with these names (a pipeline's cluster_id) can change on update.
var ownIDFields = map[string]string{
	"cluster_policies": "policy_id",
	"clusters":         "cluster_id",
	"experiments":      "experiment_id",
	"instance_pools":   "instance_pool_id",
	"jobs":             "job_id",
	"pipelines":        "pipeline_id",
}

// A reference to a backend-set creation field of a resource updated in place
// must resolve at plan time; delayed, it plans a no-op update or a recreate of
// every dependent that the deploy only lowers once the value is known. Only
// top-level fields are checked: a nested object can be a sub-entity the update
// replaces (an app's active_deployment), so nested fields of the resource's own
// details (model_serving_endpoints.endpoint_details) are declared by hand.
func TestCreationFieldsStable(t *testing.T) {
	for resourceType, resource := range SupportedResources {
		adapter, err := NewAdapter(resource, resourceType, nil)
		require.NoError(t, err)
		if !adapter.HasDoUpdate() {
			continue
		}

		names := creationFieldNames
		if idField, ok := ownIDFields[resourceType]; ok {
			names = append(slices.Clone(names), idField)
		}
		for _, name := range names {
			path := structpath.MustParsePath(name)
			if structaccess.ValidatePath(adapter.RemoteType(), path) != nil {
				continue
			}
			assert.True(t, adapter.FieldIsStableOutput(path),
				"%s.%s is set by the backend at creation; declare it under stable_output_fields in configs/%s.yml", resourceType, name, resourceType)
		}
	}
}

// settleForTest reads the resource until its Status leaves StatusPending, as the framework's wait does.
func settleForTest(t *testing.T, ctx context.Context, adapter *Adapter, id string) any {
	t.Helper()
	for range 10 {
		remote, err := adapter.DoRead(ctx, id)
		require.NoError(t, err)
		status, err := adapter.Status(ctx, remote)
		require.NoError(t, err)
		if status != StatusPending {
			require.Equal(t, StatusReady, status)
			return remote
		}
	}
	t.Fatalf("%s did not settle after 10 reads", id)
	return nil
}
