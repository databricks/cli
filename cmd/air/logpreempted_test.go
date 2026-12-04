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
			name:    "current running attempt",
			code:    jobs.TerminationCodeCodeInternalError,
			attempt: -1,
			want:    "No logs available yet for run 1, which is still in state RUNNING\n",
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
				status := tracker.project(t.Context(), run, request)
				var out bytes.Buffer
				emitNoLogs(&out, request, status)
				assert.Equal(t, tc.want, out.String())
			}
			assert.Equal(t, tc.wantCalls, hits.Load())
		})
	}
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
	status := tracker.project(t.Context(), run, req)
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
	status := req.preemptionTracker.project(ctx, run, req)
	req.reportRetry(ctx, &stdout, status, nil)
	assert.Contains(t, stderr.String(), "Attempt 0 was preempted and requeued as attempt 1.")
	assert.NotContains(t, stderr.String(), "Retrying")

	run.Tasks[0].State = &jobs.RunState{LifeCycleState: jobs.RunLifeCycleStateInternalError, ResultState: jobs.RunResultStateFailed}
	run.Tasks = append(run.Tasks, jobs.RunTask{RunId: 11, TaskKey: "train", AttemptNumber: 1, State: &jobs.RunState{LifeCycleState: jobs.RunLifeCycleStateRunning}})
	status = req.preemptionTracker.project(ctx, run, req)
	req.reportRetry(ctx, &stdout, status, nil)
	assert.Equal(t, 1, strings.Count(stderr.String(), "preempted"))

	run.Tasks[1].State = &jobs.RunState{LifeCycleState: jobs.RunLifeCycleStateTerminated, ResultState: jobs.RunResultStateFailed}
	run.Tasks[1].Status = &jobs.RunStatus{TerminationDetails: &jobs.TerminationDetails{Code: jobs.TerminationCodeCodeClusterError}}
	run.Tasks = append(run.Tasks, jobs.RunTask{RunId: 12, TaskKey: "train", AttemptNumber: 2, State: &jobs.RunState{LifeCycleState: jobs.RunLifeCycleStateRunning}})
	status = req.preemptionTracker.project(ctx, run, req)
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
