package aircmd

import (
	"bytes"
	"net/http"
	"testing"
	"time"

	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/databricks-sdk-go/service/jobs"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// logAttempt is task run n of the "train" task of run 1. An empty code means the
// attempt is still running.
func logAttempt(n int, life jobs.RunLifeCycleState, result jobs.RunResultState, code jobs.TerminationCodeCode) jobs.RunTask {
	task := jobs.RunTask{
		RunId:         int64(10 + n),
		TaskKey:       "train",
		AttemptNumber: n,
		State:         &jobs.RunState{LifeCycleState: life, ResultState: result},
	}
	if code != "" {
		task.Status = &jobs.RunStatus{TerminationDetails: &jobs.TerminationDetails{Code: code, Message: "detail"}}
	}
	return task
}

func TestLogPreemptionCheck(t *testing.T) {
	for _, tc := range []struct {
		name      string
		code      jobs.TerminationCodeCode
		failCheck bool
		attempt   int
		want      string
		wantCalls int32
	}{
		{
			name:      "preempted attempt",
			code:      jobs.TerminationCodeCodeInternalError,
			want:      "No logs available for run 1, attempt 0. That attempt was preempted and requeued as a new attempt: detail\n",
			wantCalls: 1,
		},
		{
			name: "ordinary failure",
			code: jobs.TerminationCodeCodeClusterError,
			want: "No logs available for run 1, retry 0. That retry ended in state FAILED: detail\n",
		},
		{
			name:      "marker check fails",
			code:      jobs.TerminationCodeCodeInternalError,
			failCheck: true,
			want:      "No logs available for run 1, retry 0. That retry ended in state FAILED: detail\n",
			wantCalls: 1,
		},
		{
			name:      "current running attempt with preempted history",
			code:      jobs.TerminationCodeCodeInternalError,
			attempt:   -1,
			want:      "No logs available yet for run 1, which is still in state RUNNING\n",
			wantCalls: 1,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w, hits := runsGetWorkspace(t, func(int32, *http.Request) (int, string) {
				if tc.failCheck {
					return http.StatusBadRequest, `{"message":"unavailable"}`
				}
				return http.StatusOK, `{"tasks":[{"run_id":10,"status":` + preemptedStatus + `}]}`
			})
			tracker := newLogPreemptionTracker(w)
			request := logRequest{runID: 1, attempt: tc.attempt}
			// Two polls: a checked attempt is not fetched again, and a failed check is not retried.
			for range 2 {
				run := &jobs.Run{
					RunId: 1,
					State: &jobs.RunState{LifeCycleState: jobs.RunLifeCycleStateRunning},
					Tasks: []jobs.RunTask{
						logAttempt(0, jobs.RunLifeCycleStateInternalError, jobs.RunResultStateFailed, tc.code),
						logAttempt(1, jobs.RunLifeCycleStateRunning, "", ""),
					},
				}
				var out bytes.Buffer
				emitNoLogs(&out, request, tracker.project(t.Context(), run))
				assert.Equal(t, tc.want, out.String())
			}
			assert.Equal(t, tc.wantCalls, hits.Load())
		})
	}
}

