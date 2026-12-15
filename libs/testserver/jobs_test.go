package testserver

import (
	"encoding/json"
	"errors"
	"net/url"
	"os/exec"
	"strconv"
	"strings"
	"testing"

	"github.com/databricks/databricks-sdk-go/service/jobs"
	"github.com/databricks/databricks-sdk-go/service/workspace"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func submitRun(t *testing.T, workspace *FakeWorkspace, request jobs.SubmitRun) jobs.SubmitRunResponse {
	t.Helper()
	body, err := json.Marshal(request)
	require.NoError(t, err)

	response := workspace.JobsSubmit(Request{Body: body})
	require.Equal(t, 0, response.StatusCode)

	submitResponse, ok := response.Body.(jobs.SubmitRunResponse)
	require.True(t, ok)
	return submitResponse
}

func getRun(t *testing.T, workspace *FakeWorkspace, runID int64) jobs.Run {
	t.Helper()
	response := workspace.JobsGetRun(Request{
		URL: &url.URL{RawQuery: "run_id=" + strconv.FormatInt(runID, 10)},
	})
	require.Equal(t, 0, response.StatusCode)

	run, ok := response.Body.(jobs.Run)
	require.True(t, ok)
	return run
}

func TestJobsSubmit_RecordsRunAndReportsRunningTasks(t *testing.T) {
	workspace := NewFakeWorkspace("http://test", "dbapi123")

	submitResponse := submitRun(t, workspace, jobs.SubmitRun{
		RunName: "ssh-tunnel",
		Tasks: []jobs.SubmitTask{
			{TaskKey: "main", EnvironmentKey: "default"},
		},
	})
	require.NotZero(t, submitResponse.RunId)

	run := getRun(t, workspace, submitResponse.RunId)
	assert.Equal(t, "ssh-tunnel", run.RunName)
	assert.Equal(t, jobs.RunTypeSubmitRun, run.RunType)

	require.Len(t, run.Tasks, 1)
	task := run.Tasks[0]
	assert.Equal(t, "main", task.TaskKey)
	// ssh connect's waitForJobToStart polls the V2 per-task status.
	require.NotNil(t, task.Status)
	assert.Equal(t, jobs.RunLifecycleStateV2StateRunning, task.Status.State)
}

func TestJobsSubmit_DefaultsRunNameToUntitled(t *testing.T) {
	workspace := NewFakeWorkspace("http://test", "dbapi123")

	submitResponse := submitRun(t, workspace, jobs.SubmitRun{
		Tasks: []jobs.SubmitTask{{TaskKey: "main"}},
	})

	run := getRun(t, workspace, submitResponse.RunId)
	assert.Equal(t, "Untitled", run.RunName)
}

func TestJobsSubmit_RunReachesTerminalStateOnPoll(t *testing.T) {
	workspace := NewFakeWorkspace("http://test", "dbapi123")

	submitResponse := submitRun(t, workspace, jobs.SubmitRun{
		Tasks: []jobs.SubmitTask{{TaskKey: "main"}},
	})

	// The generic `jobs submit` waiter polls the V1 run-level state: RUNNING first,
	// then TERMINATED/SUCCESS.
	first := getRun(t, workspace, submitResponse.RunId)
	assert.Equal(t, jobs.RunLifeCycleStateRunning, first.State.LifeCycleState)

	second := getRun(t, workspace, submitResponse.RunId)
	assert.Equal(t, jobs.RunLifeCycleStateTerminated, second.State.LifeCycleState)
	assert.Equal(t, jobs.RunResultStateSuccess, second.State.ResultState)
}

func createJob(t *testing.T, workspace *FakeWorkspace, tasks ...jobs.Task) int64 {
	t.Helper()
	body, err := json.Marshal(jobs.CreateJob{Name: "my-job", Tasks: tasks})
	require.NoError(t, err)

	response := workspace.JobsCreate(Request{Body: body})
	require.Equal(t, 0, response.StatusCode)
	return response.Body.(jobs.CreateResponse).JobId
}

func runNow(t *testing.T, workspace *FakeWorkspace, request jobs.RunNow) Response {
	t.Helper()
	body, err := json.Marshal(request)
	require.NoError(t, err)
	return workspace.JobsRunNow(Request{Body: body})
}

func terminatedTask(taskKey string, result jobs.RunResultState) jobs.RunTask {
	return jobs.RunTask{
		TaskKey: taskKey,
		State: &jobs.RunState{
			LifeCycleState: jobs.RunLifeCycleStateTerminated,
			ResultState:    result,
		},
	}
}

func TestTerminateRun_FailedTaskFailsTheRun(t *testing.T) {
	run := jobs.Run{Tasks: []jobs.RunTask{
		terminatedTask("first", jobs.RunResultStateSuccess),
		terminatedTask("second", jobs.RunResultStateFailed),
	}}

	terminateRun(&run)

	// A failed run reports INTERNAL_ERROR, not TERMINATED, in life_cycle_state.
	assert.Equal(t, jobs.RunLifeCycleStateInternalError, run.State.LifeCycleState)
	assert.Equal(t, jobs.RunResultStateFailed, run.State.ResultState)
	assert.Equal(t, "Task second failed with message: Workload failed, see run output for details.", run.State.StateMessage)
}

func TestNewTaskFailure_ReportsTheExceptionAndTheTraceback(t *testing.T) {
	output := "Traceback (most recent call last):\n  File \"fail.py\", line 1\nRuntimeError: intentional failure\n"

	failure := newTaskFailure(errors.New("exit status 1"), output)

	assert.Equal(t, "RuntimeError: intentional failure", failure.Error())
	assert.Equal(t, strings.TrimRight(output, "\n"), failure.trace)
}

func TestNewTaskFailure_SingleLineOutputIsTheException(t *testing.T) {
	failure := newTaskFailure(errors.New("exit status 1"), "RuntimeError: intentional failure\n")

	assert.Equal(t, "RuntimeError: intentional failure", failure.Error())
}

// A task can exit non-zero without writing anything, e.g. sys.exit(1).
func TestNewTaskFailure_SilentFailureIsReportedAsTheExitError(t *testing.T) {
	failure := newTaskFailure(errors.New("exit status 1"), "")

	assert.Equal(t, "exit status 1", failure.Error())
}

func TestTerminateRun_CompletesTasksThatAreStillRunning(t *testing.T) {
	// jobs/runs/submit records its tasks as running: they are never executed.
	run := jobs.Run{Tasks: []jobs.RunTask{
		{TaskKey: "main", State: &jobs.RunState{LifeCycleState: jobs.RunLifeCycleStateRunning}},
	}}

	terminateRun(&run)

	assert.Equal(t, jobs.RunResultStateSuccess, run.State.ResultState)
	assert.Empty(t, run.State.StateMessage)
	assert.Equal(t, jobs.RunResultStateSuccess, run.Tasks[0].State.ResultState)
}

// See errNoCodeInWorkspace: a missing notebook is this server's gap, not a
// failure of the job.
func TestJobsGetRun_TaskWithoutCodeDoesNotFailTheRun(t *testing.T) {
	workspace := NewFakeWorkspace("http://test", "dbapi123")
	jobID := createJob(t, workspace, jobs.Task{
		TaskKey:      "main",
		NotebookTask: &jobs.NotebookTask{NotebookPath: "/missing-notebook"},
	})

	response := runNow(t, workspace, jobs.RunNow{JobId: jobID})
	require.Equal(t, 0, response.StatusCode)
	runID := response.Body.(jobs.RunNowResponse).RunId

	// The first poll reports RUNNING, the second the terminal state.
	require.Equal(t, jobs.RunLifeCycleStateRunning, getRun(t, workspace, runID).State.LifeCycleState)
	assert.Equal(t, jobs.RunResultStateSuccess, getRun(t, workspace, runID).State.ResultState)
}

func TestJobsRunNow_RepeatedTokenReturnsTheSameRun(t *testing.T) {
	workspace := NewFakeWorkspace("http://test", "dbapi123")
	jobID := createJob(t, workspace, jobs.Task{TaskKey: "main"})
	request := jobs.RunNow{JobId: jobID, IdempotencyToken: "token"}

	first := runNow(t, workspace, request).Body.(jobs.RunNowResponse).RunId
	second := runNow(t, workspace, request).Body.(jobs.RunNowResponse).RunId

	assert.Equal(t, first, second)
	assert.Len(t, workspace.JobRuns, 1)
}

// Requests without a token are never deduped (`bundle run`, `jobs run-now`).
func TestJobsRunNow_WithoutATokenIsNeverDeduped(t *testing.T) {
	workspace := NewFakeWorkspace("http://test", "dbapi123")
	jobID := createJob(t, workspace, jobs.Task{TaskKey: "main"})

	first := runNow(t, workspace, jobs.RunNow{JobId: jobID}).Body.(jobs.RunNowResponse).RunId
	second := runNow(t, workspace, jobs.RunNow{JobId: jobID}).Body.(jobs.RunNowResponse).RunId

	assert.NotEqual(t, first, second)
	assert.Len(t, workspace.JobRuns, 2)
}

// An interrupted deploy leaves the run going, and the CLI cancels it before
// deleting it, since jobs/runs/delete rejects an active run.
func TestJobsCancelRun_SettlesAnActiveRun(t *testing.T) {
	workspace := NewFakeWorkspace("http://test", "dbapi123")
	jobID := createJob(t, workspace, jobs.Task{
		TaskKey:      "main",
		NotebookTask: &jobs.NotebookTask{NotebookPath: "/missing-notebook"},
	})
	runID := runNow(t, workspace, jobs.RunNow{JobId: jobID}).Body.(jobs.RunNowResponse).RunId

	body, err := json.Marshal(jobs.CancelRun{RunId: runID})
	require.NoError(t, err)
	require.Equal(t, 0, workspace.JobsCancelRun(Request{Body: body}).StatusCode)

	run := getRun(t, workspace, runID)
	assert.Equal(t, jobs.RunLifeCycleStateTerminated, run.State.LifeCycleState)
	assert.Equal(t, jobs.RunResultStateCanceled, run.State.ResultState)
}

func TestJobsCancelRun_LeavesAFinishedRunAlone(t *testing.T) {
	workspace := NewFakeWorkspace("http://test", "dbapi123")
	jobID := createJob(t, workspace, jobs.Task{
		TaskKey:      "main",
		NotebookTask: &jobs.NotebookTask{NotebookPath: "/missing-notebook"},
	})
	runID := runNow(t, workspace, jobs.RunNow{JobId: jobID}).Body.(jobs.RunNowResponse).RunId

	// The first poll settles the run, the way a completed deploy leaves it.
	getRun(t, workspace, runID)
	require.Equal(t, jobs.RunResultStateSuccess, getRun(t, workspace, runID).State.ResultState)

	body, err := json.Marshal(jobs.CancelRun{RunId: runID})
	require.NoError(t, err)
	require.Equal(t, 0, workspace.JobsCancelRun(Request{Body: body}).StatusCode)

	assert.Equal(t, jobs.RunResultStateSuccess, getRun(t, workspace, runID).State.ResultState)
}

func TestJobsSubmit_RejectsInvalidGitProvider(t *testing.T) {
	workspace := NewFakeWorkspace("http://test", "dbapi123")

	body, err := json.Marshal(jobs.SubmitRun{
		GitSource: &jobs.GitSource{GitUrl: "https://example.com/repo"},
		Tasks:     []jobs.SubmitTask{{TaskKey: "main"}},
	})
	require.NoError(t, err)

	response := workspace.JobsSubmit(Request{Body: body})
	assert.Equal(t, 400, response.StatusCode)
	assert.Equal(t, missingJobGitProviderMessage, response.Body.(map[string]string)["message"])
}

// The Jobs API has no logs for a notebook task (see RunOutput.logs in .codegen/cli.json): a
// notebook that ends without dbutils.notebook.exit, successfully or not, has an empty
// notebook_output, not its prints; an exit with "" sends an empty result.
func TestJobsRunNow_NotebookOutputWithoutLogs(t *testing.T) {
	if _, err := exec.LookPath("uv"); err != nil {
		t.Skip("running a notebook task needs uv")
	}
	for _, tc := range []struct {
		name   string
		source string
		want   string
	}{
		{
			name:   "no exit",
			source: "print('printed without exit')",
			want:   `{"notebook_output":{}}`,
		},
		{
			name:   "empty exit",
			source: "print('printed')\ndbutils.notebook.exit('')",
			want:   `{"notebook_output":{"result":""}}`,
		},
		{
			name:   "failure",
			source: "print('printed')\nraise ValueError('boom')",
			want:   `{"notebook_output":{}}`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := NewFakeWorkspace("http://test", "dbapi123")
			w.files["/nb"] = FileEntry{
				Info: workspace.ObjectInfo{ObjectType: workspace.ObjectTypeNotebook, Path: "/nb", Language: workspace.LanguagePython},
				Data: []byte("# Databricks notebook source\n" + tc.source + "\n"),
			}
			jobID := createJob(t, w, jobs.Task{
				TaskKey:      "main",
				NotebookTask: &jobs.NotebookTask{NotebookPath: "/nb"},
			})
			runID := runNow(t, w, jobs.RunNow{JobId: jobID}).Body.(jobs.RunNowResponse).RunId

			run := getRun(t, w, runID)
			require.Len(t, run.Tasks, 1)
			output, ok := w.JobRunOutputs[run.Tasks[0].RunId]
			require.True(t, ok)
			assert.Empty(t, output.Logs)
			body, err := json.Marshal(jobs.RunOutput{NotebookOutput: output.NotebookOutput})
			require.NoError(t, err)
			assert.JSONEq(t, tc.want, string(body))
		})
	}
}

