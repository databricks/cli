package aircmd

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"sync"

	"github.com/databricks/cli/libs/log"
)

// From this AI environment version on, transformers defaults report_to to
// "none"; before it (transformers 4.x), the default "all" includes MLflow.
const firstAIVersionWithoutDefaultMLflowReporting = 6

// Patterns for the Trainer MLflow check. Each matches one line; the leading
// [^#]* skips commented-out code.
const (
	// mlflow.start_run with a run ID: run_id= in any position, or a first
	// positional argument (one that isn't a keyword argument such as nested=True).
	startRunWithRunIDPattern = `^[^#]*mlflow\.start_run[[:space:]]*\((([^)]*,)?[[:space:]]*run_id[[:space:]]*=|[[:space:]]*[^)[:space:]][^=,)]*[,)])`
	// Code that removes MLFLOW_RUN_ID, after which the Trainer doesn't start the run.
	mlflowRunIDClearedPattern   = `^[^#]*(\.pop[[:space:]]*\([[:space:]]*["']MLFLOW_RUN_ID|del[[:space:]]+os\.environ[[:space:]]*\[[[:space:]]*["']MLFLOW_RUN_ID|unsetenv[[:space:]]*\([[:space:]]*["']MLFLOW_RUN_ID)`
	trainCallPattern            = `^[^#]*\.train[[:space:]]*\(`
	reportToPattern             = `^[^#]*report_to[[:space:]]*=`
	trainerReportsMLflowPattern = `^[^#]*report_to[[:space:]]*=[^#]*(mlflow|["']all["'])`
	// A Hugging Face Trainer constructed: Trainer(, Seq2SeqTrainer( or an
	// all-caps prefix such as SFTTrainer(, but not Ray's TorchTrainer(.
	hfTrainerPattern = `^[^#]*(^|[^[:alnum:]_])([A-Z0-9]*|Seq2Seq)Trainer[[:space:]]*\(`
)

var trainerMLflowRes = sync.OnceValue(func() map[string]*regexp.Regexp {
	res := map[string]*regexp.Regexp{}
	for _, p := range []string{startRunWithRunIDPattern, mlflowRunIDClearedPattern, trainCallPattern, reportToPattern, trainerReportsMLflowPattern, hfTrainerPattern} {
		res[p] = regexp.MustCompile(p)
	}
	return res
})

// trainerMLflowRunWarning returns a warning when a code_source file passes a run
// ID to mlflow.start_run() before training a Hugging Face Trainer that reports to
// MLflow, or "". A bare mlflow.start_run() resumes the AI Runtime run and removes
// MLFLOW_RUN_ID, but with a run ID passed in, MLFLOW_RUN_ID stays set, so the
// Trainer's MLflowCallback starts that run again and the job fails when training
// begins, after it has waited for a GPU.
func trainerMLflowRunWarning(ctx context.Context, cfg *runConfig, configPath string) string {
	repoPath, plan, ok := resolveCodeSource(ctx, cfg, configPath)
	if !ok {
		return ""
	}
	defaultReportsMLflow := aiVersionReportsMLflowByDefault(ctx, cfg)
	file, err := findPyFile(ctx, repoPath, plan, []string{startRunWithRunIDPattern}, func(lines []string) bool {
		return trainerMLflowConflict(lines, defaultReportsMLflow)
	})
	if err != nil {
		log.Debugf(ctx, "air: skipping Trainer MLflow check: %v", err)
		return ""
	}
	if file == "" {
		return ""
	}
	return fmt.Sprintf(`Warning: %s passes a run ID to mlflow.start_run() and has a Hugging Face Trainer report to MLflow. With a run ID passed in, MLFLOW_RUN_ID stays set, so the Trainer also starts that run and the job fails when training begins with "Run ... is already active". Call mlflow.start_run() without a run ID; it resumes the AI Runtime run and the Trainer logs into it.`, file)
}

// trainerMLflowConflict reports whether lines pass a run ID to mlflow.start_run()
// while MLFLOW_RUN_ID is still set and then train a Trainer that reports to
// MLflow. defaultReportsMLflow is whether a Trainer without report_to reports to
// MLflow, as it does on transformers 4.x.
func trainerMLflowConflict(lines []string, defaultReportsMLflow bool) bool {
	res := trainerMLflowRes()
	if firstMatchingLine(lines, res[mlflowRunIDClearedPattern], 0) >= 0 {
		return false
	}
	start := firstMatchingLine(lines, res[startRunWithRunIDPattern], 0)
	if start < 0 || firstMatchingLine(lines, res[trainCallPattern], start) < 0 {
		return false
	}
	if firstMatchingLine(lines, res[trainerReportsMLflowPattern], 0) >= 0 {
		return true
	}
	return defaultReportsMLflow &&
		firstMatchingLine(lines, res[hfTrainerPattern], 0) >= 0 &&
		firstMatchingLine(lines, res[reportToPattern], 0) < 0
}

// aiVersionReportsMLflowByDefault reports whether the run's environment is an AI
// environment whose transformers has report_to default to MLflow. Other
// environments install transformers themselves, at a version the check can't know.
func aiVersionReportsMLflowByDefault(ctx context.Context, cfg *runConfig) bool {
	if cfg.Environment != nil && cfg.Environment.UnityCatalogImage != "" {
		return false
	}
	cfgVersion, _ := cfg.runtimeVersion()
	version, ok := strings.CutPrefix(strings.ToLower(dlRuntimeImage(ctx, cfgVersion)), databricksAIPrefix)
	if !ok {
		return false
	}
	major, err := strconv.Atoi(version)
	return err == nil && major < firstAIVersionWithoutDefaultMLflowReporting
}
