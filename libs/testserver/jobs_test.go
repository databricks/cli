package testserver

import (
	"encoding/json"
	"errors"
	"net/url"
	"os/exec"
	"strconv"
	"strings"
	"testing"

	"github.com/databricks/databricks-sdk-go/service/compute"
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

func dependsOn(task jobs.RunTask, upstream ...string) jobs.RunTask {
	for _, key := range upstream {
		task.DependsOn = append(task.DependsOn, jobs.TaskDependency{TaskKey: key})
	}
	return task
}

func TestTerminateRun_SucceededLeafAfterAFailedTaskIsSuccessWithFailures(t *testing.T) {
	run := jobs.Run{Tasks: []jobs.RunTask{
		terminatedTask("first", jobs.RunResultStateFailed),
		dependsOn(terminatedTask("leaf", jobs.RunResultStateSuccess), "first"),
	}}

	terminateRun(&run)

	assert.Equal(t, jobs.RunLifeCycleStateTerminated, run.State.LifeCycleState)
	assert.Equal(t, jobs.RunResultStateSuccessWithFailures, run.State.ResultState)
	assert.Equal(t, "The job run succeeded with 1 failed task", run.State.StateMessage)
}

// A task skipped because its upstream failed is a leaf that did not succeed, so the run fails.
func TestTerminateRun_SkippedLeafFailsTheRun(t *testing.T) {
	skipped := upstreamFailedState
	// The job lists the skipped task first; the run still names the task that failed.
	run := jobs.Run{Tasks: []jobs.RunTask{
		dependsOn(jobs.RunTask{TaskKey: "leaf", State: &skipped}, "first"),
		terminatedTask("first", jobs.RunResultStateFailed),
	}}

	terminateRun(&run)

	assert.Equal(t, jobs.RunResultStateFailed, run.State.ResultState)
	assert.Equal(t, "Task first failed with message: Workload failed, see run output for details.", run.State.StateMessage)
}

func TestTasksInRunOrder_PutsUpstreamTasksFirst(t *testing.T) {
	tasks := []jobs.Task{
		{TaskKey: "c", DependsOn: []jobs.TaskDependency{{TaskKey: "b"}}},
		{TaskKey: "a"},
		{TaskKey: "b", DependsOn: []jobs.TaskDependency{{TaskKey: "a"}}},
		{TaskKey: "d"},
	}

	var keys []string
	for _, task := range tasksInRunOrder(tasks) {
		keys = append(keys, task.TaskKey)
	}

	assert.Equal(t, []string{"a", "b", "d", "c"}, keys)
}

func TestTasksInRunOrder_KeepsACycleInJobOrder(t *testing.T) {
	tasks := []jobs.Task{
		{TaskKey: "a", DependsOn: []jobs.TaskDependency{{TaskKey: "b"}}},
		{TaskKey: "b", DependsOn: []jobs.TaskDependency{{TaskKey: "a"}}},
	}

	var keys []string
	for _, task := range tasksInRunOrder(tasks) {
		keys = append(keys, task.TaskKey)
	}

	assert.Equal(t, []string{"a", "b"}, keys)
}

func TestTasksInRunOrder_KeepsTasksWithADuplicateKey(t *testing.T) {
	tasks := []jobs.Task{
		{TaskKey: "a"},
		{TaskKey: "a"},
	}

	assert.Len(t, tasksInRunOrder(tasks), 2)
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

func TestJobsRunNow_ListsTasksInJobOrder(t *testing.T) {
	workspace := NewFakeWorkspace("http://test", "dbapi123")
	jobID := createJob(t, workspace,
		jobs.Task{TaskKey: "second", DependsOn: []jobs.TaskDependency{{TaskKey: "first"}}},
		jobs.Task{TaskKey: "first"},
	)

	runID := runNow(t, workspace, jobs.RunNow{JobId: jobID}).Body.(jobs.RunNowResponse).RunId

	run := getRun(t, workspace, runID)
	require.Len(t, run.Tasks, 2)
	assert.Equal(t, "second", run.Tasks[0].TaskKey)
	require.Len(t, run.Tasks[0].DependsOn, 1)
	assert.Equal(t, "first", run.Tasks[0].DependsOn[0].TaskKey)
	assert.Equal(t, "first", run.Tasks[1].TaskKey)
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

func TestUpdateJobSettings(t *testing.T) {
	current := jobs.JobSettings{
		Name:              "my-job",
		MaxConcurrentRuns: 2,
		Tags:              map[string]string{"team": "a", "env": "dev"},
		Tasks: []jobs.Task{
			{TaskKey: "a", NotebookTask: &jobs.NotebookTask{NotebookPath: "/a"}},
			{TaskKey: "b", NotebookTask: &jobs.NotebookTask{NotebookPath: "/b"}},
		},
		JobClusters: []jobs.JobCluster{
			{JobClusterKey: "c", NewCluster: &compute.ClusterSpec{SparkVersion: "15.4.x"}},
		},
	}
	currentTasks := `[{"task_key": "a", "notebook_task": {"notebook_path": "/a"}}, {"task_key": "b", "notebook_task": {"notebook_path": "/b"}}]`
	currentClusters := `[{"job_cluster_key": "c", "new_cluster": {"spark_version": "15.4.x"}}]`

	for _, tc := range []struct {
		name           string
		newSettings    string
		fieldsToRemove []string
		want           string
	}{
		{
			name:        "a top-level field replaces the job's whole, a zero value included",
			newSettings: `{"tags": {"team": "b"}, "max_concurrent_runs": 0}`,
			want:        `{"name": "my-job", "max_concurrent_runs": 0, "tags": {"team": "b"}, "tasks": ` + currentTasks + `, "job_clusters": ` + currentClusters + `}`,
		},
		{
			name:        "a task replaces the job's task of its key, and a task of a new key is added",
			newSettings: `{"tasks": [{"task_key": "b", "notebook_task": {"notebook_path": "/b2"}}, {"task_key": "d", "notebook_task": {"notebook_path": "/d"}}]}`,
			want:        `{"name": "my-job", "max_concurrent_runs": 2, "tags": {"team": "a", "env": "dev"}, "tasks": [{"task_key": "a", "notebook_task": {"notebook_path": "/a"}}, {"task_key": "b", "notebook_task": {"notebook_path": "/b2"}}, {"task_key": "d", "notebook_task": {"notebook_path": "/d"}}], "job_clusters": ` + currentClusters + `}`,
		},
		{
			name:        "a job cluster replaces the job's cluster of its key, and one of a new key is added",
			newSettings: `{"job_clusters": [{"job_cluster_key": "c", "new_cluster": {"spark_version": "16.4.x"}}, {"job_cluster_key": "e", "new_cluster": {"spark_version": "15.4.x"}}]}`,
			want:        `{"name": "my-job", "max_concurrent_runs": 2, "tags": {"team": "a", "env": "dev"}, "tasks": ` + currentTasks + `, "job_clusters": [{"job_cluster_key": "c", "new_cluster": {"spark_version": "16.4.x"}}, {"job_cluster_key": "e", "new_cluster": {"spark_version": "15.4.x"}}]}`,
		},
		{
			name:           "fields_to_remove drops top-level fields, tasks and job clusters by key",
			fieldsToRemove: []string{"tags", "tasks/a", "job_clusters/c"},
			want:           `{"name": "my-job", "max_concurrent_runs": 2, "tasks": [{"task_key": "b", "notebook_task": {"notebook_path": "/b"}}]}`,
		},
		{
			name:           "fields_to_remove applies after new_settings",
			newSettings:    `{"tags": {"team": "b"}, "tasks": [{"task_key": "d", "notebook_task": {"notebook_path": "/d"}}], "job_clusters": [{"job_cluster_key": "e", "new_cluster": {"spark_version": "15.4.x"}}]}`,
			fieldsToRemove: []string{"tags", "tasks/d", "job_clusters"},
			want:           `{"name": "my-job", "max_concurrent_runs": 2, "tasks": ` + currentTasks + `}`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var newSettings map[string]json.RawMessage
			if tc.newSettings != "" {
				require.NoError(t, json.Unmarshal([]byte(tc.newSettings), &newSettings))
			}

			settings, err := updateJobSettings(current, newSettings, tc.fieldsToRemove)
			require.NoError(t, err)
			got, err := json.Marshal(settings)
			require.NoError(t, err)
			assert.JSONEq(t, tc.want, string(got))
		})
	}
}

func updateJob(workspace *FakeWorkspace, body string) Response {
	return workspace.JobsUpdate(Request{Body: []byte(body)})
}

func TestJobsUpdate_RejectsRemovingANestedField(t *testing.T) {
	workspace := NewFakeWorkspace("http://test", "dbapi123")
	jobID := createJob(t, workspace, jobs.Task{TaskKey: "main"})

	for _, field := range []string{"email_notifications/on_failure", "tasks/main/notebook_task", "job_clusters/c/new_cluster"} {
		t.Run(field, func(t *testing.T) {
			response := updateJob(workspace, `{"job_id": `+strconv.FormatInt(jobID, 10)+`, "fields_to_remove": ["`+field+`"]}`)
			assert.Equal(t, 400, response.StatusCode)
			assert.Equal(t, "Removing nested field "+field+" is not supported.", response.Body.(map[string]string)["message"])
		})
	}
	assert.Len(t, workspace.Jobs[jobID].Settings.Tasks, 1)
}

func TestJobsUpdate_RejectsAGitSourceWithoutProvider(t *testing.T) {
	workspace := NewFakeWorkspace("http://test", "dbapi123")
	jobID := createJob(t, workspace, jobs.Task{TaskKey: "main"})

	response := updateJob(workspace, `{"job_id": `+strconv.FormatInt(jobID, 10)+`, "new_settings": {"git_source": {"git_url": "https://example.com/repo"}}}`)
	assert.Equal(t, 400, response.StatusCode)
	assert.Equal(t, missingJobGitProviderMessage, response.Body.(map[string]string)["message"])
	assert.Nil(t, workspace.Jobs[jobID].Settings.GitSource)
}

func TestJobsExportRun(t *testing.T) {
	workspace := NewFakeWorkspace("http://test", "dbapi123")
	workspace.JobRuns[10] = jobs.Run{RunId: 10, JobId: 1, Tasks: []jobs.RunTask{
		{RunId: 11, TaskKey: "notebook"},
		{RunId: 12, TaskKey: "python"},
	}}
	workspace.JobTaskRunNotebooks[11] = "/Workspace/Users/me/main"
	notebookView := []jobs.ViewItem{{Name: "main", Type: jobs.ViewTypeNotebook}}

	for _, tc := range []struct {
		name       string
		query      string
		wantStatus int
		wantViews  []jobs.ViewItem
	}{
		{
			name:      "CODE exports the code",
			query:     "run_id=11&views_to_export=CODE",
			wantViews: notebookView,
		},
		{
			name:       "the run of another kind of task can't be exported",
			query:      "run_id=12",
			wantStatus: 400,
		},
		{
			name:       "a multi-task job's run isn't a task run",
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

func exportRunViews(t *testing.T, workspace *FakeWorkspace, runID int64) []jobs.ViewItem {
	t.Helper()
	response := workspace.JobsExportRun(Request{URL: &url.URL{RawQuery: "run_id=" + strconv.FormatInt(runID, 10)}})
	require.Equal(t, 0, response.StatusCode)
	return response.Body.(jobs.ExportRunOutput).Views
}

// A run exports the notebook it ran, whatever its job holds by then.
func TestJobsExportRun_ExportsTheNotebookTheRunRan(t *testing.T) {
	workspace := NewFakeWorkspace("http://test", "dbapi123")
	jobID := createJob(t, workspace, jobs.Task{
		TaskKey:      "main",
		NotebookTask: &jobs.NotebookTask{NotebookPath: "/missing/first"},
	})
	runID := runNow(t, workspace, jobs.RunNow{JobId: jobID}).Body.(jobs.RunNowResponse).RunId
	taskRunID := getRun(t, workspace, runID).Tasks[0].RunId

	response := updateJob(workspace, `{"job_id": `+strconv.FormatInt(jobID, 10)+`, "new_settings": {"tasks": [{"task_key": "main", "notebook_task": {"notebook_path": "/missing/second"}}]}}`)
	require.Equal(t, 0, response.StatusCode)

	assert.Equal(t, []jobs.ViewItem{{Name: "first", Type: jobs.ViewTypeNotebook}}, exportRunViews(t, workspace, taskRunID))
}

func TestJobsExportRun_ExportsASubmittedNotebookRun(t *testing.T) {
	workspace := NewFakeWorkspace("http://test", "dbapi123")
	submitResponse := submitRun(t, workspace, jobs.SubmitRun{
		Tasks: []jobs.SubmitTask{{TaskKey: "main", NotebookTask: &jobs.NotebookTask{NotebookPath: "/Workspace/nb"}}},
	})
	taskRunID := getRun(t, workspace, submitResponse.RunId).Tasks[0].RunId

	assert.Equal(t, []jobs.ViewItem{{Name: "nb", Type: jobs.ViewTypeNotebook}}, exportRunViews(t, workspace, taskRunID))
}

func TestJobsListRuns_FiltersByJobAndActive(t *testing.T) {
	workspace := NewFakeWorkspace("http://test", "dbapi123")
	running := createJob(t, workspace)
	other := createJob(t, workspace)
	runID := runNow(t, workspace, jobs.RunNow{JobId: running}).Body.(jobs.RunNowResponse).RunId

	listRuns := func(query string) []jobs.Run {
		t.Helper()
		request := Request{URL: &url.URL{RawQuery: query}}
		return workspace.JobsListRuns(request).Body.(map[string]any)["runs"].([]jobs.Run)
	}

	assert.Len(t, listRuns("job_id="+strconv.FormatInt(running, 10)+"&active_only=true"), 1)
	assert.Empty(t, listRuns("job_id="+strconv.FormatInt(other, 10)+"&active_only=true"))

	// The first poll reports RUNNING and completes the run.
	getRun(t, workspace, runID)
	assert.Empty(t, listRuns("job_id="+strconv.FormatInt(running, 10)+"&active_only=true"))
	assert.Len(t, listRuns("job_id="+strconv.FormatInt(running, 10)), 1)
}
