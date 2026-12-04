package aircmd

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/databricks-sdk-go/service/jobs"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLogPreemptionCheck(t *testing.T) {
	for _, tc := range []struct {
		name      string
		code      jobs.TerminationCodeCode
		failCheck bool
		rawStatus string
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
			name:      "marker from another domain",
			code:      jobs.TerminationCodeCodeInternalError,
			rawStatus: `{"termination_details":{"error_details":{"error_info":{"reason":"TASK_PREEMPTED","domain":"other.test"}}}}`,
			want:      "No logs available for run 1, retry 0. That retry ended in state FAILED: detail\n",
			wantCalls: 1,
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
			var hits atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != jobsRunsGetPath {
					_, _ = w.Write([]byte(`{}`))
					return
				}
				hits.Add(1)
				if tc.failCheck {
					w.WriteHeader(http.StatusBadRequest)
					_, _ = w.Write([]byte(`{"message":"unavailable"}`))
					return
				}
				status := tc.rawStatus
				if status == "" {
					status = preemptedStatus
				}
				_, _ = w.Write([]byte(`{"tasks":[{"run_id":10,"status":` + status + `}]}`))
			}))
			t.Cleanup(srv.Close)
			tracker := newLogPreemptionTracker(newTestWorkspaceClient(t, srv.URL))
			request := logRequest{runID: 1, attempt: tc.attempt}
			makeRun := func() *jobs.Run {
				return &jobs.Run{
					RunId: 1,
					State: &jobs.RunState{LifeCycleState: jobs.RunLifeCycleStateRunning},
					Tasks: []jobs.RunTask{
						{RunId: 10, TaskKey: "train", State: &jobs.RunState{LifeCycleState: jobs.RunLifeCycleStateInternalError, ResultState: jobs.RunResultStateFailed}, Status: &jobs.RunStatus{TerminationDetails: &jobs.TerminationDetails{Code: tc.code, Message: "detail"}}},
						{RunId: 11, TaskKey: "train", AttemptNumber: 1, State: &jobs.RunState{LifeCycleState: jobs.RunLifeCycleStateRunning}},
					},
				}
			}
			for range 2 {
				run := makeRun()
				status := tracker.project(t.Context(), run)
				var out bytes.Buffer
				emitNoLogs(&out, request, status)
				assert.Equal(t, tc.want, out.String())
			}
			assert.Equal(t, tc.wantCalls, hits.Load())
		})
	}
}

func TestLogPreemptionHistory(t *testing.T) {
	preempted := func(attempt int) jobs.RunTask {
		return jobs.RunTask{
			RunId: int64(10 + attempt), TaskKey: "train", AttemptNumber: attempt,
			State:  &jobs.RunState{LifeCycleState: jobs.RunLifeCycleStateInternalError, ResultState: jobs.RunResultStateFailed},
			Status: &jobs.RunStatus{TerminationDetails: &jobs.TerminationDetails{Code: jobs.TerminationCodeCodeInternalError}},
		}
	}
	failed := func(attempt int) jobs.RunTask {
		return jobs.RunTask{
			RunId: int64(10 + attempt), TaskKey: "train", AttemptNumber: attempt,
			State:  &jobs.RunState{LifeCycleState: jobs.RunLifeCycleStateTerminated, ResultState: jobs.RunResultStateFailed},
			Status: &jobs.RunStatus{TerminationDetails: &jobs.TerminationDetails{Code: jobs.TerminationCodeCodeClusterError}},
		}
	}
	running := func(attempt int) jobs.RunTask {
		return jobs.RunTask{
			RunId: int64(10 + attempt), TaskKey: "train", AttemptNumber: attempt,
			State: &jobs.RunState{LifeCycleState: jobs.RunLifeCycleStateRunning},
		}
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
			var hits atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == jobsRunsGetPath {
					hits.Add(1)
					_, _ = w.Write([]byte(`{"tasks":[{"run_id":10,"status":` + preemptedStatus + `},{"run_id":11,"status":` + preemptedStatus + `}]}`))
					return
				}
				_, _ = w.Write([]byte(`{}`))
			}))
			t.Cleanup(srv.Close)
			tracker := newLogPreemptionTracker(newTestWorkspaceClient(t, srv.URL))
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

