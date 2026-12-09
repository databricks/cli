package sandbox

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/databricks-sdk-go"
	sdk "github.com/databricks/databricks-sdk-go/service/sandbox"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEnsureRunningLifecycle(t *testing.T) {
	type requestStep struct {
		method string
		path   string
		status string
	}

	for _, tc := range []struct {
		name          string
		initialStatus string
		steps         []requestStep
		wantStatus    string
		wantErr       string
		wantStarts    int32
	}{
		{
			name:          "stopping waits for stopped before starting",
			initialStatus: "Stopping",
			steps: []requestStep{
				{method: http.MethodGet, path: "/api/2.0/sandboxes/test-id", status: "Stopped"},
				{method: http.MethodPost, path: "/api/2.0/sandboxes/test-id" + "/start", status: "Pending"},
				{method: http.MethodGet, path: "/api/2.0/sandboxes/test-id", status: "Running"},
			},
			wantStatus: "Running",
			wantStarts: 1,
		},
		{
			name:          "stopped starts normally",
			initialStatus: "Stopped",
			steps: []requestStep{
				{method: http.MethodPost, path: "/api/2.0/sandboxes/test-id" + "/start", status: "Pending"},
				{method: http.MethodGet, path: "/api/2.0/sandboxes/test-id", status: "Running"},
			},
			wantStatus: "Running",
			wantStarts: 1,
		},
		{
			name:          "stopped starts synchronously",
			initialStatus: "Stopped",
			steps: []requestStep{
				{method: http.MethodPost, path: "/api/2.0/sandboxes/test-id/start", status: "Running"},
			},
			wantStatus: "Running",
			wantStarts: 1,
		},
		{
			name:          "creating waits without another start",
			initialStatus: "Creating",
			steps: []requestStep{
				{method: http.MethodGet, path: "/api/2.0/sandboxes/test-id", status: "Running"},
			},
			wantStatus: "Running",
		},
		{
			name: "initial fetch observes running",
			steps: []requestStep{
				{method: http.MethodGet, path: "/api/2.0/sandboxes/test-id", status: "Running"},
			},
			wantStatus: "Running",
		},
		{
			name: "initial fetch observes pending",
			steps: []requestStep{
				{method: http.MethodGet, path: "/api/2.0/sandboxes/test-id", status: "Pending"},
				{method: http.MethodGet, path: "/api/2.0/sandboxes/test-id", status: "Running"},
			},
			wantStatus: "Running",
		},
		{
			name:          "running is a no-op",
			initialStatus: "Running",
			wantStatus:    "Running",
		},
		{
			name:          "stale stopped read after start is tolerated",
			initialStatus: "Stopped",
			steps: []requestStep{
				{method: http.MethodPost, path: "/api/2.0/sandboxes/test-id/start", status: "Pending"},
				{method: http.MethodGet, path: "/api/2.0/sandboxes/test-id", status: "Stopped"},
				{method: http.MethodGet, path: "/api/2.0/sandboxes/test-id", status: "Running"},
			}, wantStatus: "Running", wantStarts: 1,
		},
		{
			name:          "stopped after start remains an error",
			initialStatus: "Stopped",
			steps: []requestStep{
				{method: http.MethodPost, path: "/api/2.0/sandboxes/test-id" + "/start", status: "Pending"},
				{method: http.MethodGet, path: "/api/2.0/sandboxes/test-id", status: "Pending"},
				{method: http.MethodGet, path: "/api/2.0/sandboxes/test-id", status: "Stopped"},
			},
			wantErr:    `sandbox sandboxes/test-id stopped before becoming ready`,
			wantStarts: 1,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var requestCount atomic.Int32
			var startCount atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/.well-known/databricks-config" {
					assert.NoError(t, json.NewEncoder(w).Encode(map[string]string{
						"oidc_endpoint": "https://workspace.example.test/oidc",
					}))
					return
				}

				index := int(requestCount.Add(1) - 1)
				if index >= len(tc.steps) {
					t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
					http.Error(w, "unexpected request", http.StatusInternalServerError)
					return
				}

				step := tc.steps[index]
				assert.Equal(t, step.method, r.Method)
				assert.Equal(t, step.path, r.URL.Path)
				if r.Method == http.MethodPost && r.URL.Path == "/api/2.0/sandboxes/test-id"+"/start" {
					startCount.Add(1)
				}
				assert.NoError(t, json.NewEncoder(w).Encode(sdk.Sandbox{Name: "sandboxes/test-id", Status: &sdk.SandboxStatus{State: sdk.SandboxState("SANDBOX_STATE_" + strings.ToUpper(step.status))}}))
			}))
			t.Cleanup(server.Close)

			workspaceClient, err := databricks.NewWorkspaceClient(&databricks.Config{
				Host:  server.URL,
				Token: "test-token",
			})
			require.NoError(t, err)
			api, err := newSandboxAPI(t.Context(), workspaceClient)
			require.NoError(t, err)

			ctx := cmdio.MockDiscard(t.Context())
			var initial *sdk.Sandbox
			var got *sdk.Sandbox
			if tc.initialStatus == "" {
				got, err = api.waitForRunning(ctx, "test-id", nil, true, nil)
			} else {
				state := sdk.SandboxState("SANDBOX_STATE_" + strings.ToUpper(tc.initialStatus))
				if tc.initialStatus == "Creating" {
					state = sdk.SandboxStateSandboxStatePending
				}
				initial = &sdk.Sandbox{Name: "sandboxes/test-id", DisplayName: "project", Status: &sdk.SandboxStatus{State: state}}
				got, err = ensureRunning(ctx, api, "test-id", initial)
			}
			if tc.wantErr != "" {
				require.EqualError(t, err, tc.wantErr)
				assert.Nil(t, got)
			} else {
				require.NoError(t, err)
				require.NotNil(t, got)
				assert.Equal(t, tc.wantStatus, sandboxStatus(got))
				if tc.initialStatus == "Running" {
					assert.Same(t, initial, got)
				}
			}
			assert.Equal(t, int32(len(tc.steps)), requestCount.Load())
			assert.Equal(t, tc.wantStarts, startCount.Load())
		})
	}
}

