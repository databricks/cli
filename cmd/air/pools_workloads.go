package aircmd

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/cli/libs/textutil"
	"github.com/spf13/cobra"
)

// pendingState is the state of a workload waiting in the pool's queue.
const pendingState = "TRAINING_WORKFLOW_STATE_PENDING"

// workloadsMaxPages (about 2,000 rows at the server's default page size) and
// workloadsMaxRestarts bound the paging of one pool; past either the result is
// marked incomplete.
const (
	workloadsMaxPages    = 80
	workloadsMaxRestarts = 2
)

// apiID decodes an id that the REST gateway may send either as a JSON string
// or, for an int64 field such as a job run id, as a number.
type apiID string

func (s *apiID) UnmarshalJSON(b []byte) error {
	if len(b) > 0 && b[0] == '"' {
		return json.Unmarshal(b, (*string)(s))
	}
	if string(b) != "null" {
		*s = apiID(b)
	}
	return nil
}

// listAcceleratorPoolWorkloadsResponse is one page of the workloads call. Its
// rows are TrainingWorkflows, as in the index `air list` reads.
type listAcceleratorPoolWorkloadsResponse struct {
	Workloads     []aiTrainingWorkflow `json:"accelerator_pool_workloads"`
	NextPageToken string               `json:"next_page_token"`
}

// workloadKey identifies a row across pages. The rows carry no id of their
// own, so a row is the same only when all of these match.
type workloadKey struct {
	jobRunID, taskRunID, notebookID, creator, submitTime string
}

func keyOf(w aiTrainingWorkflow) (workloadKey, bool) {
	k := workloadKey{
		jobRunID:   w.JobRunID.String(),
		taskRunID:  string(w.TaskRunID),
		notebookID: string(w.NotebookID),
		submitTime: string(w.SubmitTime),
	}
	if w.Metadata != nil {
		k.creator = w.Metadata.CreatorName
	}
	return k, k != workloadKey{}
}

func workflowState(w aiTrainingWorkflow) string {
	if w.Status == nil {
		return ""
	}
	return w.Status.State
}

// displayWorkflowState names a TrainingWorkflow state as `air list` names the
// run states it shows. A state added later is shown without its prefix.
func displayWorkflowState(state string) string {
	switch state {
	case "TRAINING_WORKFLOW_STATE_PENDING_SENT":
		return "STARTING"
	case "TRAINING_WORKFLOW_STATE_TERMINATION_REQUESTED", "TRAINING_WORKFLOW_STATE_TERMINATION_SENT":
		return "TERMINATING"
	case "", "TRAINING_WORKFLOW_STATE_UNSPECIFIED":
		return "UNKNOWN"
	}
	return strings.TrimPrefix(state, "TRAINING_WORKFLOW_STATE_")
}

// poolWorkloads is the fully paged answer of the workloads call for one pool.
type poolWorkloads struct {
	Workloads []aiTrainingWorkflow
	// MoreNotShown is set when paging stopped before the last page.
	MoreNotShown bool
}

// poolWorkloadsData is the `air pools get POOL_ID` payload when the workload
// view is on: the fields of poolDetailData, then the workloads.
type poolWorkloadsData struct {
	poolDetailData
	// The counts are null unless every workload was read.
	TotalWorkloads     *int64            `json:"total_workloads"`
	QueuedWorkloads    *int64            `json:"queued_workloads"`
	MoreNotShown       bool              `json:"more_not_shown"`
	WorkloadsErrorCode string            `json:"workloads_error_code,omitempty"`
	WorkloadsError     string            `json:"workloads_error,omitempty"`
	Workloads          []poolWorkloadRow `json:"workloads"`
	// viewOff marks a pool shown without the workload view: summary only.
	viewOff bool
}