func TestWaitingPreemptionMarkerAppearsLater(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == jobsRunsGetPath {
			if hits.Add(1) == 1 {
				_, _ = w.Write([]byte(`{}`))
			} else {
				_, _ = w.Write([]byte(`{"tasks":[{"run_id":10,"status":` + preemptedStatus + `}]}`))
			}
			return
		}
		_, _ = w.Write([]byte(`{}`))
	}))
	t.Cleanup(srv.Close)
	tracker := newLogPreemptionTracker(newTestWorkspaceClient(t, srv.URL))
	run := &jobs.Run{RunId: 1, State: &jobs.RunState{LifeCycleState: jobs.RunLifeCycleStateRunning}, Tasks: []jobs.RunTask{{
		RunId: 10, TaskKey: "train", State: &jobs.RunState{LifeCycleState: jobs.RunLifeCycleStateWaitingForRetry},
		Status: &jobs.RunStatus{TerminationDetails: &jobs.TerminationDetails{Code: jobs.TerminationCodeCodeInternalError}},
	}}}
	var stdout, stderr bytes.Buffer
	ctx := cmdio.InContext(t.Context(), cmdio.NewTestIOWith(nil, &stdout, &stderr, cmdio.TestOptions{}))
	req := logRequest{retryTracker: newRetryTracker(logRunStatus{})}
	status := tracker.project(ctx, run)
	assert.Empty(t, tracker.checked)
	req.reportRetry(ctx, &stdout, status, nil)
	assert.Empty(t, stderr.String())
	run.Tasks[0].State = &jobs.RunState{LifeCycleState: jobs.RunLifeCycleStateInternalError, ResultState: jobs.RunResultStateFailed}
	status = tracker.project(ctx, run)
	assert.Equal(t, "PREEMPTED", status.attemptOutcomes[0].resultState)
	req.reportRetry(ctx, &stdout, status, nil)
	run.Tasks = append(run.Tasks, jobs.RunTask{RunId: 11, TaskKey: "train", AttemptNumber: 1, State: &jobs.RunState{LifeCycleState: jobs.RunLifeCycleStateRunning}})
	status = tracker.project(ctx, run)
	req.reportRetry(ctx, &stdout, status, nil)
	assert.Contains(t, stderr.String(), "Attempt 0 was preempted and requeued as attempt 1")
	assert.NotContains(t, stderr.String(), "Retrying")
	assert.Equal(t, int32(2), hits.Load())
}

func TestLogPreemptionTerminalDuringTransition(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == jobsRunsGetPath {
			hits.Add(1)
			_, _ = w.Write([]byte(`{"tasks":[{"run_id":11,"status":` + preemptedStatus + `}]}`))
			return
		}
		_, _ = w.Write([]byte(`{}`))
	}))
	t.Cleanup(srv.Close)
	req := logRequest{attempt: -1, retryTracker: newRetryTracker(logRunStatus{})}
	tracker := newLogPreemptionTracker(newTestWorkspaceClient(t, srv.URL))
	run := &jobs.Run{
		RunId: 1,
		State: &jobs.RunState{LifeCycleState: jobs.RunLifeCycleStateInternalError, ResultState: jobs.RunResultStateFailed},
		Tasks: []jobs.RunTask{
			{RunId: 10, TaskKey: "train", State: &jobs.RunState{LifeCycleState: jobs.RunLifeCycleStateTerminated, ResultState: jobs.RunResultStateFailed}},
			{RunId: 11, TaskKey: "train", AttemptNumber: 1, State: &jobs.RunState{LifeCycleState: jobs.RunLifeCycleStateInternalError, ResultState: jobs.RunResultStateFailed}, Status: &jobs.RunStatus{TerminationDetails: &jobs.TerminationDetails{Code: jobs.TerminationCodeCodeInternalError}}},
		},
	}
	status := tracker.project(t.Context(), run)
	assert.Equal(t, "PREEMPTED", status.displayState())
	assert.Equal(t, int32(1), hits.Load())
	var stdout, stderr bytes.Buffer
	ctx := cmdio.InContext(t.Context(), cmdio.NewTestIOWith(nil, &stdout, &stderr, cmdio.TestOptions{}))
	req.reportRetry(ctx, &stdout, status, nil)
	assert.Contains(t, stderr.String(), "Retrying (1)")
}

