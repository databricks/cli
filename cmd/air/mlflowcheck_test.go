package aircmd

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTrainerMLflowRunWarning(t *testing.T) {
	const (
		imports  = "import os\nimport mlflow\nfrom transformers import Trainer, TrainingArguments\n"
		startRun = imports + "mlflow.start_run(run_id=os.environ[\"MLFLOW_RUN_ID\"])\n"
		train    = "Trainer(args=args).train()\n"
	)
	cases := []struct {
		name    string
		version string
		script  string
		want    bool
	}{
		{name: "run ID and report_to mlflow", script: startRun + "args = TrainingArguments(output_dir='o', report_to=[\"mlflow\"])\n" + train, want: true},
		{name: "positional run ID in a with block", script: imports + "with mlflow.start_run(os.environ['MLFLOW_RUN_ID']):\n    args = SFTConfig(report_to='mlflow')\n    trainer.train()\n", want: true},
		{name: "report_to all", script: startRun + "args = TrainingArguments(report_to=\"all\")\n" + train, want: true},
		// A bare start_run resumes the run and removes MLFLOW_RUN_ID, so the
		// Trainer logs into it.
		{name: "bare start_run", script: imports + "with mlflow.start_run():\n    args = SFTConfig(report_to='mlflow')\n    trainer.train()\n"},
		{name: "keyword argument other than run_id", script: imports + "mlflow.start_run(nested=True)\nargs = TrainingArguments(report_to=['mlflow'])\n" + train},
		{name: "MLFLOW_RUN_ID popped first", script: imports + "run_id = os.environ.pop('MLFLOW_RUN_ID')\nmlflow.start_run(run_id=run_id)\nargs = TrainingArguments(report_to=['mlflow'])\n" + train},
		{name: "MLFLOW_RUN_ID deleted first", script: startRun + "del os.environ[\"MLFLOW_RUN_ID\"]\nargs = TrainingArguments(report_to=['mlflow'])\n" + train},
		{name: "run started after training", script: imports + "args = TrainingArguments(report_to=['mlflow'])\n" + train + "with mlflow.start_run(run_id=os.environ['MLFLOW_RUN_ID']):\n    mlflow.log_metric('acc', 1.0)\n"},
		{name: "run_id after another keyword", script: imports + "mlflow.start_run(run_name=\"sft\", run_id=os.environ[\"MLFLOW_RUN_ID\"])\nargs = TrainingArguments(report_to=['mlflow'])\n" + train, want: true},
		{name: "keyword arguments with a dict", script: imports + "mlflow.start_run(run_name='x', tags={'a': 1, 'b': 2})\nargs = TrainingArguments(report_to=['mlflow'])\n" + train},
		{name: "parent_run_id keyword", script: imports + "mlflow.start_run(nested=True, parent_run_id=rid)\nargs = TrainingArguments(report_to=['mlflow'])\n" + train},
		// Seen in an agent trial: training arguments built as a dict.
		{
			name:   "report_to set through a dict item",
			script: startRun + "extra = {}\nextra[\"report_to\"] = [\"mlflow\"]\nargs = TrainingArguments(output_dir='o', **extra)\n" + train,
			want:   true,
		},
		{
			name:   "report_to in a dict literal",
			script: startRun + "kw = {\"output_dir\": \"o\", \"report_to\": \"mlflow\"}\nargs = TrainingArguments(**kw)\n" + train,
			want:   true,
		},
		{
			name:   "report_to compared, not set",
			script: startRun + "if cfg.report_to == \"mlflow\":\n    print('x')\nargs = TrainingArguments(report_to=[])\n" + train,
		},
		{
			name:   "reporting disabled through a dict item",
			script: startRun + "extra[\"report_to\"] = []\nargs = TrainingArguments(**extra)\n" + train,
		},
		// Reading report_to isn't setting it, so on v5 the default still applies.
		{
			name:    "report_to read in a condition on AI v5",
			version: "databricks_ai_v5",
			script:  startRun + "if args.report_to:\n    print(args.report_to)\nargs = TrainingArguments(output_dir='o')\n" + train,
			want:    true,
		},
		// An annotated field whose help text names mlflow doesn't report to it.
		{
			name:   "annotated report_to field with mlflow in its help",
			script: startRun + "    report_to: str = field(default=\"none\", metadata={\"help\": \"one of mlflow, wandb\"})\nargs = TrainingArguments(report_to=[])\n" + train,
		},
		{name: "no start_run", script: imports + "args = TrainingArguments(report_to=[\"mlflow\"])\n" + train},
		{name: "reporting disabled", script: startRun + "args = TrainingArguments(report_to=[])\n" + train},
		// report_to=[] on one line must not combine with a later "mlflow" on another.
		{name: "reporting disabled then mlflow logging", script: startRun + "args = TrainingArguments(report_to=[])\n" + train + "mlflow.log_metric('acc', 1.0)\n"},
		{name: "commented out", script: startRun + "# args = TrainingArguments(report_to=[\"mlflow\"])\n" + train},
		{name: "docstring mention", script: startRun + "def run():\n    \"\"\"Do not use report_to=[\"mlflow\"] here.\"\"\"\n    args = TrainingArguments(report_to=[])\n    " + train},
		{name: "single-quoted docstring", script: startRun + "'''\nreport_to=['mlflow'] clashes\n'''\n" + train},
		// transformers 4.x on AI v5 defaults report_to to "all", which includes MLflow.
		{name: "default report_to on AI v5", version: "databricks_ai_v5", script: startRun + "args = TrainingArguments(output_dir='o')\n" + train, want: true},
		{name: "default report_to on AI v6", version: "databricks_ai_v6", script: startRun + "args = TrainingArguments(output_dir='o')\n" + train},
		{name: "default report_to with SFTTrainer on AI v5", version: "databricks_ai_v5", script: startRun + "trainer = SFTTrainer(model=m, train_dataset=ds)\n" + "trainer.train()\n", want: true},
		// A plain torch loop, or Ray's TorchTrainer, with transformers imported isn't a
		// Hugging Face Trainer.
		{name: "default report_to with a torch loop on AI v5", version: "databricks_ai_v5", script: startRun + "model = AutoModelForCausalLM.from_pretrained('m')\nmodel.train()\n"},
		{name: "default report_to with Ray TorchTrainer on AI v5", version: "databricks_ai_v5", script: startRun + "trainer = TorchTrainer(train_loop)\ntrainer.fit()\nmodel.train()\n"},
		{name: "default report_to with a Trainer subclass on AI v5", version: "databricks_ai_v5", script: startRun + "trainer = WeightedTrainer(model=m, args=args)\n" + "trainer.train()\n", want: true},
		{name: "default report_to with RewardTrainer on AI v5", version: "databricks_ai_v5", script: startRun + "trainer = RewardTrainer(model=m)\n" + "trainer.train()\n", want: true},
		{name: "default report_to with Lightning on AI v5", version: "databricks_ai_v5", script: startRun + "trainer = pl.Trainer(max_epochs=1)\nmodel.train()\ntrainer.fit(model)\n"},
		{name: "default report_to with a Trainer but no transformers import on AI v5", version: "databricks_ai_v5", script: "import os, mlflow\nmlflow.start_run(run_id=os.environ['MLFLOW_RUN_ID'])\ntrainer = MyTrainer()\ntrainer.train()\n"},
		{
			name:    "default report_to with transformers.Trainer on AI v5",
			version: "databricks_ai_v5",
			script:  "import os, mlflow, transformers\nmlflow.start_run(run_id=os.environ['MLFLOW_RUN_ID'])\ntrainer = transformers.Trainer(model=m)\ntrainer.train()\n",
			want:    true,
		},
		{
			name:    "default report_to with lightning.pytorch on AI v5",
			version: "databricks_ai_v5",
			script:  startRun + "trainer = lightning.pytorch.Trainer(max_epochs=1)\nmodel.train()\n",
		},
		// Only transformers or trl themselves count, not a module or name that
		// shares the name, and not a mention in a comment.
		{
			name:    "default report_to with a module named like transformers on AI v5",
			version: "databricks_ai_v5",
			script:  "import os, mlflow\nfrom mypkg.transformers import Block\nmlflow.start_run(run_id=os.environ['MLFLOW_RUN_ID'])\ntrainer = MyTrainer()\ntrainer.train()\n",
		},
		{
			name:    "default report_to with a local transformers module on AI v5",
			version: "databricks_ai_v5",
			script:  "import os, mlflow\nfrom mypkg import transformers\nmlflow.start_run(run_id=os.environ['MLFLOW_RUN_ID'])\ntrainer = MyTrainer()\ntrainer.train()\n",
		},
		{
			name:    "default report_to with a relative trl import on AI v5",
			version: "databricks_ai_v5",
			script:  "import os, mlflow\nfrom . import trl\nmlflow.start_run(run_id=os.environ['MLFLOW_RUN_ID'])\ntrainer = MyTrainer()\ntrainer.train()\n",
		},
		{
			name:    "default report_to with transformers in a comment on AI v5",
			version: "databricks_ai_v5",
			script:  "import os, mlflow\nimport torch  # no transformers here\nmlflow.start_run(run_id=os.environ['MLFLOW_RUN_ID'])\ntrainer = MyTrainer()\ntrainer.train()\n",
		},
		{name: "default report_to without transformers", version: "databricks_ai_v5", script: "import os, mlflow, xgboost\nmlflow.start_run(run_id=os.environ['MLFLOW_RUN_ID'])\nxgboost.train(params, dtrain)\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			require.NoError(t, os.WriteFile(filepath.Join(dir, "train.py"), []byte(tc.script), 0o644))
			env := ""
			if tc.version != "" {
				env = "environment:\n  version: " + tc.version + "\n"
			}
			cfg := writeTorchRunConfig(t, dir, env)

			got := trainerMLflowRunWarning(t.Context(), cfg, newCodeSourceScan(cfg, filepath.Join(dir, "run.yaml")))
			if tc.want {
				assert.Contains(t, got, "Warning: train.py passes a run ID to mlflow.start_run() and has a Hugging Face Trainer report to MLflow")
			} else {
				assert.Empty(t, got)
			}
		})
	}
}

