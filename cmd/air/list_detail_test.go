package aircmd

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"charm.land/lipgloss/v2"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/databricks-sdk-go/service/jobs"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRunLogsSnapshotFailedRetryWithoutLogs(t *testing.T) {
	// Only attempt 0 ran: retries 1 and 2 failed before they started, with no
	// logs or MLflow output of their own. The pane still links the MLflow run
	// that attempt 0 logged to.
	run := `{"run_id": 123, "state": {"life_cycle_state": "TERMINATED", "result_state": "FAILED", "state_message": "Out of capacity"},
		"tasks": [{"run_id": 456, "attempt_number": 0}, {"run_id": 457, "attempt_number": 1}, {"run_id": 458, "attempt_number": 2}]}`
	srv := getRunServer(t, new(atomic.Int32), run, map[string]string{
		"456": `{"ai_runtime_task_output": {"mlflow_experiment_id": "E1", "mlflow_run_id": "R1"}}`,
		"457": `{}`,
		"458": `{}`,
	})

	got, err := runLogsSnapshot(t.Context(), newTestWorkspaceClient(t, srv.URL), 123, "")
	require.NoError(t, err)
	assert.Equal(t, "No logs available for run 123. Run terminated in state FAILED: Out of capacity. "+
		"Earlier retries may have logs; pass --retry N (0 through 1) to see them\n"+
		"\nMLflow URL (retry 0): "+srv.URL+"/ml/experiments/E1/runs/R1/logs\n", got)
}

func TestRunLogsSnapshotPreemptedWithoutLogs(t *testing.T) {
	w, _ := runsGetWorkspace(t, always(`{"run_id":123,"state":`+failedRunState+`,"tasks":[
		{"run_id":456,"task_key":"train","attempt_number":0},
		{"run_id":457,"task_key":"train","attempt_number":1,"state":`+preemptedState+`,"status":`+preemptedStatus+`}]}`))

	got, err := runLogsSnapshot(t.Context(), w, 123, "")
	require.NoError(t, err)
	assert.Contains(t, got, "Run terminated in state PREEMPTED")
	assert.Contains(t, got, "Earlier attempts may have logs; pass --retry 0 to see them")
}

func TestRunLogsSnapshotEscapesControlCharactersInTheMLflowURL(t *testing.T) {
	run := `{"run_id": 123, "state": {"life_cycle_state": "TERMINATED", "result_state": "FAILED"}, "tasks": [{"run_id": 456, "attempt_number": 0}]}`
	srv := getRunServer(t, new(atomic.Int32), run, map[string]string{
		"456": `{"ai_runtime_task_output": {"mlflow_experiment_id": "E1", "mlflow_run_id": "R1\u001b]0;t\u0007\u001b[2J\u001b[31m\r"}}`,
	})

	got, err := runLogsSnapshot(t.Context(), newTestWorkspaceClient(t, srv.URL), 123, "")
	require.NoError(t, err)
	assert.Equal(t, "No logs available for run 123. Run terminated in state FAILED\n"+
		"\nMLflow URL: "+srv.URL+`/ml/experiments/E1/runs/R1\u001b]0;t\u0007\u001b[2J\u001b[31m\r/logs`+"\n", got)
}

func TestRunDetailTextEscapesTheMLflowRunIDWhenTheRunHasNoName(t *testing.T) {
	// The MLflow name lookup finds nothing, so the MLflow Run field shows the run ID
	// that get-output returned.
	run := `{"run_id": 123, "state": {"life_cycle_state": "TERMINATED", "result_state": "FAILED"}, "tasks": [{"run_id": 456, "attempt_number": 0}]}`
	srv := getRunServer(t, new(atomic.Int32), run, map[string]string{
		"456": `{"ai_runtime_task_output": {"mlflow_experiment_id": "E1", "mlflow_run_id": "R1\u001b]0;t\u0007\u001b[2J\u001b[31m\r"}}`,
	})

	info, err := runDetailText(cmdio.MockDiscard(t.Context()), newTestWorkspaceClient(t, srv.URL), 123, "")
	require.NoError(t, err)
	assert.Contains(t, info, `MLflow Run    R1\u001b]0;t\u0007\u001b[2J\u001b[31m\r`)
	assert.NotContains(t, info, "\x1b")
}

