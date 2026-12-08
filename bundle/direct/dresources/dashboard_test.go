package dresources

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/cli/libs/testserver"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/experimental/mocks"
	"github.com/databricks/databricks-sdk-go/service/dashboards"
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

func TestDashboardUpdateMatches(t *testing.T) {
	desired := dashboards.Dashboard{
		DisplayName:         "dashboard",
		ParentPath:          "/Workspace/Users/test",
		WarehouseId:         "warehouse-1",
		SerializedDashboard: `{"pages":[{"name":"page","displayName":"Page"}],"datasets":[{"name":"data"}]}`,
	}
	remote := &dashboards.Dashboard{
		DisplayName:         "dashboard",
		ParentPath:          "/Users/test",
		WarehouseId:         "warehouse-1",
		SerializedDashboard: "{\"datasets\":[{\"name\":\"data\"}],\"pages\":[{\"displayName\":\"Page\",\"name\":\"page\",\"pageType\":\"PAGE_TYPE_CANVAS\"}]}\n",
	}

	assert.True(t, dashboardUpdateMatches(remote, desired, "", ""))
	withOverrides := *remote
	withOverrides.SerializedDashboard = strings.ReplaceAll(withOverrides.SerializedDashboard, `"name":"data"`, `"name":"data","catalog":"cat","schema":"sch"`)
	assert.True(t, dashboardUpdateMatches(&withOverrides, desired, "cat", "sch"))

	changed := *remote
	changed.DisplayName = "other"
	assert.False(t, dashboardUpdateMatches(&changed, desired, "", ""))
	changed = *remote
	changed.ParentPath = "/Users/other"
	assert.False(t, dashboardUpdateMatches(&changed, desired, "", ""))
	changed = *remote
	changed.WarehouseId = "warehouse-2"
	assert.False(t, dashboardUpdateMatches(&changed, desired, "", ""))
	changed = *remote
	changed.SerializedDashboard = strings.ReplaceAll(changed.SerializedDashboard, "Page", "Concurrent edit")
	assert.False(t, dashboardUpdateMatches(&changed, desired, "", ""))
}

func TestDashboardSerializedContentMatches(t *testing.T) {
	for _, tc := range []struct {
		name    string
		remote  string
		desired string
		want    bool
	}{
		{
			name:    "formatting and key order preserve exact numbers",
			remote:  "{\"large\":9007199254740993,\"value\":1}\n",
			desired: `{ "value": 1, "large": 9007199254740993 }`,
			want:    true,
		},
		{
			name:    "distinct large integers",
			remote:  `{"value":9007199254740993}`,
			desired: `{"value":9007199254740992}`,
		},
		{
			name:    "distinct negative large integers",
			remote:  `{"value":-9007199254740993}`,
			desired: `{"value":-9007199254740992}`,
		},
		{
			name:    "distinct precise decimals",
			remote:  `{"value":1.0000000000000000001}`,
			desired: `{"value":1.0000000000000000002}`,
		},
		{
			name:    "number spelling changes fail closed",
			remote:  `{"value":1.0}`,
			desired: `{"value":1}`,
		},
		{
			name:    "empty input",
			desired: `{}`,
		},
		{
			name:    "invalid JSON",
			remote:  `{"value":}`,
			desired: `{}`,
		},
		{
			name:    "invalid number",
			remote:  `{"value":01}`,
			desired: `{"value":1}`,
		},
		{
			name:    "trailing object",
			remote:  `{} {}`,
			desired: `{}`,
		},
		{
			name:    "trailing scalar",
			remote:  `{} null`,
			desired: `{}`,
		},
		{
			name:    "trailing invalid input",
			remote:  `{} invalid`,
			desired: `{}`,
		},
		{
			name:    "non-object",
			remote:  `[]`,
			desired: `[]`,
		},
		{
			name:    "null",
			remote:  `null`,
			desired: `null`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, dashboardSerializedContentMatches(tc.remote, tc.desired, "", ""))
			assert.Equal(t, tc.want, dashboardSerializedContentMatches(tc.desired, tc.remote, "", ""))
		})
	}
}

func TestDashboardDoUpdateDoesNotAdoptDifferentLargeInteger(t *testing.T) {
	ctx := t.Context()
	server, client := setupTestServerClient(t)
	resource := (&ResourceDashboard{}).New(client)
	desired := dashboards.Dashboard{
		DisplayName:         "dashboard",
		ParentPath:          "/Workspace",
		WarehouseId:         "warehouse-1",
		SerializedDashboard: `{"value":9007199254740992}`,
	}
	created, err := client.Lakeview.Create(ctx, dashboards.CreateDashboardRequest{Dashboard: desired})
	require.NoError(t, err)
	concurrent := desired
	concurrent.Etag = created.Etag
	concurrent.SerializedDashboard = `{"value":9007199254740993}`
	edited, err := client.Lakeview.Update(ctx, dashboards.UpdateDashboardRequest{
		DashboardId: created.DashboardId,
		Dashboard:   concurrent,
	})
	require.NoError(t, err)
	require.NotEqual(t, created.Etag, edited.Etag)

	var patches atomic.Int32
	var publishes atomic.Int32
	server.RequestCallback = func(request *testserver.Request) {
		if request.Method == http.MethodPatch {
			patches.Add(1)
		}
		if request.Method == http.MethodPost && strings.HasSuffix(request.URL.Path, "/published") {
			publishes.Add(1)
		}
	}
	config := &DashboardState{
		DisplayName:         desired.DisplayName,
		ParentPath:          desired.ParentPath,
		WarehouseId:         desired.WarehouseId,
		SerializedDashboard: desired.SerializedDashboard,
		Etag:                created.Etag,
		Published:           true,
	}
	entry := &PlanEntry{RemoteState: &DashboardState{Etag: created.Etag}}
	remote, err := resource.DoUpdate(ctx, created.DashboardId, config, entry)
	var apiError *apierr.APIError
	require.ErrorAs(t, err, &apiError)
	assert.Equal(t, http.StatusConflict, apiError.StatusCode)
	assert.Equal(t, "ABORTED", apiError.ErrorCode)
	assert.Equal(t, "The dashboard was modified. Fetch it again before updating.", apiError.Message)
	assert.Nil(t, remote)
	assert.Equal(t, int32(1), patches.Load())
	assert.Zero(t, publishes.Load())
	assert.Equal(t, created.Etag, config.Etag)
	assert.Empty(t, config.successfulUpdateEtag)
}

