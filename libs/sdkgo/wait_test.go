package sdkgo

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/databricks/cli/libs/cmdio/cmdiotest"
	"github.com/databricks/databricks-sdk-go/useragent"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// warehouse stands in for an object of sdk-go that a command polls, whose Health holds its
// status message.
type warehouse struct {
	State  string
	Health *health
}

type health struct {
	Summary string
}

func warehouseState(w *warehouse) string { return w.State }

func warehouseSummary(w *warehouse) (string, bool) {
	if w.Health == nil {
		return "", false
	}
	return w.Health.Summary, true
}

// pollOf returns a WaitFor that polls the objects in turn, repeating the last, and records
// the User-Agent of each poll.
func pollOf(userAgents *[]string, objects ...*warehouse) WaitFor[warehouse] {
	return WaitFor[warehouse]{
		Poll: func(ctx context.Context) (*warehouse, error) {
			*userAgents = append(*userAgents, useragent.FromContext(ctx))
			object := objects[min(len(*userAgents), len(objects))-1]
			return object, nil
		},
		Success: []string{"RUNNING"},
		Failure: []string{"STOPPED", "DELETED"},
		State:   warehouseState,
		Message: warehouseSummary,
	}
}

func noBackoff(int) time.Duration { return 0 }

func TestWaitReturnsTheObjectThatReachesASuccessState(t *testing.T) {
	var userAgents, shown []string
	running := &warehouse{State: "RUNNING", Health: &health{Summary: "up"}}
	w := pollOf(&userAgents,
		&warehouse{State: "STARTING"},
		&warehouse{State: "STARTING", Health: &health{Summary: "starting"}},
		running,
	)
	got, err := wait(t.Context(), time.Minute, w, func(m string) { shown = append(shown, m) }, noBackoff)
	require.NoError(t, err)
	assert.Same(t, running, got)
	// The first object has no Health, so it shows nothing, as the classic commands do.
	assert.Equal(t, []string{"starting", "up"}, shown)
	require.Len(t, userAgents, 3)
	for _, ua := range userAgents {
		assert.Contains(t, ua, "sdk-feature/long-running")
	}
}

func TestWaitFailsInAFailureStateWithTheClassicMessage(t *testing.T) {
	testCases := []struct {
		name    string
		success []string
		message func(*warehouse) (string, bool)
		object  *warehouse
		err     string
	}{
		{
			name:    "with the status message",
			success: []string{"RUNNING"},
			message: warehouseSummary,
			object:  &warehouse{State: "STOPPED", Health: &health{Summary: "out of capacity"}},
			err:     "failed to reach RUNNING, got STOPPED: out of capacity",
		},
		{
			name:    "while the message that holds the status message is unset",
			success: []string{"RUNNING"},
			message: warehouseSummary,
			object:  &warehouse{State: "DELETED"},
			err:     "failed to reach RUNNING, got DELETED: current status: DELETED",
		},
		{
			name:    "for an object without a status message",
			success: []string{"RUNNING"},
			object:  &warehouse{State: "STOPPED", Health: &health{Summary: "ignored"}},
			err:     "failed to reach RUNNING, got STOPPED: current status: STOPPED",
		},
		{
			name:    "with two success states",
			success: []string{"TERMINATED", "SKIPPED"},
			message: warehouseSummary,
			object:  &warehouse{State: "STOPPED", Health: &health{Summary: "lost"}},
			err:     "failed to reach TERMINATED or SKIPPED, got STOPPED: lost",
		},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			var userAgents []string
			w := pollOf(&userAgents, tc.object)
			w.Success = tc.success
			w.Message = tc.message
			_, err := wait(t.Context(), time.Minute, w, func(string) {}, noBackoff)
			assert.EqualError(t, err, tc.err)
			assert.Len(t, userAgents, 1)
		})
	}
}

