package direct

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	bundleenv "github.com/databricks/cli/bundle/env"
	"github.com/databricks/cli/libs/dagrun"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/retries"
)

// maxWaitUnset means "no cap configured", which must stay distinguishable from an explicit
// 0 ("do not wait at all").
const maxWaitUnset = time.Duration(-1)

// resourceMaxWait returns the cap on waiting for a resource to reach its target state, or
// maxWaitUnset when the environment variable is absent. Unlike the retry interval, a malformed
// value is an error rather than a silent fallback: ignoring a typo would restore the
// multi-hour default wait that the user was trying to shorten.
func resourceMaxWait(ctx context.Context) (time.Duration, error) {
	v, ok := bundleenv.ResourceMaxWait(ctx)
	if !ok {
		return maxWaitUnset, nil
	}
	seconds, err := strconv.Atoi(v)
	if err != nil || seconds < 0 {
		return maxWaitUnset, fmt.Errorf("invalid %s=%q: expected a non-negative number of seconds", bundleenv.ResourceMaxWaitVariable, v)
	}
	return time.Duration(seconds) * time.Second, nil
}

// hasBlockingDependents reports whether any node that runs after resourceKey needs it to have
// reached its target state.
//
// Child nodes (.permissions, .grants) are excluded: they reference nothing but the parent's id
// (see PrepareGrantsInputConfig and PreparePermissionsInputConfig), which DoCreate returns
// before the wait even starts, so they attach to a resource that exists but is not yet
// provisioned. Only a 4-segment key can have a 3-segment resource key as its prefix, so the
// prefix test cannot match a sibling.
func hasBlockingDependents(g *dagrun.Graph, resourceKey string) bool {
	for _, edge := range g.Adj[resourceKey] {
		if !strings.HasPrefix(edge.To, resourceKey+".") {
			return true
		}
	}
	return false
}

// waitCapped runs wait under maxWait. When the cap expires the wait is abandoned with a
// warning instead of failing the deployment: state is written before the wait, so the
// resource stays tracked and the next plan reconciles it. Genuine failures still propagate,
// since retries reports those without a timeout error.
func waitCapped[T any](ctx context.Context, maxWait time.Duration, description string, wait func(context.Context) (T, error)) (T, error) {
	if maxWait == maxWaitUnset {
		return wait(ctx)
	}

	if maxWait == 0 {
		// Skip the call rather than starting a poll that is already out of time, which would
		// spend one request to learn what the caller has already said it does not care about.
		log.Warnf(ctx, "Not waiting for %s (%s=0); it may still be in progress", description, bundleenv.ResourceMaxWaitVariable)
		var zero T
		return zero, nil
	}

	// A timer, not a context deadline: the SDK's rate limiter fails a request that would wait
	// past a deadline, or that starts after it, with an error that hides the timeout.
	waitCtx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	timer := time.AfterFunc(maxWait, func() { cancel(errMaxWaitReached) })
	defer timer.Stop()

	result, err := wait(waitCtx)

	// The cap fired but ctx is not done: the whole deployment being canceled must keep failing,
	// so an interrupt is not swallowed.
	if err != nil && ctx.Err() == nil && errors.Is(context.Cause(waitCtx), errMaxWaitReached) && isWaitTimeout(ctx, err) {
		log.Warnf(ctx, "Stopped waiting for %s after %s (%s); it may still be in progress", description, maxWait, bundleenv.ResourceMaxWaitVariable)
		var zero T
		return zero, nil
	}

	return result, err
}

// errMaxWaitReached is the cause waitCapped cancels a wait with when its cap passes.
var errMaxWaitReached = errors.New("resource max wait reached")

// isWaitTimeout reports whether err is a wait that ran out of time rather than a resource
// that failed. Four shapes reach here: retries.Poll reports the cap as ErrTimedOut wrapping
// the last poll message, retry.With returns a bare context error when the cap lands while it
// sleeps between transient-error retries (the SDK wraps the one its rate limiter returns), the
// HTTP client reports the cause of a request the cap cuts off, and the SDK returns the last
// error it was retrying, such as a 503, when the cap ends its backoff.
func isWaitTimeout(ctx context.Context, err error) bool {
	if _, ok := errors.AsType[*retries.ErrTimedOut](err); ok {
		return true
	}
	if apiErr, ok := errors.AsType[*apierr.APIError](err); ok && apiErr.IsRetriable(ctx) {
		return true
	}
	return errors.Is(err, context.Canceled) || errors.Is(err, errMaxWaitReached)
}
