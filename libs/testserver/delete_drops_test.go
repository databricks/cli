package testserver

import (
	"testing"

	"github.com/databricks/databricks-sdk-go/service/catalog"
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