func TestWaitShowsTheStateOfAnObjectWithoutAStatusMessage(t *testing.T) {
	var userAgents, shown []string
	w := pollOf(&userAgents, &warehouse{State: "STARTING"}, &warehouse{State: "RUNNING"})
	w.Message = nil
	_, err := wait(t.Context(), time.Minute, w, func(m string) { shown = append(shown, m) }, noBackoff)
	require.NoError(t, err)
	assert.Equal(t, []string{"current status: STARTING", "current status: RUNNING"}, shown)
}

func TestWaitReturnsThePollError(t *testing.T) {
	failed := errors.New("get failed")
	w := WaitFor[warehouse]{
		Poll:  func(context.Context) (*warehouse, error) { return nil, failed },
		State: warehouseState,
	}
	_, err := wait(t.Context(), time.Minute, w, func(string) {}, noBackoff)
	// The command renders an API error of sdk-go only when nothing wraps it.
	assert.Same(t, failed, err)
}

func TestWaitTimesOutWithTheLastStatusMessage(t *testing.T) {
	testCases := []struct {
		name    string
		timeout time.Duration
		cancel  bool
	}{
		{
			name:    "after the timeout",
			timeout: time.Millisecond,
		},
		{
			name:    "once the context ends",
			timeout: -1,
			cancel:  true,
		},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			var userAgents []string
			w := pollOf(&userAgents, &warehouse{State: "STARTING", Health: &health{Summary: "queued"}})
			if tc.cancel {
				poll := w.Poll
				w.Poll = func(ctx context.Context) (*warehouse, error) {
					cancel()
					return poll(ctx)
				}
			}
			sleep := func(int) time.Duration { return time.Hour }
			_, err := wait(ctx, tc.timeout, w, func(string) {}, sleep)
			assert.EqualError(t, err, "timed out: queued")
			assert.Len(t, userAgents, 1)
		})
	}
}

func TestWaitPollsWithoutALimitForANegativeTimeout(t *testing.T) {
	var userAgents []string
	w := pollOf(&userAgents, &warehouse{State: "STARTING"}, &warehouse{State: "STARTING"},
		&warehouse{State: "RUNNING"})
	sleep := func(int) time.Duration { return time.Millisecond }
	_, err := wait(t.Context(), -1, w, func(string) {}, sleep)
	require.NoError(t, err)
	assert.Len(t, userAgents, 3)
}

func TestWaitShowsTheStatusMessageInASpinner(t *testing.T) {
	stop := make(chan struct{})
	stopOnce := sync.OnceFunc(func() { close(stop) })
	t.Cleanup(stopOnce)
	polls := 0
	w := WaitFor[warehouse]{
		// The second poll holds the wait until the screen shows the first poll's
		// status message.
		Poll: func(ctx context.Context) (*warehouse, error) {
			polls++
			if polls == 1 {
				return &warehouse{State: "STARTING", Health: &health{Summary: "warming up"}}, nil
			}
			select {
			case <-stop:
				return &warehouse{State: "RUNNING"}, nil
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		},
		Success: []string{"RUNNING"},
		State:   warehouseState,
		Message: warehouseSummary,
	}
	tm := cmdiotest.StartOnPipeterm(t, func(ctx context.Context) (*warehouse, error) {
		return Wait(ctx, time.Minute, w)
	})
	tm.WaitForScreen("warming up")
	stopOnce()
	got, err := tm.Result()
	require.NoError(t, err)
	assert.Equal(t, "RUNNING", got.State)
}

func TestBackoffIsTheClassicSDKs(t *testing.T) {
	for _, tc := range []struct {
		attempt int
		base    time.Duration
	}{
		{
			attempt: 1,
			base:    time.Second,
		},
		{
			attempt: 4,
			base:    4 * time.Second,
		},
		{
			attempt: 30,
			base:    10 * time.Second,
		},
	} {
		for range 100 {
			sleep := backoff(tc.attempt)
			assert.GreaterOrEqual(t, sleep, tc.base+50*time.Millisecond)
			assert.LessOrEqual(t, sleep, tc.base+750*time.Millisecond)
		}
	}
}
