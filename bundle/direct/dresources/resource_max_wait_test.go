package dresources

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/databricks/databricks-sdk-go/retries"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// waitCapped runs WaitCapped under maxWait, as the framework attaches it.
func waitCapped[T any](ctx context.Context, maxWait time.Duration, description string, wait func(context.Context) (T, error)) (T, error) {
	result, _, err := WaitCapped(WithResourceMaxWait(ctx, maxWait), description, wait)
	return result, err
}

// TestWaitCappedAbandonsPoll covers the shape produced by retries.Poll, which every resource
// wait goes through: the parent deadline wins over the resource's own timeout and surfaces as
// ErrTimedOut rather than a context error.
func TestWaitCappedAbandonsPoll(t *testing.T) {
	polls := 0
	_, err := waitCapped(t.Context(), 50*time.Millisecond, "test resource", func(ctx context.Context) (any, error) {
		return retries.Poll(ctx, time.Hour, func() (*struct{}, *retries.Err) {
			polls++
			return nil, retries.Continues("still provisioning")
		})
	})

	require.NoError(t, err)
	assert.Positive(t, polls)
}

// TestWaitCappedAbandonsBareContextError covers the other shape: retry.With returns ctx.Err()
// directly when the cap lands while it sleeps between transient-error retries.
func TestWaitCappedAbandonsBareContextError(t *testing.T) {
	_, err := waitCapped(t.Context(), 20*time.Millisecond, "test resource", blockUntilDone)
	require.NoError(t, err)
}

func TestWaitCappedPropagatesFailure(t *testing.T) {
	sentinel := errors.New("index failed to provision")

	_, err := waitCapped(t.Context(), time.Minute, "test resource", func(ctx context.Context) (any, error) {
		return retries.Poll(ctx, time.Hour, func() (*struct{}, *retries.Err) {
			return nil, retries.Halt(sentinel)
		})
	})

	require.ErrorIs(t, err, sentinel)
}

// TestWaitCappedPropagatesCancellation asserts the cap does not swallow the deployment being
// canceled or timing out as a whole, which would carry on past the user's interrupt.
func TestWaitCappedPropagatesCancellation(t *testing.T) {
	t.Run("canceled", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()

		_, err := waitCapped(ctx, time.Minute, "test resource", blockUntilDone)
		require.ErrorIs(t, err, context.Canceled)
	})

	t.Run("parent deadline", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
		defer cancel()

		// Cap is longer than the parent deadline, so the parent is what expires.
		_, err := waitCapped(ctx, time.Minute, "test resource", blockUntilDone)
		require.ErrorIs(t, err, context.DeadlineExceeded)
	})
}

func TestWaitCappedUnsetAddsNoDeadline(t *testing.T) {
	_, err := waitCapped(t.Context(), -1, "test resource", func(ctx context.Context) (struct{}, error) {
		_, ok := ctx.Deadline()
		assert.False(t, ok, "unset cap must not impose a deadline")
		return struct{}{}, nil
	})
	require.NoError(t, err)
}

func TestWaitCappedZeroDoesNotWait(t *testing.T) {
	called := false
	_, err := waitCapped(t.Context(), 0, "test resource", func(ctx context.Context) (struct{}, error) {
		called = true
		return struct{}{}, nil
	})
	require.NoError(t, err)
	assert.False(t, called, "a zero cap must not call the wait at all")
}

func TestWaitCappedMarksNotWaited(t *testing.T) {
	notWaited := false
	ctx := WithNotWaited(WithResourceMaxWait(t.Context(), 0), &notWaited)
	_, waited, err := WaitCapped(ctx, "test resource", blockUntilDone)
	require.NoError(t, err)
	assert.False(t, waited)
	assert.True(t, notWaited)
}

// blockUntilDone blocks until the context is done and reports its error, standing in for a wait
// that never observes its resource becoming ready.
func blockUntilDone(ctx context.Context) (struct{}, error) {
	<-ctx.Done()
	return struct{}{}, ctx.Err()
}
