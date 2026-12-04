package dresources

import (
	"context"
	"errors"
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
// Adapter.recoverCreate handles).
func IsRetrySafe(ctx context.Context, err error) bool {
	_, ok := errors.AsType[*RetrySafeError](err)
	return ok && isUncertainCreateError(ctx, err)
}

// UnwrapRetrySafe removes the retrySafe wrapper, returning the underlying error.
// If err is not retrySafe-wrapped, it returns err unchanged.
func UnwrapRetrySafe(err error) error {
	if safe, ok := errors.AsType[*RetrySafeError](err); ok {
		return safe.err
	}
	return err
}

// afterCreateError wraps an error from a step DoCreate takes after its create request succeeded,
// such as waiting for the create operation or publishing a new dashboard.
type afterCreateError struct {
	err error
}

func (e *afterCreateError) Error() string { return e.err.Error() }
func (e *afterCreateError) Unwrap() error { return e.err }

// afterCreate wraps err, from a step DoCreate takes after its create request succeeded, so that
// the framework returns it as is: the create request's outcome is known, so even a timeout here
// does not start recovery (see Adapter.recoverCreate).
func afterCreate(err error) error {
	if err == nil {
		return nil
	}
	return &afterCreateError{err: err}
}