func TestListRowAndPanesLinkTheSameOlderRetry(t *testing.T) {
	// Given a failed run whose retries 0 and 1 logged to MLflow and whose last
	// retry failed before it started.
	t.Setenv("DATABRICKS_CACHE_DIR", t.TempDir())
	run := indexRun(7, 1000_000)
	run.State.ResultState = jobs.RunResultStateFailed
	task := run.Tasks[0]
	run.Tasks = nil
	for attempt, taskRunID := range []int64{70, 71, 72} {
		task.RunId, task.AttemptNumber = taskRunID, attempt
		run.Tasks = append(run.Tasks, task)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case aiTrainingWorkflowsPath:
			_, _ = w.Write([]byte(`{"training_workflows": [{"job_run_id": "7", "submit_time": {"seconds": 1000}}]}`))
		case "/api/2.2/jobs/runs/get":
			_ = json.NewEncoder(w).Encode(run)
		case "/api/2.2/jobs/runs/get-output":
			switch r.URL.Query().Get("run_id") {
			case "70":
				_, _ = w.Write([]byte(`{"ai_runtime_task_output": {"mlflow_experiment_id": "E1", "mlflow_run_id": "R0"}}`))
			case "71":
				_, _ = w.Write([]byte(`{"ai_runtime_task_output": {"mlflow_experiment_id": "E1", "mlflow_run_id": "R1"}}`))
			default:
				_, _ = w.Write([]byte(`{}`))
			}
		case "/api/2.0/mlflow/runs/get":
			_, _ = w.Write([]byte(`{"run": {"info": {"run_name": "train-` + r.URL.Query().Get("run_id") + `"}}}`))
		default:
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	t.Cleanup(srv.Close)
	ctx := cmdio.MockDiscard(t.Context())
	w := newTestWorkspaceClient(t, srv.URL)
	wantURL := srv.URL + "/ml/experiments/E1/runs/R1/logs"

	// When the list, the info pane and the logs pane render the run.
	rows, err := newRunFetcher(ctx, w, listQuery{
		currentUser: selfUser, limit: 10, fetchMLflow: true,
	}).next(10)
	require.NoError(t, err)
	info, err := runDetailText(ctx, w, 7, "")
	require.NoError(t, err)
	logs, err := runLogsSnapshot(ctx, w, 7, "")
	require.NoError(t, err)

	// Then each links retry 1's MLflow run and names that retry.
	require.Len(t, rows, 1)
	assert.Equal(t, wantURL, rows[0].MLflowURL)
	assert.Equal(t, "train-R1 (retry 1)", rows[0].MLflowLabel)
	assert.Contains(t, info, "train-R1 (retry 1)")
	assert.Contains(t, info, "MLflow URL: "+srv.URL+"/ml/experiments/E1/runs/R1\n")
	assert.Contains(t, logs, "\nMLflow URL (retry 1): "+wantURL+"\n")
}

func TestUnnamedOlderRetryLabelFitsTheListColumnAndIsWholeInTheInfoPane(t *testing.T) {
	// Given a failed run whose retry 0 logged to an MLflow run with no name and
	// whose last retry failed before it started.
	t.Setenv("DATABRICKS_CACHE_DIR", t.TempDir())
	const mlflowRunID = "0123456789abcdef0123456789abcdef"
	run := indexRun(7, 1000_000)
	run.State.ResultState = jobs.RunResultStateFailed
	task := run.Tasks[0]
	run.Tasks = nil
	for attempt, taskRunID := range []int64{70, 71} {
		task.RunId, task.AttemptNumber = taskRunID, attempt
		run.Tasks = append(run.Tasks, task)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case aiTrainingWorkflowsPath:
			_, _ = w.Write([]byte(`{"training_workflows": [{"job_run_id": "7", "submit_time": {"seconds": 1000}}]}`))
		case "/api/2.2/jobs/runs/get":
			_ = json.NewEncoder(w).Encode(run)
		case "/api/2.2/jobs/runs/get-output":
			if r.URL.Query().Get("run_id") == "70" {
				_, _ = w.Write([]byte(`{"ai_runtime_task_output": {"mlflow_experiment_id": "E1", "mlflow_run_id": "` + mlflowRunID + `"}}`))
				return
			}
			_, _ = w.Write([]byte(`{}`))
		default:
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	t.Cleanup(srv.Close)
	ctx := cmdio.MockDiscard(t.Context())
	w := newTestWorkspaceClient(t, srv.URL)

	// When the list and the info pane render the run.
	rows, err := newRunFetcher(ctx, w, listQuery{
		currentUser: selfUser, limit: 10, fetchMLflow: true,
	}).next(10)
	require.NoError(t, err)
	info, err := runDetailText(ctx, w, 7, "")
	require.NoError(t, err)

	// Then the list row keeps the end of the ID and the whole retry note within
	// the column, and the info pane shows the whole ID.
	require.Len(t, rows, 1)
	assert.Equal(t, "…56789abcdef (retry 0)", rows[0].MLflowLabel)
	assert.Equal(t, mlflowColWidth, lipgloss.Width(rows[0].MLflowLabel))
	assert.Contains(t, info, mlflowRunID+" (retry 0)")
}

func TestRunDetailTextReadsTheUploadedConfig(t *testing.T) {
	const configPath = "/Workspace/Users/me@example.com/.air/cli_launch/exp/exp_abc/training_config.yaml"
	tests := []struct {
		name    string
		runType string
		config  string // "" means the download fails
		want    string
	}{
		{"configured limit", "SUBMIT_RUN", "experiment_name: exp\nmax_retries: 1\n", "Max Retries   1 "},
		{"unset limit", "SUBMIT_RUN", "experiment_name: exp\n", "Max Retries   3 (CLI default)"},
		{"config download fails", "SUBMIT_RUN", "", "Max Retries   N/A"},
		{"job run", "JOB_RUN", "experiment_name: exp\nmax_retries: 1\n", "Max Retries   N/A"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Given an ai_runtime run whose runs/get omits max_retries, as the
			// Jobs API does.
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/2.2/jobs/runs/get":
					_, _ = w.Write([]byte(`{"run_id": 123, "run_type": "` + tt.runType + `",
						"state": {"life_cycle_state": "TERMINATED", "result_state": "FAILED"},
						"tasks": [{"run_id": 456, "attempt_number": 0, "ai_runtime_task": {"experiment": "/Users/me@example.com/exp",
							"deployments": [{"command_path": "/Workspace/Users/me@example.com/.air/cli_launch/exp/exp_abc/command.sh",
								"compute": {"accelerator_type": "GPU_1xA10", "accelerator_count": 1}}]}}]}`))
				case "/api/2.0/workspace/export":
					if tt.config != "" && r.URL.Query().Get("path") == configPath {
						_, _ = w.Write([]byte(tt.config))
						return
					}
					w.WriteHeader(http.StatusNotFound)
				default:
					_, _ = w.Write([]byte(`{}`))
				}
			}))
			t.Cleanup(srv.Close)

			// When the list's info pane renders it.
			got, err := runDetailText(cmdio.MockDiscard(t.Context()), newTestWorkspaceClient(t, srv.URL), 123, "")
			require.NoError(t, err)

			// Then it shows the same config box and limit as `air get`.
			assert.Contains(t, got, tt.want)
			assert.Contains(t, got, "1x A10")
			if tt.config != "" {
				assert.Contains(t, got, "experiment_name: exp")
			}
		})
	}
}

