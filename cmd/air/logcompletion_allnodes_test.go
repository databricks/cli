package aircmd

import (
	"context"
	"errors"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/databricks/databricks-sdk-go/service/jobs"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRunLogCompletionWaitsForAllNodes(t *testing.T) {
	summary := completionTestLines("Time in container: 1.2s", "Completed at Tue Dec 1 12:00:00 UTC 2026")
	tails := [][]string{summary, nil}
	c := runLogCompletion{nodes: len(tails)}
	readTail := func(_ context.Context, node, attempt int) ([]string, error) {
		assert.Equal(t, 3, attempt)
		return tails[node], nil
	}
	assert.False(t, c.check(t.Context(), 3, readTail))
	assert.Nil(t, c.tails)

	tails[1] = summary
	assert.False(t, c.check(t.Context(), 3, readTail))
	assert.Equal(t, 0, c.quietPolls)
	c.seenAt = time.Now().Add(-logCompletionSettleTime)
	for range bricklensTerminalEmptyPolls - 1 {
		assert.False(t, c.check(t.Context(), 3, readTail))
	}
	assert.True(t, c.check(t.Context(), 3, readTail))
}

func TestRunLogCompletionRequiresSettleTime(t *testing.T) {
	oldFloor := logCompletionSettleTime
	logCompletionSettleTime = time.Hour
	t.Cleanup(func() { logCompletionSettleTime = oldFloor })
	summary := completionTestLines("Time in container: 1.2s", "Completed at Tue Dec 1 12:00:00 UTC 2026")
	c := runLogCompletion{nodes: 1}
	readTail := func(context.Context, int, int) ([]string, error) {
		return summary, nil
	}
	for range bricklensTerminalEmptyPolls + 2 {
		assert.False(t, c.check(t.Context(), 0, readTail))
	}
	c.seenAt = time.Now().Add(-logCompletionSettleTime)
	assert.True(t, c.check(t.Context(), 0, readTail))
}

func TestRunLogCompletionResetsOnChangedAttemptOrTail(t *testing.T) {
	summary := completionTestLines("Time in container: 1.2s", "Completed at Tue Dec 1 12:00:00 UTC 2026")
	tails := [][]string{slices.Clone(summary), slices.Clone(summary)}
	c := runLogCompletion{nodes: len(tails)}
	readTail := func(_ context.Context, node, _ int) ([]string, error) {
		return tails[node], nil
	}
	assert.False(t, c.check(t.Context(), 0, readTail))
	c.seenAt = time.Now().Add(-logCompletionSettleTime)
	c.quietPolls = bricklensTerminalEmptyPolls
	assert.False(t, c.check(t.Context(), 1, readTail))
	assert.Equal(t, 1, c.attempt)
	assert.Equal(t, 0, c.quietPolls)

	c.seenAt = time.Now().Add(-logCompletionSettleTime)
	c.quietPolls = bricklensTerminalEmptyPolls
	tails[1][3] = "Time in container: 2.3s"
	assert.False(t, c.check(t.Context(), 1, readTail))
	assert.Equal(t, 0, c.quietPolls)
	assert.Equal(t, tails, c.tails)
}

func TestRunLogCompletionResetsOnIncompletePoll(t *testing.T) {
	success := completionTestLines("Time in container: 1.2s", "Completed at Tue Dec 1 12:00:00 UTC 2026")
	for _, tt := range []struct {
		name  string
		lines []string
		err   error
	}{
		{
			name: "missing",
		},
		{
			name:  "failed command",
			lines: completionTestLines("Time in container: 1.2s", "ERROR: Script failed with exit code 7 after 1s"),
		},
		{
			name:  "incomplete summary",
			lines: success[:len(success)-1],
		},
		{
			name:  "output after summary",
			lines: append(slices.Clone(success), "background output"),
		},
		{
			name: "read error",
			err:  errors.New("cannot read logs"),
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			c := runLogCompletion{nodes: 2}
			readSuccess := func(context.Context, int, int) ([]string, error) { return success, nil }
			assert.False(t, c.check(t.Context(), 1, readSuccess))
			c.seenAt = time.Now().Add(-logCompletionSettleTime)
			c.quietPolls = bricklensTerminalEmptyPolls
			assert.False(t, c.check(t.Context(), 1, func(_ context.Context, node, _ int) ([]string, error) {
				if node == 1 {
					return tt.lines, tt.err
				}
				return success, nil
			}))
			assert.Nil(t, c.tails)
			assert.Equal(t, 2, c.nodes)
			assert.Equal(t, 0, c.quietPolls)
			assert.False(t, c.check(t.Context(), 1, readSuccess))
			assert.Equal(t, 0, c.quietPolls)
		})
	}
}

