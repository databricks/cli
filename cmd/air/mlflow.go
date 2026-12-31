package aircmd

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/textutil"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/service/jobs"
	"github.com/databricks/databricks-sdk-go/service/ml"
)

// mlflowIdentifiers are the experiment and run IDs MLflow assigns to a run.
type mlflowIdentifiers struct {
	ExperimentID string
	RunID        string
	// OlderRetry is the retry the IDs came from when it isn't the run's latest
	// (see mlflowIDsFromRetries), else nil.
	OlderRetry *int
}

// retryNote is " (retry N)" when ids come from an older retry, else "".
func (ids *mlflowIdentifiers) retryNote() string {
	if ids.OlderRetry == nil {
		return ""
	}
	return fmt.Sprintf(" (retry %d)", *ids.OlderRetry)
}

// mlflowIDs fetches the MLflow IDs a run's views link to (see
// mlflowIDsFromRetries). Returns nil if they can't be obtained.
func mlflowIDs(ctx context.Context, w *databricks.WorkspaceClient, run *jobs.Run) *mlflowIdentifiers {
	return mlflowIDsForRetries(ctx, w, run.Tasks, isTerminal(run))
}

// mlflowIDsForRetries is mlflowIDs given only the task runs and whether the run
// has finished, which is what a cached list row keeps.
func mlflowIDsForRetries(ctx context.Context, w *databricks.WorkspaceClient, tasks []jobs.RunTask, terminal bool) *mlflowIdentifiers {
	latest, err := latestTaskOutput(ctx, w, tasks)
	return mlflowIDsFromRetries(ctx, w, tasks, terminal, latest, err)
}

// mlflowIDsFromRetries returns the IDs from latest (the latest retry's output),
// else, for a finished run, from the newest earlier retry of the same task that
// has them: a last retry that failed before it started never got an MLflow run
// of its own. A run still in progress keeps only the latest retry's IDs, so its
// link and ETA never point at a previous retry.
//
// If a get-output call fails (latestErr, or an earlier retry's), it returns nil
// rather than skip that retry: the retry it couldn't read may have the newest
// MLflow run, and an older link would then look current.
func mlflowIDsFromRetries(ctx context.Context, w *databricks.WorkspaceClient, tasks []jobs.RunTask, terminal bool, latest *jobs.AiRuntimeTaskOutput, latestErr error) *mlflowIdentifiers {
	if latestErr != nil {
		return nil
	}
	if ids := mlflowIDsFromOutput(latest); ids != nil || len(tasks) < 2 || !terminal {
		return ids
	}
	last := tasks[len(tasks)-1]
	for _, task := range slices.Backward(tasks[:len(tasks)-1]) {
		if task.TaskKey != last.TaskKey {
			continue
		}
		out, err := aiRuntimeTaskOutputForTask(ctx, w, task.RunId)
		if err != nil {
			return nil
		}
		if ids := mlflowIDsFromOutput(out); ids != nil {
			ids.OlderRetry = &task.AttemptNumber
			return ids
		}
	}
	return nil
}

func aiRuntimeTaskOutput(ctx context.Context, w *databricks.WorkspaceClient, run *jobs.Run) *jobs.AiRuntimeTaskOutput {
	out, _ := latestTaskOutput(ctx, w, run.Tasks)
	return out
}

// latestTaskRunID is the run ID of the last of tasks, the run's latest retry, or 0 if there are
// none yet.
func latestTaskRunID(tasks []jobs.RunTask) int64 {
	if len(tasks) == 0 {
		return 0
	}
	return tasks[len(tasks)-1].RunId
}

// latestTaskOutput fetches the output of the last of tasks, the run's latest
// retry (see aiRuntimeTaskOutputForTask).
func latestTaskOutput(ctx context.Context, w *databricks.WorkspaceClient, tasks []jobs.RunTask) (*jobs.AiRuntimeTaskOutput, error) {
	return aiRuntimeTaskOutputForTask(ctx, w, latestTaskRunID(tasks))
}