// TestLogPreemptionAttach starts following after earlier attempts were preempted:
// the first poll reads the marker once, and a later real failure is the only
// retry counted.
func TestLogPreemptionAttach(t *testing.T) {
	preempted := func(n int) jobs.RunTask {
		return logAttempt(n, jobs.RunLifeCycleStateInternalError, jobs.RunResultStateFailed, jobs.TerminationCodeCodeInternalError)
	}
	failed := func(n int) jobs.RunTask {
		return logAttempt(n, jobs.RunLifeCycleStateTerminated, jobs.RunResultStateFailed, jobs.TerminationCodeCodeClusterError)
	}
	running := func(n int) jobs.RunTask {
		return logAttempt(n, jobs.RunLifeCycleStateRunning, "", "")
	}
	for _, tc := range []struct {
		name       string
		initial    []jobs.RunTask
		updated    []jobs.RunTask
		attachHits int32
	}{
		{
			name:       "attach after two preemptions",
			initial:    []jobs.RunTask{preempted(0), preempted(1), running(2)},
			updated:    []jobs.RunTask{preempted(0), preempted(1), failed(2), running(3)},
			attachHits: 1,
		},
		{
			name:    "missed failure and preemption in one poll",
			initial: []jobs.RunTask{running(0)},
			updated: []jobs.RunTask{failed(0), preempted(1), running(2)},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w, hits := runsGetWorkspace(t, always(`{"tasks":[{"run_id":10,"status":`+preemptedStatus+`},{"run_id":11,"status":`+preemptedStatus+`}]}`))
			tracker := newLogPreemptionTracker(w)
			run := &jobs.Run{RunId: 1, State: &jobs.RunState{LifeCycleState: jobs.RunLifeCycleStateRunning}, Tasks: tc.initial}
			status := tracker.project(t.Context(), run)
			assert.Equal(t, tc.attachHits, hits.Load())
			if tc.attachHits > 0 {
				finishedTasks := append([]jobs.RunTask(nil), tc.initial...)
				finishedTasks[len(finishedTasks)-1].State = &jobs.RunState{LifeCycleState: jobs.RunLifeCycleStateTerminated, ResultState: jobs.RunResultStateSuccess}
				finished := &jobs.Run{RunId: 1, State: &jobs.RunState{LifeCycleState: jobs.RunLifeCycleStateTerminated, ResultState: jobs.RunResultStateSuccess}, Tasks: finishedTasks}
				var out bytes.Buffer
				emitNoLogs(&out, logRequest{runID: 1, attempt: -1}, tracker.project(t.Context(), finished))
				assert.Contains(t, out.String(), "Earlier attempts may have logs")
			}

			var stdout, stderr bytes.Buffer
			ctx := cmdio.InContext(t.Context(), cmdio.NewTestIOWith(nil, &stdout, &stderr, cmdio.TestOptions{}))
			maxRetries := 3
			req := logRequest{retryTracker: newRetryTracker(status), maxRetries: &maxRetries}
			run.Tasks = tc.updated
			status = tracker.project(ctx, run)
			req.reportRetry(ctx, &stdout, status, nil)
			assert.Contains(t, stderr.String(), "Retrying (1 of 3)")
			assert.Equal(t, int32(1), hits.Load())
		})
	}
}

func TestLogPreemptionTracksStreamedTask(t *testing.T) {
	w, _ := runsGetWorkspace(t, always(`{"tasks":[{"run_id":10,"status":`+preemptedStatus+`},{"run_id":11,"status":`+preemptedStatus+`}]}`))
	tracker := newLogPreemptionTracker(w)
	other := logAttempt(0, jobs.RunLifeCycleStatePending, "", "")
	other.RunId, other.TaskKey = 20, "eval"
	run := &jobs.Run{RunId: 1, State: &jobs.RunState{LifeCycleState: jobs.RunLifeCycleStateRunning}, Tasks: []jobs.RunTask{
		logAttempt(0, jobs.RunLifeCycleStateInternalError, jobs.RunResultStateFailed, jobs.TerminationCodeCodeInternalError),
		other,
		logAttempt(1, jobs.RunLifeCycleStateInternalError, jobs.RunResultStateFailed, jobs.TerminationCodeCodeInternalError),
		logAttempt(2, jobs.RunLifeCycleStateRunning, "", ""),
	}}
	status := tracker.project(t.Context(), run)
	req := logRequest{jsonOutput: true, retryTracker: newRetryTracker(status)}
	run.Tasks[3] = logAttempt(2, jobs.RunLifeCycleStateTerminated, jobs.RunResultStateFailed, jobs.TerminationCodeCodeClusterError)
	run.Tasks = append(run.Tasks, logAttempt(3, jobs.RunLifeCycleStateRunning, "", ""))
	status = tracker.project(t.Context(), run)
	assert.Equal(t, 3, status.latestAttempt)
	assert.Equal(t, 1, status.retries)
	assert.Equal(t, 2, status.preemptions)
	assert.Equal(t, "PREEMPTED", status.attemptOutcomes[0].resultState)
	assert.Equal(t, "PREEMPTED", status.attemptOutcomes[1].resultState)
	var out bytes.Buffer
	req.reportRetry(t.Context(), &out, status, nil)
	assert.Contains(t, out.String(), `"type":"RETRY"`)
	assert.Contains(t, out.String(), `"retry":1`)
	assert.NotContains(t, out.String(), `"retry":3`)

	_, taskRunID, err := resolveLogAttempt(run, 0)
	require.NoError(t, err)
	assert.Equal(t, int64(10), taskRunID)

	run.Tasks = []jobs.RunTask{run.Tasks[0], run.Tasks[2], run.Tasks[3], run.Tasks[4], other}
	_, _, err = resolveLogAttempt(run, 3)
	assert.EqualError(t, err, "invalid retry 3: available retries are 0 to 0")
	status = tracker.project(t.Context(), run)
	assert.Equal(t, 0, status.latestAttempt)
	assert.Equal(t, 0, status.retries)
	assert.Equal(t, 0, status.preemptions)
	assert.Empty(t, status.attemptOutcomes)
	out.Reset()
	req = logRequest{jsonOutput: true, retryTracker: newRetryTracker(logRunStatus{})}
	req.reportRetry(t.Context(), &out, status, nil)
	assert.Empty(t, out.String())
}

