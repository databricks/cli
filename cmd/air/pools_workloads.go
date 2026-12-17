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
	"github.com/databricks/cli/libs/flags"
	"github.com/spf13/cobra"
)

// pendingState is the state of a workload waiting in the pool's queue. The
// others (STARTING, RUNNING, TERMINATING, or ones added later) are shown as
// received.
const pendingState = "PENDING"

const workloadsPageSize = 100

// workloadsMaxPages (2,000 rows) and workloadsMaxRestarts bound the paging of
// one pool; past either the result is marked incomplete.
const (
	workloadsMaxPages    = 20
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

// apiTime decodes a timestamp: RFC 3339 per proto3 JSON, or epoch millis as
// some gateways send. A value it cannot read is dropped rather than failing the
// whole answer.
type apiTime struct{ time.Time }

func (t *apiTime) UnmarshalJSON(b []byte) error {
	s := strings.Trim(string(b), `"`)
	if s == "" || s == "null" {
		return nil
	}
	if ms, err := strconv.ParseInt(s, 10, 64); err == nil {
		t.Time = time.UnixMilli(ms)
	} else if v, err := time.Parse(time.RFC3339Nano, s); err == nil {
		t.Time = v
	}
	return nil
}

// The wire structs below mirror the JSON of the workloads call
// (ListAcceleratorPoolWorkloads).
type listAcceleratorPoolWorkloadsResponse struct {
	Workloads     []acceleratorPoolWorkload `json:"accelerator_pool_workloads"`
	NextPageToken string                    `json:"next_page_token"`
}

type acceleratorPoolWorkload struct {
	WorkloadID       string   `json:"workload_id"`
	State            string   `json:"state"`
	Priority         string   `json:"priority"`
	AcceleratorCount apiInt64 `json:"accelerator_count"`
	CreatorEmail     string   `json:"creator_email"`
	JobID            apiID    `json:"job_id"`
	JobRunID         apiID    `json:"job_run_id"`
	NotebookID       apiID    `json:"notebook_id"`
	CreateTime       apiTime  `json:"create_time"`
	StartTime        apiTime  `json:"start_time"`
	Message          string   `json:"message"`
}

// poolWorkloads is the fully paged answer of the workloads call for one pool.
type poolWorkloads struct {
	Workloads []acceleratorPoolWorkload
	// MoreNotShown is set when paging stopped before the last page.
	MoreNotShown bool
	// QueueOrdered says the PENDING rows arrive in the order the scheduler tries
	// them, so they get positions.
	QueueOrdered bool
}

// poolWorkloadsData is the `air pools get POOL_ID` payload when the workload
// view is on: the fields of poolDetailData, then the workloads.
type poolWorkloadsData struct {
	poolDetailData
	// The counts are null when WorkloadsError is set.
	TotalWorkloads  *int64            `json:"total_workloads"`
	QueuedWorkloads *int64            `json:"queued_workloads"`
	MoreNotShown    bool              `json:"more_not_shown"`
	WorkloadsError  string            `json:"workloads_error,omitempty"`
	Workloads       []poolWorkloadRow `json:"workloads"`
}

type poolWorkloadRow struct {
	Position     *int64  `json:"position"`
	WorkloadID   string  `json:"workload_id"`
	State        string  `json:"state"`
	Priority     string  `json:"priority"`
	Accelerators int64   `json:"accelerators"`
	Owner        string  `json:"owner"`
	JobID        string  `json:"job_id,omitempty"`
	JobRunID     string  `json:"job_run_id,omitempty"`
	NotebookID   string  `json:"notebook_id,omitempty"`
	CreateTime   *string `json:"create_time"`
	StartTime    *string `json:"start_time"`
	Message      string  `json:"message,omitempty"`
}

// poolWorkloadsListData is the `air pools get` payload with no argument when
// the workload view is on.
type poolWorkloadsListData struct {
	Pools []poolWorkloadsData `json:"pools"`
}

// workloads pages the workloads call of one pool to the end. The server may
// restart paging from the first page, possibly a call before the CLI can tell.
// So a page that repeats a workload of this pass, or a next token this pass
// already followed, starts a new pass from the first page, and only the last
// pass is kept.
func (p *poolsClient) workloads(ctx context.Context, id string) (poolWorkloads, error) {
	// The server sends no signal yet whether the pool reports its queue order.
	out := poolWorkloads{QueueOrdered: true}
	// Not sent through call: this route exists only under the accelerator-pools
	// path, so there is no legacy path to repeat it on.
	path := poolsAPIPath + "/" + url.PathEscape(id) + "/workloads"
	var pass []acceleratorPoolWorkload
	seenIDs, seenTokens := map[string]bool{}, map[string]bool{}
	restarts := 0
	pageToken := ""
	// The cap bounds every call of the pool, restarts included.
	for range workloadsMaxPages {
		query := map[string]any{"page_size": workloadsPageSize}
		if pageToken != "" {
			query["page_token"] = pageToken
		}
		var resp listAcceleratorPoolWorkloadsResponse
		if err := p.api.Do(ctx, http.MethodGet, path, p.headers, nil, query, &resp); err != nil {
			return poolWorkloads{}, err
		}
		next := resp.NextPageToken
		if seenTokens[next] || slices.ContainsFunc(resp.Workloads, func(w acceleratorPoolWorkload) bool { return seenIDs[w.WorkloadID] }) {
			if restarts == workloadsMaxRestarts {
				break
			}
			restarts++
			pass = nil
			clear(seenIDs)
			clear(seenTokens)
			pageToken = ""
			continue
		}
		pass = append(pass, resp.Workloads...)
		for _, w := range resp.Workloads {
			if w.WorkloadID != "" {
				seenIDs[w.WorkloadID] = true
			}
		}
		// A page may be empty while more remain, so only the token ends the loop.
		if next == "" {
			out.Workloads = dedupWorkloads(pass)
			return out, nil
		}
		seenTokens[next] = true
		pageToken = next
	}
	out.Workloads = dedupWorkloads(pass)
	out.MoreNotShown = true
	return out, nil
}

// dedupWorkloads keeps each workload id at its last occurrence, in case one
// pass of the server lists a workload twice.
func dedupWorkloads(ws []acceleratorPoolWorkload) []acceleratorPoolWorkload {
	last := make(map[string]int, len(ws))
	for i, w := range ws {
		if w.WorkloadID != "" {
			last[w.WorkloadID] = i
		}
	}
	out := make([]acceleratorPoolWorkload, 0, len(ws))
	for i, w := range ws {
		if w.WorkloadID == "" || last[w.WorkloadID] == i {
			out = append(out, w)
		}
	}
	return out
}

// poolWorkloadsFrom combines a pool's summary with its workloads. The CLI
// moves the PENDING rows below the others and, where the queue is ordered,
// numbers them in the order received; it never reorders them.
func poolWorkloadsFrom(detail poolDetailData, pw poolWorkloads) poolWorkloadsData {
	data := poolWorkloadsData{
		poolDetailData: detail,
		MoreNotShown:   pw.MoreNotShown,
		Workloads:      make([]poolWorkloadRow, 0, len(pw.Workloads)),
	}
	var queued []poolWorkloadRow
	for _, w := range pw.Workloads {
		row := poolWorkloadRowFrom(w)
		if w.State != pendingState {
			data.Workloads = append(data.Workloads, row)
			continue
		}
		if pw.QueueOrdered {
			position := int64(len(queued) + 1)
			row.Position = &position
		}
		queued = append(queued, row)
	}
	data.Workloads = append(data.Workloads, queued...)
	// When MoreNotShown the counts are of the rows shown.
	total, queuedCount := int64(len(data.Workloads)), int64(len(queued))
	data.TotalWorkloads, data.QueuedWorkloads = &total, &queuedCount
	return data
}

func poolWorkloadRowFrom(w acceleratorPoolWorkload) poolWorkloadRow {
	return poolWorkloadRow{
		WorkloadID:   w.WorkloadID,
		State:        w.State,
		Priority:     w.Priority,
		Accelerators: int64(w.AcceleratorCount),
		Owner:        w.CreatorEmail,
		JobID:        string(w.JobID),
		JobRunID:     string(w.JobRunID),
		NotebookID:   string(w.NotebookID),
		CreateTime:   isoTime(w.CreateTime),
		StartTime:    isoTime(w.StartTime),
		Message:      w.Message,
	}
}

func isoTime(t apiTime) *string {
	if t.IsZero() {
		return nil
	}
	s := isoFormat(t.Time)
	return &s
}

// showPoolWorkloads prints the workload view. A named pool keeps the payload of
// a single pool, as before the view.
func showPoolWorkloads(ctx context.Context, cmd *cobra.Command, named bool, pools []poolWorkloadsData) error {
	if root.OutputType(cmd) != flags.OutputText {
		if named {
			return renderEnvelope(ctx, pools[0])
		}
		return renderEnvelope(ctx, poolWorkloadsListData{Pools: pools})
	}
	renderPoolWorkloads(cmd.OutOrStdout(), pools)
	return nil
}

// renderPoolWorkloads prints each pool as a summary line followed by its
// workload rows.
func renderPoolWorkloads(out io.Writer, pools []poolWorkloadsData) {
	for i, p := range pools {
		if i > 0 {
			fmt.Fprintln(out)
		}
		writeColumns(out, [][]string{
			{"POOL", "TYPE", "RESERVED", "USED", "IDLE", "QUEUED"},
			{
				orNA(p.ID), orNA(p.AcceleratorType), strconv.FormatInt(p.ReservedAccelerators, 10),
				countCell(p.UsedAccelerators), countCell(p.IdleAccelerators), countCell(p.QueuedWorkloads),
			},
		})
		fmt.Fprintln(out)

		switch {
		case p.WorkloadsError != "":
			fmt.Fprintln(out, p.WorkloadsError)
			continue
		case p.MoreNotShown:
			fmt.Fprintln(out, "Not all workloads are shown: the counts are of the rows below.")
		case len(p.Workloads) == 0:
			fmt.Fprintln(out, "No running or queued workloads.")
			continue
		}
		rows := [][]string{{"POS", "RUN", "KIND", "OWNER", "PRIORITY", "GPUS", "STATE", "SUBMITTED", "MESSAGE"}}
		for _, w := range p.Workloads {
			run, kind := workloadRun(w)
			rows = append(rows, []string{
				countCell(w.Position), run, kind, orDash(w.Owner), orDash(w.Priority),
				strconv.FormatInt(w.Accelerators, 10), w.State, submittedCell(w.CreateTime), w.Message,
			})
		}
		writeColumns(out, rows)
	}
}

// workloadRun names a workload by what the user submitted, falling back to the
// workload id when it is neither a job nor a notebook.
func workloadRun(w poolWorkloadRow) (run, kind string) {
	switch {
	case w.JobRunID != "":
		return w.JobRunID, "job"
	case w.NotebookID != "":
		return w.NotebookID, "notebook"
	case w.JobID != "":
		return w.JobID, "job"
	}
	return orNA(w.WorkloadID), "-"
}

func submittedCell(iso *string) string {
	if iso == nil {
		return "-"
	}
	t, err := time.Parse(time.RFC3339Nano, *iso)
	if err != nil {
		return "-"
	}
	return t.UTC().Format("2006-01-02 15:04 MST")
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

// countCell renders an optional number of the workload view, showing "-" when
// it does not apply (the position of a running workload) or is unknown.
func countCell(v *int64) string {
	if v == nil {
		return "-"
	}
	return strconv.FormatInt(*v, 10)
}

// writeColumns prints rows as left-aligned columns. Cells are server-supplied,
// so control characters are stripped, and lines carry no trailing padding.
func writeColumns(out io.Writer, rows [][]string) {
	var sb strings.Builder
	tw := tabwriter.NewWriter(&sb, 0, 0, 2, ' ', 0)
	for _, row := range rows {
		cells := make([]string, len(row))
		for i, cell := range row {
			cells[i] = stripControl(cell)
		}
		fmt.Fprintln(tw, strings.Join(cells, "\t"))
	}
	tw.Flush()
	for line := range strings.Lines(sb.String()) {
		fmt.Fprintln(out, strings.TrimRight(line, " \n"))
	}
}
