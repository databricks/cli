package aircmd

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"text/tabwriter"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/flags"
	"github.com/spf13/cobra"
)

// allPoolsID, sent in place of a pool id, asks the workloads call for every
// GPU Pool the caller may use. The backend reserves it, so no pool has this id.
const allPoolsID = "-"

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

// The wire structs below mirror the JSON of the workloads call
// (ListAcceleratorPoolWorkloads).
type listAcceleratorPoolWorkloadsResponse struct {
	AcceleratorPoolWorkloads []acceleratorPoolWorkloads `json:"accelerator_pool_workloads"`
}

// acceleratorPoolWorkloads is one pool's entry: its summary and its running and
// queued workloads, already sorted (running, starting, stopping, then queued in
// position order).
type acceleratorPoolWorkloads struct {
	AcceleratorPoolID    string    `json:"accelerator_pool_id"`
	AcceleratorType      string    `json:"accelerator_type"`
	AcceleratorCount     apiInt64  `json:"accelerator_count"`
	UsedAcceleratorCount *apiInt64 `json:"used_accelerator_count"`
	IdleAcceleratorCount *apiInt64 `json:"idle_accelerator_count"`
	// WorkloadCount is every running and queued workload of the pool, the ones
	// left out of a Truncated pool's Workloads included.
	WorkloadCount *apiInt64 `json:"workload_count"`
	// Truncated marks a pool that did not fit in the server's read budget. Its
	// Workloads are an arbitrary subset without positions, so its queue size is
	// unknown, as its usage and WorkloadCount may be.
	Truncated bool                      `json:"truncated"`
	Workloads []acceleratorPoolWorkload `json:"workloads"`
}

type acceleratorPoolWorkload struct {
	// State is RUNNING, STARTING, STOPPING or QUEUED.
	State string `json:"state"`
	// Position is set on queued workloads only.
	Position *apiInt64 `json:"position"`
	Kind     string    `json:"kind"`
	// A job row carries JobRunID, a notebook row NotebookID.
	JobRunID         apiID    `json:"job_run_id"`
	NotebookID       apiID    `json:"notebook_id"`
	Owner            string   `json:"owner"`
	Priority         string   `json:"priority"`
	AcceleratorCount apiInt64 `json:"accelerator_count"`
}

// poolWorkloadsData is the `air pools get POOL_ID` payload when the workload
// view is on: the fields of poolDetailData, then the workloads.
type poolWorkloadsData struct {
	poolDetailData
	// TotalWorkloads is null when a MoreNotShown pool did not report it.
	TotalWorkloads *int64 `json:"total_workloads"`
	// QueuedWorkloads is the number of Workloads with a position, the M of
	// "position N of M". It is null when MoreNotShown.
	QueuedWorkloads *int64            `json:"queued_workloads"`
	MoreNotShown    bool              `json:"more_not_shown"`
	Workloads       []poolWorkloadRow `json:"workloads"`
}

type poolWorkloadRow struct {
	Position     *int64 `json:"position"`
	RunID        string `json:"run_id"`
	Kind         string `json:"kind"`
	Owner        string `json:"owner"`
	Priority     string `json:"priority"`
	Accelerators int64  `json:"accelerators"`
	Status       string `json:"status"`
}

// poolWorkloadsListData is the `air pools get` payload with no argument when
// the workload view is on.
type poolWorkloadsListData struct {
	Pools []poolWorkloadsData `json:"pools"`
}

// workloads fetches the workload view of one pool or, with an empty id, of
// every pool the caller may use. It is one call either way.
func (p *poolsClient) workloads(ctx context.Context, id string) ([]acceleratorPoolWorkloads, error) {
	if id == "" {
		id = allPoolsID
	}
	var resp listAcceleratorPoolWorkloadsResponse
	// Not sent through call: this route exists only under the accelerator-pools
	// path, so there is no legacy path to repeat it on.
	path := poolsAPIPath + "/" + url.PathEscape(id) + "/workloads"
	if err := p.api.Do(ctx, http.MethodGet, path, p.headers, nil, nil, &resp); err != nil {
		return nil, err
	}
	return resp.AcceleratorPoolWorkloads, nil
}

