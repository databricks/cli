package aircmd

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/databricks/cli/cmd/air/internal/airio"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/yamlutil"
	"github.com/databricks/databricks-sdk-go/service/jobs"
	"go.yaml.in/yaml/v4"
)

// na is the placeholder shown for an empty text-table cell, matching the Python CLI.
const na = "N/A"

// orNA returns s, or "N/A" when s is empty, for text-table cells.
func orNA(s string) string {
	if s == "" {
		return na
	}
	return s
}

// hyperlink renders label as a terminal hyperlink to url when out is a rich
// terminal, otherwise it returns label unchanged. This mirrors the Python CLI's
// Rich link markup, which drops the URL on non-terminals (so piped or captured
// output stays plain text).
func hyperlink(ctx context.Context, out io.Writer, label, url string) string {
	if url == "" || !cmdio.SupportsColor(ctx, out) {
		return label
	}
	return cmdio.Hyperlink(url, label)
}

// reformatYAMLForDisplay re-renders a training-config YAML so multi-line strings
// (notably the `command:` field) appear as `|` block literals instead of the
// quoted "\n"-escaped single line they are stored as, which is unreadable. It
// mirrors Python's _reformat_yaml_for_display (cli_display.py); we skip the
// Rich syntax-highlighted panel and only fix the whitespace. On any parse or
// re-encode failure it returns the original content unchanged.
func reformatYAMLForDisplay(content []byte) string {
	var node yaml.Node
	if err := yaml.Unmarshal(content, &node); err != nil {
		return string(content)
	}
	forceLiteralBlockStrings(&node)

	var buf bytes.Buffer
	if err := yamlutil.Encode(&buf, &node); err != nil {
		return string(content)
	}
	return buf.String()
}

// forceLiteralBlockStrings walks a YAML node tree and marks every multi-line
// string scalar for `|` block-literal rendering. The encoder automatically
// falls back to a quoted style when a value can't be represented as a block
// literal (e.g. control characters), so no explicit guard is needed.
func forceLiteralBlockStrings(node *yaml.Node) {
	if node.Kind == yaml.ScalarNode && node.Tag == "!!str" && strings.Contains(node.Value, "\n") {
		node.Style = yaml.LiteralStyle
	}
	for _, child := range node.Content {
		forceLiteralBlockStrings(child)
	}
}

// gpuDisplayNames maps the GPU identifiers returned by the backend to the short
// names we show to users. Unknown identifiers are shown unchanged.
var gpuDisplayNames = map[string]string{
	"h100_80gb":     "H100",
	"a10":           "A10",
	"GPU_1xA10":     "A10",
	"GPU_8xH100":    "H100",
	"GPU_1xH100":    "H100",
	"GPU_8xB300":    "B300",
	"GPU_1xRTX6000": "RTX6000",
}

// isRunning reports whether a run is currently executing (lifecycle RUNNING), as
// opposed to pending, terminal, or state-unknown. Only a running run has a
// meaningful remaining-time estimate.
func isRunning(run *jobs.Run) bool {
	return run.State != nil && run.State.LifeCycleState == jobs.RunLifeCycleStateRunning
}

// runStatus returns the single status word to show for a run. The backend
// reports two values: a lifecycle state (e.g. PENDING, RUNNING) and, once the
// run has finished, a result state (e.g. SUCCESS, FAILED). The result state is
// the more meaningful one, so we prefer it when it is set.
func runStatus(state *jobs.RunState) string {
	if state == nil {
		return "UNKNOWN"
	}
	return statusWord(string(state.LifeCycleState), string(state.ResultState))
}

func displayRunStatus(run *jobs.Run) string {
	status := runStatus(run.State)
	if runAppearsPending(run) {
		return "PENDING"
	}
	return status
}

// displayAirRunStatus reports RUNNING only after an AIR task has appeared with
// a state that shows it started. The Jobs parent can start before that task is
// present in runs/get.
func displayAirRunStatus(run *jobs.Run) string {
	run = defaultTaskRun(run)
	status := displayRunStatus(run)
	if status != "RUNNING" {
		return status
	}
	task := latestTaskAttempt(run)
	if task == nil {
		return "PENDING"
	}
	if !isAirTask(task) {
		if isKnownNonAirTask(task) {
			return status
		}
		return "PENDING"
	}
	if task.State == nil {
		return "PENDING"
	}
	switch task.State.LifeCycleState {
	case jobs.RunLifeCycleStateRunning, jobs.RunLifeCycleStateTerminating,
		jobs.RunLifeCycleStateTerminated:
		return status
	default:
		return "PENDING"
	}
}

