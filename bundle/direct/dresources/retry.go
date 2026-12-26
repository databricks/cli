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

// knownOutcomeError wraps an error from DoCreate that leaves no doubt about the create request's
// outcome; see knownOutcome.
type knownOutcomeError struct {
	err error
}

func (e *knownOutcomeError) Error() string { return e.err.Error() }
func (e *knownOutcomeError) Unwrap() error { return e.err }

// knownOutcome wraps err, from a step of DoCreate other than an uncertain create request, so that the
// framework returns it as is instead of starting recovery (see Adapter.recoverCreate), even for a
// timeout: a step after the create request succeeded (waiting for its operation, publishing a new
// dashboard), or one before it was sent (creating a dashboard's folder). A DoCreate that reported
// [Progress] is not recovered either way; the wrap matters for a step that comes before any report,
// such as the wait for a Postgres role whose id the backend picks.
func knownOutcome(err error) error {
	if err == nil {
		return nil
	}
	return &knownOutcomeError{err: err}
}
