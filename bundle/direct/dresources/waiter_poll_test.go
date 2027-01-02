package dresources

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/retry"
	"github.com/databricks/cli/libs/testserver"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/service/serving"
	"github.com/databricks/databricks-sdk-go/service/sql"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// scriptedClient returns a client whose GET of path answers with responses in order, repeating the
// last one.
func scriptedClient(t *testing.T, path string, responses []any) *databricks.WorkspaceClient {
	t.Helper()
	server := testserver.New(t)
	reads := 0
	server.Handle("GET", path, func(req testserver.Request) any {
		resp := responses[min(reads, len(responses)-1)]
		reads++
		return resp
	})
	client, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "testtoken"})
	require.NoError(t, err)
	return client
}

// noSDKWaitWarehouses and noSDKWaitEndpoints fail the test if the copy under test calls the SDK's
// waiter instead of polling itself, as it would without its fake-clock branch.
type noSDKWaitWarehouses struct {
	sql.WarehousesInterface
	t *testing.T
}

func (w noSDKWaitWarehouses) WaitGetWarehouseRunning(context.Context, string, time.Duration, func(*sql.GetWarehouseResponse)) (*sql.GetWarehouseResponse, error) {
	w.t.Error("the copy called the SDK's WaitGetWarehouseRunning")
	return nil, errors.New("called the SDK's waiter")
}

func (w noSDKWaitWarehouses) WaitGetWarehouseStopped(context.Context, string, time.Duration, func(*sql.GetWarehouseResponse)) (*sql.GetWarehouseResponse, error) {
	w.t.Error("the copy called the SDK's WaitGetWarehouseStopped")
	return nil, errors.New("called the SDK's waiter")
}

type noSDKWaitEndpoints struct {
	serving.ServingEndpointsInterface
	t *testing.T
}

func (e noSDKWaitEndpoints) WaitGetServingEndpointNotUpdating(context.Context, string, time.Duration, func(*serving.ServingEndpointDetailed)) (*serving.ServingEndpointDetailed, error) {
	e.t.Error("the copy called the SDK's WaitGetServingEndpointNotUpdating")
	return nil, errors.New("called the SDK's waiter")
}

type waiterCase struct {
	name      string
	responses []any
	timeout   time.Duration
	// wantErr is the error the SDK's waiter returns too; empty for success.
	wantErr string
}

// assertCopyMatchesSDK runs the fake-clock copy and the SDK's own waiter, on the real clock, against
// the same responses, and checks both give tc's outcome.
func assertCopyMatchesSDK[T any](t *testing.T, tc waiterCase, path string, copyWait, sdkWait func(ctx context.Context, client *databricks.WorkspaceClient) (*T, error)) {
	t.Helper()
	fake := env.Set(t.Context(), retry.FakeClockVariable, "1")
	got, err := copyWait(fake, scriptedClient(t, path, tc.responses))
	want, sdkErr := sdkWait(t.Context(), scriptedClient(t, path, tc.responses))
	if tc.wantErr == "" {
		require.NoError(t, sdkErr)
		require.NoError(t, err)
		assert.Equal(t, want, got)
		return
	}
	require.EqualError(t, sdkErr, tc.wantErr)
	require.EqualError(t, err, tc.wantErr)
	assert.Equal(t, retry.IsTimedOut(sdkErr), retry.IsTimedOut(err))
	assert.Equal(t, apierr.IsMissing(sdkErr), apierr.IsMissing(err))
	assert.Nil(t, got)
}

func warehouse(state, summary string) map[string]any {
	w := map[string]any{"id": "w1", "state": state}
	if summary != "" {
		w["health"] = map[string]any{"summary": summary}
	}
	return w
}

