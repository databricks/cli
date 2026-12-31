package dresources

import (
	"context"
	"fmt"
	"time"

	"github.com/databricks/cli/libs/retry"
	"github.com/databricks/databricks-sdk-go/retries"
	"github.com/databricks/databricks-sdk-go/service/serving"
	"github.com/databricks/databricks-sdk-go/service/sql"
	"github.com/databricks/databricks-sdk-go/useragent"
)

// The functions below are the SDK's waiters (as of databricks-sdk-go v0.218.0) with their pauses on
// retry.Sleep; recheck them against the SDK's when it is updated. The SDK's waiters
// sleep on timers of their own, so tests on the fake clock use these instead; elsewhere the SDK's
// waiters run.

func waitWarehouseRunning(ctx context.Context, api sql.WarehousesInterface, id string, timeout time.Duration) (*sql.GetWarehouseResponse, error) {
	if !retry.OnFakeClock(ctx) {
		return api.WaitGetWarehouseRunning(ctx, id, timeout, nil)
	}
	ctx = useragent.InContext(ctx, "sdk-feature", "long-running")
	return retry.Poll(ctx, timeout, func(ctx context.Context) (*sql.GetWarehouseResponse, *retries.Err) {
		warehouse, err := api.Get(ctx, sql.GetWarehouseRequest{Id: id})
		if err != nil {
			return nil, retries.Halt(err)
		}
		status, statusMessage := warehouseStatus(warehouse)
		switch status {
		case sql.StateRunning:
			return warehouse, nil
		case sql.StateStopped, sql.StateDeleted:
			return nil, retries.Halt(fmt.Errorf("failed to reach %s, got %s: %s", sql.StateRunning, status, statusMessage))
		default:
			return nil, retries.Continues(statusMessage)
		}
	})
}

func waitWarehouseStopped(ctx context.Context, api sql.WarehousesInterface, id string, timeout time.Duration) (*sql.GetWarehouseResponse, error) {
	if !retry.OnFakeClock(ctx) {
		return api.WaitGetWarehouseStopped(ctx, id, timeout, nil)
	}
	ctx = useragent.InContext(ctx, "sdk-feature", "long-running")
	return retry.Poll(ctx, timeout, func(ctx context.Context) (*sql.GetWarehouseResponse, *retries.Err) {
		warehouse, err := api.Get(ctx, sql.GetWarehouseRequest{Id: id})
		if err != nil {
			return nil, retries.Halt(err)
		}
		status, statusMessage := warehouseStatus(warehouse)
		if status == sql.StateStopped {
			return warehouse, nil
		}
		return nil, retries.Continues(statusMessage)
	})
}

func warehouseStatus(warehouse *sql.GetWarehouseResponse) (sql.State, string) {
	statusMessage := fmt.Sprintf("current status: %s", warehouse.State)
	if warehouse.Health != nil {
		statusMessage = warehouse.Health.Summary
	}
	return warehouse.State, statusMessage
}

func waitServingEndpointNotUpdating(ctx context.Context, api serving.ServingEndpointsInterface, name string, timeout time.Duration) (*serving.ServingEndpointDetailed, error) {
	if !retry.OnFakeClock(ctx) {
		return api.WaitGetServingEndpointNotUpdating(ctx, name, timeout, nil)
	}
	ctx = useragent.InContext(ctx, "sdk-feature", "long-running")
	return retry.Poll(ctx, timeout, func(ctx context.Context) (*serving.ServingEndpointDetailed, *retries.Err) {
		endpoint, err := api.Get(ctx, serving.GetServingEndpointRequest{Name: name})
		if err != nil {
			return nil, retries.Halt(err)
		}
		status := endpoint.State.ConfigUpdate
		statusMessage := fmt.Sprintf("current status: %s", status)
		switch status {
		case serving.EndpointStateConfigUpdateNotUpdating:
			return endpoint, nil
		case serving.EndpointStateConfigUpdateUpdateFailed, serving.EndpointStateConfigUpdateUpdateCanceled:
			return nil, retries.Halt(fmt.Errorf("failed to reach %s, got %s: %s", serving.EndpointStateConfigUpdateNotUpdating, status, statusMessage))
		default:
			return nil, retries.Continues(statusMessage)
		}
	})
}
