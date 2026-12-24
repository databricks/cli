package dresources

import (
	"context"
	"fmt"
	"time"

	"github.com/databricks/cli/libs/retry"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/experimental/api"
	"github.com/databricks/databricks-sdk-go/retries"
	"github.com/databricks/databricks-sdk-go/service/postgres"
)

// waitCreateOperation polls a postgres create operation, polling again when a poll fails with a
// transient error (observed: 500 INTERNAL_ERROR and inactivity timeouts on GET .../operations/...).
// The create request was already accepted, so polling again cannot create a second resource,
// whereas a failure returned from DoCreate is not retried at all.
func waitCreateOperation[T any](ctx context.Context, wait func(context.Context, ...api.Option) (T, error)) (T, error) {
	return retry.With(ctx, retry.IsTransientRead, func(ctx context.Context) (T, error) {
		return wait(ctx)
	})
}

// waitPendingOperation waits for operation, the create operation of a resource that an earlier
// deploy recorded before the operation finished (see Progress), and returns its failure.
func waitPendingOperation(ctx context.Context, client *databricks.WorkspaceClient, operation string) error {
	if operation == "" {
		return nil
	}
	_, err := retries.Poll(ctx, 20*time.Minute, func() (*postgres.Operation, *retries.Err) {
		op, err := client.Postgres.GetOperation(ctx, postgres.GetOperationRequest{Name: operation})
		if apierr.IsMissing(err) {
			// The backend no longer keeps the operation, so it finished long ago.
			return nil, nil
		}
		if retry.IsTransientRead(ctx, err) {
			return nil, retries.Continues(err.Error())
		}
		if err != nil {
			return nil, retries.Halt(err)
		}
		if !op.Done {
			return nil, retries.Continues("operation " + operation + " is still running")
		}
		if op.Error != nil {
			return nil, retries.Halt(fmt.Errorf("create operation %s failed: %s", operation, op.Error.Message))
		}
		return op, nil
	})
	return err
}
