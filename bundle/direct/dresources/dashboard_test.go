package dresources

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/retry"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/cli/libs/testserver"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/service/dashboards"
	"github.com/databricks/databricks-sdk-go/service/workspace"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDashboardState_JSONSerialization_PublishedField(t *testing.T) {
	state := &DashboardState{
		DisplayName: "test-dashboard",
		WarehouseId: "warehouse123",
		Published:   true,
	}

	data, err := json.Marshal(state)
	require.NoError(t, err)

	assert.Contains(t, string(data), `"published":true`)
}

func TestDashboardCompactState(t *testing.T) {
	requireLargeEnoughToHash(t, largeDashboard)

	state := &DashboardState{
		DisplayName:         "test-dashboard",
		Etag:                "etag-123",
		SerializedDashboard: largeDashboard,
	}

	out, err := CompactState(GetResourceConfig("dashboards"), state)
	require.NoError(t, err)
	compacted := out.(*DashboardState)

	// serialized_dashboard is replaced by a content hash; other fields are preserved.
	require.IsType(t, "", compacted.SerializedDashboard)
	assert.True(t, strings.HasPrefix(compacted.SerializedDashboard.(string), stateHashPrefix))
	assert.Equal(t, "test-dashboard", compacted.DisplayName)
	assert.Equal(t, "etag-123", compacted.Etag)

	// The original state is not mutated.
	assert.Equal(t, largeDashboard, state.SerializedDashboard)

	// Compacting is idempotent.
	out2, err := CompactState(GetResourceConfig("dashboards"), compacted)
	require.NoError(t, err)
	assert.Equal(t, compacted.SerializedDashboard, out2.(*DashboardState).SerializedDashboard)
}

// TestDashboardSerializedDashboardStateRules documents that serialized_dashboard carries
// two independent declarations: hashed_fields (persist only its hash, since the blob is
// large) and ignore_remote_changes (the server normalizes the content, so its remote hash
// never matches the config hash — drift is detected via etag instead). The two are
// orthogonal in general; serialized_dashboard just happens to need both.
func TestDashboardSerializedDashboardStateRules(t *testing.T) {
	cfg := GetResourceConfig("dashboards")
	path := structpath.NewStringKey(nil, "serialized_dashboard")

	ignoresRemote := false
	for _, rule := range cfg.IgnoreRemoteChanges {
		if path.HasPatternPrefix(rule.Field) {
			ignoresRemote = true
			break
		}
	}

	assert.True(t, slices.Contains(cfg.HashedFields, "serialized_dashboard"), "serialized_dashboard must be declared hashed_fields")
	assert.True(t, ignoresRemote, "serialized_dashboard must be ignore_remote_changes (server normalizes the content)")
}

// A dashboard create answered with 404 needs its folder: when creating the folder times out, the
// second create was never sent, so the deploy fails without looking the dashboard up.
func TestDashboardCreateReturnsFolderErrorWithoutRecovery(t *testing.T) {
	server := testserver.New(t)
	creates, mkdirs, lookups := 0, 0, 0
	server.Handle("POST", "/api/2.0/lakeview/dashboards", func(req testserver.Request) any {
		creates++
		return testserver.Response{StatusCode: 404, Body: map[string]string{"error_code": "RESOURCE_DOES_NOT_EXIST", "message": "parent folder does not exist"}}
	})
	server.Handle("POST", "/api/2.0/workspace/mkdirs", func(req testserver.Request) any {
		mkdirs++
		return testserver.Response{StatusCode: 504, Body: map[string]string{"error_code": "DEADLINE_EXCEEDED", "message": ""}}
	})
	server.Handle("GET", "/api/2.0/workspace/get-status", func(req testserver.Request) any {
		lookups++
		return testserver.Response{StatusCode: 404, Body: map[string]string{"error_code": "RESOURCE_DOES_NOT_EXIST", "message": "not found"}}
	})
	testserver.AddDefaultHandlers(server)
	client, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "testtoken"})
	require.NoError(t, err)

	ctx := env.Set(t.Context(), retry.IntervalMsVariable, "1")
	_, _, err = createLikeDeploy[DashboardState](t, ctx, "dashboards", client, &DashboardState{
		DisplayName:         "d",
		WarehouseId:         "w",
		ParentPath:          "/Workspace/Users/someone/folder",
		SerializedDashboard: "{}",
		Published:           true,
	})

	require.ErrorContains(t, err, "failed to create parent directory")
	assert.Equal(t, 1, creates)
	assert.Equal(t, 0, lookups)
}

