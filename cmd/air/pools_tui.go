package aircmd

import (
	"context"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/spf13/cobra"
)

// runPoolsTable shows the workload view as the interactive `air list` table:
// the pools' summary as its heading, then every workload, the pool of each in
// a POOL column when there are several pools.
func runPoolsTable(ctx context.Context, cmd *cobra.Command, r *cmdio.Renderer, pools []poolWorkloadsData, reload func(context.Context) ([]poolWorkloadsData, error)) error {
	out := cmd.OutOrStdout()
	runs := runsSource{fetcher: &runFetcher{ctx: ctx, w: cmdctx.WorkspaceClient(ctx)}}
	source := newPoolsSource(newListStyles(r), pools, runs, reload)
	_, err := cmdio.NewTeaProgram(
		newTableModel[poolTableRow, poolCols](r, source, poolTableRows(pools)),
		cmd.InOrStdin(),
		out,
		nil,
		append(cmdio.TeaContextOptions(ctx, out),
			tea.WithContext(ctx),
			tea.WithColorProfile(r.Profile()),
		)...,
	).Run()
	return err
}

// poolTableRow is one workload of the interactive view, with its pool.
type poolTableRow struct {
	pool string
	poolWorkloadRow
}

func poolTableRows(pools []poolWorkloadsData) []poolTableRow {
	var rows []poolTableRow
	for _, p := range pools {
		for _, w := range p.Workloads {
			rows = append(rows, poolTableRow{pool: p.ID, poolWorkloadRow: w})
		}
	}
	return rows
}

// poolColumn identifies a column of the interactive view, in display order.
type poolColumn int

const (
	poolColumnPool poolColumn = iota
	poolColumnRun
	poolColumnKind
	poolColumnOwner
	poolColumnPriority
	poolColumnGPUs
	poolColumnState
	poolColumnSubmitted
	numPoolColumns
)

var poolColumnNames = [numPoolColumns]string{"POOL", "RUN", "KIND", "OWNER", "PRIORITY", "GPUS", "STATE", "SUBMITTED"}

// poolHideOrder lists the columns a too-narrow terminal drops, lowest priority
// first.
var poolHideOrder = []poolColumn{poolColumnSubmitted, poolColumnPriority, poolColumnKind, poolColumnOwner}

// poolCols is the interactive view's layout: each column's width, 0 for a
// column that is not shown.
type poolCols struct {
	widths [numPoolColumns]int
	hidden []string
}

func (c poolCols) hiddenNames() []string { return c.hidden }

func (c poolCols) tableWidth() int {
	w := 1
	for _, width := range c.widths {
		if width > 0 {
			w += width + 2
		}
	}
	return w
}

func (r poolTableRow) cells() [numPoolColumns]string {
	run, kind := workloadRun(r.poolWorkloadRow)
	return [numPoolColumns]string{
		r.pool, run, kind, orDash(r.Owner), orDash(r.Priority),
		strconv.FormatInt(r.Accelerators, 10), "● " + r.State, submittedCell(r.submitTimeMs),
	}
}

// poolsSource is the interactive view's table source. All rows are loaded up
// front; r reloads them with the pools' summary.
type poolsSource struct {
	styles   listStyles
	pools    []poolWorkloadsData
	multi    bool
	runs     runsSource
	reloadFn func(context.Context) ([]poolWorkloadsData, error)
}

func newPoolsSource(styles listStyles, pools []poolWorkloadsData, runs runsSource, reload func(context.Context) ([]poolWorkloadsData, error)) poolsSource {
	return poolsSource{styles: styles, pools: pools, multi: len(pools) > 1, runs: runs, reloadFn: reload}
}

func (s poolsSource) next(int) ([]poolTableRow, error) { return nil, nil }

func (s poolsSource) more() bool { return false }

func (s poolsSource) layout(rows []poolTableRow, width int) poolCols {
	var c poolCols
	for col := range numPoolColumns {
		c.widths[col] = lipgloss.Width(poolColumnNames[col])
	}
	for _, row := range rows {
		for col, text := range row.cells() {
			c.widths[col] = max(c.widths[col], lipgloss.Width(stripControl(text)))
		}
	}
	if !s.multi {
		c.widths[poolColumnPool] = 0
	}
	for _, col := range poolHideOrder {
		if width <= 0 || c.tableWidth() <= width {
			break
		}
		c.widths[col] = 0
		c.hidden = append(c.hidden, poolColumnNames[col])
	}
	return c
}

