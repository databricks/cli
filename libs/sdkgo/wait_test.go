package sdkgo

import (
	"context"
	"errors"
	"sync"
	"testing"
	"testing/synctest"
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

// The tests of wait that sleep between polls run in a synctest bubble, so the classic SDK's
// sleeps take no real time.

func TestWaitReturnsTheObjectThatReachesASuccessState(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var userAgents, shown []string
		running := &warehouse{State: "RUNNING", Health: &health{Summary: "up"}}
		w := pollOf(&userAgents,
			&warehouse{State: "STARTING"},
			&warehouse{State: "STARTING", Health: &health{Summary: "starting"}},
			running,
		)
		got, err := wait(t.Context(), time.Minute, w, func(m string) { shown = append(shown, m) })
		require.NoError(t, err)
		assert.Same(t, running, got)
		// The first object has no Health, so it shows nothing, as the classic commands do.
		assert.Equal(t, []string{"starting", "up"}, shown)
		require.Len(t, userAgents, 3)
		for _, ua := range userAgents {
			assert.Contains(t, ua, "sdk-feature/long-running")
		}
	})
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
			_, err := wait(t.Context(), time.Minute, w, func(string) {})
			assert.EqualError(t, err, tc.err)
			assert.Len(t, userAgents, 1)
		})
	}
}

func TestWaitShowsTheStateOfAnObjectWithoutAStatusMessage(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var userAgents, shown []string
		w := pollOf(&userAgents, &warehouse{State: "STARTING"}, &warehouse{State: "RUNNING"})
		w.Message = nil
		_, err := wait(t.Context(), time.Minute, w, func(m string) { shown = append(shown, m) })
		require.NoError(t, err)
		assert.Equal(t, []string{"current status: STARTING", "current status: RUNNING"}, shown)
	})
}

func TestWaitReturnsThePollError(t *testing.T) {
	failed := errors.New("get failed")
	w := WaitFor[warehouse]{
		Poll:  func(context.Context) (*warehouse, error) { return nil, failed },
		State: warehouseState,
	}
	_, err := wait(t.Context(), time.Minute, w, func(string) {})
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
			synctest.Test(t, func(t *testing.T) {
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
				// The classic SDK sleeps at least a second before the second poll, so the wait
				// ends during that sleep.
				_, err := wait(ctx, tc.timeout, w, func(string) {})
				assert.EqualError(t, err, "timed out: queued")
				assert.Len(t, userAgents, 1)
			})
		})
	}
}

func TestWaitTimesOutAfter20MinutesForAZeroTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var userAgents []string
		w := pollOf(&userAgents, &warehouse{State: "STARTING", Health: &health{Summary: "queued"}})
		start := time.Now()
		_, err := wait(t.Context(), 0, w, func(string) {})
		assert.EqualError(t, err, "timed out: queued")
		assert.Equal(t, 20*time.Minute, time.Since(start))
	})
}

func TestWaitPollsWithoutALimitForANegativeTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var userAgents []string
		w := pollOf(&userAgents, &warehouse{State: "STARTING"}, &warehouse{State: "STARTING"},
			&warehouse{State: "RUNNING"})
		_, err := wait(t.Context(), -1, w, func(string) {})
		require.NoError(t, err)
		assert.Len(t, userAgents, 3)
	})
}

func TestWaitSleepsAsTheClassicSDKBetweenPolls(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var polls []time.Time
		w := WaitFor[warehouse]{
			Poll: func(context.Context) (*warehouse, error) {
				polls = append(polls, time.Now())
				if len(polls) == 13 {
					return &warehouse{State: "RUNNING"}, nil
				}
				return &warehouse{State: "STARTING"}, nil
			},
			Success: []string{"RUNNING"},
			State:   warehouseState,
		}
		_, err := wait(t.Context(), -1, w, func(string) {})
		require.NoError(t, err)
		require.Len(t, polls, 13)
		// A second per attempt, at most 10 seconds, with 50 to 750 milliseconds of jitter.
		for attempt := 1; attempt < len(polls); attempt++ {
			base := min(time.Duration(attempt)*time.Second, 10*time.Second)
			sleep := polls[attempt].Sub(polls[attempt-1])
			assert.GreaterOrEqual(t, sleep, base+50*time.Millisecond, "attempt %d", attempt)
			assert.LessOrEqual(t, sleep, base+750*time.Millisecond, "attempt %d", attempt)
		}
	})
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