// TestLogPreemptionTransitions follows one attempt from waiting to preempted and
// then a real failure, and checks the text and JSON the follow prints.
func TestLogPreemptionTransitions(t *testing.T) {
	// The marker is absent on the first read, as while the attempt is still waiting to retry.
	w, hits := runsGetWorkspace(t, func(n int32, _ *http.Request) (int, string) {
		if n == 1 {
			return http.StatusOK, `{}`
		}
		return http.StatusOK, `{"tasks":[{"run_id":10,"status":` + preemptedStatus + `}]}`
	})
	tracker := newLogPreemptionTracker(w)
	var stdout, stderr bytes.Buffer
	ctx := cmdio.InContext(t.Context(), cmdio.NewTestIOWith(nil, &stdout, &stderr, cmdio.TestOptions{}))
	maxRetries := 3
	req := logRequest{attempt: -1, retryTracker: newRetryTracker(logRunStatus{}), maxRetries: &maxRetries}
	waiting := logAttempt(0, jobs.RunLifeCycleStateWaitingForRetry, "", jobs.TerminationCodeCodeInternalError)
	run := &jobs.Run{RunId: 1, State: &jobs.RunState{LifeCycleState: jobs.RunLifeCycleStateRunning}, Tasks: []jobs.RunTask{waiting}}

	status := tracker.project(ctx, run)
	assert.Empty(t, tracker.checked)
	req.reportRetry(ctx, &stdout, status, nil)
	assert.Empty(t, stderr.String())

	run.Tasks[0].State = &jobs.RunState{LifeCycleState: jobs.RunLifeCycleStateInternalError, ResultState: jobs.RunResultStateFailed}
	status = tracker.project(ctx, run)
	assert.Equal(t, "PREEMPTED", status.attemptOutcomes[0].resultState)
	req.reportRetry(ctx, &stdout, status, nil)
	run.Tasks = append(run.Tasks, logAttempt(1, jobs.RunLifeCycleStateRunning, "", ""))
	status = tracker.project(ctx, run)
	req.reportRetry(ctx, &stdout, status, nil)
	assert.Contains(t, stderr.String(), "Attempt 0 was preempted and requeued as attempt 1.")
	assert.NotContains(t, stderr.String(), "Retrying")

	run.Tasks[1] = logAttempt(1, jobs.RunLifeCycleStateTerminated, jobs.RunResultStateFailed, jobs.TerminationCodeCodeClusterError)
	run.Tasks = append(run.Tasks, logAttempt(2, jobs.RunLifeCycleStateRunning, "", ""))
	status = tracker.project(ctx, run)
	req.reportRetry(ctx, &stdout, status, nil)
	assert.Contains(t, stderr.String(), "Retrying (1 of 3)")
	assert.Empty(t, stdout.String())
	assert.Equal(t, int32(2), hits.Load())

	jsonReq := logRequest{jsonOutput: true, retryTracker: newRetryTracker(logRunStatus{}), maxRetries: &maxRetries}
	jsonStatus := logRunStatus{latestAttempt: 1, attemptOutcomes: map[int]attemptOutcome{0: {resultState: "PREEMPTED"}}}
	jsonReq.reportRetry(ctx, &stdout, jsonStatus, nil)
	assert.Contains(t, stdout.String(), `"type":"PREEMPTED"`)
	assert.Contains(t, stdout.String(), "Attempt 0 was preempted and requeued as attempt 1.")
	assert.NotContains(t, stdout.String(), `"type":"RETRY"`)

	// The closing event of `air run --watch -o json` reports a run that ended on a preemption as PREEMPTED.
	ended := &jobs.Run{RunId: 1, State: &jobs.RunState{LifeCycleState: jobs.RunLifeCycleStateInternalError, ResultState: jobs.RunResultStateFailed}, Tasks: []jobs.RunTask{logAttempt(0, jobs.RunLifeCycleStateInternalError, jobs.RunResultStateFailed, jobs.TerminationCodeCodeInternalError)}}
	assert.Equal(t, "PREEMPTED", tracker.project(ctx, ended).displayState())
	assert.Equal(t, int32(2), hits.Load())
}

