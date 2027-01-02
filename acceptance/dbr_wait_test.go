package acceptance_test

import (
	"context"
	"io"
	"net/url"
	"slices"
	"testing"
	"time"

	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/service/jobs"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// pollResult is what one call of the fake getRun returns: a run in lifeCycleState, or err.
type pollResult struct {
	lifeCycleState jobs.RunLifeCycleState
	err            error
}

// fakeGetRun returns the results in order and repeats the last one.
func fakeGetRun(results []pollResult) (func(context.Context) (*jobs.Run, error), *int) {
	calls := 0
	return func(context.Context) (*jobs.Run, error) {
		r := results[min(calls, len(results)-1)]
		calls++
		if r.err != nil {
			return nil, r.err
		}
		return &jobs.Run{State: &jobs.RunState{LifeCycleState: r.lifeCycleState, StateMessage: "message"}}, nil
	}, &calls
}

func TestWaitForRun(t *testing.T) {
	errPoll := &url.Error{Op: "Get", URL: "https://host/api/2.2/jobs/runs/get?run_id=1", Err: io.ErrUnexpectedEOF}
	errDenied := &apierr.APIError{StatusCode: 403, ErrorCode: "PERMISSION_DENIED", Message: "denied"}
	failedPolls := make([]pollResult, dbrMaxPollErrors)
	for i := range failedPolls {
		failedPolls[i] = pollResult{err: errPoll}
	}

	tests := []struct {
		name      string
		results   []pollResult
		wantState jobs.RunLifeCycleState
		wantErr   string
		wantCalls int
	}{
		{
			name:      "a successful poll resets the count of failed ones",
			results:   slices.Concat(failedPolls[1:], []pollResult{{lifeCycleState: jobs.RunLifeCycleStateRunning}}, failedPolls[1:], []pollResult{{lifeCycleState: jobs.RunLifeCycleStateTerminated}}),
			wantState: jobs.RunLifeCycleStateTerminated,
			wantCalls: 2 * dbrMaxPollErrors,
		},
		{
			name:      "too many failed polls in a row",
			results:   append([]pollResult{{lifeCycleState: jobs.RunLifeCycleStateRunning}}, failedPolls...),
			wantState: jobs.RunLifeCycleStateRunning,
			wantErr:   "10 polls of the run failed in a row, the last one: " + errPoll.Error(),
			wantCalls: 1 + dbrMaxPollErrors,
		},
		{
			name: "a permanent error is not retried",
			results: []pollResult{
				{lifeCycleState: jobs.RunLifeCycleStateRunning},
				{err: errDenied},
			},
			wantState: jobs.RunLifeCycleStateRunning,
			wantErr:   "denied",
			wantCalls: 2,
		},
		{
			name: "internal error",
			results: []pollResult{
				{lifeCycleState: jobs.RunLifeCycleStatePending},
				{lifeCycleState: jobs.RunLifeCycleStateInternalError},
			},
			wantState: jobs.RunLifeCycleStateInternalError,
			wantErr:   "failed to reach TERMINATED or SKIPPED, got INTERNAL_ERROR: message",
			wantCalls: 2,
		},
		{
			name: "skipped",
			results: []pollResult{
				{lifeCycleState: jobs.RunLifeCycleStateSkipped},
			},
			wantState: jobs.RunLifeCycleStateSkipped,
			wantCalls: 1,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			getRun, calls := fakeGetRun(tc.results)
			run, err := waitForRun(t.Context(), getRun, time.Minute, time.Millisecond, t.Logf)
			if tc.wantErr != "" {
				assert.EqualError(t, err, tc.wantErr)
			} else {
				assert.NoError(t, err)
			}
			require.NotNil(t, run)
			assert.Equal(t, tc.wantState, run.State.LifeCycleState)
			assert.Equal(t, tc.wantCalls, *calls)
		})
	}
}

func TestWaitForRunCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	getRun := func(context.Context) (*jobs.Run, error) {
		cancel()
		return &jobs.Run{State: &jobs.RunState{LifeCycleState: jobs.RunLifeCycleStateRunning}}, nil
	}
	_, err := waitForRun(ctx, getRun, time.Minute, time.Minute, t.Logf)
	assert.ErrorIs(t, err, context.Canceled)
}

func TestWaitForRunTimeout(t *testing.T) {
	getRun, _ := fakeGetRun([]pollResult{{lifeCycleState: jobs.RunLifeCycleStateRunning}})
	run, err := waitForRun(t.Context(), getRun, 50*time.Millisecond, time.Millisecond, t.Logf)
	assert.ErrorContains(t, err, "timed out after 50ms")
	require.NotNil(t, run)
	assert.Equal(t, jobs.RunLifeCycleStateRunning, run.State.LifeCycleState)
}
