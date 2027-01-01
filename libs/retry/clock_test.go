package retry

import (
	"context"
	"errors"
	"math"
	"testing"
	"time"

	"github.com/databricks/cli/libs/env"
	"github.com/databricks/databricks-sdk-go/retries"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func fakeClockContext(t *testing.T) context.Context {
	return env.Set(t.Context(), FakeClockVariable, "1")
}

func TestFakeClockSleepReturnsAtOnce(t *testing.T) {
	ctx := fakeClockContext(t)
	start := time.Now()
	require.NoError(t, Sleep(ctx, time.Hour))
	assert.Less(t, time.Since(start), time.Minute)
}

func TestSleepReturnsWhenContextEnds(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	assert.ErrorIs(t, Sleep(ctx, time.Hour), context.Canceled)
	assert.ErrorIs(t, Sleep(env.Set(ctx, FakeClockVariable, "1"), time.Hour), context.Canceled)
}

func TestFakeClockTimeoutEndsOnSleptTime(t *testing.T) {
	ctx, cancel := WithTimeout(fakeClockContext(t), 10*time.Second)
	defer cancel()

	require.NoError(t, Sleep(ctx, 6*time.Second))
	require.NoError(t, ctx.Err())
	assert.ErrorIs(t, Sleep(ctx, 6*time.Second), context.DeadlineExceeded)
	assert.ErrorIs(t, ctx.Err(), context.DeadlineExceeded)

	// A context derived from it ends with it, with the same error.
	child, cancelChild := context.WithCancel(ctx)
	defer cancelChild()
	<-child.Done()
	assert.ErrorIs(t, child.Err(), context.DeadlineExceeded)
}

func TestFakeClockNestedTimeouts(t *testing.T) {
	outer, cancelOuter := WithTimeout(fakeClockContext(t), 10*time.Second)
	defer cancelOuter()
	inner, cancelInner := WithTimeout(outer, time.Hour)
	defer cancelInner()

	// Sleeps under the inner timeout count toward the outer one too.
	require.NoError(t, Sleep(inner, 6*time.Second))
	assert.ErrorIs(t, Sleep(inner, 6*time.Second), context.DeadlineExceeded)
	assert.ErrorIs(t, outer.Err(), context.DeadlineExceeded)
}

func TestFakeClockCanceledTimeoutReportsCanceled(t *testing.T) {
	ctx, cancel := WithTimeout(fakeClockContext(t), time.Hour)
	cancel()
	assert.ErrorIs(t, ctx.Err(), context.Canceled)
}

func TestDeadline(t *testing.T) {
	for _, tc := range []struct {
		name string
		ctx  func(*testing.T) context.Context
	}{
		{
			name: "real clock",
			ctx:  func(t *testing.T) context.Context { return t.Context() },
		},
		{
			name: "fake clock",
			ctx:  fakeClockContext,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, deadline := StartDeadline(tc.ctx(t), 20*time.Millisecond)
			assert.False(t, deadline.Passed())
			require.NoError(t, Sleep(ctx, 30*time.Millisecond))
			assert.True(t, deadline.Passed())
			// The context stays usable once the limit has passed.
			require.NoError(t, ctx.Err())
		})
	}
}

func TestPollFakeClock(t *testing.T) {
	ctx := fakeClockContext(t)
	reads := 0
	res, err := Poll(ctx, time.Minute, func(context.Context) (*int, *retries.Err) {
		reads++
		if reads < 3 {
			return nil, retries.Continues("still pending")
		}
		return &reads, nil
	})
	require.NoError(t, err)
	assert.Equal(t, 3, *res)
}

func TestPollTimesOutOnSleptTime(t *testing.T) {
	// The pauses are 1s, 2s, 3s, ... plus jitter, so a 10s timeout allows 4 reads and ends in the 4th pause.
	ctx := fakeClockContext(t)
	reads := 0
	_, err := Poll[struct{}](ctx, 10*time.Second, func(context.Context) (*struct{}, *retries.Err) {
		reads++
		return nil, retries.Continues("still pending")
	})
	assert.True(t, IsTimedOut(err))
	assert.EqualError(t, err, "timed out: still pending")
	assert.Equal(t, 4, reads)
}

