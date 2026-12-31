package workspace

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/databricks/cli/libs/auth"
	"github.com/databricks/cli/libs/retry"
	"github.com/databricks/databricks-sdk-go"
	databricksclient "github.com/databricks/databricks-sdk-go/client"
	"github.com/databricks/databricks-sdk-go/service/jobs"
)

// SSHServerTaskKey is the key of the task in the bootstrap job that runs the SSH server.
const SSHServerTaskKey = "start_ssh_server"

// The Jobs API may not report the pool right after the submit, so reads are retried. The delay is
// a package-level var so tests don't sleep.
const acceleratorPoolReadAttempts = 3

var AcceleratorPoolReadDelay = 2 * time.Second

// ReadRunAcceleratorPool is FetchRunAcceleratorPool retried while the read fails or reports no
// pool. A reported pool does not change on a re-read, so it is returned at once.
func ReadRunAcceleratorPool(ctx context.Context, client *databricks.WorkspaceClient, runID int64) (string, error) {
	var pool string
	var err error
	for attempt := range acceleratorPoolReadAttempts {
		if attempt > 0 {
			if err := retry.Sleep(ctx, AcceleratorPoolReadDelay); err != nil {
				return "", err
			}
		}
		pool, err = FetchRunAcceleratorPool(ctx, client, runID)
		if err == nil && pool != "" {
			return pool, nil
		}
	}
	return pool, err
}

// FetchRunAcceleratorPool returns the pool the Jobs API reports on the SSH server task of runID.
func FetchRunAcceleratorPool(ctx context.Context, client *databricks.WorkspaceClient, runID int64) (string, error) {
	apiClient, err := databricksclient.New(client.Config)
	if err != nil {
		return "", fmt.Errorf("failed to create API client: %w", err)
	}
	var raw json.RawMessage
	if err := apiClient.Do(ctx, http.MethodGet, "/api/2.2/jobs/runs/get", auth.WorkspaceIDHeaders(client.Config), nil, jobs.GetRunRequest{RunId: runID}, &raw); err != nil {
		return "", err
	}
	return acceleratorPoolFromRun(raw, SSHServerTaskKey)
}

// acceleratorPoolFromRun returns the pool the run reports on its task taskKey, or "" when that task
// reports none. The pinned SDK's jobs.Compute has no such field, so it is read from the raw JSON.
func acceleratorPoolFromRun(body []byte, taskKey string) (string, error) {
	var run struct {
		Tasks []struct {
			TaskKey string `json:"task_key"`
			Compute struct {
				AcceleratorPoolID string `json:"accelerator_pool_id"`
			} `json:"compute"`
		} `json:"tasks"`
	}
	if err := json.Unmarshal(body, &run); err != nil {
		return "", err
	}
	for _, task := range run.Tasks {
		if task.TaskKey == taskKey {
			return task.Compute.AcceleratorPoolID, nil
		}
	}
	return "", fmt.Errorf("run has no task %q", taskKey)
}
