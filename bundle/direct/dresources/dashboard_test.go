package dresources

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/libs/structs/structpath"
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