// runAppearsPending reports whether a run is pending itself, or running while
// its lead task waits to start. It does not identify why the task is waiting.
// A run that is queued, blocked on an upstream task or waiting to retry at run
// level reports that state instead. A task of a multi-task run carries its own
// state (see taskRun): PENDING while it waits to start, BLOCKED while it waits
// on an upstream task.
func runAppearsPending(run *jobs.Run) bool {
	if run.State == nil || run.State.ResultState != "" {
		return false
	}
	if run.State.LifeCycleState == jobs.RunLifeCycleStatePending {
		return true
	}
	task := leadTask(run)
	if run.State.LifeCycleState != jobs.RunLifeCycleStateRunning || task == nil || task.State == nil {
		return false
	}
	return isWaitingState(task.State.LifeCycleState)
}

// isWaitingState reports whether a task lifecycle state means it has not
// started running yet.
func isWaitingState(s jobs.RunLifeCycleState) bool {
	switch s {
	case jobs.RunLifeCycleStatePending, jobs.RunLifeCycleStateQueued,
		jobs.RunLifeCycleStateWaitingForRetry, jobs.RunLifeCycleStateBlocked:
		return true
	default:
		return false
	}
}

func detailedDisplayRunStatus(run *jobs.Run, statusMessage string) string {
	if run.State != nil && run.State.ResultState == "" && statusMessage != "" {
		return statusMessage
	}
	status := displayAirRunStatus(run)
	if status == "PENDING" {
		return waitingForWorkloadStatus
	}
	return status
}

func terminationReason(run *jobs.Run) *string {
	status := runStatus(run.State)
	// A canceled run gets its reason too: it may have been canceled by another
	// session of the same user, which is otherwise hard to tell apart.
	if status != "FAILED" && status != "TIMEDOUT" && status != "INTERNAL_ERROR" && status != "CANCELED" &&
		status != string(resultStatePreempted) {
		return nil
	}
	if run.Status != nil && run.Status.TerminationDetails != nil {
		if message := strings.TrimSpace(run.Status.TerminationDetails.Message); message != "" {
			return &message
		}
	}
	if run.State != nil {
		if message := strings.TrimSpace(run.State.StateMessage); message != "" {
			return &message
		}
	}
	if task := leadTask(run); task != nil && task.State != nil {
		if message := strings.TrimSpace(task.State.StateMessage); message != "" {
			return &message
		}
	}
	return nil
}

// statusWord picks the status word to show from a run's lifecycle and result
// states: the result state is the more meaningful one, so it wins when set.
func statusWord(lifeCycle, result string) string {
	if result != "" {
		return result
	}
	if lifeCycle != "" {
		return lifeCycle
	}
	return "UNKNOWN"
}

// reportedTiming returns the run's start and end times (epoch milliseconds),
// preferring the last task's window over the run-level times so a retried run
// reports its latest attempt. Mirrors Python's _reported_attempt_timing
// (cli_display.py:78-87).
func reportedTiming(run *jobs.Run) (startMillis, endMillis int64) {
	startMillis, endMillis = run.StartTime, run.EndTime
	if n := len(run.Tasks); n > 0 {
		last := run.Tasks[n-1]
		if last.StartTime > 0 {
			startMillis = last.StartTime
		}
		if last.EndTime > 0 {
			endMillis = last.EndTime
		}
	}
	return startMillis, endMillis
}

// startedAt returns the run's start time as a Python-isoformat string ("+00:00",
// not "Z"; microseconds only when non-zero, cli_entrypoint.py:1899), or nil if it
// hasn't started.
func startedAt(run *jobs.Run) *string {
	startMillis, _ := reportedTiming(run)
	if startMillis == 0 {
		return nil
	}
	s := isoFormat(time.UnixMilli(startMillis))
	return &s
}

// isoFormat renders a time as a Python-style isoformat string in UTC ("+00:00",
// not "Z"; microseconds only when the sub-second part is non-zero), matching
// cli_entrypoint.py:1899.
func isoFormat(t time.Time) string {
	t = t.UTC()
	layout := "2006-01-02T15:04:05-07:00"
	if t.Nanosecond() != 0 {
		layout = "2006-01-02T15:04:05.000000-07:00"
	}
	return t.Format(layout)
}