func TestPollHalts(t *testing.T) {
	failed := errors.New("failed")
	_, err := Poll[struct{}](fakeClockContext(t), time.Minute, func(context.Context) (*struct{}, *retries.Err) {
		return nil, retries.Halt(failed)
	})
	assert.ErrorIs(t, err, failed)
	assert.False(t, IsTimedOut(err))
}

func TestPollBackoffMatchesSDK(t *testing.T) {
	// A second per attempt, capped at 10s, plus 50ms to 750ms of jitter, for both.
	backoffs := map[string]func(int) time.Duration{"cli": pollBackoff, "sdk": retries.RetryConfig{}.Backoff}
	for attempt := 1; attempt <= 15; attempt++ {
		base := min(time.Duration(attempt)*time.Second, 10*time.Second)
		for name, backoff := range backoffs {
			lowest, highest := time.Duration(math.MaxInt64), time.Duration(0)
			for range 2000 {
				d := backoff(attempt)
				lowest, highest = min(lowest, d), max(highest, d)
			}
			assert.GreaterOrEqual(t, lowest, base+50*time.Millisecond, "%s attempt %d", name, attempt)
			assert.LessOrEqual(t, highest, base+750*time.Millisecond, "%s attempt %d", name, attempt)
			// The jitter spans the whole range.
			assert.Less(t, lowest, base+100*time.Millisecond, "%s attempt %d", name, attempt)
			assert.Greater(t, highest, base+700*time.Millisecond, "%s attempt %d", name, attempt)
		}
	}
}

func TestFakeClockTimeoutSeesParentCancelAtOnce(t *testing.T) {
	parent, cancelParent := context.WithCancel(fakeClockContext(t))
	ctx, cancel := WithTimeout(parent, time.Hour)
	defer cancel()

	cancelParent()
	assert.ErrorIs(t, ctx.Err(), context.Canceled)
	assert.ErrorIs(t, Sleep(ctx, time.Second), context.Canceled)
	<-ctx.Done()
}

func TestWithSleepLimit(t *testing.T) {
	errLimit := errors.New("limit")
	inner, cancel := context.WithCancelCause(fakeClockContext(t))
	defer cancel(nil)
	ctx := WithSleepLimit(inner, 10*time.Second, func() { cancel(errLimit) })

	require.NoError(t, Sleep(ctx, 6*time.Second))
	assert.ErrorIs(t, Sleep(ctx, 6*time.Second), context.Canceled)
	assert.ErrorIs(t, context.Cause(ctx), errLimit)

	// The real clock leaves the context alone.
	bg := t.Context()
	assert.Equal(t, bg, WithSleepLimit(bg, time.Second, func() { t.Fatal("called") }))
}

func TestFakeClockSleepStopsAtFirstTimeout(t *testing.T) {
	outer, cancelOuter := WithTimeout(fakeClockContext(t), 10*time.Second)
	defer cancelOuter()
	inner, cancelInner := WithTimeout(outer, time.Second)
	defer cancelInner()

	// A real 5s sleep ends after 1s, at the inner timeout, so the outer one has 9s left.
	assert.ErrorIs(t, Sleep(inner, 5*time.Second), context.DeadlineExceeded)
	left, ok := TimeLeft(outer)
	require.True(t, ok)
	assert.Equal(t, 9*time.Second, left)
	require.NoError(t, outer.Err())
}

func TestFakeClockZeroLimitsStartExpired(t *testing.T) {
	ctx := fakeClockContext(t)
	_, deadline := StartDeadline(ctx, 0)
	assert.True(t, deadline.Passed())

	timeoutCtx, cancel := WithTimeout(ctx, 0)
	defer cancel()
	assert.ErrorIs(t, timeoutCtx.Err(), context.DeadlineExceeded)
}

func TestFakeClockDeadlineKeepsRealLimit(t *testing.T) {
	ctx, deadline := StartDeadline(fakeClockContext(t), 50*time.Millisecond)
	// Pauses of zero never spend the budget; the real limit still ends the loop.
	start := time.Now()
	for !deadline.Passed() {
		require.Less(t, time.Since(start), 5*time.Second, "the real limit didn't end the deadline")
		require.NoError(t, Sleep(ctx, 0))
	}
	assert.LessOrEqual(t, deadline.Remaining(), time.Duration(0))
}

