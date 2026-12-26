package skills

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http/httptrace"
	"sync/atomic"
	"time"

	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/httptransport"
)

// The first-answer wait and the budget are variables so that a test can widen
// them: the test of a slow server runs on CI runners that can take longer than
// the default wait to deliver the first answer.
var (
	// liveFirstAnswerWait is how long a call waits for the live source to answer
	// its first request when a cached catalog is on disk to serve instead. It
	// bounds a hung server. Once the server has answered, the call gets
	// liveBudget to finish, so a slow network that works still refreshes.
	liveFirstAnswerWait = 300 * time.Millisecond

	// liveBudget is how long a call may take in all when the bundled copy or a
	// cached catalog can stand in for it.
	liveBudget = 1500 * time.Millisecond
)

// liveBudgetNoStandIn is how long a call may take when nothing can stand in
// for the live source (a pinned release, and no cache): a timeout is then a
// failure, so it keeps the limit the release source had before.
const liveBudgetNoStandIn = 5 * time.Second

// liveTimeoutEnv overrides the live budget, as a Go duration, for tests and
// slow networks. It replaces both the wait for the first answer and the total.
const liveTimeoutEnv = "DATABRICKS_SKILLS_LIVE_TIMEOUT"

// budgetPlan is the time a live call gets: how long to wait for the first
// answer from the server, and how long the whole call may take.
type budgetPlan struct {
	firstAnswer time.Duration
	total       time.Duration
}

// planBudget returns the budget of a live call. cached says whether a cached
// catalog can be served instead and bundled whether the bundled copy can. A
// DATABRICKS_SKILLS_LIVE_TIMEOUT that is not a positive duration is an error,
// since the caller asked for a budget it cannot get.
func planBudget(ctx context.Context, cached, bundled bool) (budgetPlan, error) {
	if v := env.Get(ctx, liveTimeoutEnv); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil || d <= 0 {
			return budgetPlan{}, fmt.Errorf("%s=%q is not a positive duration, for example 2s", liveTimeoutEnv, v)
		}
		return budgetPlan{d, d}, nil
	}
	switch {
	case cached:
		return budgetPlan{liveFirstAnswerWait, liveBudget}, nil
	case bundled:
		return budgetPlan{liveBudget, liveBudget}, nil
	}
	return budgetPlan{liveBudgetNoStandIn, liveBudgetNoStandIn}, nil
}

// timeoutError reports that the live source used up its budget. It keeps the
// underlying failure, so the error still reads as an unreachable source.
type timeoutError struct {
	budget time.Duration
	err    error
}

func (e *timeoutError) Error() string {
	return fmt.Sprintf("live source timed out after %s: %v", e.budget, e.err)
}
func (e *timeoutError) Unwrap() error { return e.err }

// budgetExpired is the cancel cause of a call that ran out of time.
type budgetExpired struct{ budget time.Duration }

func (e *budgetExpired) Error() string { return fmt.Sprintf("timed out after %s", e.budget) }

// withLiveBudget runs call under the plan: the call is canceled when the server
// has not answered within plan.firstAnswer, or when it has not finished within
// plan.total. A failure caused by that is a *timeoutError. A caller that
// canceled or timed out itself is not.
func withLiveBudget[T any](ctx context.Context, plan budgetPlan, call func(context.Context) (T, error)) (T, error) {
	callCtx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	start := time.Now()
	total := time.AfterFunc(plan.total, func() { cancel(&budgetExpired{plan.total}) })
	defer total.Stop()
	first := time.AfterFunc(plan.firstAnswer, func() { cancel(&budgetExpired{plan.firstAnswer}) })
	defer first.Stop()
	var answered atomic.Bool
	// Context tracing also observes clients outside skills, such as the
	// compatibility-manifest client, without replacing their transports.
	callCtx = httptrace.WithClientTrace(callCtx, &httptrace.ClientTrace{
		GotFirstResponseByte: func() {
			first.Stop()
			answered.Store(true)
		},
	})
	// The timers cancel the call, so the retries of the skills client learn from this when that
	// happens, and return the last answer rather than pause into a timeout.
	callCtx = httptransport.WithCancelAt(callCtx, func() (time.Time, bool) {
		if answered.Load() {
			return start.Add(plan.total), true
		}
		return start.Add(min(plan.firstAnswer, plan.total)), true
	})
	v, err := call(callCtx)
	// Only a failure that is the cancel itself is a timeout: a 404 or an
	// oversized manifest that arrives after the budget is not.
	// The HTTP client reports the cancel cause, other callers context.Canceled.
	_, causeInErr := errors.AsType[*budgetExpired](err)
	if expired, ok := errors.AsType[*budgetExpired](context.Cause(callCtx)); ok && err != nil && ctx.Err() == nil && (causeInErr || errors.Is(err, context.Canceled)) {
		if !errors.Is(err, ErrSourceUnreachable) {
			err = fmt.Errorf("%w: %w", ErrSourceUnreachable, err)
		}
		err = &timeoutError{budget: expired.budget, err: err}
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
