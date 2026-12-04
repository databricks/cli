package aircmd

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/databricks/databricks-sdk-go/service/jobs"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	preemptedMessage = "Task AI Runtime Task was preempted: Capacity was reclaimed for a higher-priority workload"
	preemptedStatus  = `{"state":"TERMINATED","termination_details":{"code":"INTERNAL_ERROR","type":"INTERNAL_ERROR",` +
		`"message":"` + preemptedMessage + `","error_details":{"error_info":{"reason":"TASK_PREEMPTED","domain":"jobs.databricks.com"}}}}`
	preemptedState  = `{"life_cycle_state":"INTERNAL_ERROR","result_state":"FAILED","state_message":"` + preemptedMessage + `"}`
	systemErrStatus = `{"state":"TERMINATED","termination_details":{"code":"INTERNAL_ERROR","type":"INTERNAL_ERROR","message":"System error"}}`
	systemErrState  = `{"life_cycle_state":"INTERNAL_ERROR","result_state":"FAILED","state_message":"System error"}`
	successStatus   = `{"state":"TERMINATED","termination_details":{"code":"SUCCESS","type":"SUCCESS"}}`
	successState    = `{"life_cycle_state":"TERMINATED","result_state":"SUCCESS"}`
	failedRunStatus = `{"state":"TERMINATED","termination_details":{"code":"INTERNAL_ERROR","type":"INTERNAL_ERROR","message":"Task train failed"}}`
	failedRunState  = `{"life_cycle_state":"INTERNAL_ERROR","result_state":"FAILED"}`
)

func preemptTaskJSON(runID, key, state, status string) string {
	return `{"run_id":` + runID + `,"task_key":"` + key + `","state":` + state + `,"status":` + status + `}`
}

// runsGetServer serves body for every runs/get request and counts them.
func runsGetServer(t *testing.T, body string, failRaw bool) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != jobsRunsGetPath {
			_, _ = w.Write([]byte(`{}`))
			return
		}
		// The first request is the typed GetRun; later ones are markPreempted's.
		if hits.Add(1) > 1 && failRaw {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv, &hits
}

func TestMarkPreempted(t *testing.T) {
	tests := []struct {
		name    string
		body    string
		failRaw bool
		// want* are the status words after marking.
		wantRun   string
		wantTasks []string
		wantCalls int32
	}{
		{
			name: "preempted and requeued attempts then success",
			body: `{"run_id":1,"state":` + successState + `,"status":` + successStatus + `,"tasks":[` +
				preemptTaskJSON("10", "train", preemptedState, preemptedStatus) + `,` +
				preemptTaskJSON("11", "train", preemptedState, preemptedStatus) + `,` +
				preemptTaskJSON("12", "train", successState, successStatus) + `]}`,
			wantRun:   "SUCCESS",
			wantTasks: []string{"FAILED", "FAILED", "SUCCESS"},
			wantCalls: 1,
		},
		{
			name: "active run with an earlier preempted attempt",
			body: `{"run_id":1,"state":{"life_cycle_state":"RUNNING"},"status":` + preemptedStatus + `,"tasks":[` +
				preemptTaskJSON("10", "train", preemptedState, preemptedStatus) + `,` +
				preemptTaskJSON("11", "train", `{"life_cycle_state":"RUNNING"}`, `{"state":"RUNNING"}`) + `]}`,
			wantRun:   "RUNNING",
			wantTasks: []string{"FAILED", "RUNNING"},
			wantCalls: 1,
		},
		{
			name: "run ended on a preempted attempt",
			body: `{"run_id":1,"state":` + failedRunState + `,"status":` + failedRunStatus + `,"tasks":[` +
				preemptTaskJSON("10", "train", preemptedState, preemptedStatus) + `]}`,
			wantRun:   "PREEMPTED",
			wantTasks: []string{"PREEMPTED"},
			wantCalls: 2,
		},
		{
			name:      "attempt fetched by its own run id",
			body:      `{"run_id":10,"state":` + preemptedState + `,"status":` + preemptedStatus + `}`,
			wantRun:   "PREEMPTED",
			wantCalls: 2,
		},
		{
			name: "another task failed for another reason",
			body: `{"run_id":1,"state":` + failedRunState + `,"status":` + failedRunStatus + `,"tasks":[` +
				preemptTaskJSON("10", "train", preemptedState, preemptedStatus) + `,` +
				preemptTaskJSON("20", "eval", systemErrState, systemErrStatus) + `]}`,
			wantRun:   "FAILED",
			wantTasks: []string{"PREEMPTED", "FAILED"},
			wantCalls: 2,
		},
		{
			name: "top-level preemption followed by a real failure",
			body: `{"run_id":1,"state":` + failedRunState + `,"status":` + preemptedStatus + `,"tasks":[` +
				preemptTaskJSON("10", "train", preemptedState, preemptedStatus) + `,` +
				preemptTaskJSON("11", "train", systemErrState, systemErrStatus) + `]}`,
			wantRun:   "FAILED",
			wantTasks: []string{"PREEMPTED", "FAILED"},
			wantCalls: 2,
		},
		{
			name: "preempted then canceled",
			body: `{"run_id":1,"state":{"life_cycle_state":"TERMINATED","result_state":"CANCELED"},"status":` + preemptedStatus + `,"tasks":[` +
				preemptTaskJSON("10", "train", preemptedState, preemptedStatus) + `,` +
				preemptTaskJSON("11", "train", `{"life_cycle_state":"TERMINATED","result_state":"CANCELED"}`, `{"state":"TERMINATED"}`) + `]}`,
			wantRun:   "CANCELED",
			wantTasks: []string{"FAILED", "CANCELED"},
			wantCalls: 1,
		},
		{
			name: "internal error without the preempted reason",
			body: `{"run_id":1,"state":` + failedRunState + `,"status":` + failedRunStatus + `,"tasks":[` +
				preemptTaskJSON("10", "train", systemErrState, systemErrStatus) + `]}`,
			wantRun:   "FAILED",
			wantTasks: []string{"FAILED"},
			wantCalls: 2,
		},
		{
			name: "no internal error skips the extra request",
			body: `{"run_id":1,"state":` + successState + `,"status":` + successStatus + `,"tasks":[` +
				preemptTaskJSON("10", "train", successState, successStatus) + `]}`,
			wantRun:   "SUCCESS",
			wantTasks: []string{"SUCCESS"},
			wantCalls: 1,
		},
		{
			name: "failed check keeps FAILED",
			body: `{"run_id":1,"state":` + failedRunState + `,"status":` + failedRunStatus + `,"tasks":[` +
				preemptTaskJSON("10", "train", preemptedState, preemptedStatus) + `]}`,
			failRaw:   true,
			wantRun:   "FAILED",
			wantTasks: []string{"FAILED"},
			wantCalls: 2,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv, hits := runsGetServer(t, tt.body, tt.failRaw)
			w := newTestWorkspaceClient(t, srv.URL)
			run, err := w.Jobs.GetRun(t.Context(), jobs.GetRunRequest{RunId: 1})
			require.NoError(t, err)

			checked, _ := newPreemptionChecker(w).markPreempted(t.Context(), run, false)
			assert.Equal(t, !tt.failRaw, checked)

			assert.Equal(t, tt.wantRun, runStatus(run.State))
			var tasks []string
			for _, task := range run.Tasks {
				tasks = append(tasks, runStatus(task.State))
			}
			assert.Equal(t, tt.wantTasks, tasks)
			assert.Equal(t, tt.wantCalls, hits.Load())
		})
	}
}

