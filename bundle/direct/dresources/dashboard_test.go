package dresources

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/retry"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/cli/libs/testserver"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/experimental/mocks"
	"github.com/databricks/databricks-sdk-go/service/dashboards"
	"github.com/databricks/databricks-sdk-go/service/workspace"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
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

func TestDashboardDoReadEtag(t *testing.T) {
	for _, tc := range []struct {
		name      string
		remote    *dashboards.Dashboard
		readErr   error
		want      string
		wantErr   error
		wantError string
	}{
		{
			name:   "active dashboard needs only the draft GET",
			remote: &dashboards.Dashboard{Etag: "etag-1", LifecycleState: dashboards.LifecycleStateActive},
			want:   "etag-1",
		},
		{
			name:    "trashed dashboard is missing",
			remote:  &dashboards.Dashboard{Etag: "etag-1", LifecycleState: dashboards.LifecycleStateTrashed},
			wantErr: apierr.ErrNotFound,
		},
		{
			name:      "missing etag fails closed",
			remote:    &dashboards.Dashboard{LifecycleState: dashboards.LifecycleStateActive},
			wantError: "remote state etag is missing or empty",
		},
		{
			name:    "missing dashboard error is preserved",
			readErr: apierr.ErrNotFound,
			wantErr: apierr.ErrNotFound,
		},
		{
			name:    "read failure is preserved",
			readErr: apierr.ErrPermissionDenied,
			wantErr: apierr.ErrPermissionDenied,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			clientMock := mocks.NewMockWorkspaceClient(t)
			lakeview := clientMock.GetMockLakeviewAPI()
			lakeview.EXPECT().Get(ctx, dashboards.GetDashboardRequest{DashboardId: "dashboard-id"}).Return(tc.remote, tc.readErr).Once()
			resource := (&ResourceDashboard{}).New(clientMock.WorkspaceClient)

			etag, err := resource.DoReadEtag(ctx, "dashboard-id")
			assert.Equal(t, tc.want, etag)
			switch {
			case tc.wantErr != nil:
				require.ErrorIs(t, err, tc.wantErr)
			case tc.wantError != "":
				require.ErrorContains(t, err, tc.wantError)
			default:
				require.NoError(t, err)
			}
			assert.Len(t, lakeview.Calls, 1)
		})
	}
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