// submittedDisplay formats the run's start time for the text table as
// "2006-01-02 15:04 UTC", or "N/A" if it hasn't started. Mirrors Python's
// _format_timestamp (cli_display.py); we render in UTC for stable output rather
// than the local zone Python uses.
func submittedDisplay(run *jobs.Run) string {
	startMillis, _ := reportedTiming(run)
	if startMillis == 0 {
		return na
	}
	return time.UnixMilli(startMillis).UTC().Format("2006-01-02 15:04 MST")
}

// durationSeconds returns how long the run has taken, in whole seconds, or nil
// if it has not started. For a finished run this is the elapsed time of the
// reported attempt; for a still-running run it is the time since it started.
func durationSeconds(run *jobs.Run) *int64 {
	startMillis, endMillis := reportedTiming(run)
	if startMillis == 0 {
		return nil
	}
	if endMillis == 0 {
		// Still running: measure against the current time.
		endMillis = time.Now().UnixMilli()
	}
	d := roundMillisToSeconds(endMillis - startMillis)
	return &d
}

// roundMillisToSeconds rounds milliseconds to whole seconds, half to even, to
// match Python's round() (cli_entrypoint.py:1903).
func roundMillisToSeconds(ms int64) int64 {
	return int64(math.RoundToEven(float64(ms) / 1000))
}

// dashboardURL builds {host}/jobs/runs/{id}?o={workspace_id}, matching Python
// (cli_entrypoint.py:1911). The ?o= workspace id deep-links to the right
// workspace on multi-workspace accounts; an unknown (zero) workspace id omits
// it rather than linking to ?o=0.
func dashboardURL(host string, runID, workspaceID int64) string {
	url := fmt.Sprintf("%s/jobs/runs/%d", strings.TrimRight(host, "/"), runID)
	if workspaceID == 0 {
		return url
	}
	return fmt.Sprintf("%s?o=%d", url, workspaceID)
}

func formatDuration(totalSeconds int64) string {
	return airio.FormatDuration(totalSeconds)
}

// latestAttemptNumber is the Jobs attempt index, including preemptions.
func latestAttemptNumber(run *jobs.Run) int {
	if len(run.Tasks) == 0 {
		return 0
	}
	return run.Tasks[len(run.Tasks)-1].AttemptNumber
}

func retryAndPreemptionCounts(run *jobs.Run) (int, int) {
	retries := latestAttemptNumber(run)
	if len(run.Tasks) == 0 {
		if run.State != nil && run.State.ResultState == resultStatePreempted {
			return retries, 1
		}
		return retries, 0
	}
	latest := run.Tasks[len(run.Tasks)-1]
	preemptions := 0
	for _, task := range run.Tasks {
		if task.TaskKey != latest.TaskKey || task.State == nil || task.State.ResultState != resultStatePreempted {
			continue
		}
		preemptions++
		if task.AttemptNumber < latest.AttemptNumber {
			retries--
		}
	}
	return max(0, retries), preemptions
}

// experimentName returns the MLflow experiment name for the run, or nil if there
// isn't one. Experiment names are often stored under a user's home folder (e.g.
// "/Users/me@example.com/my-experiment"); we strip that prefix so users see just
// the experiment name they chose.
func experimentName(run *jobs.Run) *string {
	t := firstTask(run)
	if t == nil {
		return nil
	}
	task := t.GenAiComputeTask
	if task == nil || task.MlflowExperimentName == "" {
		return nil
	}
	name := stripExperimentUserPrefix(task.MlflowExperimentName)
	return &name
}

// stripExperimentUserPrefix removes a leading "/Users/<user>/" from an
// experiment name, leaving the remainder. Names without that prefix are returned
// unchanged.
func stripExperimentUserPrefix(name string) string {
	if !strings.HasPrefix(name, "/Users/") {
		return name
	}
	// Split into ["", "Users", "<user>", "<rest>"]; keep "<rest>".
	parts := strings.SplitN(name, "/", 4)
	if len(parts) == 4 {
		return parts[3]
	}
	return name
}

// acceleratorLabel renders a GPU count and type as "8x H100", "" for none, or
// the count alone ("8x") when the type is unrecognized.
func acceleratorLabel(gpuType string, count int) string {
	if count == 0 {
		return ""
	}
	if name := gpuDisplayName(gpuType); name != "" {
		return fmt.Sprintf("%dx %s", count, name)
	}
	return fmt.Sprintf("%dx", count)
}