type poolWorkloadRow struct {
	State        string  `json:"state"`
	Priority     string  `json:"priority"`
	Accelerators int64   `json:"accelerators"`
	Owner        string  `json:"owner"`
	JobRunID     string  `json:"job_run_id,omitempty"`
	TaskRunID    string  `json:"task_run_id,omitempty"`
	NotebookID   string  `json:"notebook_id,omitempty"`
	SubmitTime   *string `json:"submit_time"`
	StartTime    *string `json:"start_time,omitempty"`
	RunPageURL   string  `json:"run_page_url,omitempty"`
	MLflowExpID  string  `json:"mlflow_experiment_id,omitempty"`
	MLflowRunID  string  `json:"mlflow_run_id,omitempty"`
	submitTimeMs int64
	startTimeMs  int64
}

// mlflowIDs are the row's MLflow experiment and run, or nil without both.
func (r poolWorkloadRow) mlflowIDs() *mlflowIdentifiers {
	if r.MLflowExpID == "" || r.MLflowRunID == "" {
		return nil
	}
	return &mlflowIdentifiers{ExperimentID: r.MLflowExpID, RunID: r.MLflowRunID}
}

// mlflowLabel names the row's MLflow run as `air list` does when the run has
// no name: by its id, cut to the column.
func (r poolWorkloadRow) mlflowLabel() string {
	if ids := r.mlflowIDs(); ids != nil {
		return mlflowRunLabel("", ids.RunID, poolMLflowWidth)
	}
	return "-"
}

// poolMLflowWidth is how much of an MLflow run id the MLFLOW column shows.
const poolMLflowWidth = 12

// started is when the row started running on the pool, in the form `air list`
// shows a run's start.
func (r poolWorkloadRow) started() listRow { return listRow{StartedAt: r.StartTime} }

// poolsNow is the clock a start's age is measured against.
var poolsNow = time.Now

// startedText is the STARTED cell: the start time, in `air list`'s short form
// when compact, and how long ago; "-" while the row waits or without a start
// time.
func (r poolWorkloadRow) startedText(compact bool) string {
	if r.State == displayWorkflowState(pendingState) || r.startTimeMs == 0 {
		return "-"
	}
	at := startedDisplay(r.started())
	if compact {
		at = startedCompact(r.started())
	}
	age := max(roundMillisToSeconds(poolsNow().UnixMilli()-r.startTimeMs), 0)
	return at + " (" + ageText(age) + " ago)"
}

// ageText shortens `air list`'s duration to its two largest units, without
// seconds: "<1m" under a minute, and days past a day.
func ageText(seconds int64) string {
	const day = 24 * 3600
	switch {
	case seconds < 60:
		return "<1m"
	case seconds >= day:
		days, hours := seconds/day, seconds%day/3600
		if hours == 0 {
			return fmt.Sprintf("%dd", days)
		}
		return fmt.Sprintf("%dd %dh", days, hours)
	}
	return formatDuration(seconds - seconds%60)
}

// poolWorkloadsListData is the `air pools get` payload with no argument when
// the workload view is on.
type poolWorkloadsListData struct {
	Pools []poolWorkloadsData `json:"pools"`
}

// workloads pages the workloads call of one pool to the end. The server may
// restart paging from the first page, possibly a call before the CLI can tell.
// So a page that repeats a row of this pass, or a next token this pass
// already followed, starts a new pass from the first page, and only the last
// pass is kept.
func (p *poolsClient) workloads(ctx context.Context, id string) (poolWorkloads, error) {
	var out poolWorkloads
	// Not sent through call: this route exists only under the accelerator-pools
	// path, so there is no legacy path to repeat it on.
	path := poolsAPIPath + "/" + url.PathEscape(id) + "/workloads"
	var pass []aiTrainingWorkflow
	seenRows, seenTokens := map[workloadKey]bool{}, map[string]bool{}
	restarts := 0
	pageToken := ""
	// The cap bounds every call of the pool, restarts included.
	for range workloadsMaxPages {
		// No page_size: the server picks it.
		var query map[string]any
		if pageToken != "" {
			query = map[string]any{"page_token": pageToken}
		}
		var resp listAcceleratorPoolWorkloadsResponse
		if err := p.api.Do(ctx, http.MethodGet, path, p.headers, nil, query, &resp); err != nil {
			return poolWorkloads{}, err
		}
		next := resp.NextPageToken
		if seenTokens[next] || slices.ContainsFunc(resp.Workloads, func(w aiTrainingWorkflow) bool {
			k, ok := keyOf(w)
			return ok && seenRows[k]
		}) {
			if restarts == workloadsMaxRestarts {
				break
			}
			restarts++
			pass = nil
			clear(seenRows)
			clear(seenTokens)
			pageToken = ""
			continue
		}
		pass = append(pass, resp.Workloads...)
		for _, w := range resp.Workloads {
			if k, ok := keyOf(w); ok {
				seenRows[k] = true
			}
		}
		// A page may be empty while more remain, so only the token ends the loop.
		if next == "" {
			out.Workloads = pass
			return out, nil
		}
		seenTokens[next] = true
		pageToken = next
	}
	out.Workloads = pass
	out.MoreNotShown = true
	return out, nil
}

