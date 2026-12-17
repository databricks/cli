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
	w := cmdctx.WorkspaceClient(ctx)
	runs := runsSource{fetcher: &runFetcher{ctx: ctx, w: w}}
	source := newPoolsSource(newListStyles(r), pools, runs, reload)
	source.links = runLinks{host: w.Config.Host, workspaceID: workspaceIDForRunLink(ctx, w)}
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

// runLinks builds the table's hyperlinks as `air list` does; with no host the
// cells are plain text.
type runLinks struct {
	host        string
	workspaceID int64
}

// runURL is the row's run page: the one the server sent, else the page
// `air list` links a job run to.
func (l runLinks) runURL(r poolWorkloadRow) string {
	if r.RunPageURL != "" || l.host == "" {
		return r.RunPageURL
	}
	runID, err := parseRunID(r.JobRunID)
	if err != nil {
		return ""
	}
	return dashboardURL(l.host, runID, l.workspaceID)
}

// mlflowURL is the row's MLflow run, linked to its Logs tab as in `air list`.
func (l runLinks) mlflowURL(r poolWorkloadRow) string {
	ids := r.mlflowIDs()
	if ids == nil || l.host == "" {
		return "-"
	}
	return mlflowLogsURL(l.host, ids)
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
	poolColumnStarted
	poolColumnDuration
	poolColumnMLflow
	numPoolColumns
)

var poolColumnNames = [numPoolColumns]string{"POOL", "RUN", "KIND", "OWNER", "PRIORITY", "GPUS", "STATE", "STARTED", "DURATION", "MLFLOW"}

// poolHideOrder lists the columns a too-narrow terminal drops, lowest priority
// first, so RUN, STATE, PRIORITY and OWNER stay longest.
var poolHideOrder = []poolColumn{
	poolColumnKind, poolColumnMLflow, poolColumnStarted, poolColumnDuration,
	poolColumnGPUs, poolColumnPool, poolColumnOwner, poolColumnPriority,
}

// poolColumnIDWidth is how much of a pool id the POOL column shows; the
// summary above the table has the full id to copy.
const poolColumnIDWidth = 8

// poolCols is the interactive view's layout: each column's width, 0 for a
// column that is not shown, and whether STARTED is in its short form.
type poolCols struct {
	widths         [numPoolColumns]int
	compactStarted bool
	hidden         []string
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

// fitOwner shrinks OWNER, as `air list` shrinks User, until the table fits or
// OWNER reaches its floor.
func (c poolCols) fitOwner(width int) poolCols {
	floor := min(c.widths[poolColumnOwner], userMinWidth)
	if over := c.tableWidth() - width; over > 0 && c.widths[poolColumnOwner] > 0 {
		c.widths[poolColumnOwner] = max(c.widths[poolColumnOwner]-over, floor)
	}
	return c
}

func (r poolTableRow) cells(compactStarted bool) [numPoolColumns]string {
	run, kind := workloadRun(r.poolWorkloadRow)
	started := startedDisplay(r.started())
	if compactStarted {
		started = startedCompact(r.started())
	}
	return [numPoolColumns]string{
		shortPoolID(r.pool), run, kind, orDash(r.Owner), orDash(r.Priority),
		strconv.FormatInt(r.Accelerators, 10), "● " + r.State, started, r.duration(), r.mlflowLabel(),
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
		colN11, poolStateColor(r.State), colN9, colN9, colBlue,
	}
}

// poolRightAligned reports the numeric columns, right-aligned as in `air list`.
func poolRightAligned(col poolColumn) bool {
	return col == poolColumnGPUs || col == poolColumnDuration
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
	links    runLinks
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

// layout follows `air list`: natural widths, OWNER shrunk to its floor, then
// STARTED and MLFLOW in their short forms, then columns hidden in
// poolHideOrder with OWNER refitted after each.
func (s poolsSource) layout(rows []poolTableRow, width int) poolCols {
	natural := s.naturalCols(rows, false)
	if width <= 0 {
		return natural
	}
	cols := natural.fitOwner(width)
	if cols.tableWidth() <= width {
		return cols
	}
	compact := s.naturalCols(rows, true)
	compact.widths[poolColumnOwner] = natural.widths[poolColumnOwner]
	cols = compact.fitOwner(width)
	for _, col := range poolHideOrder {
		if cols.tableWidth() <= width {
			break
		}
		if compact.widths[col] == 0 {
			continue
		}
		compact.widths[col] = 0
		compact.hidden = append(compact.hidden, poolColumnNames[col])
		cols = compact.fitOwner(width)
	}
	return cols
}

func (s poolsSource) naturalCols(rows []poolTableRow, compactStarted bool) poolCols {
	c := poolCols{compactStarted: compactStarted}
	for col := range numPoolColumns {
		c.widths[col] = lipgloss.Width(poolColumnNames[col])
	}
	for _, row := range rows {
		for col, text := range row.cells(compactStarted) {
			c.widths[col] = max(c.widths[col], lipgloss.Width(stripControl(text)))
		}
	}
	c.widths[poolColumnOwner] = min(c.widths[poolColumnOwner], columnCap)
	if !s.multi() || s.selected != "" {
		c.widths[poolColumnPool] = 0
	}
	return c
}

func (s poolsSource) renderHeader(cols poolCols) string {
	cells := []string{" "}
	for col := range numPoolColumns {
		if cols.widths[col] > 0 {
			cells = append(cells, s.styles.r.NewStyle().Foreground(colN9).Render(pad(poolColumnNames[col], cols.widths[col], poolRightAligned(col))))
		}
	}
	return strings.TrimRight(strings.Join(cells, "  "), " ")
}

// renderRow renders a row as `air list` does, with RUN and MLFLOW as underlined
// hyperlinks where the row has them.
func (s poolsSource) renderRow(cols poolCols, row poolTableRow, selected bool) string {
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
	colors := row.colors()
	cells := []string{s.styles.cell(base, gutter, 1, fg(colN7), false, false, "")}
	for col, text := range row.cells(cols.compactStarted) {
		width := cols.widths[col]
		if width == 0 {
			continue
		}
		switch poolColumn(col) {
		case poolColumnRun:
			link := s.links.runURL(row.poolWorkloadRow)
			cells = append(cells, s.styles.cell(base, text, width, fg(colors[col]), false, link != "", link))
		case poolColumnMLflow:
			if url := s.links.mlflowURL(row.poolWorkloadRow); url != "-" {
				lr := listRow{MLflowURL: url, MLflowLabel: text}
				cells = append(cells, s.styles.mlflowCell(base, width, lr, selected, true))
				continue
			}
			// No host to link to: the label alone, in the link color.
			mlflowFg := colBlue
			if text == "-" {
				mlflowFg = colN9
			}
			cells = append(cells, s.styles.cell(base, text, width, fg(mlflowFg), false, false, ""))
		default:
			cells = append(cells, s.styles.cell(base, text, width, fg(colors[col]), poolRightAligned(poolColumn(col)), false, ""))
		}
	}
	return strings.TrimRight(strings.Join(cells, base.Render("  ")), " ")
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
		next := s
		next.pools = pools
		next = next.withSelected(s.selected)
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
