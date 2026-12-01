package aircmd

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTrainerMLflowRunWarning(t *testing.T) {
	const startRun = "import mlflow, os\nmlflow.start_run(run_id=os.environ[\"MLFLOW_RUN_ID\"])\n"
	cases := []struct {
		name   string
		script string
		want   bool
	}{
		{"start_run and report_to mlflow", startRun + "args = TrainingArguments(output_dir='o', report_to=[\"mlflow\"])\n", true},
		{"with block and report_to string", "with mlflow.start_run():\n    args = SFTConfig(report_to='mlflow')\n", true},
		{"report_to all", startRun + "args = TrainingArguments(report_to=\"all\")\n", true},
		{"report_to mlflow only", "args = TrainingArguments(report_to=[\"mlflow\"])\n", false},
		{"start_run only", startRun + "mlflow.log_metric('loss', 1.0)\n", false},
		{"reporting disabled", startRun + "args = TrainingArguments(report_to=[])\n", false},
		{"commented out", startRun + "# args = TrainingArguments(report_to=[\"mlflow\"])\n", false},
		{"docstring mention", startRun + "def train():\n    \"\"\"Do not use report_to=[\"mlflow\"] here.\"\"\"\n    args = TrainingArguments(report_to=[])\n", false},
		{"single-quoted docstring", startRun + "'''\nreport_to=['mlflow'] clashes\n'''\n", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			require.NoError(t, os.WriteFile(filepath.Join(dir, "train.py"), []byte(tc.script), 0o644))
			cfg := writeTorchRunConfig(t, dir, "")

			got := trainerMLflowRunWarning(t.Context(), cfg, filepath.Join(dir, "run.yaml"))
			if tc.want {
				assert.Contains(t, got, "Warning: train.py calls mlflow.start_run() and has a Hugging Face Trainer report to MLflow")
			} else {
				assert.Empty(t, got)
			}
		})
	}
}

func TestTrainerMLflowRunWarningScansPinnedCommit(t *testing.T) {
	repo := newTestRepo(t)
	writeRepoFile(t, repo, "train.py", "import mlflow\nmlflow.start_run()\nargs = TrainingArguments(report_to=['mlflow'])\n")
	sha := commitAll(t, repo, "clash")
	// The working tree is fixed, but the pinned commit is what gets submitted.
	writeRepoFile(t, repo, "train.py", "args = TrainingArguments(report_to=['mlflow'])\n")
	cfg := writeTorchRunConfig(t, repo, "  git:\n    commit: "+sha+"\n")

	assert.Contains(t, trainerMLflowRunWarning(t.Context(), cfg, filepath.Join(repo, "run.yaml")), "train.py calls mlflow.start_run()")
}

func TestTrainerMLflowRunWarningPinnedCommitIgnoresDocstrings(t *testing.T) {
	repo := newTestRepo(t)
	writeRepoFile(t, repo, "train.py", "import mlflow\nmlflow.start_run()\n\"\"\"report_to=['mlflow'] would clash.\"\"\"\nargs = TrainingArguments(report_to=[])\n")
	sha := commitAll(t, repo, "fixed")
	cfg := writeTorchRunConfig(t, repo, "  git:\n    commit: "+sha+"\n")

	assert.Empty(t, trainerMLflowRunWarning(t.Context(), cfg, filepath.Join(repo, "run.yaml")))
}