// A dashboard found at the path after a create request that timed out, but in the trash, is
// treated as missing, as DoRead treats it: recovery repeats the create.
func TestDashboardCreateRecoveryRepeatsCreateForTrashedDashboard(t *testing.T) {
	server := testserver.New(t)
	creates, publishes := 0, 0
	server.Handle("POST", "/api/2.0/lakeview/dashboards", func(req testserver.Request) any {
		creates++
		if creates == 1 {
			return testserver.Response{StatusCode: 504, Body: map[string]string{"error_code": "DEADLINE_EXCEEDED", "message": ""}}
		}
		return dashboards.Dashboard{DashboardId: "new", DisplayName: "d", ParentPath: "/Workspace/Users/someone/folder"}
	})
	server.Handle("GET", "/api/2.0/workspace/get-status", func(req testserver.Request) any {
		return workspace.ObjectInfo{ObjectType: workspace.ObjectTypeDashboard, ResourceId: "old", Path: "/Workspace/Users/someone/folder/d.lvdash.json"}
	})
	server.Handle("GET", "/api/2.0/lakeview/dashboards/{dashboard_id}", func(req testserver.Request) any {
		return dashboards.Dashboard{DashboardId: "old", LifecycleState: dashboards.LifecycleStateTrashed, CreateTime: time.Now().UTC().Format(time.RFC3339)}
	})
	server.Handle("POST", "/api/2.0/lakeview/dashboards/{dashboard_id}/published", func(req testserver.Request) any {
		publishes++
		return dashboards.PublishedDashboard{}
	})
	testserver.AddDefaultHandlers(server)
	client, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "testtoken"})
	require.NoError(t, err)

	ctx := env.Set(t.Context(), retry.IntervalMsVariable, "1")
	id, _, err := createLikeDeploy[DashboardState](t, ctx, "dashboards", client, &DashboardState{
		DisplayName:         "d",
		WarehouseId:         "w",
		ParentPath:          "/Workspace/Users/someone/folder",
		SerializedDashboard: "{}",
		Published:           true,
	})

	require.NoError(t, err)
	assert.Equal(t, "new", id)
	assert.Equal(t, 2, creates)
	assert.Equal(t, 1, publishes)
}

// A dashboard found at the path after a create request that timed out, but created before this
// deployment, is not taken over; the error names it by its workspace file, not its opaque ID.
func TestDashboardCreateRecoveryNamesForeignDashboardByPath(t *testing.T) {
	server := testserver.New(t)
	creates := 0
	server.Handle("POST", "/api/2.0/lakeview/dashboards", func(req testserver.Request) any {
		creates++
		return testserver.Response{StatusCode: 504, Body: map[string]string{"error_code": "DEADLINE_EXCEEDED", "message": ""}}
	})
	server.Handle("GET", "/api/2.0/workspace/get-status", func(req testserver.Request) any {
		return workspace.ObjectInfo{ObjectType: workspace.ObjectTypeDashboard, ResourceId: "old", Path: "/Workspace/Users/someone/folder/d.lvdash.json"}
	})
	server.Handle("GET", "/api/2.0/lakeview/dashboards/{dashboard_id}", func(req testserver.Request) any {
		return dashboards.Dashboard{DashboardId: "old", LifecycleState: dashboards.LifecycleStateActive, CreateTime: time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)}
	})
	testserver.AddDefaultHandlers(server)
	client, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "testtoken"})
	require.NoError(t, err)

	ctx := env.Set(t.Context(), retry.IntervalMsVariable, "1")
	_, _, err = createLikeDeploy[DashboardState](t, ctx, "dashboards", client, &DashboardState{
		DisplayName:         "d",
		WarehouseId:         "w",
		ParentPath:          "/Workspace/Users/someone/folder",
		SerializedDashboard: "{}",
		Published:           true,
	})

	require.ErrorContains(t, err, "/Workspace/Users/someone/folder/d.lvdash.json exists but was not created by this deployment")
	assert.Equal(t, 1, creates)
}