// poolWorkloadsFrom combines a pool's summary with its workloads. The CLI
// moves the PENDING rows below the others, keeping the order received, which
// is the queue order; it never reorders them.
func poolWorkloadsFrom(detail poolDetailData, pw poolWorkloads) poolWorkloadsData {
	data := poolWorkloadsData{
		poolDetailData: detail,
		MoreNotShown:   pw.MoreNotShown,
		Workloads:      make([]poolWorkloadRow, 0, len(pw.Workloads)),
	}
	var queued []poolWorkloadRow
	for _, w := range pw.Workloads {
		row := poolWorkloadRowFrom(w)
		if workflowState(w) != pendingState {
			data.Workloads = append(data.Workloads, row)
			continue
		}
		queued = append(queued, row)
	}
	data.Workloads = append(data.Workloads, queued...)
	// A truncated list would understate both counts.
	if !pw.MoreNotShown {
		total, queuedCount := int64(len(data.Workloads)), int64(len(queued))
		data.TotalWorkloads, data.QueuedWorkloads = &total, &queuedCount
	}
	return data
}

func poolWorkloadRowFrom(w aiTrainingWorkflow) poolWorkloadRow {
	row := poolWorkloadRow{
		State:      displayWorkflowState(workflowState(w)),
		JobRunID:   w.JobRunID.String(),
		TaskRunID:  string(w.TaskRunID),
		NotebookID: string(w.NotebookID),
	}
	if w.Metadata != nil {
		row.Owner = w.Metadata.CreatorName
	}
	if w.Spec != nil {
		row.Priority = w.Spec.PriorityClass
		if w.Spec.Compute != nil {
			row.Accelerators = int64(w.Spec.Compute.AcceleratorCount)
		}
	}
	if w.Status != nil && w.Status.Job != nil {
		row.RunPageURL = w.Status.Job.RunPageURL
	}
	if w.Status != nil && w.Status.Mlflow != nil {
		row.MLflowExpID, row.MLflowRunID = w.Status.Mlflow.ExperimentID, w.Status.Mlflow.RunID
	}
	if ms := parseSubmitTimeMs(w.SubmitTime); ms != 0 {
		iso := isoFormat(time.UnixMilli(ms))
		row.SubmitTime, row.submitTimeMs = &iso, ms
	}
	if w.Status != nil {
		if ms := parseSubmitTimeMs(w.Status.StartTime); ms != 0 {
			iso := isoFormat(time.UnixMilli(ms))
			row.StartTime, row.startTimeMs = &iso, ms
		}
	}
	return row
}

// showPoolWorkloads prints the workload view. A named pool keeps the payload of
// a single pool, as before the view. In a terminal with color the view is the
// interactive table, which r reloads with reload.
func showPoolWorkloads(ctx context.Context, cmd *cobra.Command, named bool, pools []poolWorkloadsData, reload func(context.Context) ([]poolWorkloadsData, error)) error {
	if root.OutputType(cmd) != flags.OutputText {
		if named {
			return renderEnvelope(ctx, pools[0])
		}
		return renderEnvelope(ctx, poolWorkloadsListData{Pools: pools})
	}
	out := cmd.OutOrStdout()
	if r, color := cmdio.NewRenderer(ctx, out); showsPoolsTable(ctx, color, reload) {
		return runPoolsTable(ctx, cmd, r, pools, reload)
	}
	renderPoolWorkloads(out, pools)
	return nil
}

