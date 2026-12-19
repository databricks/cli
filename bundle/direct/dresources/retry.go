package dresources

import (
	"context"
	"errors"

	"github.com/databricks/cli/libs/retry"
)

// RetrySafeError wraps an error to signal that the failed DoCreate or DoUpdate is safe to retry.
type RetrySafeError struct {
	err error
}

func (e *RetrySafeError) Error() string { return e.err.Error() }
func (e *RetrySafeError) Unwrap() error { return e.err }

// retrySafe wraps err to mark the operation as safe to retry from DoCreate or DoUpdate.
// Use this when the create or update is idempotent (e.g. a PUT that can be repeated safely).
func retrySafe(err error) error {
	if err == nil {
		return nil
	}
	return &RetrySafeError{err: err}
}

// IsRetrySafe reports whether a failed DoCreate or DoUpdate may be repeated: the resource marked the error
// retrySafe, and the error leaves it unknown whether the request was applied (the errors
// recoverCreate handles).
func IsRetrySafe(ctx context.Context, err error) bool {
	_, ok := errors.AsType[*RetrySafeError](err)
	// A retrySafe create or update repeats a write, such as a PUT, so a cut-off response is as safe to
	// repeat as a 5xx.
	return ok && (isUncertainCreateError(ctx, err) || retry.IsTransientRead(ctx, err))
}

// UnwrapRetrySafe removes the retrySafe wrapper, returning the underlying error.
// If err is not retrySafe-wrapped, it returns err unchanged.
func UnwrapRetrySafe(err error) error {
	if safe, ok := errors.AsType[*RetrySafeError](err); ok {
		return safe.err
	}
	return err
}
