package retry

import (
	"context"
	"errors"
	"math"
	"math/rand/v2"
	"sync"
	"time"

	"github.com/databricks/databricks-sdk-go/retries"
)

// TimedOutError is the error of a Poll or Run that ran out of time, wrapping the last error of the
// polled function. Its message is that of the SDK's retries.ErrTimedOut.
type TimedOutError struct {
	Err error
}

func (e *TimedOutError) Error() string {
	return "timed out: " + e.Err.Error()
}

func (e *TimedOutError) Unwrap() error {
	return e.Err
}

// IsTimedOut reports whether err is a poll that ran out of time, from Poll and Run or from the SDK's
// retries and waiters.
func IsTimedOut(err error) bool {
	if _, ok := errors.AsType[*TimedOutError](err); ok {
		return true
	}
	_, ok := errors.AsType[*retries.ErrTimedOut](err)
	return ok
}

// Poll is the SDK's retries.Poll with its pauses on Sleep: it calls fn until fn succeeds or halts,
// for up to timeout (0 is 20 minutes, a negative one is no limit). fn gets ctx, which, as in the
// SDK, the timeout doesn't end. On the fake clock the pauses of retries inside fn count toward the
// timeout as real time would, without the timeout cutting them short.
func Poll[T any](ctx context.Context, timeout time.Duration, fn func(context.Context) (*T, *retries.Err)) (*T, error) {
	return Run(ctx, timeout, Continues, func(runCtx context.Context) (*T, error) {
		fnCtx := ctx
		if b := budgetFrom(runCtx); b != nil && b != budgetFrom(ctx) {
			counted := &budget{parent: budgetFrom(ctx), cancel: nil, endsContextDeadline: false, alsoSpends: b, mu: sync.Mutex{}, left: math.MaxInt64, expired: false}
			fnCtx = context.WithValue(ctx, budgetKey{}, counted)
		}
		res, err := fn(fnCtx)
		if err != nil {
			return res, err
		}
		return res, nil
	})
}

// Continues is the SDK retries.Poll's choice of what to retry, for Run: a *retries.Err that
// doesn't halt.
func Continues(err error) bool {
	if e, ok := errors.AsType[*retries.Err](err); ok {
		return !e.Halt
	}
	return false
}

// Run is the SDK's Retrier.Run with its pauses on Sleep and the same backoff: it calls fn until fn
// succeeds or returns an error that shouldRetry rejects, for up to timeout (0 is 20 minutes, a
// negative one is no limit). fn gets the context that the timeout ends.
func Run[T any](ctx context.Context, timeout time.Duration, shouldRetry func(error) bool, fn func(context.Context) (*T, error)) (*T, error) {
	if timeout == 0 {
		timeout = 20 * time.Minute
	}
	if timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = WithTimeout(ctx, timeout)
		defer cancel()
	}
	for attempt := 1; ; attempt++ {
		res, err := fn(ctx)
		if err == nil {
			return res, nil
		}
		if !shouldRetry(err) {
			return nil, err
		}
		if Sleep(ctx, pollBackoff(attempt)) != nil {
			return nil, &TimedOutError{Err: err}
		}
	}
}

// pollBackoff is the SDK's pause before the next attempt: a second per attempt so far, up to 10s,
// plus 50ms to 750ms of jitter.
func pollBackoff(attempt int) time.Duration {
	wait := min(time.Duration(attempt)*time.Second, 10*time.Second)
	const minJitter, maxJitter = 50 * time.Millisecond, 750 * time.Millisecond
	return wait + minJitter + rand.N(maxJitter-minJitter+1)
}
