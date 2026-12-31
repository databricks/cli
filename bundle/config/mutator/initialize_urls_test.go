package mutator

import (
	"context"
	"net/url"
	"reflect"
	"testing"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/testserver"
	"github.com/databricks/cli/libs/workspaceurls"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/experimental/mocks"
	"github.com/databricks/databricks-sdk-go/service/apps"
	"github.com/databricks/databricks-sdk-go/service/catalog"
	"github.com/databricks/databricks-sdk-go/service/compute"
	"github.com/databricks/databricks-sdk-go/service/jobs"
	"github.com/databricks/databricks-sdk-go/service/ml"
	"github.com/databricks/databricks-sdk-go/service/pipelines"
	"github.com/databricks/databricks-sdk-go/service/postgres"
	"github.com/databricks/databricks-sdk-go/service/serving"
	"github.com/databricks/databricks-sdk-go/service/vectorsearch"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

func TestInitializeURLs(t *testing.T) {
	b := &bundle.Bundle{
		Config: config.Root{
			Workspace: config.Workspace{
				Host: "https://mycompany.databricks.com/",
			},
			Resources: config.Resources{
				Jobs: map[string]*resources.Job{
					"job1": {
						ID:          "1",
						JobSettings: jobs.JobSettings{Name: "job1"},
					},
				},
				Pipelines: map[string]*resources.Pipeline{
					"pipeline1": {
						ID:             "3",
						CreatePipeline: pipelines.CreatePipeline{Name: "pipeline1"},
					},
				},
				Experiments: map[string]*resources.MlflowExperiment{
					"experiment1": {
						ID:               "4",
						CreateExperiment: ml.CreateExperiment{Name: "experiment1"},
					},
				},
				Models: map[string]*resources.MlflowModel{
					"model1": {
						ID:                 "a model uses its name for identifier",
						CreateModelRequest: ml.CreateModelRequest{Name: "a model uses its name for identifier"},
					},
				},
				ModelServingEndpoints: map[string]*resources.ModelServingEndpoint{
					"servingendpoint1": {
						ID: "my_serving_endpoint",
						CreateServingEndpoint: serving.CreateServingEndpoint{
							Name: "my_serving_endpoint",
						},
					},
				},
				RegisteredModels: map[string]*resources.RegisteredModel{
					"registeredmodel1": {
						ID: "8",
						CreateRegisteredModelRequest: catalog.CreateRegisteredModelRequest{
							Name: "my_registered_model",
						},
					},
				},
				QualityMonitors: map[string]*resources.QualityMonitor{
					"qualityMonitor1": {
						TableName:     "catalog.schema.qualityMonitor1",
						CreateMonitor: catalog.CreateMonitor{},
					},
				},
				VectorSearchIndexes: map[string]*resources.VectorSearchIndex{
					"vectorsearchindex1": {
						ID: "catalog.schema.vectorsearchindex1",
						CreateVectorIndexRequest: vectorsearch.CreateVectorIndexRequest{
							Name: "catalog.schema.vectorsearchindex1",
						},
					},
				},
				Schemas: map[string]*resources.Schema{
					"schema1": {
						ID: "catalog.schema",
						CreateSchema: catalog.CreateSchema{
							Name: "schema",
						},
					},
				},
				Clusters: map[string]*resources.Cluster{
					"cluster1": {
						ID: "1017-103929-vlr7jzcf",
						ClusterSpec: compute.ClusterSpec{
							ClusterName: "cluster1",
						},
					},
				},
				Dashboards: map[string]*resources.Dashboard{
					"dashboard1": {
						ID: "01ef8d56871e1d50ae30ce7375e42478",
						DashboardConfig: resources.DashboardConfig{
							DisplayName: "My special dashboard",
						},
					},
				},
				Apps: map[string]*resources.App{
					"app1": {
						ID:  "my-app",
						App: apps.App{Name: "my-app"},
					},
				},
				PostgresProjects: map[string]*resources.PostgresProject{
					"postgresproject1": {
						ID:  "projects/my-project",
						Uid: "4a0e7c2e-1b7d-4c55-9a51-2f0c7b8d9e10",
						PostgresProjectConfig: resources.PostgresProjectConfig{
							ProjectId: "my-project",
						},
					},
				},
			},
		},
	}

	expectedURLs := map[string]string{
		"job1":               "https://mycompany.databricks.com/jobs/1?w=123456",
		"pipeline1":          "https://mycompany.databricks.com/pipelines/3?w=123456",
		"experiment1":        "https://mycompany.databricks.com/ml/experiments/4?w=123456",
		"model1":             "https://mycompany.databricks.com/ml/models/a%20model%20uses%20its%20name%20for%20identifier?w=123456",
		"servingendpoint1":   "https://mycompany.databricks.com/ml/endpoints/my_serving_endpoint?w=123456",
		"registeredmodel1":   "https://mycompany.databricks.com/explore/data/models/8?w=123456",
		"qualityMonitor1":    "https://mycompany.databricks.com/explore/data/catalog/schema/qualityMonitor1?w=123456",
		"vectorsearchindex1": "https://mycompany.databricks.com/explore/data/catalog/schema/vectorsearchindex1?w=123456",
		"schema1":            "https://mycompany.databricks.com/explore/data/catalog/schema?w=123456",
		"cluster1":           "https://mycompany.databricks.com/compute/clusters/1017-103929-vlr7jzcf?w=123456",
		"dashboard1":         "https://mycompany.databricks.com/dashboardsv3/01ef8d56871e1d50ae30ce7375e42478/published?w=123456",
		"app1":               "https://mycompany.databricks.com/apps/my-app?w=123456",
		"postgresproject1":   "https://mycompany.databricks.com/lakebase/projects/4a0e7c2e-1b7d-4c55-9a51-2f0c7b8d9e10?w=123456",
	}

	diags := initializeForWorkspace(t.Context(), b, workspaceurls.NewResolver(nil), "123456", "https://mycompany.databricks.com/", "")
	require.Empty(t, diags)

	for _, group := range b.Config.Resources.AllResources() {
		for key, r := range group.Resources {
			url, _ := r.GetURL()
			require.Equal(t, expectedURLs[key], url, "Unexpected URL for "+key)
		}
	}
}

func TestInitializeURLsWithoutOrgId(t *testing.T) {
	b := &bundle.Bundle{
		Config: config.Root{
			Resources: config.Resources{
				Jobs: map[string]*resources.Job{
					"job1": {
						ID:          "1",
						JobSettings: jobs.JobSettings{Name: "job1"},
					},
				},
			},
		},
	}

	diags := initializeForWorkspace(t.Context(), b, workspaceurls.NewResolver(nil), "123456", "https://adb-123456.azuredatabricks.net/", "")
	require.Empty(t, diags)

	require.Equal(t, "https://adb-123456.azuredatabricks.net/jobs/1", b.Config.Resources.Jobs["job1"].URL)
}

func TestResolverBackedURLTargets(t *testing.T) {
	baseURL := url.URL{Scheme: "https", Host: "workspace.test"}
	for field := range reflect.TypeFor[config.Resources]().Fields() {
		resource := reflect.New(field.Type.Elem().Elem()).Interface().(config.ConfigResource)
		name := resource.ResourceDescription().PluralName
		t.Run(name, func(t *testing.T) {
			needsLookup := workspaceurls.SupportsResourceType(name) && workspaceurls.ResourceURL(baseURL, name, "id") == ""
			_, target := postgresURLTarget(resource)
			assert.Equal(t, needsLookup, target != nil, "resolver-backed resources must expose their ID and URL target")
		})
	}
}

func TestInitializeURLsPostgresExternalParents(t *testing.T) {
	client := mocks.NewMockWorkspaceClient(t)
	api := client.GetMockPostgresAPI()
	api.EXPECT().GetProject(mock.Anything, postgres.GetProjectRequest{Name: "projects/external-project"}).Return(&postgres.Project{Uid: "project-uid"}, nil).Once()
	api.EXPECT().GetBranch(mock.Anything, postgres.GetBranchRequest{Name: "projects/external-project/branches/production"}).Return(&postgres.Branch{Uid: "branch-uid"}, nil).Once()
	bundle := &bundle.Bundle{
		Config: config.Root{
			Resources: config.Resources{
				PostgresEndpoints: map[string]*resources.PostgresEndpoint{
					"endpoint": {
						ID: "projects/external-project/branches/production/endpoints/endpoint",
						PostgresEndpointConfig: resources.PostgresEndpointConfig{
							Parent: "${resources.postgres_branches.not_loaded.id}",
						},
					},
				},
				PostgresRoles: map[string]*resources.PostgresRole{
					"role": {ID: "projects/external-project/branches/production/roles/role"},
				},
				PostgresDatabases: map[string]*resources.PostgresDatabase{
					"database": {ID: "projects/external-project/branches/production/databases/database"},
				},
				PostgresSnapshotSchedules: map[string]*resources.PostgresSnapshotSchedule{
					"schedule": {ID: "projects/external-project/branches/production/snapshot-schedule"},
				},
			},
		},
	}
	diags := initializeForWorkspace(t.Context(), bundle, workspaceurls.NewResolver(client.WorkspaceClient.Postgres), "42", "https://workspace.test", "")
	require.Empty(t, diags)
	assert.Equal(t, "https://workspace.test/lakebase/projects/project-uid/branches/branch-uid/computes?w=42", bundle.Config.Resources.PostgresEndpoints["endpoint"].URL)
	assert.Equal(t, "https://workspace.test/lakebase/projects/project-uid/branches/branch-uid/roles-and-databases?w=42", bundle.Config.Resources.PostgresRoles["role"].URL)
	assert.Equal(t, "https://workspace.test/lakebase/projects/project-uid/branches/branch-uid/roles-and-databases?w=42", bundle.Config.Resources.PostgresDatabases["database"].URL)
	assert.Equal(t, "https://workspace.test/lakebase/projects/project-uid/branches/branch-uid/restore?w=42", bundle.Config.Resources.PostgresSnapshotSchedules["schedule"].URL)
}

func TestInitializeURLsPostgresProjectUIDFromState(t *testing.T) {
	client := mocks.NewMockWorkspaceClient(t)
	api := client.GetMockPostgresAPI()
	api.EXPECT().GetProject(mock.Anything, postgres.GetProjectRequest{Name: "projects/legacy"}).Return(&postgres.Project{Uid: "legacy-uid"}, nil).Once()
	api.EXPECT().GetBranch(mock.Anything, postgres.GetBranchRequest{Name: "projects/recorded/branches/main"}).Return(&postgres.Branch{Uid: "branch-uid"}, nil).Once()
	b := &bundle.Bundle{
		Config: config.Root{
			Resources: config.Resources{
				PostgresProjects: map[string]*resources.PostgresProject{
					"recorded": {ID: "projects/recorded", Uid: "recorded-uid"},
					"legacy":   {ID: "projects/legacy"},
				},
				PostgresBranches: map[string]*resources.PostgresBranch{
					"branch": {ID: "projects/recorded/branches/main"},
				},
			},
		},
	}

	diags := initializeForWorkspace(t.Context(), b, workspaceurls.NewResolver(client.WorkspaceClient.Postgres), "42", "https://workspace.test", "")
	require.Empty(t, diags)
	assert.Equal(t, "https://workspace.test/lakebase/projects/recorded-uid?w=42", b.Config.Resources.PostgresProjects["recorded"].URL)
	assert.Equal(t, "https://workspace.test/lakebase/projects/legacy-uid?w=42", b.Config.Resources.PostgresProjects["legacy"].URL)
	assert.Equal(t, "https://workspace.test/lakebase/projects/recorded-uid/branches/branch-uid?w=42", b.Config.Resources.PostgresBranches["branch"].URL)
}

func TestInitializeURLsPostgresCanceledContext(t *testing.T) {
	client := mocks.NewMockWorkspaceClient(t)
	api := client.GetMockPostgresAPI()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	bundleConfig := &bundle.Bundle{
		Config: config.Root{
			Resources: config.Resources{
				Jobs: map[string]*resources.Job{
					"job": {ID: "1"},
				},
				PostgresProjects: map[string]*resources.PostgresProject{
					"project":        {ID: "projects/project-slug", URL: "https://stale.test"},
					"second_project": {ID: "projects/second-project-slug"},
					"undeployed":     {URL: "https://stale.test"},
				},
				PostgresBranches: map[string]*resources.PostgresBranch{
					"branch": {ID: "projects/project-slug/branches/main"},
				},
			},
		},
	}

	diags := initializeForWorkspace(ctx, bundleConfig, workspaceurls.NewResolver(client.WorkspaceClient.Postgres), "42", "https://workspace.test", "")
	assert.Equal(t, diag.Warningf("Cannot determine remaining Lakebase workspace URLs: context canceled"), diags)
	assert.Equal(t, map[string]bool{
		"postgres_projects.project":        true,
		"postgres_projects.second_project": true,
		"postgres_branches.branch":         true,
	}, bundleConfig.ResourceURLUnavailable)
	assert.Equal(t, "https://workspace.test/jobs/1?w=42", bundleConfig.Config.Resources.Jobs["job"].URL)
	for _, project := range bundleConfig.Config.Resources.PostgresProjects {
		assert.Empty(t, project.URL)
	}
	assert.Empty(t, bundleConfig.Config.Resources.PostgresBranches["branch"].URL)
	api.AssertNumberOfCalls(t, "GetProject", 0)
	api.AssertNumberOfCalls(t, "GetBranch", 0)
}

func TestInitializeResourceURLPostgresCanceledContext(t *testing.T) {
	client := mocks.NewMockWorkspaceClient(t)
	api := client.GetMockPostgresAPI()
	api.EXPECT().GetProject(mock.Anything, postgres.GetProjectRequest{Name: "projects/project-slug"}).Return(nil, context.Canceled).Once()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	bundleConfig := &bundle.Bundle{
		Config: config.Root{
			Resources: config.Resources{
				PostgresProjects: map[string]*resources.PostgresProject{
					"project": {ID: "projects/project-slug", URL: "https://stale.test"},
				},
			},
		},
	}

	diags := initializeForWorkspace(ctx, bundleConfig, workspaceurls.NewResolver(client.WorkspaceClient.Postgres), "42", "https://workspace.test", "postgres_projects.project")
	require.Len(t, diags, 1)
	assert.Equal(t, diag.Error, diags[0].Severity)
	assert.Equal(t, `Cannot determine workspace URL for resources.postgres_projects.project: resolve project UID for "projects/project-slug": context canceled`, diags[0].Summary)
	// Telemetry gets the message without the resource key and the error.
	assert.Equal(t, "Cannot determine workspace URL for resources.%s: %v", diags[0].Safe)
	assert.Equal(t, map[string]bool{"postgres_projects.project": true}, bundleConfig.ResourceURLUnavailable)
	assert.Empty(t, bundleConfig.Config.Resources.PostgresProjects["project"].URL)
}

// TestInitializeURLsApplyNonNumericConfigPassedThrough verifies that a
// non-numeric Config.WorkspaceID (e.g. a UUID connection-style identifier) is
// passed through unchanged into the ?w= parameter. The numeric-mismatch check
// is skipped because such IDs cannot be compared against an integer org ID.
func TestInitializeURLsApplyNonNumericConfigPassedThrough(t *testing.T) {
	server := testserver.New(t)
	testserver.AddDefaultHandlers(server)

	w, err := databricks.NewWorkspaceClient(&databricks.Config{
		Host:        server.URL,
		Token:       "testtoken",
		WorkspaceID: "some-uuid-style-id",
	})
	require.NoError(t, err)

	b := &bundle.Bundle{
		Config: config.Root{
			Resources: config.Resources{
				Jobs: map[string]*resources.Job{
					"job1": {
						ID:          "1",
						JobSettings: jobs.JobSettings{Name: "job1"},
					},
				},
			},
		},
	}
	b.SetWorkpaceClient(w)

	diags := InitializeURLs().Apply(t.Context(), b)
	require.NoError(t, diags.Error())

	// UUID flows through into ?w= unchanged — no numeric comparison is possible.
	require.Equal(t,
		server.URL+"/jobs/1?w=some-uuid-style-id",
		b.Config.Resources.Jobs["job1"].URL,
	)
}

// TestInitializeURLsApplyNoneSentinelResolvesViaAPI verifies that the "none"
// sentinel (persisted to .databrickscfg when a user explicitly skips
// workspace selection) is treated as unset rather than as a literal value: it
// must not end up as ?w=none, and it must not be compared against the API
// result (both would be wrong; the sentinel means "no preference").
func TestInitializeURLsApplyNoneSentinelResolvesViaAPI(t *testing.T) {
	server := testserver.New(t)
	testserver.AddDefaultHandlers(server)
	// /Me returns X-Databricks-Org-Id: 900800700600.

	w, err := databricks.NewWorkspaceClient(&databricks.Config{
		Host:        server.URL,
		Token:       "testtoken",
		WorkspaceID: "none",
	})
	require.NoError(t, err)

	b := &bundle.Bundle{
		Config: config.Root{
			Resources: config.Resources{
				Jobs: map[string]*resources.Job{
					"job1": {
						ID:          "1",
						JobSettings: jobs.JobSettings{Name: "job1"},
					},
				},
			},
		},
	}
	b.SetWorkpaceClient(w)

	diags := InitializeURLs().Apply(t.Context(), b)
	require.NoError(t, diags.Error())

	require.Equal(t,
		server.URL+"/jobs/1?w=900800700600",
		b.Config.Resources.Jobs["job1"].URL,
	)
}

// TestInitializeURLsApplyErrorsOnNumericWorkspaceIDMismatch verifies that Apply
// returns an error when Config.WorkspaceID is a numeric value that differs from
// the workspace org ID returned by the API. This prevents silently embedding a
// wrong ?w= parameter in resource URLs that would navigate to an unexpected workspace.
func TestInitializeURLsApplyErrorsOnNumericWorkspaceIDMismatch(t *testing.T) {
	server := testserver.New(t)
	testserver.AddDefaultHandlers(server)
	// /Me returns X-Databricks-Org-Id: 900800700600.

	w, err := databricks.NewWorkspaceClient(&databricks.Config{
		Host:        server.URL,
		Token:       "testtoken",
		WorkspaceID: "12345", // numeric but does not match 900800700600
	})
	require.NoError(t, err)

	b := &bundle.Bundle{
		Config: config.Root{
			Resources: config.Resources{
				Jobs: map[string]*resources.Job{
					"job1": {
						ID:          "1",
						JobSettings: jobs.JobSettings{Name: "job1"},
					},
				},
			},
		},
	}
	b.SetWorkpaceClient(w)

	diags := InitializeURLs().Apply(t.Context(), b)
	require.ErrorContains(t, diags.Error(), "12345")
	require.ErrorContains(t, diags.Error(), "900800700600")
	require.ErrorContains(t, diags.Error(), "disambiguate")
}
