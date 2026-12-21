package client

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"regexp"
	"sync"

	"github.com/databricks/cli/libs/auth"
	"github.com/databricks/databricks-sdk-go"
	databricksclient "github.com/databricks/databricks-sdk-go/client"
	"github.com/databricks/databricks-sdk-go/service/jobs"
)

// Shell-safe, since the ID is written into the ProxyCommand.
var acceleratorPoolIDRegex = sync.OnceValue(func() *regexp.Regexp {
	return regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)
})

// A server that predates the recording cannot be shown to match, so it is refused too.
func checkServerAcceleratorPool(meta serverMetadata, connectionName, requestedPoolID string) error {
	if requestedPoolID == "" || (meta.AcceleratorPoolRecorded && meta.AcceleratorPoolID == requestedPoolID) {
		return nil
	}
	var problem string
	if !meta.AcceleratorPoolRecorded {
		problem = fmt.Sprintf("did not record its accelerator pool, so it cannot be verified as accelerator pool %q", requestedPoolID)
	} else {
		// Without the flag the backend picks the capacity, so the server's pool is unknown, not empty.
		running := "without --accelerator-pool-id"
		if meta.AcceleratorPoolID != "" {
			running = fmt.Sprintf("with accelerator pool %q", meta.AcceleratorPoolID)
		}
		problem = fmt.Sprintf("was started %s, but accelerator pool %q was requested", running, requestedPoolID)
	}
	return fmt.Errorf("%w: the server for connection %q %s. Connect with a different --name to start a server on the requested pool, or connect without --accelerator-pool-id to use the running server",
		errServerEnvironmentMismatch, connectionName, problem)
}

// TODO: Switch to jobs.Compute.AcceleratorPoolId and client.Jobs once the pinned Go SDK has the field.
func submitRun(ctx context.Context, client *databricks.WorkspaceClient, request jobs.SubmitRun, poolID string) (int64, error) {
	if poolID == "" {
		waiter, err := client.Jobs.Submit(ctx, request)
		if err != nil {
			return 0, err
		}
		return waiter.RunId, nil
	}
	raw, err := json.Marshal(request)
	if err != nil {
		return 0, err
	}
	body, err := withAcceleratorPoolID(raw, poolID)
	if err != nil {
		return 0, err
	}
	apiClient, err := databricksclient.New(client.Config)
	if err != nil {
		return 0, fmt.Errorf("failed to create API client: %w", err)
	}
	headers := map[string]string{"Accept": "application/json", "Content-Type": "application/json"}
	maps.Copy(headers, auth.WorkspaceIDHeaders(client.Config))
	var resp jobs.SubmitRunResponse
	if err := apiClient.Do(ctx, http.MethodPost, "/api/2.2/jobs/runs/submit", headers, nil, json.RawMessage(body), &resp); err != nil {
		return 0, err
	}
	return resp.RunId, nil
}

// The pinned SDK's jobs.Compute lacks the field, so it is patched into the JSON.
func withAcceleratorPoolID(body []byte, poolID string) ([]byte, error) {
	var run map[string]json.RawMessage
	if err := json.Unmarshal(body, &run); err != nil {
		return nil, err
	}
	var tasks []map[string]json.RawMessage
	if err := json.Unmarshal(run["tasks"], &tasks); err != nil {
		return nil, err
	}
	if len(tasks) == 0 {
		return nil, errors.New("submit body has no tasks")
	}
	var compute map[string]json.RawMessage
	if err := json.Unmarshal(tasks[0]["compute"], &compute); err != nil {
		return nil, err
	}
	pool, err := json.Marshal(poolID)
	if err != nil {
		return nil, err
	}
	compute["accelerator_pool_id"] = pool
	if tasks[0]["compute"], err = json.Marshal(compute); err != nil {
		return nil, err
	}
	if run["tasks"], err = json.Marshal(tasks); err != nil {
		return nil, err
	}
	return json.Marshal(run)
}