func TestFetchPreemptedPages(t *testing.T) {
	for _, tc := range []struct {
		name       string
		secondPage string
		wantErr    bool
	}{
		{
			name:       "preemption on second page",
			secondPage: `{"tasks":[{"run_id":11,"status":` + preemptedStatus + `}]}`,
		},
		{
			name:       "repeated token is incomplete",
			secondPage: `{"next_page_token":"next"}`,
			wantErr:    true,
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
				if r.URL.Query().Get("page_token") == "" {
					_, _ = w.Write([]byte(`{"next_page_token":"next"}`))
					return
				}
				assert.Equal(t, "next", r.URL.Query().Get("page_token"))
				_, _ = w.Write([]byte(tc.secondPage))
			}))
			t.Cleanup(srv.Close)
			w := newTestWorkspaceClient(t, srv.URL)
			apiClient, err := newBoundedAirClient(w)
			require.NoError(t, err)
			_, tasks, _, err := fetchPreempted(t.Context(), apiClient, w, 1)
			if tc.wantErr {
				require.ErrorContains(t, err, "repeated page token")
			} else {
				require.NoError(t, err)
				assert.True(t, tasks[11])
			}
			assert.Equal(t, int32(2), hits.Load())
		})
	}
}

func TestTerminationReasonForPreemptedRun(t *testing.T) {
	run := &jobs.Run{
		State: &jobs.RunState{LifeCycleState: jobs.RunLifeCycleStateInternalError, ResultState: resultStatePreempted},
		Status: &jobs.RunStatus{TerminationDetails: &jobs.TerminationDetails{
			Code:    jobs.TerminationCodeCodeInternalError,
			Message: preemptedMessage,
		}},
	}
	reason := terminationReason(run)
	require.NotNil(t, reason)
	assert.Equal(t, preemptedMessage, *reason)
	// A preempted attempt is still finished and retryable.
	assert.True(t, isTerminal(run))
	assert.True(t, mayRetry(run.State))
	assert.True(t, mayRetry(&jobs.RunState{LifeCycleState: jobs.RunLifeCycleStateTerminated, ResultState: resultStatePreempted}))
}

func TestPreemptionCandidateUsesLatestAttemptNumber(t *testing.T) {
	run := &jobs.Run{
		State: &jobs.RunState{LifeCycleState: jobs.RunLifeCycleStateTerminated},
		Tasks: []jobs.RunTask{
			{TaskKey: "train", AttemptNumber: 1},
			{TaskKey: "train", AttemptNumber: 0, Status: &jobs.RunStatus{TerminationDetails: &jobs.TerminationDetails{Code: jobs.TerminationCodeCodeInternalError}}},
		},
	}
	assert.False(t, hasPreemptionCandidate(run))
}