// showsPoolsTable reports whether the view is the interactive table rather
// than printed: as for `air list`, on a color terminal that can page, and only
// for a caller that has a reload to give it.
func showsPoolsTable(ctx context.Context, color bool, reload func(context.Context) ([]poolWorkloadsData, error)) bool {
	return reload != nil && color && cmdio.IsPagerSupported(ctx)
}

// poolSummaryHeader and poolSummaryCells are the summary line of a pool, in the
// printed view and in the interactive table's heading.
var poolSummaryHeader = []string{"POOL", "TYPE", "RESERVED", "USED", "IDLE", "QUEUED"}

func poolSummaryCells(p poolWorkloadsData) []string {
	return []string{
		orNA(p.ID), orNA(p.AcceleratorType), strconv.FormatInt(p.ReservedAccelerators, 10),
		countCell(p.UsedAccelerators), countCell(p.IdleAccelerators), countCell(p.QueuedWorkloads),
	}
}

// poolNoteText is what both views say in place of a pool's rows, or above them
// when not all are shown; "" for none.
func poolNoteText(p poolWorkloadsData) string {
	switch {
	case p.viewOff:
		return "Workloads are not available for this GPU Pool yet."
	case p.WorkloadsError != "":
		return p.WorkloadsError
	case p.MoreNotShown:
		return "Not all workloads are shown."
	}
	return ""
}

// renderPoolWorkloads prints each pool as a summary line followed by its
// workload rows.
func renderPoolWorkloads(out io.Writer, pools []poolWorkloadsData) {
	// With the view off everywhere there are no workloads: one summary table.
	if !slices.ContainsFunc(pools, func(p poolWorkloadsData) bool { return !p.viewOff }) {
		rows := [][]string{poolSummaryHeader}
		for _, p := range pools {
			rows = append(rows, poolSummaryCells(p))
		}
		writeColumns(out, rows)
		return
	}
	for i, p := range pools {
		if i > 0 {
			fmt.Fprintln(out)
		}
		writeColumns(out, [][]string{poolSummaryHeader, poolSummaryCells(p)})
		fmt.Fprintln(out)

		if note := poolNoteText(p); note != "" {
			fmt.Fprintln(out, note)
			if !p.MoreNotShown {
				continue
			}
		} else if len(p.Workloads) == 0 {
			fmt.Fprintln(out, "No running or queued workloads.")
			continue
		}
		rows := [][]string{{"RUN", "KIND", "OWNER", "PRIORITY", "GPUS", "STATE", "STARTED", "MLFLOW"}}
		for _, w := range p.Workloads {
			run, kind := workloadRun(w)
			rows = append(rows, []string{
				run, kind, orDash(w.Owner), orDash(w.Priority),
				strconv.FormatInt(w.Accelerators, 10), w.State, w.startedText(false), w.mlflowLabel(),
			})
		}
		writeColumns(out, rows)
	}
}

// workloadRun names a workload by its job run or notebook.
func workloadRun(w poolWorkloadRow) (run, kind string) {
	switch {
	case w.JobRunID != "":
		return w.JobRunID, "job"
	case w.NotebookID != "":
		return w.NotebookID, "notebook"
	}
	return "-", "-"
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

// countCell renders an optional number of the workload view, showing "-" when
// it is unknown.
func countCell(v *int64) string {
	if v == nil {
		return "-"
	}
	return strconv.FormatInt(*v, 10)
}

// writeColumns prints rows as left-aligned columns. Cells are server-supplied,
// so control characters are escaped, and lines carry no trailing padding.
func writeColumns(out io.Writer, rows [][]string) {
	var sb strings.Builder
	tw := tabwriter.NewWriter(&sb, 0, 0, 2, ' ', 0)
	for _, row := range rows {
		cells := make([]string, len(row))
		for i, cell := range row {
			cells[i] = textutil.EscapeControlOneLine(cell)
		}
		fmt.Fprintln(tw, strings.Join(cells, "\t"))
	}
	tw.Flush()
	for line := range strings.Lines(sb.String()) {
		fmt.Fprintln(out, strings.TrimRight(line, " \n"))
	}
}
