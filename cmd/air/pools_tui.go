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
// the pools' summary as its heading, then the workloads. With several pools
// tab and shift+tab pick the pool whose workloads the table shows.
func runPoolsTable(ctx context.Context, cmd *cobra.Command, r *cmdio.Renderer, pools []poolWorkloadsData, reload func(context.Context) ([]poolWorkloadsData, error)) error {
	out := cmd.OutOrStdout()
	runs := runsSource{fetcher: &runFetcher{ctx: ctx, w: cmdctx.WorkspaceClient(ctx)}}
	source := newPoolsSource(newListStyles(r), pools, runs, reload)
	_, err := cmdio.NewTeaProgram(
		newTableModel[poolTableRow, poolCols](r, source, source.rows()),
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

// poolColumnIDWidth is how much of a pool id the POOL column shows; the
// summary above the table has the full id to copy.
const poolColumnIDWidth = 8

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
		shortPoolID(r.pool), run, kind, orDash(r.Owner), orDash(r.Priority),
		strconv.FormatInt(r.Accelerators, 10), "● " + r.State, submittedCell(r.submitTimeMs),
	}
}

// shortPoolID is a pool id cut to poolColumnIDWidth, with an ellipsis when cut.
func shortPoolID(id string) string {
	if r := []rune(id); len(r) > poolColumnIDWidth {
		return string(r[:poolColumnIDWidth]) + "…"
	}
	return id
}

// colors is the foreground of each cell of an unselected row. Muted is kept
// for secondary text, as in `air list`.
func (r poolTableRow) colors() [numPoolColumns]cmdio.Color {
	return [numPoolColumns]cmdio.Color{
		colBlue, colRunID, colN11, colN11, priorityColor(r.Priority),
		colN11, poolStateColor(r.State), colN9,
	}
}

