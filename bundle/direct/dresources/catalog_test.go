package dresources

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/retry"
	"github.com/databricks/cli/libs/testserver"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/service/catalog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestResourceCatalog_DoCreate_IsolationMode(t *testing.T) {
	tests := []struct {
		name          string
		isolationMode catalog.CatalogIsolationMode
		// The fake, like UC, reports OPEN for a catalog created without isolation_mode.
		want catalog.CatalogIsolationMode
	}{
		{name: "unset keeps the UC default", isolationMode: "", want: catalog.CatalogIsolationModeOpen},
		{name: "ISOLATED is applied after create", isolationMode: catalog.CatalogIsolationModeIsolated, want: catalog.CatalogIsolationModeIsolated},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, client := setupTestServerClient(t)
			adapter := (*ResourceCatalog)(nil).New(client)
			ctx := t.Context()

			id, remote, err := adapter.DoCreate(ctx, &CatalogState{
				Name:          "test_catalog",
				IsolationMode: tt.isolationMode,
			})
			require.NoError(t, err)
			assert.Equal(t, "test_catalog", id)
			assert.Equal(t, tt.want, remote.IsolationMode)

			read, err := adapter.DoRead(ctx, id)
			require.NoError(t, err)
			assert.Equal(t, tt.want, read.IsolationMode)
		})
	}
}

func TestResourceCatalog_DoUpdate_IsolationMode(t *testing.T) {
	_, client := setupTestServerClient(t)
	adapter := (*ResourceCatalog)(nil).New(client)
	ctx := t.Context()

	config := &CatalogState{
		Name:          "test_catalog",
		IsolationMode: catalog.CatalogIsolationModeIsolated,
	}
	id, _, err := adapter.DoCreate(ctx, config)
	require.NoError(t, err)

	// An update that omits isolation_mode leaves the remote value alone (partial-update
	// semantics), which is what lets a config drop the field without forcing OPEN.
	config.IsolationMode = ""
	remote, err := adapter.DoUpdate(ctx, id, config, &PlanEntry{})
	require.NoError(t, err)
	assert.Equal(t, catalog.CatalogIsolationModeIsolated, remote.IsolationMode)

	config.IsolationMode = catalog.CatalogIsolationModeOpen
	remote, err = adapter.DoUpdate(ctx, id, config, &PlanEntry{})
	require.NoError(t, err)
	assert.Equal(t, catalog.CatalogIsolationModeOpen, remote.IsolationMode)
}

// A catalog found after a create request that timed out gets the configured isolation_mode, which
// DoCreate would have set after its create request.
func TestCatalogCreateRecoverySetsIsolationMode(t *testing.T) {
	server := testserver.New(t)
	creates, updates := 0, 0
	var updated catalog.UpdateCatalog
	server.Handle("POST", "/api/2.1/unity-catalog/catalogs", func(req testserver.Request) any {
		creates++
		return featureTimeout
	})
	server.Handle("GET", "/api/2.1/unity-catalog/catalogs/{name}", func(req testserver.Request) any {
		return catalog.CatalogInfo{Name: "c", CreatedAt: time.Now().UnixMilli(), CreatedBy: testserver.TestUser.UserName, IsolationMode: catalog.CatalogIsolationModeOpen}
	})
	server.Handle("PATCH", "/api/2.1/unity-catalog/catalogs/{name}", func(req testserver.Request) any {
		updates++
		require.NoError(t, json.Unmarshal(req.Body, &updated))
		return catalog.CatalogInfo{Name: "c", IsolationMode: updated.IsolationMode}
	})
	testserver.AddDefaultHandlers(server)
	client, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "testtoken"})
	require.NoError(t, err)

	ctx := WithCurrentUser(env.Set(t.Context(), retry.IntervalMsVariable, "1"), testserver.TestUser.UserName)
	id, remote, err := createLikeDeploy[catalog.CatalogInfo](t, ctx, "catalogs", client, &CatalogState{
		Name:          "c",
		IsolationMode: catalog.CatalogIsolationModeIsolated,
	})

	require.NoError(t, err)
	assert.Equal(t, "c", id)
	assert.Equal(t, 1, creates)
	assert.Equal(t, 1, updates)
	assert.Equal(t, catalog.CatalogIsolationModeIsolated, updated.IsolationMode)
	assert.Equal(t, catalog.CatalogIsolationModeIsolated, remote.IsolationMode)
}

