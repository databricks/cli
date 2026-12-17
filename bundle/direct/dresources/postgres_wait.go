package dresources

import (
	"context"

	"github.com/databricks/cli/libs/retry"
	"github.com/databricks/databricks-sdk-go/experimental/api"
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

// waitAccepted waits for the operation of a create request that the backend accepted. When the wait
// fails, the resource exists, so the error carries a partial state that records it under id, and
// the next deploy finds it instead of failing with "already exists". requestedID is the id the
// bundle chose; when it is empty the backend assigns one, and there is nothing to record.
func waitAccepted[R any](requestedID, id string, state any, wait func() (R, error)) (R, error) {
	result, err := wait()
	if err != nil && requestedID != "" {
		return result, createdPartially(id, state, nil, err)
	}
	return result, err
}