func TestTrainerMLflowRunWarningScansPinnedCommit(t *testing.T) {
	repo := newTestRepo(t)
	writeRepoFile(t, repo, "train.py", "import mlflow\nmlflow.start_run(run_id=rid)\nargs = TrainingArguments(report_to=['mlflow'])\ntrainer.train()\n")
	sha := commitAll(t, repo, "clash")
	// The working tree is fixed, but the pinned commit is what gets submitted.
	writeRepoFile(t, repo, "train.py", "args = TrainingArguments(report_to=['mlflow'])\n")
	cfg := writeTorchRunConfig(t, repo, "  git:\n    commit: "+sha+"\n")

	assert.Contains(t, trainerMLflowRunWarning(t.Context(), cfg, newCodeSourceScan(cfg, filepath.Join(repo, "run.yaml"))), "train.py passes a run ID to mlflow.start_run()")
}

func TestSourceChecksShareOneCodeSourceScan(t *testing.T) {
	// The sentinel is gitignored, so a fresh listing of the repo cannot find it; only
	// the scan's own listing can. Each check runs once, then the listing is swapped for
	// one that names the sentinel and the root path is pointed at a missing dir, so the
	// other check finds the sentinel only by reusing the scan's resolution and listing.
	const sentinelSource = "import torch\nimport mlflow\nmlflow.start_run(run_id=rid)\nargs = TrainingArguments(report_to=['mlflow'])\ntrainer.train()\n"
	const sentinel = "sentinel/handoff.py"
	swapListing := func(scan *codeSourceScan) {
		scan.files = []snapshotFile{{rel: sentinel, size: int64(len(sentinelSource))}}
	}

	t.Run("torch then mlflow", func(t *testing.T) {
		repo := newTestRepo(t)
		writeRepoFile(t, repo, "train.py", "import mlflow\nmlflow.start_run(run_id=rid)\nargs = TrainingArguments(report_to=['mlflow'])\ntrainer.train()\n")
		writeRepoFile(t, repo, ".gitignore", "sentinel/\n")
		writeRepoFile(t, repo, sentinel, sentinelSource)
		cfg := writeTorchRunConfig(t, repo, "")
		scan := newCodeSourceScan(cfg, filepath.Join(repo, "run.yaml"))

		assert.Empty(t, missingTorchWarning(t.Context(), cfg, scan))
		swapListing(scan)
		cfg.CodeSource.Snapshot.RootPath = filepath.Join(t.TempDir(), "missing")
		assert.Contains(t, trainerMLflowRunWarning(t.Context(), cfg, scan), sentinel)
	})

	t.Run("mlflow then torch", func(t *testing.T) {
		repo := newTestRepo(t)
		writeRepoFile(t, repo, "train.py", "import mlflow\nmlflow.start_run(run_id=rid)\nargs = TrainingArguments(report_to=['mlflow'])\ntrainer.train()\n")
		writeRepoFile(t, repo, ".gitignore", "sentinel/\n")
		writeRepoFile(t, repo, sentinel, sentinelSource)
		cfg := writeTorchRunConfig(t, repo, "")
		scan := newCodeSourceScan(cfg, filepath.Join(repo, "run.yaml"))

		assert.Contains(t, trainerMLflowRunWarning(t.Context(), cfg, scan), "train.py")
		swapListing(scan)
		cfg.CodeSource.Snapshot.RootPath = filepath.Join(t.TempDir(), "missing")
		assert.Contains(t, missingTorchWarning(t.Context(), cfg, scan), sentinel)
	})
}