// A catalog found after a create request that timed out, whose isolation_mode update then fails, is
// reported with its partial state, so the deploy records it without isolation_mode and the next
// one only sets it.
func TestCatalogCreateRecoveryReportsProgressBeforeSettingIsolationMode(t *testing.T) {
	server := testserver.New(t)
	creates := 0
	server.Handle("POST", "/api/2.1/unity-catalog/catalogs", func(req testserver.Request) any {
		creates++
		return featureTimeout
	})
	server.Handle("GET", "/api/2.1/unity-catalog/catalogs/{name}", func(req testserver.Request) any {
		return catalog.CatalogInfo{Name: "c", CreatedAt: time.Now().UnixMilli(), CreatedBy: testserver.TestUser.UserName}
	})
	server.Handle("PATCH", "/api/2.1/unity-catalog/catalogs/{name}", func(req testserver.Request) any {
		return testserver.Response{StatusCode: 403, Body: map[string]string{"error_code": "PERMISSION_DENIED", "message": "no access"}}
	})
	testserver.AddDefaultHandlers(server)
	client, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "testtoken"})
	require.NoError(t, err)
	adapter, err := NewAdapter(SupportedResources["catalogs"], "catalogs", client)
	require.NoError(t, err)

	type report struct {
		id    string
		state any
		step  string
	}
	var reports []report
	ctx := WithCurrentUser(env.Set(t.Context(), retry.IntervalMsVariable, "1"), testserver.TestUser.UserName)
	ctx = WithProgress(ctx, func(id string, state any, step string) {
		reports = append(reports, report{id, state, step})
	})
	_, _, err = adapter.Create(ctx, &CatalogState{
		Name:          "c",
		IsolationMode: catalog.CatalogIsolationModeIsolated,
	})

	// The found catalog is recorded without isolation_mode, so the next deploy only sets it.
	require.ErrorContains(t, err, "no access")
	assert.Equal(t, []report{{"c", &CatalogState{Name: "c"}, "setting isolation_mode"}}, reports)
	assert.Equal(t, 1, creates, "a create that reported progress is not repeated")
}

// A step that times out after DoCreate reported progress does not start recovery: the catalog
// exists and is recorded, and the next deploy's update sets isolation_mode.
func TestCatalogCreateDoesNotRecoverAfterProgress(t *testing.T) {
	server := testserver.New(t)
	creates, gets, updates := 0, 0, 0
	server.Handle("POST", "/api/2.1/unity-catalog/catalogs", func(req testserver.Request) any {
		creates++
		return catalog.CatalogInfo{Name: "c", CreatedAt: time.Now().UnixMilli(), CreatedBy: testserver.TestUser.UserName}
	})
	server.Handle("GET", "/api/2.1/unity-catalog/catalogs/{name}", func(req testserver.Request) any {
		gets++
		return catalog.CatalogInfo{Name: "c", CreatedAt: time.Now().UnixMilli(), CreatedBy: testserver.TestUser.UserName}
	})
	server.Handle("PATCH", "/api/2.1/unity-catalog/catalogs/{name}", func(req testserver.Request) any {
		updates++
		return featureTimeout
	})
	testserver.AddDefaultHandlers(server)
	client, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "testtoken"})
	require.NoError(t, err)
	adapter, err := NewAdapter(SupportedResources["catalogs"], "catalogs", client)
	require.NoError(t, err)

	var steps []string
	ctx := WithCurrentUser(env.Set(t.Context(), retry.IntervalMsVariable, "1"), testserver.TestUser.UserName)
	ctx = WithProgress(ctx, func(id string, state any, step string) {
		steps = append(steps, step)
	})
	_, _, err = adapter.Create(ctx, &CatalogState{
		Name:          "c",
		IsolationMode: catalog.CatalogIsolationModeIsolated,
	})

	requireStatus(t, err, 504)
	assert.Equal(t, []string{"setting isolation_mode"}, steps)
	assert.Equal(t, 1, creates)
	assert.Equal(t, 0, gets, "no recovery lookup")
	assert.Equal(t, 1, updates)
}