func TestDashboardSerializedContentMatchesNormalizations(t *testing.T) {
	for _, tc := range []struct {
		name           string
		remote         string
		desired        string
		datasetCatalog string
		datasetSchema  string
		want           bool
	}{
		{
			name:    "missing page type defaults to canvas",
			remote:  `{"pages":[{"name":"page","pageType":"PAGE_TYPE_CANVAS"}]}`,
			desired: `{"pages":[{"name":"page"}]}`,
			want:    true,
		},
		{
			name:    "explicit canvas page",
			remote:  `{"pages":[{"name":"page","pageType":"PAGE_TYPE_CANVAS"}]}`,
			desired: `{"pages":[{"name":"page","pageType":"PAGE_TYPE_CANVAS"}]}`,
			want:    true,
		},
		{
			name:    "explicit global filters page",
			remote:  `{"pages":[{"name":"filters","pageType":"PAGE_TYPE_GLOBAL_FILTERS"}]}`,
			desired: `{"pages":[{"name":"filters","pageType":"PAGE_TYPE_GLOBAL_FILTERS"}]}`,
			want:    true,
		},
		{
			name:    "other explicit page type",
			remote:  `{"pages":[{"name":"page","pageType":"PAGE_TYPE_FUTURE"}]}`,
			desired: `{"pages":[{"name":"page","pageType":"PAGE_TYPE_FUTURE"}]}`,
			want:    true,
		},
		{
			name:    "explicit empty page type is not defaulted",
			remote:  `{"pages":[{"pageType":""}]}`,
			desired: `{"pages":[{"pageType":""}]}`,
			want:    true,
		},
		{
			name:    "explicit null page type is not defaulted",
			remote:  `{"pages":[{"pageType":null}]}`,
			desired: `{"pages":[{"pageType":null}]}`,
			want:    true,
		},
		{
			name:    "different explicit page type is not adopted",
			remote:  `{"pages":[{"name":"filters","pageType":"PAGE_TYPE_CANVAS"}]}`,
			desired: `{"pages":[{"name":"filters","pageType":"PAGE_TYPE_GLOBAL_FILTERS"}]}`,
		},
		{
			name:    "missing page type does not match global filters",
			remote:  `{"pages":[{"name":"page","pageType":"PAGE_TYPE_GLOBAL_FILTERS"}]}`,
			desired: `{"pages":[{"name":"page"}]}`,
		},
		{
			name:           "catalog and schema overrides replace authored values on every dataset",
			remote:         `{"datasets":[{"name":"first","catalog":"cat","schema":"sch"},{"name":"second","catalog":"cat","schema":"sch"}]}`,
			desired:        `{"datasets":[{"name":"first","catalog":"old-cat","schema":"old-sch"},{"name":"second"}]}`,
			datasetCatalog: "cat",
			datasetSchema:  "sch",
			want:           true,
		},
		{
			name:           "catalog override preserves authored schema",
			remote:         `{"datasets":[{"name":"data","catalog":"cat","schema":"authored"}]}`,
			desired:        `{"datasets":[{"name":"data","catalog":"old-cat","schema":"authored"}]}`,
			datasetCatalog: "cat",
			want:           true,
		},
		{
			name:          "schema override preserves authored catalog",
			remote:        `{"datasets":[{"name":"data","catalog":"authored","schema":"sch"}]}`,
			desired:       `{"datasets":[{"name":"data","catalog":"authored","schema":"old-sch"}]}`,
			datasetSchema: "sch",
			want:          true,
		},
		{
			name:    "dataset fields without overrides remain authored",
			remote:  `{"datasets":[{"name":"data","catalog":"other","schema":"sch"}]}`,
			desired: `{"datasets":[{"name":"data","catalog":"cat","schema":"sch"}]}`,
		},
		{
			name:           "other dataset changes are not adopted",
			remote:         `{"datasets":[{"name":"other","catalog":"cat","schema":"sch"}]}`,
			desired:        `{"datasets":[{"name":"data"}]}`,
			datasetCatalog: "cat",
			datasetSchema:  "sch",
		},
		{
			name:    "page defaults preserve exact large numbers",
			remote:  `{"pages":[{"pageType":"PAGE_TYPE_CANVAS","value":9007199254740993}]}`,
			desired: `{"pages":[{"value":9007199254740993}]}`,
			want:    true,
		},
		{
			name:    "page defaults do not hide different large numbers",
			remote:  `{"pages":[{"pageType":"PAGE_TYPE_CANVAS","value":9007199254740992}]}`,
			desired: `{"pages":[{"value":9007199254740993}]}`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, dashboardSerializedContentMatches(tc.remote, tc.desired, tc.datasetCatalog, tc.datasetSchema))
		})
	}
}