func TestRunDetailTextShowsEnvironmentAndLegacyConfig(t *testing.T) {
	// The list picker's detail pane renders through runDetailText, not `air get`,
	// so it must still resolve the environment and the full legacy config.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/2.2/jobs/runs/get":
			_, _ = w.Write([]byte(`{"run_id": 123, "run_type": "SUBMIT_RUN", "state": {"life_cycle_state": "TERMINATED", "result_state": "SUCCESS"},
				"environments": [{"environment_key": "default", "spec": {"environment_version": "4"}}],
				"tasks": [{"run_id": 456, "attempt_number": 0, "gen_ai_compute_task": {
					"compute": {"gpu_type": "GPU_1xA10", "num_gpus": 1},
					"yaml_parameters": "experiment_name: my-exp\nmax_retries: 2\ncommand: echo legacy-command\n"}}]}`))
		default:
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	t.Cleanup(srv.Close)

	got, err := runDetailText(cmdio.MockDiscard(t.Context()), newTestWorkspaceClient(t, srv.URL), 123, "")
	require.NoError(t, err)
	assert.Contains(t, got, "command: echo legacy-command")
	assert.Regexp(t, `Environment\s+4`, got)
	assert.Regexp(t, `Max Retries\s+2 `, got)
	assert.Regexp(t, `Accelerators\s+1x A10`, got)
}

