package aircmd

import (
	"context"
	"errors"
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
	c.seenAt = time.Now().Add(time.Hour)
	assert.False(t, c.check(t.Context(), 3, readTail))
	c.seenAt = time.Now().Add(-logCompletionSettleTime)
	assert.True(t, c.check(t.Context(), 3, readTail))
}

func TestRunLogCompletionResetsOnChangedAttemptOrTail(t *testing.T) {
	summary := completionTestLines("Environment setup: 1.2s", "User code: 2m 03s", "Time in container: 2m 04s", "Completed at Tue Dec  1 12:00:00 UTC 2026")
	tails := [][]string{summary, append([]string{"user output"}, summary...)}
	require.Len(t, tails[1], 9)
	c := runLogCompletion{nodes: len(tails)}
	readTail := func(_ context.Context, node, _ int) ([]string, error) {
		lines := tails[node]
		return lines[max(0, len(lines)-logCompletionContextLines):], nil
	}
	assert.False(t, c.check(t.Context(), 0, readTail))
	c.seenAt = time.Now().Add(-logCompletionSettleTime)
	c.quietPolls = bricklensTerminalEmptyPolls
	assert.False(t, c.check(t.Context(), 1, readTail))
	assert.Equal(t, 1, c.attempt)
	assert.Equal(t, 0, c.quietPolls)

	c.seenAt = time.Now().Add(-logCompletionSettleTime)
	c.quietPolls = bricklensTerminalEmptyPolls
	tails[1][0] = "late user output"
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
	c := runLogCompletion{nodes: projectRunStatus(&jobs.Run{}).nodeCount}
	assert.False(t, c.check(t.Context(), 0, func(context.Context, int, int) ([]string, error) {
		t.Error("must not read logs without a node count")
		return nil, nil
	}))
}

func TestCanCompleteFromLogs(t *testing.T) {
	for _, tc := range []struct {
		name     string
		parent   jobs.RunState
		selected jobs.RunState
		want     bool
	}{
		{
			name:   "pending startup",
			parent: jobs.RunState{LifeCycleState: jobs.RunLifeCycleStatePending},
			want:   true,
		},
		{
			name:   "queued startup",
			parent: jobs.RunState{LifeCycleState: jobs.RunLifeCycleStateQueued},
			want:   true,
		},
		{
			name:   "parent awaiting retry",
			parent: jobs.RunState{LifeCycleState: jobs.RunLifeCycleStateWaitingForRetry},
		},
		{
			name:     "task awaiting retry",
			selected: jobs.RunState{LifeCycleState: jobs.RunLifeCycleStateWaitingForRetry},
		},
		{
			name:     "task failed",
			selected: jobs.RunState{LifeCycleState: jobs.RunLifeCycleStateTerminated, ResultState: jobs.RunResultStateFailed},
		},
		{
			name:   "parent failed",
			parent: jobs.RunState{LifeCycleState: jobs.RunLifeCycleStateTerminated, ResultState: jobs.RunResultStateFailed},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			status := projectRunStatus(&jobs.Run{State: &tc.parent, Tasks: []jobs.RunTask{
				{RunId: 1, State: &jobs.RunState{ResultState: jobs.RunResultStateSuccess}},
				{RunId: 2, State: &tc.selected},
			}})
			assert.Equal(t, string(tc.selected.LifeCycleState), status.latestTaskLifeCycleState)
			assert.Equal(t, tc.want, status.canCompleteFromLogs())
		})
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

func TestRunLogCompletionBoundsConcurrentReads(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	var active, calls atomic.Int32
	entered := make(chan struct{}, downloadConcurrency*2)
	release := make(chan struct{})
	done := make(chan bool, 1)
	c := runLogCompletion{nodes: downloadConcurrency * 2}
	go func() {
		done <- c.check(ctx, 0, func(ctx context.Context, _, _ int) ([]string, error) {
			assert.LessOrEqual(t, active.Add(1), int32(downloadConcurrency))
			defer active.Add(-1)
			calls.Add(1)
			entered <- struct{}{}
			select {
			case <-release:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
			return completionTestLines("Time in container: 1.2s", "Completed at Tue Dec 1 12:00:00 UTC 2026"), nil
		})
	}()
	for range downloadConcurrency {
		select {
		case <-entered:
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	assert.EqualValues(t, downloadConcurrency, active.Load())
	close(release)
	select {
	case complete := <-done:
		require.False(t, complete)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	assert.EqualValues(t, c.nodes, calls.Load())
}
