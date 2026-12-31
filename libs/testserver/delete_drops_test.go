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
			delete:   func(w *FakeWorkspace) Response { return w.ModelProviderServicesDelete("main.default.m") },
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

func TestSchemaForceDeleteDropsItsFeatureSpecs(t *testing.T) {
	w := NewFakeWorkspace("https://workspace.test", "dbapi123")
	w.Schemas["main.s"] = catalog.SchemaInfo{CatalogName: "main", Name: "s", FullName: "main.s"}
	w.FeatureSpecs["main.s.spec"] = ml.FeatureSpec{Name: "main.s.spec"}
	w.FeatureSpecs["main.other.spec"] = ml.FeatureSpec{Name: "main.other.spec"}
	require.Zero(t, w.SchemasDelete(Request{URL: &url.URL{RawQuery: "force=true"}}, "main.s").StatusCode)
	assert.NotContains(t, w.FeatureSpecs, "main.s.spec")
	assert.Contains(t, w.FeatureSpecs, "main.other.spec")
}

func TestCatalogForceDeleteDropsItsFeatureSpecs(t *testing.T) {
	w := NewFakeWorkspace("https://workspace.test", "dbapi123")
	w.Catalogs["c"] = catalog.CatalogInfo{Name: "c"}
	w.FeatureSpecs["c.s.spec"] = ml.FeatureSpec{Name: "c.s.spec"}
	w.FeatureSpecs["main.s.spec"] = ml.FeatureSpec{Name: "main.s.spec"}
	require.Zero(t, w.CatalogsDelete(Request{URL: &url.URL{RawQuery: "force=true"}}, "c").StatusCode)
	assert.NotContains(t, w.FeatureSpecs, "c.s.spec")
	assert.Contains(t, w.FeatureSpecs, "main.s.spec")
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