// mlflowIDsForTask fetches a task run's MLflow experiment and run IDs from
// runs/get-output, or nil if they can't be obtained. They drive a convenience
// link, so any failure (endpoint error, run not yet started, no MLflow output)
// is logged and treated as "no link" rather than failing the command.
func mlflowIDsForTask(ctx context.Context, w *databricks.WorkspaceClient, taskRunID int64) *mlflowIdentifiers {
	out, _ := aiRuntimeTaskOutputForTask(ctx, w, taskRunID)
	return mlflowIDsFromOutput(out)
}

// aiRuntimeTaskOutputForTask fetches a task run's AI runtime output, logging
// any fetch error before returning it.
func aiRuntimeTaskOutputForTask(ctx context.Context, w *databricks.WorkspaceClient, taskRunID int64) (*jobs.AiRuntimeTaskOutput, error) {
	if taskRunID == 0 {
		return nil, nil
	}

	out, err := w.Jobs.GetRunOutputByRunId(ctx, taskRunID)
	if err != nil {
		log.Debugf(ctx, "air: could not fetch run output of task run %d: %v", taskRunID, err)
		return nil, err
	}

	return out.AiRuntimeTaskOutput, nil
}

func mlflowIDsFromOutput(output *jobs.AiRuntimeTaskOutput) *mlflowIdentifiers {
	if output == nil || output.MlflowExperimentId == "" || output.MlflowRunId == "" {
		return nil
	}
	return &mlflowIdentifiers{ExperimentID: output.MlflowExperimentId, RunID: output.MlflowRunId}
}

// mlflowLogsURL links to a run's Logs tab. It is also the value of the JSON
// `mlflow_url` field.
func mlflowLogsURL(host string, ids *mlflowIdentifiers) string {
	return mlflowRunURL(host, ids) + "/logs"
}

// mlflowRunURL links to the MLflow run page; it backs the MLflow Run hyperlink
// in the single-run view.
func mlflowRunURL(host string, ids *mlflowIdentifiers) string {
	return fmt.Sprintf("%s/ml/experiments/%s/runs/%s",
		strings.TrimRight(host, "/"), ids.ExperimentID, ids.RunID)
}

// mlflowExperimentURL links to the MLflow experiment page. Omits the ?o= query
// for consistency with mlflowRunURL and the run-submit dashboard URL.
func mlflowExperimentURL(host string, ids *mlflowIdentifiers) string {
	return fmt.Sprintf("%s/ml/experiments/%s", strings.TrimRight(host, "/"), ids.ExperimentID)
}

// fetchMLflowRunName fetches a run's MLflow run_name via the MLflow REST API,
// returning "" if it can't be obtained or is only control characters. Best-effort,
// like the rest of the MLflow enrichment. The name is otherwise returned as the
// server sent it, as JSON output shows it; the cells that display it escape
// control characters.
func fetchMLflowRunName(ctx context.Context, w *databricks.WorkspaceClient, mlflowRunID string) string {
	resp, err := w.Experiments.GetRun(ctx, ml.GetRunRequest{RunId: mlflowRunID})
	if err != nil {
		log.Debugf(ctx, "air get: could not fetch MLflow run name: %v", err)
		return ""
	}
	if resp.Run == nil || resp.Run.Info == nil || textutil.IsControlOnly(resp.Run.Info.RunName) {
		return ""
	}
	return resp.Run.Info.RunName
}

// mlflowRunLabel is the text shown for the MLflow Run cell: the run's name, or
// its run ID when the name is unknown. A label wider than width keeps its end
// behind a leading "…", because run names often share a prefix and differ at
// the end. A width of 0 or less means no limit.
func mlflowRunLabel(name, mlflowRunID string, width int) string {
	label := name
	if label == "" {
		label = mlflowRunID
	}
	// Both come from the server. Escaped before it is shortened, so that the width
	// is that of the text shown.
	label = textutil.EscapeControlOneLine(label)
	if width <= 0 {
		return label
	}
	return truncateStart(label, width)
}