func TestJobsExportRun(t *testing.T) {
	workspace := NewFakeWorkspace("http://test", "dbapi123")
	workspace.Jobs[1] = jobs.Job{JobId: 1, Settings: &jobs.JobSettings{Tasks: []jobs.Task{
		{TaskKey: "notebook", NotebookTask: &jobs.NotebookTask{NotebookPath: "/Workspace/Users/me/main"}},
		{TaskKey: "python", SparkPythonTask: &jobs.SparkPythonTask{PythonFile: "/Workspace/main.py"}},
	}}}
	workspace.JobRuns[10] = jobs.Run{RunId: 10, JobId: 1, Tasks: []jobs.RunTask{
		{RunId: 11, TaskKey: "notebook"},
		{RunId: 12, TaskKey: "python"},
	}}
	notebookView := []jobs.ViewItem{{Name: "main", Type: jobs.ViewTypeNotebook}}

	for _, tc := range []struct {
		name       string
		query      string
		wantStatus int
		wantViews  []jobs.ViewItem
	}{
		{
			name:      "a notebook task's run exports its code by default",
			query:     "run_id=11",
			wantViews: notebookView,
		},
		{
			name:      "ALL exports the code too",
			query:     "run_id=11&views_to_export=ALL",
			wantViews: notebookView,
		},
		{
			name:  "DASHBOARDS exports no dashboard",
			query: "run_id=11&views_to_export=DASHBOARDS",
		},
		{
			name:  "a task run of another kind of task has no view",
			query: "run_id=12",
		},
		{
			name:       "a job's run isn't a task run",
			query:      "run_id=10",
			wantStatus: 404,
		},
		{
			name:       "a run that doesn't exist",
			query:      "run_id=1",
			wantStatus: 404,
		},
		{
			name:       "a run ID that isn't an integer",
			query:      "run_id=abc",
			wantStatus: 400,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			response := workspace.JobsExportRun(Request{URL: &url.URL{RawQuery: tc.query}})
			require.Equal(t, tc.wantStatus, response.StatusCode)
			if tc.wantStatus != 0 {
				return
			}
			output, ok := response.Body.(jobs.ExportRunOutput)
			require.True(t, ok)
			assert.Equal(t, tc.wantViews, output.Views)
		})
	}
}