func TestReportPreemptedTransition(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == jobsRunsGetPath {
			hits.Add(1)
			_, _ = w.Write([]byte(`{"tasks":[{"run_id":10,"status":` + preemptedStatus + `}]}`))
			return
		}
		_, _ = w.Write([]byte(`{}`))
	}))
	t.Cleanup(srv.Close)
	var stdout, stderr bytes.Buffer
	ctx := cmdio.InContext(t.Context(), cmdio.NewTestIOWith(nil, &stdout, &stderr, cmdio.TestOptions{}))
	maxRetries := 3
	req := logRequest{attempt: -1, retryTracker: newRetryTracker(logRunStatus{}), maxRetries: &maxRetries}
	req.preemptionTracker = newLogPreemptionTracker(newTestWorkspaceClient(t, srv.URL))
	preempted := jobs.RunTask{
		RunId:   10,
		TaskKey: "train",
		State:   &jobs.RunState{LifeCycleState: jobs.RunLifeCycleStateWaitingForRetry},
		Status:  &jobs.RunStatus{TerminationDetails: &jobs.TerminationDetails{Code: jobs.TerminationCodeCodeInternalError}},
	}
	run := &jobs.Run{RunId: 1, State: &jobs.RunState{LifeCycleState: jobs.RunLifeCycleStateRunning}, Tasks: []jobs.RunTask{preempted}}
	status := req.preemptionTracker.project(ctx, run)
	req.reportRetry(ctx, &stdout, status, nil)
	assert.Contains(t, stderr.String(), "Attempt 0 was preempted and requeued as attempt 1.")
	assert.NotContains(t, stderr.String(), "Retrying")

	run.Tasks[0].State = &jobs.RunState{LifeCycleState: jobs.RunLifeCycleStateInternalError, ResultState: jobs.RunResultStateFailed}
	run.Tasks = append(run.Tasks, jobs.RunTask{RunId: 11, TaskKey: "train", AttemptNumber: 1, State: &jobs.RunState{LifeCycleState: jobs.RunLifeCycleStateRunning}})
	status = req.preemptionTracker.project(ctx, run)
	req.reportRetry(ctx, &stdout, status, nil)
	assert.Equal(t, 1, strings.Count(stderr.String(), "preempted"))

	run.Tasks[1].State = &jobs.RunState{LifeCycleState: jobs.RunLifeCycleStateTerminated, ResultState: jobs.RunResultStateFailed}
	run.Tasks[1].Status = &jobs.RunStatus{TerminationDetails: &jobs.TerminationDetails{Code: jobs.TerminationCodeCodeClusterError}}
	run.Tasks = append(run.Tasks, jobs.RunTask{RunId: 12, TaskKey: "train", AttemptNumber: 2, State: &jobs.RunState{LifeCycleState: jobs.RunLifeCycleStateRunning}})
	status = req.preemptionTracker.project(ctx, run)
	req.reportRetry(ctx, &stdout, status, nil)
	assert.Contains(t, stderr.String(), fmt.Sprintf("Retrying (%d of %d)", 1, maxRetries))
	assert.Equal(t, int32(1), hits.Load())
	require.Empty(t, stdout.String())

	jsonReq := logRequest{jsonOutput: true, retryTracker: newRetryTracker(logRunStatus{}), maxRetries: &maxRetries}
	jsonStatus := logRunStatus{latestAttempt: 1, attemptOutcomes: map[int]attemptOutcome{0: {resultState: "PREEMPTED"}}}
	jsonReq.reportRetry(ctx, &stdout, jsonStatus, nil)
	assert.Contains(t, stdout.String(), `"type":"PREEMPTED"`)
	assert.Contains(t, stdout.String(), "Attempt 0 was preempted and requeued as attempt 1.")
	assert.NotContains(t, stdout.String(), `"type":"RETRY"`)
}
