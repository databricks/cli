package dresources

import (
	"context"
	"errors"
	"time"

	bundleenv "github.com/databricks/cli/bundle/env"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/databricks-sdk-go/retries"
)

type resourceMaxWaitType struct{}

// WithResourceMaxWait attaches the engine's already-resolved
// DATABRICKS_BUNDLE_RESOURCE_MAX_WAIT cap so a resource wait can bound itself by it
// without re-reading and re-parsing the environment on every call. A negative duration
// means no cap applies (the variable is unset, or the resource has dependents that wait
// for it) and 0 that the user asked not to wait; each reader decides what 0 means for its
// own wait.
func WithResourceMaxWait(ctx context.Context, maxWait time.Duration) context.Context {
	return context.WithValue(ctx, resourceMaxWaitType{}, maxWait)
}

type notWaitedType struct{}

// WithNotWaited attaches a flag that [WaitCapped] sets when it skips or cuts short a wait, so the
// framework learns of the waits a DoCreate makes.
func WithNotWaited(ctx context.Context, notWaited *bool) context.Context {
	return context.WithValue(ctx, notWaitedType{}, notWaited)
}

func markNotWaited(ctx context.Context) {
	if notWaited, ok := ctx.Value(notWaitedType{}).(*bool); ok {
		*notWaited = true
	}
}

// resourceMaxWait returns the cap attached by [WithResourceMaxWait]; ok is false when
// none was attached.
func resourceMaxWait(ctx context.Context) (maxWait time.Duration, ok bool) {
	maxWait, ok = ctx.Value(resourceMaxWaitType{}).(time.Duration)
	return maxWait, ok
}

// WaitCapped runs wait under the cap attached by [WithResourceMaxWait], for the framework's waits
// and for those a DoCreate or DoUpdate makes. When the cap expires the wait is abandoned with a
// warning instead of failing the deployment: state is written before the wait, so the resource
// stays tracked and the next plan reconciles it. Genuine failures still propagate, since retries
// reports those without a timeout error. waited reports whether wait ran and succeeded.
func WaitCapped[T any](ctx context.Context, description string, wait func(context.Context) (T, error)) (result T, waited bool, err error) {
	maxWait, ok := resourceMaxWait(ctx)
	if !ok || maxWait < 0 {
		result, err = wait(ctx)
		return result, err == nil, err
	}

	if maxWait == 0 {
		// Skip the call rather than starting a poll that is already out of time, which would
		// spend one request to learn what the caller has already said it does not care about.
		log.Warnf(ctx, "Not waiting for %s (%s=0); it may still be in progress", description, bundleenv.ResourceMaxWaitVariable)
		markNotWaited(ctx)
		return result, false, nil
	}

	waitCtx, cancel := context.WithTimeout(ctx, maxWait)
	defer cancel()

	result, err = wait(waitCtx)

	// waitCtx expired but ctx did not: the cap fired rather than the whole deployment being
	// canceled, which must keep failing so an interrupt is not swallowed.
	if err != nil && waitCtx.Err() != nil && ctx.Err() == nil && isWaitTimeout(err) {
		log.Warnf(ctx, "Stopped waiting for %s after %s (%s); it may still be in progress", description, maxWait, bundleenv.ResourceMaxWaitVariable)
		markNotWaited(ctx)
		var zero T
		return zero, false, nil
	}

	return result, err == nil, err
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