func (s poolsSource) renderHeader(cols poolCols) string {
	cells := []string{" "}
	for col := range numPoolColumns {
		if cols.widths[col] > 0 {
			right := col == poolColumnGPUs
			cells = append(cells, s.styles.r.NewStyle().Foreground(colN9).Render(pad(poolColumnNames[col], cols.widths[col], right)))
		}
	}
	return strings.TrimRight(strings.Join(cells, "  "), " ")
}

func (s poolsSource) renderRow(cols poolCols, row poolTableRow, selected bool) string {
	base := s.styles.r.NewStyle()
	if selected {
		base = base.Background(colOverlay)
	}
	fg := func(c cmdio.Color) cmdio.Color {
		if selected {
			return colN12
		}
		return c
	}
	colors := [numPoolColumns]cmdio.Color{colN9, colRunID, colN9, colN9, colN11, colN11, poolStateColor(row.State), colN9}
	gutter := " "
	if selected {
		gutter = "▸"
	}
	cells := []string{s.styles.cell(base, gutter, 1, fg(colN7), false, false, "")}
	for col, text := range row.cells() {
		if cols.widths[col] > 0 {
			cells = append(cells, s.styles.cell(base, text, cols.widths[col], fg(colors[col]), poolColumn(col) == poolColumnGPUs, false, ""))
		}
	}
	return strings.TrimRight(strings.Join(cells, base.Render("  ")), " ")
}

// poolStateColor colors a workload state as `air list` colors run states. A
// starting workload has left the queue and holds accelerators, so it shares
// the running color.
func poolStateColor(state string) cmdio.Color {
	if state == "STARTING" {
		return colAmber
	}
	return statusColor(state)
}

// action gives a job row the details and logs of `air list`. A notebook row
// has neither, and a job of another user may not be readable: the pane then
// shows the error.
func (s poolsSource) action(key string, row *poolTableRow) (rowAction, bool) {
	if key == "r" {
		return s.reload(), true
	}
	if row == nil || row.JobRunID == "" {
		return rowAction{}, false
	}
	runID, err := parseRunID(row.JobRunID)
	if err != nil {
		return rowAction{}, false
	}
	switch key {
	case "i":
		return rowAction{detailTitle: "Run Details", cmd: s.runs.fetchRunDetail(runID, "")}, true
	case "L", "l":
		return rowAction{detailTitle: "Logs Snapshot", cmd: s.runs.fetchRunLogs(runID, "")}, true
	}
	return rowAction{}, false
}

func (s poolsSource) reload() rowAction {
	ctx := s.runs.fetcher.ctx
	return rowAction{reload: true, cmd: func() tea.Msg {
		pools, err := s.reloadFn(ctx)
		if err != nil {
			return reloadMsg[poolTableRow, poolCols]{err: err}
		}
		next := newPoolsSource(s.styles, pools, s.runs, s.reloadFn)
		return reloadMsg[poolTableRow, poolCols]{source: next, rows: poolTableRows(pools)}
	}}
}

// heading is the pools' summary, as the printed view shows it, with the notes
// of pools whose workloads are not all shown.
func (s poolsSource) heading() string {
	faint := s.styles.r.NewStyle().Foreground(colN9)
	var sb strings.Builder
	rows := [][]string{{"POOL", "TYPE", "RESERVED", "USED", "IDLE", "QUEUED"}}
	for _, p := range s.pools {
		rows = append(rows, []string{
			orNA(p.ID), orNA(p.AcceleratorType), strconv.FormatInt(p.ReservedAccelerators, 10),
			countCell(p.UsedAccelerators), countCell(p.IdleAccelerators), countCell(p.QueuedWorkloads),
		})
	}
	var table strings.Builder
	writeColumns(&table, rows)
	for i, line := range strings.Split(strings.TrimRight(table.String(), "\n"), "\n") {
		if i == 0 {
			line = faint.Render(line)
		}
		sb.WriteString(" " + line + "\n")
	}
	for _, p := range s.pools {
		if note := poolNote(p); note != "" {
			sb.WriteString(faint.Render(" "+p.ID+": "+note) + "\n")
		}
	}
	// A blank line between the summary and the table.
	sb.WriteString(" \n")
	return sb.String()
}

// poolNote is what the printed view says in place of, or above, a pool's rows.
func poolNote(p poolWorkloadsData) string {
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

func (s poolsSource) legend() (full, short string) {
	return "↑/↓ navigate · ←/→ page · i info · L logs · r reload · q quit", "↑/↓ ←/→ i L r q"
}

func (s poolsSource) emptyText() string { return "No running or queued workloads." }