func TestPollCallbackSpendsTheTimeout(t *testing.T) {
	reads := 0
	_, err := Poll[struct{}](fakeClockContext(t), 10*time.Second, func(ctx context.Context) (*struct{}, *retries.Err) {
		reads++
		// A retry inside the callback pauses on its ctx, as real time would count toward the timeout.
		_ = Sleep(ctx, 4*time.Second)
		return nil, retries.Continues("still pending")
	})
	assert.True(t, IsTimedOut(err))
	assert.Equal(t, 2, reads)
}

func TestPollTimeoutDoesNotCutCallbackPauses(t *testing.T) {
	var sleepErrs []error
	_, err := Poll[struct{}](fakeClockContext(t), 5*time.Second, func(ctx context.Context) (*struct{}, *retries.Err) {
		// Retries of a read past the poll's timeout, which the SDK's poll doesn't cut short either.
		sleepErrs = append(sleepErrs, Sleep(ctx, 4*time.Second), Sleep(ctx, 4*time.Second))
		_, hasDeadline := TimeLeft(ctx)
		assert.False(t, hasDeadline)
		return nil, retries.Continues("still pending")
	})
	assert.True(t, IsTimedOut(err))
	assert.Equal(t, []error{nil, nil}, sleepErrs)
}

func TestTimeLeftCountsOnlyTimeouts(t *testing.T) {
	// A sleep limit and a StartDeadline aren't context deadlines on the real clock either.
	ctx := WithSleepLimit(fakeClockContext(t), time.Second, func() {})
	ctx, _ = StartDeadline(ctx, time.Second)
	_, ok := TimeLeft(ctx)
	assert.False(t, ok)

	timeoutCtx, cancel := WithTimeout(ctx, time.Minute)
	defer cancel()
	require.NoError(t, Sleep(timeoutCtx, 100*time.Millisecond))
	left, ok := TimeLeft(timeoutCtx)
	require.True(t, ok)
	assert.Equal(t, time.Minute-100*time.Millisecond, left)
}

func TestFakeClockZeroAndNegativeLimitsExpireAtOnce(t *testing.T) {
	for _, limit := range []time.Duration{0, -time.Second} {
		ctx := fakeClockContext(t)
		expired := 0
		limited := WithSleepLimit(ctx, limit, func() { expired++ })
		assert.Equal(t, 1, expired, "WithSleepLimit(%s)", limit)
		// The limit has run out already: a pause reports it without firing it again.
		assert.ErrorIs(t, Sleep(limited, time.Second), context.DeadlineExceeded)
		assert.Equal(t, 1, expired, "WithSleepLimit(%s)", limit)

		_, deadline := StartDeadline(ctx, limit)
		assert.True(t, deadline.Passed(), "StartDeadline(%s)", limit)
	}
}

func TestFakeClockNonpositivePausesSpendNothing(t *testing.T) {
	ctx, cancel := WithTimeout(fakeClockContext(t), 3*time.Second)
	defer cancel()
	require.NoError(t, Sleep(ctx, 0))
	require.NoError(t, Sleep(ctx, -time.Second))
	// The 3s are used exactly by the pauses that take time.
	require.NoError(t, Sleep(ctx, 2*time.Second))
	assert.ErrorIs(t, Sleep(ctx, time.Second), context.DeadlineExceeded)
}

func TestFakeClockSleepLimitCountsPausesUpToTheLimit(t *testing.T) {
	for _, tc := range []struct {
		limit  time.Duration
		pauses int
	}{
		{limit: 3 * time.Second, pauses: 3},                  // the third 1s pause uses the limit exactly
		{limit: 2500 * time.Millisecond, pauses: 3},          // the third crosses it
		{limit: 3*time.Second + time.Millisecond, pauses: 4}, // three fit, the fourth crosses it
	} {
		expired := false
		ctx := WithSleepLimit(fakeClockContext(t), tc.limit, func() { expired = true })
		pauses := 0
		var err error
		for err == nil {
			err = Sleep(ctx, time.Second)
			pauses++
		}
		assert.ErrorIs(t, err, context.DeadlineExceeded, "limit %s", tc.limit)
		assert.True(t, expired, "limit %s", tc.limit)
		assert.Equal(t, tc.pauses, pauses, "limit %s", tc.limit)
	}
}