// TestWaitingPreemptionRecheckIsThrottled covers the reads of an attempt that
// is still waiting to retry: no-marker polls are spaced by waitingRecheckInterval,
// a terminal attempt is checked at once, and a failed check is cached as unchecked.
func TestWaitingPreemptionRecheckIsThrottled(t *testing.T) {
	now := time.Now()
	t.Run("no marker is re-read once per interval", func(t *testing.T) {
		w, hits := runsGetWorkspace(t, always(`{}`))
		tracker := newLogPreemptionTracker(w)
		tracker.now = func() time.Time { return now }
		run := &jobs.Run{RunId: 1, State: &jobs.RunState{LifeCycleState: jobs.RunLifeCycleStateRunning}, Tasks: []jobs.RunTask{logAttempt(0, jobs.RunLifeCycleStateWaitingForRetry, "", jobs.TerminationCodeCodeInternalError)}}
		for range 5 {
			tracker.project(t.Context(), run)
		}
		assert.Equal(t, int32(1), hits.Load())
		now = now.Add(waitingRecheckInterval)
		tracker.project(t.Context(), run)
		assert.Equal(t, int32(2), hits.Load())

		// Terminal without a marker is cached as unchecked immediately, whatever the interval.
		run.Tasks[0] = logAttempt(0, jobs.RunLifeCycleStateInternalError, jobs.RunResultStateFailed, jobs.TerminationCodeCodeInternalError)
		tracker.project(t.Context(), run)
		assert.Equal(t, int32(3), hits.Load())
	})
	t.Run("failed check releases the retry announcement", func(t *testing.T) {
		w, hits := runsGetWorkspace(t, func(int32, *http.Request) (int, string) {
			return http.StatusBadRequest, `{"message":"unavailable"}`
		})
		now := time.Now()
		tracker := newLogPreemptionTracker(w)
		tracker.now = func() time.Time { return now }
		var stdout, stderr bytes.Buffer
		ctx := cmdio.InContext(t.Context(), cmdio.NewTestIOWith(nil, &stdout, &stderr, cmdio.TestOptions{}))
		maxRetries := 3
		req := logRequest{attempt: -1, retryTracker: newRetryTracker(logRunStatus{}), maxRetries: &maxRetries}
		run := &jobs.Run{RunId: 1, State: &jobs.RunState{LifeCycleState: jobs.RunLifeCycleStateRunning}, Tasks: []jobs.RunTask{
			logAttempt(0, jobs.RunLifeCycleStateWaitingForRetry, "", jobs.TerminationCodeCodeInternalError),
			logAttempt(1, jobs.RunLifeCycleStateRunning, "", ""),
		}}
		status := tracker.project(ctx, run)
		req.reportRetry(ctx, &stdout, status, nil)
		assert.Contains(t, stderr.String(), "Retrying (1 of 3)")
		now = now.Add(2 * waitingRecheckInterval)
		tracker.project(ctx, run)
		assert.Equal(t, int32(1), hits.Load())
	})
}
