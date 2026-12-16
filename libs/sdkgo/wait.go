package sdkgo

import (
	"context"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"time"

	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/databricks-sdk-go/logger"
	"github.com/databricks/databricks-sdk-go/useragent"
)

// WaitFor is how a command polls an object until it reaches a state.
type WaitFor[T any] struct {
	// Poll gets the object once.
	Poll func(context.Context) (*T, error)

	// Success and Failure are the wire values of the states that end the wait with the
	// object and with an error.
	Success []string
	Failure []string

	// State returns the object's state. Message returns its status message, or false when
	// the message that holds the status message is unset; it is nil for an object without
	// a status message, whose status message then names its state.
	State   func(*T) string
	Message func(*T) (string, bool)
}

// defaultWaitTimeout is how long the classic SDK waits when the timeout is zero.
const defaultWaitTimeout = 20 * time.Minute

// Wait polls w until its object reaches a success state, as the classic SDK's waiters
// do, showing each status message in a spinner as the classic commands do. It fails with
// the classic error on a failure state, and with "timed out: " and the last status
// message once timeout passes or ctx ends. A zero timeout waits 20 minutes and a negative
// one without a limit. A poll's error is returned as it is.
func Wait[T any](ctx context.Context, timeout time.Duration, w WaitFor[T]) (*T, error) {
	sp := cmdio.NewSpinner(ctx)
	defer sp.Close()
	return wait(ctx, timeout, w, sp.Update, backoff)
}

func wait[T any](
	ctx context.Context,
	timeout time.Duration,
	w WaitFor[T],
	progress func(string),
	backoff func(attempt int) time.Duration,
) (*T, error) {
	// The classic SDK adds this segment to the User-Agent of each poll.
	pollCtx := useragent.InContext(ctx, "sdk-feature", "long-running")
	if timeout == 0 {
		timeout = defaultWaitTimeout
	}
	// As in the classic SDK, the timeout ends the sleep between polls, not a poll.
	sleepCtx := ctx
	if timeout > 0 {
		var cancel context.CancelFunc
		sleepCtx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	for attempt := 1; ; attempt++ {
		object, err := w.Poll(pollCtx)
		if err != nil {
			logger.Debugf(ctx, "non-retriable error: %s", err)
			return nil, err
		}
		state := w.State(object)
		message := "current status: " + state
		show := true
		if w.Message != nil {
			m, ok := w.Message(object)
			if ok {
				message = m
			}
			// The classic commands show nothing while the message that holds the status
			// message is unset.
			show = ok
		}
		if show {
			progress(message)
		}
		switch {
		case slices.Contains(w.Success, state):
			return object, nil
		case slices.Contains(w.Failure, state):
			err := fmt.Errorf("failed to reach %s, got %s: %s",
				strings.Join(w.Success, " or "), state, message)
			logger.Debugf(ctx, "non-retriable error: %s", err)
			return nil, err
		}
		sleep := backoff(attempt)
		logger.Tracef(ctx, "%s. Sleeping %s",
			strings.TrimSuffix(message, "."), sleep.Round(time.Millisecond))
		timer := time.NewTimer(sleep)
		select {
		case <-sleepCtx.Done():
			timer.Stop()
			return nil, fmt.Errorf("timed out: %s", message)
		case <-timer.C:
		}
	}
}

// backoff returns the classic SDK's sleep before the next poll: a second per attempt, at
// most 10 seconds, with 50 to 750 milliseconds of jitter.
func backoff(attempt int) time.Duration {
	sleep := min(time.Duration(attempt)*time.Second, 10*time.Second)
	return sleep + 50*time.Millisecond + rand.N(700*time.Millisecond+1)
}