func TestWaitWarehouseRunningMatchesSDK(t *testing.T) {
	for _, tc := range []waiterCase{
		{name: "running", responses: []any{warehouse("RUNNING", "")}},
		{name: "starting then running", responses: []any{warehouse("STARTING", ""), warehouse("RUNNING", "")}},
		{name: "stopped during startup", responses: []any{warehouse("STOPPED", "")}, wantErr: "failed to reach RUNNING, got STOPPED: current status: STOPPED"},
		{name: "deleted during startup", responses: []any{warehouse("DELETED", "")}, wantErr: "failed to reach RUNNING, got DELETED: current status: DELETED"},
		{name: "health message on failure", responses: []any{warehouse("STOPPED", "cluster failed to start")}, wantErr: "failed to reach RUNNING, got STOPPED: cluster failed to start"},
		{name: "failed read", responses: []any{branchError(404, "RESOURCE_DOES_NOT_EXIST", "warehouse w1 does not exist")}, wantErr: "warehouse w1 does not exist"},
		{name: "health message on timeout", responses: []any{warehouse("STARTING", "waiting for capacity")}, timeout: 500 * time.Millisecond, wantErr: "timed out: waiting for capacity"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			timeout := tc.timeout
			if timeout == 0 {
				timeout = time.Minute
			}
			assertCopyMatchesSDK(t, tc, "/api/2.0/sql/warehouses/{warehouse_id}",
				func(ctx context.Context, c *databricks.WorkspaceClient) (*sql.GetWarehouseResponse, error) {
					return waitWarehouseRunning(ctx, noSDKWaitWarehouses{c.Warehouses, t}, "w1", timeout)
				},
				func(ctx context.Context, c *databricks.WorkspaceClient) (*sql.GetWarehouseResponse, error) {
					return c.Warehouses.WaitGetWarehouseRunning(ctx, "w1", timeout, nil)
				})
		})
	}
}

func TestWaitWarehouseStoppedMatchesSDK(t *testing.T) {
	for _, tc := range []waiterCase{
		{name: "stopped", responses: []any{warehouse("STOPPED", "")}},
		{name: "stopping during shutdown then stopped", responses: []any{warehouse("STOPPING", ""), warehouse("STOPPED", "")}},
		{name: "failed read", responses: []any{branchError(404, "RESOURCE_DOES_NOT_EXIST", "warehouse w1 does not exist")}, wantErr: "warehouse w1 does not exist"},
		{name: "running is not a failure", responses: []any{warehouse("RUNNING", "")}, timeout: 500 * time.Millisecond, wantErr: "timed out: current status: RUNNING"},
		{name: "health message on timeout", responses: []any{warehouse("STOPPING", "draining queries")}, timeout: 500 * time.Millisecond, wantErr: "timed out: draining queries"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			timeout := tc.timeout
			if timeout == 0 {
				timeout = time.Minute
			}
			assertCopyMatchesSDK(t, tc, "/api/2.0/sql/warehouses/{warehouse_id}",
				func(ctx context.Context, c *databricks.WorkspaceClient) (*sql.GetWarehouseResponse, error) {
					return waitWarehouseStopped(ctx, noSDKWaitWarehouses{c.Warehouses, t}, "w1", timeout)
				},
				func(ctx context.Context, c *databricks.WorkspaceClient) (*sql.GetWarehouseResponse, error) {
					return c.Warehouses.WaitGetWarehouseStopped(ctx, "w1", timeout, nil)
				})
		})
	}
}

func endpoint(configUpdate string) map[string]any {
	return map[string]any{"name": "e1", "state": map[string]any{"config_update": configUpdate}}
}

func TestWaitServingEndpointNotUpdatingMatchesSDK(t *testing.T) {
	for _, tc := range []waiterCase{
		{name: "not updating", responses: []any{endpoint("NOT_UPDATING")}},
		{name: "in progress then not updating", responses: []any{endpoint("IN_PROGRESS"), endpoint("NOT_UPDATING")}},
		{name: "update failed", responses: []any{endpoint("UPDATE_FAILED")}, wantErr: "failed to reach NOT_UPDATING, got UPDATE_FAILED: current status: UPDATE_FAILED"},
		{name: "failed read", responses: []any{branchError(404, "RESOURCE_DOES_NOT_EXIST", "endpoint e1 does not exist")}, wantErr: "endpoint e1 does not exist"},
		{name: "update canceled", responses: []any{endpoint("UPDATE_CANCELED")}, wantErr: "failed to reach NOT_UPDATING, got UPDATE_CANCELED: current status: UPDATE_CANCELED"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assertCopyMatchesSDK(t, tc, "/api/2.0/serving-endpoints/{name}",
				func(ctx context.Context, c *databricks.WorkspaceClient) (*serving.ServingEndpointDetailed, error) {
					return waitServingEndpointNotUpdating(ctx, noSDKWaitEndpoints{c.ServingEndpoints, t}, "e1", time.Minute)
				},
				func(ctx context.Context, c *databricks.WorkspaceClient) (*serving.ServingEndpointDetailed, error) {
					return c.ServingEndpoints.WaitGetServingEndpointNotUpdating(ctx, "e1", time.Minute, nil)
				})
		})
	}
}