// gpuDisplayName returns the friendly name for a GPU identifier, falling back to
// the identifier itself when it is not one we recognize.
func gpuDisplayName(gpuType string) string {
	if name, ok := gpuDisplayNames[gpuType]; ok {
		return name
	}
	return gpuType
}

// maxRetriesSource says where a run's retry limit was read from.
type maxRetriesSource string

const (
	// maxRetriesReported: runs/get returned max_retries on the task.
	maxRetriesReported maxRetriesSource = "reported"
	// maxRetriesConfigured: the run's uploaded config sets max_retries.
	maxRetriesConfigured maxRetriesSource = "configured"
	// maxRetriesCLIDefault: the config leaves max_retries unset, and the CLI
	// submitted its default.
	maxRetriesCLIDefault maxRetriesSource = "cli_default"
)

// runMaxRetries is a run's retry limit and where it came from. Limit -1 means
// unlimited.
type runMaxRetries struct {
	Limit  int              `json:"limit"`
	Source maxRetriesSource `json:"source"`
}

// resolveMaxRetries returns the retry limit of the run's latest task, or nil
// when it can't be known. configRaw is the run's training config as uploaded
// (nil when it was not found or could not be downloaded).
//
// runs/get omits max_retries on task runs, and the SDK decodes the missing field
// as 0, so a value is trusted only when the response actually carried the key.
// Otherwise the limit is read from the config, and only for one-time submit
// runs: a job run (for example a bundle deployed with `air convert-to-dabs`)
// takes its retries from the job settings, which the config doesn't track. When
// the config leaves the key unset, the CLI default is assumed only for
// ai_runtime_task runs, because every CLI that submits that task type sends 3
// (runsubmit.go always sends max_retries). Legacy gen_ai_compute_task runs may
// predate the Python CLI's switch from 0 to 3, so their unset limit is unknown.
func resolveMaxRetries(run *jobs.Run, configRaw []byte) *runMaxRetries {
	if n, ok := reportedMaxRetries(run); ok {
		return &runMaxRetries{Limit: n, Source: maxRetriesReported}
	}
	if run.RunType != jobs.RunTypeSubmitRun {
		return nil
	}
	n, set, ok := configMaxRetries(configRaw)
	switch {
	case !ok:
		return nil
	case set:
		return &runMaxRetries{Limit: n, Source: maxRetriesConfigured}
	case aiRuntimeTaskOf(run) != nil:
		return &runMaxRetries{Limit: defaultMaxRetries, Source: maxRetriesCLIDefault}
	default:
		return nil
	}
}

// maxRetriesDisplay renders a retry limit for the text view: "N/A" when it is
// unknown, "unlimited" for -1, and a "(CLI default)" note when the config left
// it unset.
func maxRetriesDisplay(m *runMaxRetries) string {
	if m == nil {
		return na
	}
	s := strconv.Itoa(m.Limit)
	if m.Limit < 0 {
		s = "unlimited"
	}
	if m.Source == maxRetriesCLIDefault {
		s += " (CLI default)"
	}
	return s
}

// reportedMaxRetries returns the latest task's max_retries if the runs/get
// response carried the key. The SDK records a decoded zero value in
// ForceSendFields, which tells an explicit 0 apart from a missing field.
func reportedMaxRetries(run *jobs.Run) (int, bool) {
	if len(run.Tasks) == 0 {
		return 0, false
	}
	t := run.Tasks[len(run.Tasks)-1]
	if t.MaxRetries == 0 && !slices.Contains(t.ForceSendFields, "MaxRetries") {
		return 0, false
	}
	return t.MaxRetries, true
}

// configMaxRetries reads max_retries from a run's config YAML: the value, whether
// the key is set, and whether the config parsed at all. It decodes only that
// key so configs written by other CLI versions still parse.
func configMaxRetries(raw []byte) (n int, set, ok bool) {
	if len(raw) == 0 {
		return 0, false, false
	}
	var cfg struct {
		MaxRetries *int `yaml:"max_retries"`
	}
	if err := yaml.Unmarshal(raw, &cfg); err != nil {
		return 0, false, false
	}
	if cfg.MaxRetries == nil {
		return 0, false, true
	}
	return *cfg.MaxRetries, true, true
}