func TestStartReportsWhetherSandboxWasAlreadyRunning(t *testing.T) {
	for _, tc := range []struct {
		name, initial, response, message string
		requests                         []string
	}{
		{"synchronous start", "STOPPED", "RUNNING", "Started test-id", []string{"GET", "POST"}},
		{"asynchronous start", "STOPPED", "PENDING", "Started test-id", []string{"GET", "POST", "GET"}},
		{"already running", "RUNNING", "", "Already running test-id", []string{"GET"}},
		{"already pending", "PENDING", "", "Started test-id", []string{"GET", "GET"}},
		{"stopping waits before start", "STOPPING", "PENDING", "Started test-id", []string{"GET", "GET", "POST", "GET"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var requests []string
			api := newLifecycleFaultAPI(t, "", func(w http.ResponseWriter, r *http.Request) {
				path := "/api/2.0/sandboxes/test-id"
				if r.Method == http.MethodPost {
					path += "/start"
				}
				assert.Equal(t, path, r.URL.Path)
				requests = append(requests, r.Method)
				state := "RUNNING"
				if len(requests) == 1 {
					state = tc.initial
				}
				if tc.initial == "STOPPING" && len(requests) == 2 {
					state = "STOPPED"
				}
				if r.Method == http.MethodPost {
					state = tc.response
				}
				_, _ = fmt.Fprintf(w, `{"name":"sandboxes/test-id","display_name":"project","status":{"state":"SANDBOX_STATE_%s"}}`, state)
			})
			w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: api.w.Config.Host, Token: api.w.Config.Token})
			require.NoError(t, err)
			ctx, _ := stateCtx(t)
			ctx, stderr := cmdio.NewTestContextWithStderr(cmdctx.SetWorkspaceClient(ctx, w))
			cmd := newStartCommand()
			cmd.SetContext(ctx)
			require.NoError(t, cmd.RunE(cmd, []string{"test-id"}))
			assert.Contains(t, stderr.String(), tc.message)
			assert.Equal(t, tc.requests, requests)
			assert.Equal(t, []cachedSandbox{{ID: "test-id", Name: "project"}}, getSandboxes(ctx, w.Config.Host))
			// A second invocation must observe Running and avoid another start request.
			stderr.Reset()
			require.NoError(t, cmd.RunE(cmd, []string{"test-id"}))
			assert.Contains(t, stderr.String(), "Already running test-id")
			assert.Equal(t, append(tc.requests, "GET"), requests)
		})
	}
}