func TestDashboardDoUpdateWithoutPlannedEtagFails(t *testing.T) {
	m := mocks.NewMockWorkspaceClient(t)
	r := (&ResourceDashboard{}).New(m.WorkspaceClient)
	config := &DashboardState{
		SerializedDashboard: "{}",
		Etag:                "loaded-baseline",
	}
	_, err := r.DoUpdate(t.Context(), "dashboard-id", config, nil)
	require.ErrorContains(t, err, "cannot update dashboard without a planned etag")
}

func TestDashboardDoUpdateUsesPlannedEtagInsteadOfLoadedEtag(t *testing.T) {
	ctx := t.Context()
	m := mocks.NewMockWorkspaceClient(t)
	r := (&ResourceDashboard{}).New(m.WorkspaceClient)
	config := &DashboardState{
		DisplayName:         "new",
		WarehouseId:         "warehouse-1",
		SerializedDashboard: "{}",
		Etag:                "loaded-baseline",
	}
	entry := &deployplan.PlanEntry{RemoteState: &DashboardState{
		Etag: "planned-etag",
	}}
	m.GetMockLakeviewAPI().EXPECT().Update(ctx, dashboards.UpdateDashboardRequest{
		DashboardId: "dashboard-id",
		Dashboard: dashboards.Dashboard{
			DisplayName:         "new",
			WarehouseId:         "warehouse-1",
			SerializedDashboard: "{}",
			Etag:                "planned-etag",
		},
	}).Return(&dashboards.Dashboard{
		DashboardId:         "dashboard-id",
		DisplayName:         "new",
		WarehouseId:         "warehouse-1",
		SerializedDashboard: "{}",
		Etag:                "written-etag",
	}, nil).Once()

	_, err := r.DoUpdate(ctx, "dashboard-id", config, entry)
	require.NoError(t, err)
	require.Equal(t, "written-etag", config.Etag)
	require.Equal(t, "written-etag", config.successfulUpdateEtag)
}

func TestDashboardDoUpdateReusesSuccessfulEtagAfterPublishFailure(t *testing.T) {
	ctx := t.Context()
	m := mocks.NewMockWorkspaceClient(t)
	r := (&ResourceDashboard{}).New(m.WorkspaceClient)
	config := &DashboardState{
		DisplayName:         "new",
		WarehouseId:         "warehouse-1",
		SerializedDashboard: "{}",
		Etag:                "loaded-baseline",
		Published:           true,
	}
	entry := &deployplan.PlanEntry{RemoteState: &DashboardState{
		Etag: "planned-etag",
	}}
	request := func(etag string) dashboards.UpdateDashboardRequest {
		return dashboards.UpdateDashboardRequest{
			DashboardId: "dashboard-id",
			Dashboard: dashboards.Dashboard{
				DisplayName:         "new",
				WarehouseId:         "warehouse-1",
				SerializedDashboard: "{}",
				Etag:                etag,
			},
		}
	}
	response := func(etag string) *dashboards.Dashboard {
		return &dashboards.Dashboard{
			DashboardId:         "dashboard-id",
			DisplayName:         "new",
			WarehouseId:         "warehouse-1",
			SerializedDashboard: "{}",
			Etag:                etag,
		}
	}
	m.GetMockLakeviewAPI().EXPECT().Update(ctx, request("planned-etag")).Return(response("written-etag"), nil).Once()
	m.GetMockLakeviewAPI().EXPECT().Publish(ctx, dashboards.PublishRequest{
		DashboardId:     "dashboard-id",
		WarehouseId:     "warehouse-1",
		ForceSendFields: []string{"EmbedCredentials"},
	}).Return(nil, &apierr.APIError{StatusCode: http.StatusGatewayTimeout}).Once()
	m.GetMockLakeviewAPI().EXPECT().Update(ctx, request("written-etag")).Return(response("written-etag-2"), nil).Once()
	m.GetMockLakeviewAPI().EXPECT().Publish(ctx, dashboards.PublishRequest{
		DashboardId:     "dashboard-id",
		WarehouseId:     "warehouse-1",
		ForceSendFields: []string{"EmbedCredentials"},
	}).Return(&dashboards.PublishedDashboard{WarehouseId: "warehouse-1"}, nil).Once()

	_, err := r.DoUpdate(ctx, "dashboard-id", config, entry)
	require.Error(t, err)
	_, err = r.DoUpdate(ctx, "dashboard-id", config, entry)
	require.NoError(t, err)
	require.Equal(t, "written-etag-2", config.Etag)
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