func TestCodeSourceScanRetriesAfterAFailure(t *testing.T) {
	const source = "import mlflow\nmlflow.start_run(run_id=rid)\nargs = TrainingArguments(report_to=['mlflow'])\ntrainer.train()\n"

	t.Run("failed resolve", func(t *testing.T) {
		repo := newTestRepo(t)
		writeRepoFile(t, repo, "train.py", source)
		cfg := writeTorchRunConfig(t, repo, "")
		scan := newCodeSourceScan(cfg, filepath.Join(repo, "run.yaml"))

		cfg.CodeSource.Snapshot.RootPath = filepath.Join(t.TempDir(), "missing")
		assert.Empty(t, trainerMLflowRunWarning(t.Context(), cfg, scan))
		cfg.CodeSource.Snapshot.RootPath = "."
		assert.Contains(t, trainerMLflowRunWarning(t.Context(), cfg, scan), "train.py")
	})

	t.Run("failed listing", func(t *testing.T) {
		repo := newTestRepo(t)
		writeRepoFile(t, repo, "train.py", source)
		cfg := writeTorchRunConfig(t, repo, "")
		scan := newCodeSourceScan(cfg, filepath.Join(repo, "run.yaml"))
		require.True(t, scan.ensureResolved(t.Context()))

		// Without .git, the resolved repo's ls-files fails.
		require.NoError(t, os.Rename(filepath.Join(repo, ".git"), filepath.Join(repo, ".git-off")))
		assert.Empty(t, trainerMLflowRunWarning(t.Context(), cfg, scan))
		require.NoError(t, os.Rename(filepath.Join(repo, ".git-off"), filepath.Join(repo, ".git")))
		assert.Contains(t, trainerMLflowRunWarning(t.Context(), cfg, scan), "train.py")
	})
}

func TestTrainerMLflowRunWarningPinnedCommitIgnoresDocstrings(t *testing.T) {
	repo := newTestRepo(t)
	writeRepoFile(t, repo, "train.py", "import mlflow\nmlflow.start_run(run_id=rid)\n\"\"\"report_to=['mlflow'] would clash.\"\"\"\nargs = TrainingArguments(report_to=[])\ntrainer.train()\n")
	sha := commitAll(t, repo, "fixed")
	cfg := writeTorchRunConfig(t, repo, "  git:\n    commit: "+sha+"\n")

	assert.Empty(t, trainerMLflowRunWarning(t.Context(), cfg, newCodeSourceScan(cfg, filepath.Join(repo, "run.yaml"))))
}
