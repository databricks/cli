package retry

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/databricks/databricks-sdk-go/retries"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// pollOutcome is what one poll did: its result, its error and when each attempt started.
type pollOutcome struct {
	res      *int
	err      error
	attempts []time.Duration
}

// pollBoth runs the same poll through Poll on the real clock and through the SDK's retries.Poll.
// fn gets the attempt number, from 1.
func pollBoth(t *testing.T, ctx func() context.Context, timeout time.Duration, fn func(attempt int) (*int, *retries.Err)) (cli, sdk pollOutcome) {
	t.Helper()
	run := func(poll func(context.Context, func() (*int, *retries.Err)) (*int, error)) pollOutcome {
		var out pollOutcome
		start := time.Now()
		out.res, out.err = poll(ctx(), func() (*int, *retries.Err) {
			out.attempts = append(out.attempts, time.Since(start))
			return fn(len(out.attempts))
		})
		return out
	}
	done := make(chan pollOutcome)
	go func() {
		done <- run(func(ctx context.Context, f func() (*int, *retries.Err)) (*int, error) {
			return retries.Poll(ctx, timeout, f)
		})
	}()
	cli = run(func(ctx context.Context, f func() (*int, *retries.Err)) (*int, error) {
		require.False(t, OnFakeClock(ctx))
		return Poll(ctx, timeout, func(context.Context) (*int, *retries.Err) { return f() })
	})
	return cli, <-done
}

// assertSameError checks that both polls failed alike: same type, except for the timeout error
// that the SDK doesn't let callers construct, the same message and the same wrapped error.
func assertSameError(t *testing.T, cli, sdk, inner error) {
	t.Helper()
	require.Error(t, cli)
	require.Error(t, sdk)
	assert.Equal(t, sdk.Error(), cli.Error())
	assert.Equal(t, IsTimedOut(sdk), IsTimedOut(cli))
	if !IsTimedOut(sdk) {
		assert.Equal(t, reflect.TypeOf(sdk), reflect.TypeOf(cli))
	}
	assert.ErrorIs(t, cli, inner)
	assert.ErrorIs(t, sdk, inner)
}

