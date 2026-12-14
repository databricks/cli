package aircmd

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/databricks/databricks-sdk-go"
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
	runningState    = `{"life_cycle_state":"RUNNING"}`
	canceledState   = `{"life_cycle_state":"TERMINATED","result_state":"CANCELED"}`
)

var otherDomainStatus = strings.Replace(preemptedStatus, "jobs.databricks.com", "other.test", 1)

// runsGetWorkspace returns a workspace client whose runs/get answers with
// respond, given the 1-based request count and the request. Other paths get {}.
func runsGetWorkspace(t *testing.T, respond func(n int32, r *http.Request) (int, string)) (*databricks.WorkspaceClient, *atomic.Int32) {
	t.Helper()
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != jobsRunsGetPath {
			_, _ = w.Write([]byte(`{}`))
			return
		}
		code, body := respond(hits.Add(1), r)
		w.WriteHeader(code)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return newTestWorkspaceClient(t, srv.URL), &hits
}

func always(body string) func(int32, *http.Request) (int, string) {
	return func(int32, *http.Request) (int, string) { return http.StatusOK, body }
}

// runBody is a runs/get response for run 1 whose tasks are the given task JSON objects.
func runBody(state, status string, tasks ...string) string {
	return `{"run_id":1,"state":` + state + `,"status":` + status + `,"tasks":[` + strings.Join(tasks, ",") + `]}`
}

func taskJSON(runID, key, state, status string) string {
	return `{"run_id":` + runID + `,"task_key":"` + key + `","state":` + state + `,"status":` + status + `}`
}

func TestMarkPreempted(t *testing.T) {
	preempted10 := taskJSON("10", "train", preemptedState, preemptedStatus)
	preempted11 := taskJSON("11", "train", preemptedState, preemptedStatus)
	success12 := taskJSON("12", "train", successState, successStatus)
	systemErr11 := taskJSON("11", "train", systemErrState, systemErrStatus)
	systemErr20 := taskJSON("20", "eval", systemErrState, systemErrStatus)
	running11 := taskJSON("11", "train", runningState, `{"state":"RUNNING"}`)
	canceled11 := taskJSON("11", "train", canceledState, `{"state":"TERMINATED"}`)
	otherDomain20 := taskJSON("20", "eval", preemptedState, otherDomainStatus)
	tests := []struct {
		name      string
		body      string
		failRaw   bool
		wantRun   string
		wantTasks []string
		wantCalls int32
	}{
		{
			name:      "run ended on a preempted attempt",
			body:      runBody(failedRunState, failedRunStatus, preempted10),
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
			name:      "preempted attempts then success needs no raw read",
			body:      runBody(successState, successStatus, preempted10, preempted11, success12),
			wantRun:   "SUCCESS",
			wantTasks: []string{"FAILED", "FAILED", "SUCCESS"},
			wantCalls: 1,
		},
		{
			name:      "active run with an earlier preempted attempt needs no raw read",
			body:      runBody(runningState, preemptedStatus, preempted10, running11),
			wantRun:   "RUNNING",
			wantTasks: []string{"FAILED", "RUNNING"},
			wantCalls: 1,
		},
		{
			name:      "top-level marker then a real failure",
			body:      runBody(failedRunState, preemptedStatus, preempted10, systemErr11),
			wantRun:   "FAILED",
			wantTasks: []string{"PREEMPTED", "FAILED"},
			wantCalls: 2,
		},
		{
			name:      "another task failed for another reason",
			body:      runBody(failedRunState, failedRunStatus, preempted10, systemErr20),
			wantRun:   "FAILED",
			wantTasks: []string{"PREEMPTED", "FAILED"},
			wantCalls: 2,
		},
		{
			name:      "preempted then canceled",
			body:      runBody(canceledState, preemptedStatus, preempted10, canceled11),
			wantRun:   "CANCELED",
			wantTasks: []string{"FAILED", "CANCELED"},
			wantCalls: 1,
		},
		{
			name:      "internal error without the marker, and a marker from another domain",
			body:      runBody(failedRunState, failedRunStatus, systemErr11, otherDomain20),
			wantRun:   "FAILED",
			wantTasks: []string{"FAILED", "FAILED"},
			wantCalls: 2,
		},
		{
			// The typed GetRun succeeds; the raw marker read fails.
			name:      "failed raw check keeps FAILED",
			body:      runBody(failedRunState, failedRunStatus, preempted10),
			failRaw:   true,
			wantRun:   "FAILED",
			wantTasks: []string{"FAILED"},
			wantCalls: 2,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			respond := always(tt.body)
			if tt.failRaw {
				respond = func(n int32, _ *http.Request) (int, string) {
					if n == 1 {
						return http.StatusOK, tt.body
					}
					return http.StatusBadRequest, `{"message":"unavailable"}`
				}
			}
			w, hits := runsGetWorkspace(t, respond)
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
			w, hits := runsGetWorkspace(t, func(_ int32, r *http.Request) (int, string) {
				if r.URL.Query().Get("page_token") == "" {
					return http.StatusOK, `{"next_page_token":"next"}`
				}
				assert.Equal(t, "next", r.URL.Query().Get("page_token"))
				return http.StatusOK, tc.secondPage
			})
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
