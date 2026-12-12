package dresources

import (
	"context"
	"errors"
	"fmt"
	"time"

	bundleenv "github.com/databricks/cli/bundle/env"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/retry"
	"github.com/databricks/databricks-sdk-go/retries"
)

// MaxWaitUnset means "no cap configured", which must stay distinguishable from an explicit
// 0 ("do not wait at all").
const MaxWaitUnset = time.Duration(-1)

// WaitCapped runs wait under maxWait. When the cap expires the wait is abandoned with a
// warning instead of failing the deployment: state is written before the wait, so the
// resource stays tracked and the next plan reconciles it. Genuine failures still propagate,
// since retries reports those without a timeout error.
func WaitCapped[T any](ctx context.Context, maxWait time.Duration, description string, wait func(context.Context) (T, error)) (T, error) {
	if maxWait == MaxWaitUnset {
		return wait(ctx)
	}

	if maxWait == 0 {
		// Skip the call rather than starting a poll that is already out of time, which would
		// spend one request to learn what the caller has already said it does not care about.
		log.Warnf(ctx, "Not waiting for %s (%s=0); it may still be in progress", description, bundleenv.ResourceMaxWaitVariable)
		var zero T
		return zero, nil
	}

	waitCtx, cancel := context.WithTimeout(ctx, maxWait)
	defer cancel()

	result, err := wait(waitCtx)

	// waitCtx expired but ctx did not: the cap fired rather than the whole deployment being
	// canceled, which must keep failing so an interrupt is not swallowed.
	if err != nil && waitCtx.Err() != nil && ctx.Err() == nil && isWaitTimeout(err) {
		log.Warnf(ctx, "Stopped waiting for %s after %s (%s); it may still be in progress", description, maxWait, bundleenv.ResourceMaxWaitVariable)
		var zero T
		return zero, nil
	}

	return result, err
}

// isWaitTimeout reports whether err is a wait that ran out of time rather than a resource
// that failed. Two shapes reach here: retries.Poll reports a deadline as ErrTimedOut wrapping
// the last poll message, while retry.With returns a bare context error when the deadline lands
// while it sleeps between transient-error retries.
func isWaitTimeout(err error) bool {
	if _, ok := errors.AsType[*retries.ErrTimedOut](err); ok {
		return true
	}
	return errors.Is(err, context.DeadlineExceeded)
}

// waitAfterCreate runs the part of DoCreate that waits for the created resource to become ready.
// It first saves state for the resource at id (StateSaver), so a wait that fails or is
// interrupted leaves the resource tracked. It retries transient read errors and is capped by
// RESOURCE_MAX_WAIT (WithResourceMaxWait): a capped wait returns the zero value and no error, and
// is recorded on saver (StateSaver.CreateWaitSkipped).
func waitAfterCreate[T any](ctx context.Context, saver *StateSaver, id string, state any, wait func(context.Context) (T, error)) (T, error) {
	if err := saver.SaveState(ctx, id, state); err != nil {
		var zero T
		return zero, err
	}
	maxWait, ok := resourceMaxWait(ctx)
	if !ok {
		maxWait = MaxWaitUnset
	}
	description := "creation of resources." + ResourceKey(ctx)
	// WaitCapped returns no error for a wait it skipped or cut short, so this records whether the
	// wait itself succeeded.
	waited := false
	result, err := WaitCapped(ctx, maxWait, description, func(ctx context.Context) (T, error) {
		result, err := retry.With(ctx, retry.IsTransientRead, func(ctx context.Context) (T, error) {
			return wait(ctx)
		})
		waited = err == nil
		return result, err
	})
	if err == nil && !waited && saver != nil {
		saver.createWaitSkipped = true
	}
	if err != nil {
		return result, &waitError{err: fmt.Errorf("waiting after creating id=%s: %w", id, err)}
	}
	return result, nil
}

// waitAfterUpdate runs the part of DoUpdate that waits for the resource to reach the state the
// update asked for. It retries transient read errors and is not capped.
func waitAfterUpdate[T any](ctx context.Context, id string, wait func(context.Context) (T, error)) (T, error) {
	result, err := retry.With(ctx, retry.IsTransientRead, func(ctx context.Context) (T, error) {
		return wait(ctx)
	})
	if err != nil {
		return result, &waitError{err: fmt.Errorf("waiting after updating id=%s: %w", id, err)}
	}
	return result, nil
}

// waitError is a failed wait after the create or update it follows was applied. The framework
// does not repeat the operation for it: the change already landed, and the wait already retried
// transient read errors.
type waitError struct {
	err error
}

func (e *waitError) Error() string { return e.err.Error() }

func (e *waitError) Unwrap() error { return e.err }

// IsWaitError reports whether err is a failed wait from waitAfterCreate or waitAfterUpdate.
func IsWaitError(err error) bool {
	_, ok := errors.AsType[*waitError](err)
	return ok
}