func TestRunLogCompletionRequiresKnownNodes(t *testing.T) {
	c := runLogCompletion{}
	assert.False(t, c.check(t.Context(), 0, func(context.Context, int, int) ([]string, error) {
		t.Error("must not read logs without a node count")
		return nil, nil
	}))
}

func TestCanCompleteFromLogs(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status logRunStatus
		want   bool
	}{
		{
			name:   "pending startup",
			status: logRunStatus{lifeCycleState: "PENDING"},
			want:   true,
		},
		{
			name:   "queued startup",
			status: logRunStatus{lifeCycleState: "QUEUED"},
			want:   true,
		},
		{
			name:   "parent awaiting retry",
			status: logRunStatus{lifeCycleState: "WAITING_FOR_RETRY"},
		},
		{
			name:   "task awaiting retry",
			status: logRunStatus{latestTaskLifeCycleState: "WAITING_FOR_RETRY"},
		},
		{
			name:   "task failed",
			status: logRunStatus{attemptOutcomes: map[int]attemptOutcome{0: {resultState: "FAILED"}}},
		},
		{
			name:   "parent failed",
			status: logRunStatus{lifeCycleState: "TERMINATED", resultState: "FAILED"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) { assert.Equal(t, tc.want, tc.status.canCompleteFromLogs()) })
	}
}

func TestRunLogCompletionCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	c := runLogCompletion{nodes: 1}
	assert.False(t, c.check(ctx, 0, func(context.Context, int, int) ([]string, error) {
		return completionTestLines("Time in container: 1.2s", "Completed at Tue Dec 1 12:00:00 UTC 2026"), nil
	}))
	assert.Nil(t, c.tails)
}

func TestCompletionUsesSelectedTaskOutcome(t *testing.T) {
	for _, state := range []jobs.RunState{
		{
			LifeCycleState: jobs.RunLifeCycleStateTerminated,
			ResultState:    jobs.RunResultStateFailed,
		},
		{
			LifeCycleState: jobs.RunLifeCycleStateWaitingForRetry,
		},
	} {
		t.Run(string(state.LifeCycleState), func(t *testing.T) {
			run := &jobs.Run{Tasks: []jobs.RunTask{
				{RunId: 1, State: &jobs.RunState{ResultState: jobs.RunResultStateSuccess}},
				{RunId: 2, State: &state},
			}}
			status := projectRunStatus(run)
			assert.Equal(t, string(state.LifeCycleState), status.latestTaskLifeCycleState)
			assert.False(t, status.canCompleteFromLogs())
		})
	}
}

func TestRunLogCompletionBoundsConcurrentReads(t *testing.T) {
	var active, maximum, calls atomic.Int32
	entered := make(chan struct{}, downloadConcurrency)
	release := make(chan struct{})
	t.Cleanup(func() {
		select {
		case <-release:
		default:
			close(release)
		}
	})
	done := make(chan bool, 1)
	c := runLogCompletion{nodes: downloadConcurrency * 2}
	go func() {
		done <- c.check(t.Context(), 0, func(context.Context, int, int) ([]string, error) {
			current := active.Add(1)
			for previous := maximum.Load(); current > previous; previous = maximum.Load() {
				if maximum.CompareAndSwap(previous, current) {
					break
				}
			}
			calls.Add(1)
			entered <- struct{}{}
			<-release
			active.Add(-1)
			return completionTestLines("Time in container: 1.2s", "Completed at Tue Dec 1 12:00:00 UTC 2026"), nil
		})
	}()
	for range downloadConcurrency {
		select {
		case <-entered:
		case <-time.After(5 * time.Second):
			t.Fatal("log readers did not start")
		}
	}
	assert.EqualValues(t, downloadConcurrency, active.Load())
	close(release)
	select {
	case complete := <-done:
		require.False(t, complete)
	case <-time.After(5 * time.Second):
		t.Fatal("log readers did not finish")
	}
	assert.LessOrEqual(t, maximum.Load(), int32(downloadConcurrency))
	assert.EqualValues(t, c.nodes, calls.Load())
}
