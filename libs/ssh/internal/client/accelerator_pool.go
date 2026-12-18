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
	"github.com/databricks/cli/libs/gpupools"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/apierr"
	databricksclient "github.com/databricks/databricks-sdk-go/client"
	"github.com/databricks/databricks-sdk-go/service/jobs"
)

// Sent as is: the backend reads this exact value as "no pool".
const OnDemandAcceleratorPool = "ON_DEMAND"

// Shell-safe, since the ID is written into the ProxyCommand; the backend caps IDs at 255 characters.
var acceleratorPoolIDRegex = sync.OnceValue(func() *regexp.Regexp {
	return regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,254}$`)
})

// Found before any server is submitted, so telemetry must not count it as a start failure.
type acceleratorPoolError struct {
	msg string
}

func (e *acceleratorPoolError) Error() string { return e.msg }

func isAcceleratorPoolError(err error) bool {
	_, ok := errors.AsType[*acceleratorPoolError](err)
	return ok
}

// Fails for a missing pool or one for another accelerator type. Other read failures only
// warn, since the backend validates the pool on submit. Empty and ON_DEMAND are not checked.
func checkAcceleratorPool(ctx context.Context, client *databricks.WorkspaceClient, poolID, accelerator string) error {
	if poolID == "" || poolID == OnDemandAcceleratorPool {
		return nil
	}
	pool, err := gpupools.Get(ctx, client, poolID)
	if err != nil {
		if errors.Is(err, apierr.ErrResourceDoesNotExist) {
			return &acceleratorPoolError{msg: fmt.Sprintf("GPU pool %q does not exist in this workspace", poolID)}
		}
		log.Warnf(ctx, "Cannot check GPU pool %q before starting the SSH server, the workspace checks it on submit: %v", poolID, err)
		return nil
	}
	if pool.Spec != nil && pool.Spec.AcceleratorType != "" && pool.Spec.AcceleratorType != accelerator {
		return &acceleratorPoolError{msg: fmt.Sprintf("GPU pool %q is for %s, not %s", poolID, pool.Spec.AcceleratorType, accelerator)}
	}
	return nil
}

// A server that predates the recording cannot be shown to match, so it is refused too.
func checkServerAcceleratorPool(meta serverMetadata, connectionName, requestedPoolID string) error {
	if requestedPoolID == "" || (meta.AcceleratorPoolRecorded && meta.AcceleratorPoolID == requestedPoolID) {
		return nil
	}
	var problem string
	if !meta.AcceleratorPoolRecorded {
		problem = fmt.Sprintf("did not record its accelerator pool, so it cannot be verified as accelerator pool %q", requestedPoolID)
	} else {
		running := "no accelerator pool"
		if meta.AcceleratorPoolID != "" {
			running = fmt.Sprintf("accelerator pool %q", meta.AcceleratorPoolID)
		}
		problem = fmt.Sprintf("was started with %s, but accelerator pool %q was requested", running, requestedPoolID)
	}
	return fmt.Errorf("%w: the server for connection %q %s. Connect with a different --name to start a server on the requested pool",
		errServerEnvironmentMismatch, connectionName, problem)
}

// TODO: Switch to Compute.AcceleratorPoolID and client.Jobs once the SDK has the field.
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