// showPoolWorkloads prints the workload view: the pool with the given id, or
// every returned pool when id is empty.
func showPoolWorkloads(ctx context.Context, cmd *cobra.Command, id string, pools []acceleratorPoolWorkloads) error {
	if len(pools) == 0 {
		if id == "" {
			return noPoolsError(ctx, cmd)
		}
		return poolNotFoundError(ctx, cmd, id)
	}

	data := poolWorkloadsListData{Pools: make([]poolWorkloadsData, 0, len(pools))}
	for _, p := range pools {
		data.Pools = append(data.Pools, poolWorkloadsFrom(p))
	}

	if root.OutputType(cmd) == flags.OutputText {
		renderPoolWorkloads(cmd.OutOrStdout(), data.Pools)
		return nil
	}
	if id != "" {
		// With a pool id the payload stays a single pool, as before the view.
		return renderEnvelope(ctx, data.Pools[0])
	}
	return renderEnvelope(ctx, data)
}

// poolWorkloadsFrom projects one pool's wire entry to the payload.
func poolWorkloadsFrom(p acceleratorPoolWorkloads) poolWorkloadsData {
	data := poolWorkloadsData{
		ID:                   p.AcceleratorPoolID,
		AcceleratorType:      p.AcceleratorType,
		ReservedAccelerators: int64(p.AcceleratorCount),
		UsedAccelerators:     poolCount(p.UsedAcceleratorCount, p.Truncated),
		IdleAccelerators:     poolCount(p.IdleAcceleratorCount, p.Truncated),
		TotalWorkloads:       poolCount(p.WorkloadCount, p.Truncated),
		MoreNotShown:         p.Truncated,
		Workloads:            make([]poolWorkloadRow, 0, len(p.Workloads)),
	}
	var queued int64
	for _, w := range p.Workloads {
		row := poolWorkloadRow{
			RunID:        string(w.JobRunID),
			Kind:         strings.ToLower(w.Kind),
			Owner:        w.Owner,
			Priority:     w.Priority,
			Accelerators: int64(w.AcceleratorCount),
			Status:       w.State,
		}
		if row.RunID == "" {
			row.RunID = string(w.NotebookID)
		}
		if w.Position != nil {
			position := int64(*w.Position)
			row.Position = &position
			queued++
		}
		data.Workloads = append(data.Workloads, row)
	}
	// The server sends no queue size. On a truncated pool the rows carry no
	// positions, so counting them would wrongly say that nothing is queued.
	if !p.Truncated {
		data.QueuedWorkloads = &queued
	}
	return data
}

// poolCount converts an optional count of a pool's entry. Only a truncated
// pool has unknown counts; elsewhere an absent count is a zero that the
// gateway left out.
func poolCount(v *apiInt64, truncated bool) *int64 {
	if v == nil && truncated {
		return nil
	}
	var n int64
	if v != nil {
		n = int64(*v)
	}
	return &n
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

		if p.MoreNotShown {
			fmt.Fprintln(out, moreNotShownNote(p))
		}
		if len(p.Workloads) == 0 {
			if !p.MoreNotShown {
				fmt.Fprintln(out, "No running or queued workloads.")
			}
			continue
		}
		rows := [][]string{{"POS", "RUN", "KIND", "OWNER", "PRIORITY", "GPUS", "STATUS"}}
		for _, w := range p.Workloads {
			rows = append(rows, []string{
				countCell(w.Position), w.RunID, w.Kind, w.Owner, w.Priority,
				strconv.FormatInt(w.Accelerators, 10), w.Status,
			})
		}
		writeColumns(out, rows)
	}
}

// moreNotShownNote says that the rows of a pool are an incomplete subset. It
// gives the counts only when the pool reported how many workloads it has.
func moreNotShownNote(p poolWorkloadsData) string {
	if p.TotalWorkloads == nil {
		return "Not all workloads are shown. The rows are in no order, without positions."
	}
	return fmt.Sprintf("%d of %d workloads shown, in no order, without positions.", len(p.Workloads), *p.TotalWorkloads)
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
