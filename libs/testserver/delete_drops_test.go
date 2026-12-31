package testserver

import (
	"net/http"
	"net/url"
	"testing"

	"github.com/databricks/databricks-sdk-go/service/catalog"
	"github.com/databricks/databricks-sdk-go/service/iam"
	"github.com/databricks/databricks-sdk-go/service/ml"
	"github.com/databricks/databricks-sdk-go/service/postgres"
	"github.com/databricks/databricks-sdk-go/service/zeroops"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDeleteDropsTheGrants(t *testing.T) {
	tests := []struct {
		name     string
		grantsOn string
		create   func(w *FakeWorkspace)
		delete   func(w *FakeWorkspace) Response
	}{
		{
			name:     "secret",
			grantsOn: grantsKey("secret", "main.default.s"),
			create: func(w *FakeWorkspace) {
				w.UCSecrets = map[string]catalog.Secret{"main.default.s": {FullName: "main.default.s"}}
			},
			delete: func(w *FakeWorkspace) Response {
				return w.SecretsUcDeleteSecret(Request{Vars: map[string]string{"full_name": "main.default.s"}})
			},
		},
		{
			name:     "model provider service",
			grantsOn: grantsKey("model_provider_service", "main.default.m"),
			create:   func(w *FakeWorkspace) { w.ModelProviderServices["main.default.m"] = catalog.ModelProviderService{} },
			delete: func(w *FakeWorkspace) Response {
				return deleteUCService(Request{Workspace: w, Vars: map[string]string{"name": "main.default.m"}}, w.ModelProviderServices, "model_provider_service")
			},
		},
		{
			name:     "model service",
			grantsOn: grantsKey("model_service", "main.default.ms"),
			create:   func(w *FakeWorkspace) { w.ModelServices["main.default.ms"] = catalog.ModelService{} },
			delete: func(w *FakeWorkspace) Response {
				return deleteUCService(Request{Workspace: w, Vars: map[string]string{"name": "main.default.ms"}}, w.ModelServices, "model_service")
			},
		},
		{
			name:     "vector search index",
			grantsOn: grantsKey("table", "main.default.i"),
			create:   func(w *FakeWorkspace) { w.VectorSearchIndexes["main.default.i"] = fakeVectorSearchIndex{} },
			delete:   func(w *FakeWorkspace) Response { return w.VectorSearchIndexDelete("main.default.i") },
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := NewFakeWorkspace("https://workspace.test", "dbapi123")
			tt.create(w)
			w.Grants[tt.grantsOn] = []catalog.PrivilegeAssignment{{Principal: "account users"}}
			require.Zero(t, tt.delete(w).StatusCode)
			assert.NotContains(t, w.Grants, tt.grantsOn)
		})
	}
}

func TestZeroOpsAgentDeleteDropsItsNotificationSubscription(t *testing.T) {
	w := NewFakeWorkspace("https://workspace.test", "dbapi123")
	w.ZeroOpsAgents["a"] = zeroops.ZeroOpsAgent{Name: "agents/a"}
	w.ZeroOpsNotifications["a"] = zeroops.ZeroOpsAgentNotificationSubscription{}
	require.Zero(t, w.ZeroOpsAgentDelete(Request{Vars: map[string]string{"zero_ops_agent_id": "a"}}).StatusCode)
	assert.NotContains(t, w.ZeroOpsNotifications, "a")
}

// addUCServices adds a feature spec, a model, MCP and model provider service and a vector search
// index named prefix+"x", each with grants.
func addUCServices(w *FakeWorkspace, prefix string) {
	name := prefix + "x"
	w.FeatureSpecs[name] = ml.FeatureSpec{Name: name}
	w.ModelServices[name] = catalog.ModelService{}
	w.McpServices[name] = catalog.McpService{}
	w.ModelProviderServices[name] = catalog.ModelProviderService{}
	w.VectorSearchIndexes[name] = fakeVectorSearchIndex{}
	for _, kind := range []string{"function", "model_service", "mcp_service", "model_provider_service", "table"} {
		w.Grants[grantsKey(kind, name)] = []catalog.PrivilegeAssignment{{Principal: "account users"}}
	}
}

