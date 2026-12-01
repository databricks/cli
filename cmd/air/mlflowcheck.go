package aircmd

import (
	"context"
	"fmt"

	"github.com/databricks/cli/libs/log"
)

// Patterns for code that starts the MLflow run itself and also has a Hugging Face
// Trainer report to MLflow. The leading [^#]* skips commented-out lines.
const (
	mlflowStartRunPattern       = `^[^#]*mlflow\.start_run[[:space:]]*\(`
	trainerReportsMLflowPattern = `^[^#]*report_to[[:space:]]*=[^#]*(mlflow|["']all["'])`
)

// trainerMLflowRunWarning returns a warning when a code_source file both calls
// mlflow.start_run() and has a Hugging Face Trainer report to MLflow, or "".
// AI Runtime sets MLFLOW_RUN_ID, and with it set the Trainer's MLflowCallback
// always calls mlflow.start_run() itself, so a run the script already started
// fails the job at the first training step, after it has waited for a GPU.
func trainerMLflowRunWarning(ctx context.Context, cfg *runConfig, configPath string) string {
	repoPath, plan, ok := resolveCodeSource(ctx, cfg, configPath)
	if !ok {
		return ""
	}
	file, err := findPyFileMatchingAll(ctx, repoPath, plan, mlflowStartRunPattern, trainerReportsMLflowPattern)
	if err != nil {
		log.Debugf(ctx, "air: skipping Trainer MLflow check: %v", err)
		return ""
	}
	if file == "" {
		return ""
	}
	return fmt.Sprintf(`Warning: %s calls mlflow.start_run() and has a Hugging Face Trainer report to MLflow. AI Runtime sets MLFLOW_RUN_ID, and the Trainer then starts that run itself, so a run your script already started may fail the job at the first training step with "Run ... is already active". Remove the mlflow.start_run() call around trainer.train(), or set report_to=[] and log metrics yourself.`, file)
}