func TestRunDetailTextShowsAiRuntimeTaskFields(t *testing.T) {
	// An ai_runtime_task run carries its experiment, accelerators and config
	// path on the task, not on a gen_ai_compute_task.
	const experiment = "quickstart/qwen-finetune-lora-r16-alpha32-lr2e-4-warmup500-seed42"
	run := jobs.Run{RunId: 7, Tasks: []jobs.RunTask{{
		RunId: 70,
		AiRuntimeTask: &jobs.AiRuntimeTask{
			Experiment: "/Users/me@example.com/" + experiment,
			Deployments: []jobs.DeploymentSpec{{
				CommandPath: "/Workspace/run/command.sh",
				Compute:     jobs.ComputeSpec{AcceleratorType: jobs.ComputeSpecAcceleratorTypeGpu1xA10, AcceleratorCount: 1},
			}},
		},
	}}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/2.2/jobs/runs/get":
			_ = json.NewEncoder(w).Encode(run)
		case "/api/2.0/workspace/export":
			if r.URL.Query().Get("path") == "/Workspace/run/training_config.yaml" {
				_, _ = w.Write([]byte("command: python train.py\n"))
				return
			}
			w.WriteHeader(http.StatusNotFound)
		default:
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	t.Cleanup(srv.Close)
	ctx := cmdio.MockDiscard(t.Context())

	info, err := runDetailText(ctx, newTestWorkspaceClient(t, srv.URL), 7, "")
	require.NoError(t, err)

	// The pane shows what the list row and `air get` show, with the experiment
	// name whole.
	assert.Equal(t, experiment, buildListRow(&run, srv.URL, 0).Experiment)
	assert.Contains(t, info, "Experiment    "+experiment)
	assert.Contains(t, info, "Accelerators  1x A10")
	assert.Contains(t, info, "command: python train.py")
}

func TestRunDetailTextShowsTheSelectedAirTask(t *testing.T) {
	run := jobs.Run{RunId: 7, State: &jobs.RunState{LifeCycleState: jobs.RunLifeCycleStateTerminated, ResultState: jobs.RunResultStateSuccess}, Tasks: []jobs.RunTask{
		notebookTask("prep", 71),
		aiRuntimeTask("train", 72, "/Users/me@example.com/exp-train", "GPU_1xA10", 1),
		aiRuntimeTask("eval", 73, "/Users/me@example.com/exp-eval", "GPU_8xH100", 8),
	}}
	run.Tasks[2].AiRuntimeTask.UnityCatalogImagePath = "main.training.eval:v1"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/2.2/jobs/runs/get" {
			_ = json.NewEncoder(w).Encode(run)
			return
		}
		_, _ = w.Write([]byte(`{}`))
	}))
	t.Cleanup(srv.Close)
	ctx := cmdio.MockDiscard(t.Context())
	w := newTestWorkspaceClient(t, srv.URL)

	info, err := runDetailText(ctx, w, 7, "")
	require.NoError(t, err)
	assert.Contains(t, info, "Experiment    exp-train", "the default is the first AIR task, not the notebook")
	assert.Contains(t, info, "Task          train")
	assert.NotContains(t, info, "Custom Image")

	info, err = runDetailText(ctx, w, 7, "eval")
	require.NoError(t, err)
	assert.Contains(t, info, "Experiment    exp-eval")
	assert.Contains(t, info, "Accelerators  8x H100")
	assert.Contains(t, info, "Task          eval")
	assert.Contains(t, info, "Custom Image  main.training.eval:v1")
}

func TestLogTaskNote(t *testing.T) {
	run := &jobs.Run{RunId: 7, Tasks: []jobs.RunTask{
		aiRuntimeTask("train", 71, "e", "GPU_1xA10", 1),
		aiRuntimeTask("eval", 72, "e", "GPU_1xA10", 1),
	}}
	assert.Equal(t, `Note: these are the logs of task "eval", the run's latest task, not of the selected task "train". Logs are not yet available per task.`, logTaskNote(run, "train"))
	assert.Empty(t, logTaskNote(run, "eval"), "the logs are the selected task's")
	assert.Empty(t, logTaskNote(run, ""), "no task selected")
}