// assertUCServices checks that the objects addUCServices named prefix+"x" are all there, or all gone.
func assertUCServices(t *testing.T, w *FakeWorkspace, prefix string, there bool) {
	name := prefix + "x"
	check := assert.NotContains
	if there {
		check = assert.Contains
	}
	check(t, w.FeatureSpecs, name)
	check(t, w.ModelServices, name)
	check(t, w.McpServices, name)
	check(t, w.ModelProviderServices, name)
	check(t, w.VectorSearchIndexes, name)
	for _, kind := range []string{"function", "model_service", "mcp_service", "model_provider_service", "table"} {
		check(t, w.Grants, grantsKey(kind, name))
	}
}

func TestSchemaForceDeleteDropsItsServicesAndIndexes(t *testing.T) {
	w := NewFakeWorkspace("https://workspace.test", "dbapi123")
	w.Schemas["main.s"] = catalog.SchemaInfo{CatalogName: "main", Name: "s", FullName: "main.s"}
	addUCServices(w, "main.s.")
	addUCServices(w, "main.other.")
	require.Zero(t, w.SchemasDelete(Request{URL: &url.URL{RawQuery: "force=true"}}, "main.s").StatusCode)
	assertUCServices(t, w, "main.s.", false)
	assertUCServices(t, w, "main.other.", true)
}

func TestCatalogForceDeleteDropsItsServicesAndIndexes(t *testing.T) {
	w := NewFakeWorkspace("https://workspace.test", "dbapi123")
	w.Catalogs["c"] = catalog.CatalogInfo{Name: "c"}
	addUCServices(w, "c.s.")
	addUCServices(w, "main.s.")
	require.Zero(t, w.CatalogsDelete(Request{URL: &url.URL{RawQuery: "force=true"}}, "c").StatusCode)
	assertUCServices(t, w, "c.s.", false)
	assertUCServices(t, w, "main.s.", true)
}

func TestPostgresProjectDeleteDropsItsSnapshotSchedulesAndPermissions(t *testing.T) {
	w := NewFakeWorkspace("https://workspace.test", "dbapi123")
	w.PostgresProjects["projects/p"] = postgres.Project{Name: "projects/p"}
	w.PostgresSnapshotSchedules["projects/p/branches/production/snapshot-schedule"] = postgres.SnapshotSchedule{}
	w.Permissions["/database-projects/p"] = iam.ObjectPermissions{}
	require.Zero(t, w.PostgresProjectDelete("projects/p").StatusCode)
	assert.Empty(t, w.PostgresSnapshotSchedules)
	assert.NotContains(t, w.Permissions, "/database-projects/p")
}

func TestMaterializedFeaturesListNeedsAFeatureAndAPageUpTo200(t *testing.T) {
	w := NewFakeWorkspace("https://workspace.test", "dbapi123")
	list := func(query string) int {
		return w.MaterializedFeaturesList(Request{URL: &url.URL{RawQuery: query}}).StatusCode
	}
	assert.Equal(t, http.StatusBadRequest, list("page_size=200"))
	assert.Equal(t, http.StatusBadRequest, list("feature_name=main.s.f&page_size=1000"))
	assert.Equal(t, http.StatusBadRequest, list("feature_name=main.s.f&page_size=-5"))
	assert.Zero(t, list("feature_name=main.s.f&page_size=200"))
}

func TestSchemaRenameKeepsItsServicesGrants(t *testing.T) {
	w := NewFakeWorkspace("https://workspace.test", "dbapi123")
	require.Zero(t, w.SchemasCreate(Request{Body: []byte(`{"catalog_name":"main","name":"s"}`)}).StatusCode)
	w.ModelServices["main.s.m"] = catalog.ModelService{}
	w.Grants[grantsKey("model_service", "main.s.m")] = []catalog.PrivilegeAssignment{{Principal: "account users"}}
	require.Zero(t, w.SchemasUpdate(Request{Body: []byte(`{"new_name":"r"}`)}, "main.s").StatusCode)
	// The rename doesn't move the service, so its grants stay where it is.
	assert.Contains(t, w.ModelServices, "main.s.m")
	assert.Contains(t, w.Grants, grantsKey("model_service", "main.s.m"))
}
