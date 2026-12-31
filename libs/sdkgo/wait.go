package sdkgo

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/databricks-sdk-go/retries"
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

// Wait polls w until its object reaches a success state with the classic SDK's
// retries.Poll, as the classic SDK's waiters do, showing each status message in a spinner
// as the classic commands do. It fails with the classic error on a failure state, and with
// "timed out: " and the last status message once timeout passes or ctx ends. A zero
// timeout waits 20 minutes and a negative one without a limit. A poll's error is returned
// as it is.
func Wait[T any](ctx context.Context, timeout time.Duration, w WaitFor[T]) (*T, error) {
	sp := cmdio.NewSpinner(ctx)
	defer sp.Close()
	return wait(ctx, timeout, w, sp.Update)
}

func wait[T any](
	ctx context.Context, timeout time.Duration, w WaitFor[T], progress func(string),
) (*T, error) {
	// The classic SDK adds this segment to the User-Agent of each poll.
	ctx = useragent.InContext(ctx, "sdk-feature", "long-running")
	object, err := retries.Poll(ctx, timeout, func() (*T, *retries.Err) {
		// As in the classic waiters, w.Poll gets ctx, not the context that
		// retries.Poll derives with the timeout, so the timeout ends the sleep between
		// polls, not a poll.
		object, err := w.Poll(ctx)
		if err != nil {
			return nil, retries.Halt(err)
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
			return nil, retries.Halt(fmt.Errorf("failed to reach %s, got %s: %s",
				strings.Join(w.Success, " or "), state, message))
		default:
			return nil, retries.Continues(message)
		}
	})
	// retries.Poll returns the error that halts it in a *retries.Err, and the command
	// renders an API error of sdk-go only when nothing wraps it.
	if halt, ok := err.(*retries.Err); ok { //nolint:errorlint // Only the error that retries.Poll returns.
		return nil, halt.Err
	}
	return object, err
}