// priorityColor makes HIGH stand out and PREEMPTABLE recede.
func priorityColor(priority string) cmdio.Color {
	switch priority {
	case "HIGH":
		return colAmber
	case "PREEMPTABLE":
		return colN7
	}
	return colN11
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

// poolsSource is the interactive view's table source. All rows are loaded up
// front; r reloads them with the pools' summary. selected is the pool whose
// workloads the table shows, or "" for every pool.
type poolsSource struct {
	styles   listStyles
	pools    []poolWorkloadsData
	selected string
	runs     runsSource
	reloadFn func(context.Context) ([]poolWorkloadsData, error)
}

func newPoolsSource(styles listStyles, pools []poolWorkloadsData, runs runsSource, reload func(context.Context) ([]poolWorkloadsData, error)) poolsSource {
	return poolsSource{styles: styles, pools: pools, runs: runs, reloadFn: reload}
}

// multi reports whether there are pools to choose between.
func (s poolsSource) multi() bool { return len(s.pools) > 1 }

// rows are the workloads of the selected pool, or of every pool in summary
// order.
func (s poolsSource) rows() []poolTableRow {
	var rows []poolTableRow
	for _, p := range s.pools {
		if s.selected != "" && p.ID != s.selected {
			continue
		}
		for _, w := range p.Workloads {
			rows = append(rows, poolTableRow{pool: p.ID, poolWorkloadRow: w})
		}
	}
	return rows
}

// withSelected selects the pool with the given id, or every pool when the id
// is no longer listed.
func (s poolsSource) withSelected(id string) poolsSource {
	s.selected = ""
	for _, p := range s.pools {
		if p.ID == id {
			s.selected = id
		}
	}
	return s
}

// cycled is the source with the next pool selected (step 1) or the previous
// one (step -1), "every pool" counting as the first choice.
func (s poolsSource) cycled(step int) poolsSource {
	choices := []string{""}
	current := 0
	for i, p := range s.pools {
		choices = append(choices, p.ID)
		if p.ID == s.selected {
			current = i + 1
		}
	}
	n := len(choices)
	return s.withSelected(choices[((current+step)%n+n)%n])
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
	if !s.multi() || s.selected != "" {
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
	colors := row.colors()
	var widths []int
	var texts []string
	var fgs []cmdio.Color
	var right []bool
	for col, text := range row.cells() {
		if cols.widths[col] > 0 {
			widths = append(widths, cols.widths[col])
			texts = append(texts, text)
			fgs = append(fgs, colors[col])
			right = append(right, poolColumn(col) == poolColumnGPUs)
		}
	}
	return s.renderLine(texts, widths, fgs, right, selected)
}

// renderLine renders one line of cells as `air list` renders a row: a gutter,
// then each cell in its color, or all in the selected style.
func (s poolsSource) renderLine(texts []string, widths []int, fgs []cmdio.Color, right []bool, selected bool) string {
	base := s.styles.r.NewStyle()
	gutter := " "
	if selected {
		base = base.Background(colOverlay)
		gutter = "▸"
	}
	fg := func(c cmdio.Color) cmdio.Color {
		if selected {
			return colN12
		}
		return c
	}
	cells := []string{s.styles.cell(base, gutter, 1, fg(colN7), false, false, "")}
	for i, text := range texts {
		cells = append(cells, s.styles.cell(base, text, widths[i], fg(fgs[i]), right[i], false, ""))
	}
	return strings.TrimRight(strings.Join(cells, base.Render("  ")), " ")
}

// action gives a job row the details and logs of `air list`. A notebook row
// has neither, and a job of another user may not be readable: the pane then
// shows the error.
func (s poolsSource) action(key string, row *poolTableRow) (rowAction, bool) {
	switch key {
	case "r":
		return s.reload(), true
	case "tab", "shift+tab":
		if !s.multi() {
			return rowAction{}, false
		}
		step := 1
		if key == "shift+tab" {
			step = -1
		}
		next := s.cycled(step)
		return rowAction{cmd: func() tea.Msg {
			return reloadMsg[poolTableRow, poolCols]{source: next, rows: next.rows()}
		}}, true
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

// reload reads the pools again, keeping the selected pool.
func (s poolsSource) reload() rowAction {
	ctx := s.runs.fetcher.ctx
	return rowAction{reload: true, cmd: func() tea.Msg {
		pools, err := s.reloadFn(ctx)
		if err != nil {
			return reloadMsg[poolTableRow, poolCols]{err: err}
		}
		next := newPoolsSource(s.styles, pools, s.runs, s.reloadFn).withSelected(s.selected)
		return reloadMsg[poolTableRow, poolCols]{source: next, rows: next.rows()}
	}}
}

var poolSummaryNames = []string{"POOL", "TYPE", "RESERVED", "USED", "IDLE", "QUEUED"}

// summaryCells is a pool's line of the summary, with the color of each cell.
func summaryCells(p poolWorkloadsData) ([]string, []cmdio.Color) {
	queued := colN11
	if p.QueuedWorkloads != nil && *p.QueuedWorkloads > 0 {
		queued = colAmber
	}
	return []string{
		orNA(p.ID), orNA(p.AcceleratorType), strconv.FormatInt(p.ReservedAccelerators, 10),
		countCell(p.UsedAccelerators), countCell(p.IdleAccelerators), countCell(p.QueuedWorkloads),
	}, []cmdio.Color{
		colBlue, colN11, colN11, colN11, colN11, queued,
	}
}

// heading is the pools' summary, as the printed view shows it, with the
// selected pool marked like the selected row and the notes of pools whose
// workloads are not all shown.
func (s poolsSource) heading() string {
	widths := make([]int, len(poolSummaryNames))
	right := make([]bool, len(poolSummaryNames))
	for i, name := range poolSummaryNames {
		widths[i] = lipgloss.Width(name)
	}
	for _, p := range s.pools {
		texts, _ := summaryCells(p)
		for i, text := range texts {
			widths[i] = max(widths[i], lipgloss.Width(stripControl(text)))
		}
	}
	muted := make([]cmdio.Color, len(poolSummaryNames))
	for i := range muted {
		muted[i] = colN9
	}
	lines := []string{s.renderLine(poolSummaryNames, widths, muted, right, false)}
	for _, p := range s.pools {
		texts, colors := summaryCells(p)
		lines = append(lines, s.renderLine(texts, widths, colors, right, p.ID == s.selected))
	}
	faint := s.styles.r.NewStyle().Foreground(colN9)
	for _, p := range s.pools {
		if note := poolNote(p); note != "" {
			lines = append(lines, faint.Render("   "+p.ID+": "+note))
		}
	}
	// A blank line between the summary and the table.
	return strings.Join(lines, "\n") + "\n \n"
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
	if s.multi() {
		return "↑/↓ navigate · ←/→ page · tab pool · i info · L logs · r reload · q quit", "↑/↓ ←/→ tab i L r q"
	}
	return "↑/↓ navigate · ←/→ page · i info · L logs · r reload · q quit", "↑/↓ ←/→ i L r q"
}

func (s poolsSource) emptyText() string {
	if s.selected != "" {
		return "No running or queued workloads in this GPU Pool."
	}
	return "No running or queued workloads."
}