func TestPollMatchesSDKOnTheRealClock(t *testing.T) {
	failed := errors.New("failed")
	background := func() context.Context { return t.Context() }

	t.Run("success", func(t *testing.T) {
		t.Parallel()
		cli, sdk := pollBoth(t, background, time.Minute, func(int) (*int, *retries.Err) { v := 7; return &v, nil })
		require.NoError(t, cli.err)
		require.NoError(t, sdk.err)
		assert.Equal(t, *sdk.res, *cli.res)
		assert.Len(t, cli.attempts, 1)
		assert.Len(t, sdk.attempts, 1)
	})

	t.Run("halt returns the retries.Err at once", func(t *testing.T) {
		t.Parallel()
		cli, sdk := pollBoth(t, background, time.Minute, func(int) (*int, *retries.Err) { return nil, retries.Halt(failed) })
		assertSameError(t, cli.err, sdk.err, failed)
		var halted *retries.Err
		assert.ErrorAs(t, cli.err, &halted)
		assert.Nil(t, cli.res)
		assert.Len(t, cli.attempts, 1)
		assert.Len(t, sdk.attempts, 1)
	})

	t.Run("continue pauses for the first backoff, then retries", func(t *testing.T) {
		t.Parallel()
		cli, sdk := pollBoth(t, background, time.Minute, func(attempt int) (*int, *retries.Err) {
			if attempt == 1 {
				return nil, retries.Continues("pending")
			}
			return &attempt, nil
		})
		require.NoError(t, cli.err)
		require.NoError(t, sdk.err)
		assert.Equal(t, 2, *cli.res)
		assert.Equal(t, 2, *sdk.res)
		for _, out := range []pollOutcome{cli, sdk} {
			require.Len(t, out.attempts, 2)
			pause := out.attempts[1] - out.attempts[0]
			// 1s for the first attempt plus 50ms to 750ms of jitter; scheduling adds a little.
			assert.GreaterOrEqual(t, pause, time.Second+50*time.Millisecond)
			assert.Less(t, pause, time.Second+850*time.Millisecond)
		}
	})

	t.Run("timeout during a pause wraps the last error", func(t *testing.T) {
		t.Parallel()
		cli, sdk := pollBoth(t, background, 100*time.Millisecond, func(int) (*int, *retries.Err) { return nil, retries.Continue(failed) })
		assertSameError(t, cli.err, sdk.err, failed)
		assert.True(t, IsTimedOut(cli.err))
		assert.Equal(t, "timed out: failed", cli.err.Error())
		assert.Len(t, cli.attempts, 1)
		assert.Len(t, sdk.attempts, 1)
	})

	t.Run("parent canceled during a pause is reported as timed out", func(t *testing.T) {
		t.Parallel()
		canceledSoon := func() context.Context {
			ctx, cancel := context.WithCancel(t.Context())
			time.AfterFunc(50*time.Millisecond, cancel)
			return ctx
		}
		cli, sdk := pollBoth(t, canceledSoon, time.Minute, func(int) (*int, *retries.Err) { return nil, retries.Continue(failed) })
		assertSameError(t, cli.err, sdk.err, failed)
		assert.True(t, IsTimedOut(cli.err))
		assert.Len(t, cli.attempts, 1)
		assert.Len(t, sdk.attempts, 1)
	})

	t.Run("parent canceled before the poll still makes the first attempt", func(t *testing.T) {
		t.Parallel()
		canceled := func() context.Context {
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			return ctx
		}
		cli, sdk := pollBoth(t, canceled, time.Minute, func(int) (*int, *retries.Err) { return nil, retries.Continue(failed) })
		assertSameError(t, cli.err, sdk.err, failed)
		assert.Len(t, cli.attempts, 1)
		assert.Len(t, sdk.attempts, 1)
	})

	t.Run("the callback's context has no deadline from the timeout", func(t *testing.T) {
		t.Parallel()
		// SDK retries.Poll passes no context: its callback uses the caller's, as Poll's does.
		_, err := Poll(t.Context(), time.Minute, func(ctx context.Context) (*int, *retries.Err) {
			_, ok := ctx.Deadline()
			assert.False(t, ok)
			return nil, retries.Halt(failed)
		})
		assert.ErrorIs(t, err, failed)
	})
}

func TestRunTimeoutsMatchSDKOnTheRealClock(t *testing.T) {
	failed := errors.New("failed")
	for _, tc := range []struct {
		timeout      time.Duration
		wantDeadline time.Duration // 0 for no deadline
	}{
		{timeout: 0, wantDeadline: 20 * time.Minute},
		{timeout: -time.Second},
		{timeout: time.Minute, wantDeadline: time.Minute},
	} {
		t.Run(fmt.Sprint(tc.timeout), func(t *testing.T) {
			deadlineOf := func(ctx context.Context) time.Duration {
				d, ok := ctx.Deadline()
				if !ok {
					return 0
				}
				return time.Until(d).Round(time.Second)
			}
			var cli, sdk time.Duration
			_, err := Run(t.Context(), tc.timeout, Continues, func(ctx context.Context) (*int, error) {
				cli = deadlineOf(ctx)
				return nil, retries.Halt(failed)
			})
			require.ErrorIs(t, err, failed)
			_, err = retries.New[int](retries.WithTimeout(tc.timeout), retries.WithRetryFunc(Continues)).Run(t.Context(), func(ctx context.Context) (*int, error) {
				sdk = deadlineOf(ctx)
				return nil, retries.Halt(failed)
			})
			require.ErrorIs(t, err, failed)
			assert.Equal(t, tc.wantDeadline, cli)
			assert.Equal(t, sdk, cli)
		})
	}
}