func TestDashboardDoUpdateRecoversNormalizedPageTypes(t *testing.T) {
	for _, tc := range []struct {
		name        string
		status      int
		wantPatches int32
		wantAborted int32
	}{
		{
			name:        "lost 504 response",
			status:      http.StatusGatewayTimeout,
			wantPatches: 1,
		},
		{
			name:        "SDK retries 503 with the original etag",
			status:      http.StatusServiceUnavailable,
			wantPatches: 2,
			wantAborted: 1,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			server, client := setupTestServerClient(t)
			resource := (&ResourceDashboard{}).New(client)
			created, err := client.Lakeview.Create(ctx, dashboards.CreateDashboardRequest{Dashboard: dashboards.Dashboard{
				DisplayName:         "dashboard",
				ParentPath:          "/Workspace",
				WarehouseId:         "warehouse-1",
				SerializedDashboard: "{}",
			}})
			require.NoError(t, err)

			faultBody, err := json.Marshal(map[string]any{
				"pattern":       "PATCH /api/2.0/lakeview/dashboards/*",
				"status_code":   tc.status,
				"body":          `{"error_code":"DEADLINE_EXCEEDED","message":"Fault injected by test."}`,
				"after_handler": true,
				"times":         1,
			})
			require.NoError(t, err)
			faultRequest, err := http.NewRequestWithContext(ctx, http.MethodPost, server.URL+"/__testserver/fault", bytes.NewReader(faultBody))
			require.NoError(t, err)
			faultRequest.Header.Set("Authorization", "Bearer testtoken")
			faultResponse, err := http.DefaultClient.Do(faultRequest)
			require.NoError(t, err)
			require.NoError(t, faultResponse.Body.Close())
			require.Equal(t, http.StatusOK, faultResponse.StatusCode)

			const desired = `{"datasets":[{"name":"data","catalog":"old-cat","schema":"old-sch"}],"pages":[{"name":"canvas","value":9007199254740993},{"name":"filters","pageType":"PAGE_TYPE_GLOBAL_FILTERS"}]}`
			var patches, publishes, aborted atomic.Int32
			server.RequestCallback = func(request *testserver.Request) {
				if request.Method == http.MethodPatch {
					patches.Add(1)
					var body dashboards.Dashboard
					assert.NoError(t, json.Unmarshal(request.Body, &body))
					assert.Equal(t, created.Etag, body.Etag)
					assert.Equal(t, desired, body.SerializedDashboard)
					assert.Equal(t, "cat", request.URL.Query().Get("dataset_catalog"))
					assert.Equal(t, "sch", request.URL.Query().Get("dataset_schema"))
				}
				if request.Method == http.MethodPost && strings.HasSuffix(request.URL.Path, "/published") {
					publishes.Add(1)
				}
			}
			server.ResponseCallback = func(request *testserver.Request, response *testserver.EncodedResponse) {
				if request.Method == http.MethodPatch && response.StatusCode == http.StatusConflict {
					aborted.Add(1)
					var apiError struct {
						ErrorCode string `json:"error_code"`
					}
					assert.NoError(t, json.Unmarshal(response.Body, &apiError))
					assert.Equal(t, "ABORTED", apiError.ErrorCode)
				}
			}
			config := &DashboardState{
				DisplayName:         "dashboard",
				ParentPath:          "/Workspace",
				WarehouseId:         "warehouse-1",
				SerializedDashboard: desired,
				DatasetCatalog:      "cat",
				DatasetSchema:       "sch",
				Etag:                created.Etag,
				Published:           true,
			}
			entry := &PlanEntry{RemoteState: &DashboardState{Etag: created.Etag}}
			remote, err := resource.DoUpdate(ctx, created.DashboardId, config, entry)
			require.NoError(t, err)
			require.NotNil(t, remote)
			assert.Equal(t, tc.wantPatches, patches.Load())
			assert.Equal(t, tc.wantAborted, aborted.Load())
			assert.Equal(t, int32(1), publishes.Load())
			assert.NotEqual(t, created.Etag, config.Etag)
			assert.Equal(t, config.Etag, remote.Etag)
			assert.Equal(t, desired, remote.SerializedDashboard)
			assert.True(t, remote.Published)

			stored, err := client.Lakeview.Get(ctx, dashboards.GetDashboardRequest{DashboardId: created.DashboardId})
			require.NoError(t, err)
			assert.Equal(t, config.Etag, stored.Etag)
			assert.Equal(t, "{\"datasets\":[{\"catalog\":\"cat\",\"name\":\"data\",\"schema\":\"sch\"}],\"pages\":[{\"name\":\"canvas\",\"pageType\":\"PAGE_TYPE_CANVAS\",\"value\":9007199254740993},{\"name\":\"filters\",\"pageType\":\"PAGE_TYPE_GLOBAL_FILTERS\"}]}\n", stored.SerializedDashboard)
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
}

func TestDashboardDoUpdateWithoutPlannedEtagFails(t *testing.T) {
	m := mocks.NewMockWorkspaceClient(t)
	r := (&ResourceDashboard{}).New(m.WorkspaceClient)
	config := &DashboardState{
		SerializedDashboard: "{}",
		Etag:                "loaded-baseline",
	}
	_, err := r.DoUpdate(t.Context(), "dashboard-id", config, &PlanEntry{})
	require.ErrorContains(t, err, "cannot update dashboard without a planned etag")
}

func TestDashboardDoUpdateReportsUnrecoveredError(test *testing.T) {
	for _, testCase := range []struct {
		name         string
		updateErr    *apierr.APIError
		recoveryRead bool
		wantAdvice   bool
	}{
		{
			name:         "etag conflict",
			updateErr:    &apierr.APIError{StatusCode: http.StatusConflict, ErrorCode: "ABORTED"},
			recoveryRead: true,
			wantAdvice:   true,
		},
		{
			name:         "unrecovered transient error",
			updateErr:    &apierr.APIError{StatusCode: http.StatusGatewayTimeout, ErrorCode: "DEADLINE_EXCEEDED"},
			recoveryRead: true,
		},
		{
			name:      "permanent error",
			updateErr: &apierr.APIError{StatusCode: http.StatusBadRequest, ErrorCode: "INVALID_PARAMETER_VALUE"},
		},
	} {
		test.Run(testCase.name, func(test *testing.T) {
			ctx := test.Context()
			clientMock := mocks.NewMockWorkspaceClient(test)
			lakeview := clientMock.GetMockLakeviewAPI()
			resource := (&ResourceDashboard{}).New(clientMock.WorkspaceClient)
			config := &DashboardState{
				DisplayName:         "new",
				SerializedDashboard: "{}",
				Etag:                "deployed-etag",
				Published:           true,
			}
			entry := &PlanEntry{RemoteState: &DashboardState{Etag: "planned-etag"}}
			lakeview.EXPECT().Update(ctx, dashboards.UpdateDashboardRequest{
				DashboardId: "dashboard-id",
				Dashboard: dashboards.Dashboard{
					DisplayName:         "new",
					SerializedDashboard: "{}",
					Etag:                "planned-etag",
				},
			}).Return(nil, testCase.updateErr).Once()
			if testCase.recoveryRead {
				lakeview.EXPECT().Get(mock.Anything, dashboards.GetDashboardRequest{DashboardId: "dashboard-id"}).
					Return(&dashboards.Dashboard{DisplayName: "concurrent", Etag: "other-etag"}, nil).Once()
			}

			remote, err := resource.DoUpdate(ctx, "dashboard-id", config, entry)
			require.ErrorIs(test, err, testCase.updateErr)
			apiErr, ok := errors.AsType[*apierr.APIError](err)
			require.True(test, ok)
			assert.Same(test, testCase.updateErr, apiErr)
			if testCase.wantAdvice {
				assert.ErrorContains(test, err, "inspect the remote resource")
				assert.ErrorContains(test, err, "run 'bundle plan' to create a fresh plan")
			} else {
				assert.Same(test, testCase.updateErr, err)
			}
			assert.Nil(test, remote)
			assert.Equal(test, "deployed-etag", config.Etag)
		})
	}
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
}

// The written etag, not the planned one, must reach state, or the next plan reports the
// dashboard's own update as a remote edit.
func TestDashboardDoUpdateRecordsWrittenEtagWhenPublishFails(t *testing.T) {
	var recorded any
	ctx := WithProgress(t.Context(), func(_ string, state any, _ string) { recorded = state })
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
	publishErr := &apierr.APIError{StatusCode: http.StatusBadRequest, ErrorCode: "INVALID_PARAMETER_VALUE"}
	m.GetMockLakeviewAPI().EXPECT().Update(ctx, request("planned-etag")).Return(response("written-etag"), nil).Once()
	m.GetMockLakeviewAPI().EXPECT().Publish(mock.Anything, dashboards.PublishRequest{
		DashboardId:     "dashboard-id",
		WarehouseId:     "warehouse-1",
		ForceSendFields: []string{"EmbedCredentials"},
	}).Return(nil, publishErr).Once()

	remote, err := r.DoUpdate(ctx, "dashboard-id", config, entry)
	require.ErrorIs(t, err, publishErr)
	assert.Nil(t, remote)
	state, ok := recorded.(*DashboardState)
	require.True(t, ok)
	assert.Equal(t, "written-etag", state.Etag)
	assert.False(t, state.Published)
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
