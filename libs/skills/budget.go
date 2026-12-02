package skills

import (
	"context"
	"errors"
	"fmt"
	"net"
	"time"

	"github.com/databricks/cli/libs/env"
)

const (
	// liveConnectTimeout bounds opening a connection to the live source.
	liveConnectTimeout = 500 * time.Millisecond

	// liveBudgetWithCache is how long a call waits for the live source when a
	// cached catalog is on disk to serve instead.
	liveBudgetWithCache = 300 * time.Millisecond

	// liveBudgetNoCache is how long a call waits for the live source when only
	// the bundled copy is left to serve instead.
	liveBudgetNoCache = 1500 * time.Millisecond
)

// liveTimeoutEnv overrides the live budget, as a Go duration, for tests and
// slow networks.
const liveTimeoutEnv = "DATABRICKS_SKILLS_LIVE_TIMEOUT"

type connectTimeoutKey struct{}

// connectTimeout returns the connect timeout ctx asks for, if any.
func connectTimeout(ctx context.Context) (time.Duration, bool) {
	d, ok := ctx.Value(connectTimeoutKey{}).(time.Duration)
	return d, ok
}

// liveBudget returns how long a live call may take. cached says whether a copy
// on disk can be served instead. A DATABRICKS_SKILLS_LIVE_TIMEOUT that is not a
// positive duration is an error, since the caller asked for a budget it cannot
// get.
func liveBudget(ctx context.Context, cached bool) (time.Duration, error) {
	if v := env.Get(ctx, liveTimeoutEnv); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil || d <= 0 {
			return 0, fmt.Errorf("%s=%q is not a positive duration, for example 2s", liveTimeoutEnv, v)
		}
		return d, nil
	}
	if cached {
		return liveBudgetWithCache, nil
	}
	return liveBudgetNoCache, nil
}

// timeoutError reports that the live source used up its budget. It keeps the
// underlying failure, so the error still reads as an unreachable source.
type timeoutError struct {
	budget time.Duration
	err    error
}

func (e *timeoutError) Error() string { return e.err.Error() }
func (e *timeoutError) Unwrap() error { return e.err }

// withLiveBudget runs call under the live budget and the connect timeout. A
// failure caused by the budget running out is a *timeoutError. A caller that
// canceled or timed out itself is not.
func withLiveBudget[T any](ctx context.Context, cached bool, call func(context.Context) (T, error)) (T, error) {
	budget, err := liveBudget(ctx, cached)
	if err != nil {
		var zero T
		return zero, err
	}
	callCtx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	callCtx = context.WithValue(callCtx, connectTimeoutKey{}, liveConnectTimeout)
	v, err := call(callCtx)
	// Only a failure that is the deadline itself is a timeout: a 404 or an
	// oversized manifest that arrives after the budget is not.
	if err != nil && ctx.Err() == nil && errors.Is(callCtx.Err(), context.DeadlineExceeded) && errors.Is(err, context.DeadlineExceeded) {
		err = &timeoutError{budget: budget, err: unreachable(err)}
	}
	return v, err
}

// staleReason says in a few words why the live source was not used.
func staleReason(err error) string {
	if te, ok := errors.AsType[*timeoutError](err); ok {
		return fmt.Sprintf("live source timed out after %s", te.budget)
	}
	fetchErr, isFetch := errors.AsType[*FetchError](err)
	netErr, isNet := errors.AsType[net.Error](err)
	switch {
	case isFetch && fetchErr.RateLimited:
		return "GitHub rate limit reached"
	case isFetch && fetchErr.StatusCode != 0:
		return fmt.Sprintf("HTTP %d from the skills release", fetchErr.StatusCode)
	case errors.Is(err, context.DeadlineExceeded) || (isNet && netErr.Timeout()):
		return "the skills release did not answer in time"
	default:
		return "the skills release could not be reached"
	}
}
