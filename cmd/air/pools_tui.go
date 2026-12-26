package aircmd

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/textutil"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/service/jobs"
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

// runLinks builds the table's hyperlinks as `air list` does.
type runLinks struct {
	host        string
	workspaceID int64
}

// runURL is the row's run page: the one the server sent, else the page
// `air list` links a job run to. Without the workspace id that page could open
// another workspace on a unified host, so the run is then not linked.
func (l runLinks) runURL(r poolWorkloadRow) string {
	if r.RunPageURL != "" || l.workspaceID == 0 {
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
	if ids == nil {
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
	poolColumnMLflow
	numPoolColumns
)

var poolColumnNames = [numPoolColumns]string{"POOL", "RUN", "KIND", "OWNER", "PRIORITY", "GPUS", "STATE", "STARTED", "MLFLOW"}

// poolHideOrder lists the columns a too-narrow terminal drops, lowest priority
// first, so RUN, STATE, PRIORITY and OWNER stay longest.
var poolHideOrder = []poolColumn{
	poolColumnKind, poolColumnMLflow, poolColumnStarted,
	poolColumnGPUs, poolColumnPool, poolColumnOwner, poolColumnPriority,
}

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

// fitOwner shrinks OWNER, as `air list` shrinks User, until the table fits or
// OWNER reaches its floor.
func (c poolCols) fitOwner(width int) poolCols {
	floor := min(c.widths[poolColumnOwner], userMinWidth)
	if over := c.tableWidth() - width; over > 0 && c.widths[poolColumnOwner] > 0 {
		c.widths[poolColumnOwner] = max(c.widths[poolColumnOwner]-over, floor)
	}
	return c
}

// cells are the row's texts. STARTED takes `air list`'s short form of the time
// at every width.
func (r poolTableRow) cells() [numPoolColumns]string {
	run, kind := workloadRun(r.poolWorkloadRow)
	return [numPoolColumns]string{
		shortPoolID(r.pool), run, kind, orDash(r.Owner), orDash(r.Priority),
		strconv.FormatInt(r.Accelerators, 10), "● " + r.State, r.startedText(true), r.mlflowLabel(),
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
		colN11, colRunID, colN11, colN11, priorityColor(r.Priority),
		colN11, poolStateColor(r.State), colN9, colBlue,
	}
}

// poolRightAligned reports the numeric columns, right-aligned as in `air list`.
func poolRightAligned(col poolColumn) bool {
	return col == poolColumnGPUs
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

// poolStateColor tells the states of a pool apart, unlike `air list` where
// running and pending share amber: waiting amber, starting green on its way to
// running blue, and terminating muted as it leaves.
func poolStateColor(state string) cmdio.Color {
	switch state {
	case "PENDING":
		return colAmber
	case "STARTING":
		return colGreen
	case "RUNNING":
		return colBlue
	case "TERMINATING":
		return colN9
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
// columns hidden in poolHideOrder with OWNER refitted after each.
func (s poolsSource) layout(rows []poolTableRow, width int) poolCols {
	natural := s.naturalCols(rows)
	if width <= 0 {
		return natural
	}
	cols := natural.fitOwner(width)
	for _, col := range poolHideOrder {
		if cols.tableWidth() <= width {
			break
		}
		if natural.widths[col] == 0 {
			continue
		}
		natural.widths[col] = 0
		natural.hidden = append(natural.hidden, poolColumnNames[col])
		cols = natural.fitOwner(width)
	}
	return cols
}

func (s poolsSource) naturalCols(rows []poolTableRow) poolCols {
	var c poolCols
	for col := range numPoolColumns {
		c.widths[col] = lipgloss.Width(poolColumnNames[col])
	}
	for _, row := range rows {
		for col, text := range row.cells() {
			c.widths[col] = max(c.widths[col], lipgloss.Width(textutil.EscapeControlOneLine(text)))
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
	for col, text := range row.cells() {
		width := cols.widths[col]
		if width == 0 {
			continue
		}
		switch poolColumn(col) {
		case poolColumnRun:
			link := s.links.runURL(row.poolWorkloadRow)
			cells = append(cells, s.styles.cell(base, text, width, fg(colors[col]), false, link != "", link))
		case poolColumnMLflow:
			lr := listRow{MLflowURL: s.links.mlflowURL(row.poolWorkloadRow), MLflowLabel: text}
			cells = append(cells, s.styles.mlflowCell(base, width, lr, selected, true))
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
		// A reload action, so it waits for a reload in flight, which would
		// otherwise land on the pool selected before it.
		return rowAction{reload: true, cmd: func() tea.Msg {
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
		return rowAction{detailTitle: "Run Details", cmd: s.taskDetail("Run Details", runID, row.TaskRunID, runDetailTextOf)}, true
	case "L", "l":
		return rowAction{detailTitle: "Logs Snapshot", cmd: s.taskDetail("Logs Snapshot", runID, row.TaskRunID, runLogsSnapshotOf)}, true
	}
	return rowAction{}, false
}

// taskDetail fetches the run and fills the pane with render for the task that
// holds the pool, the one taskRunID names, as `air list` does for its row's
// task.
func (s poolsSource) taskDetail(title string, runID int64, taskRunID string, render func(context.Context, *databricks.WorkspaceClient, *jobs.Run, int64, string) (string, error)) tea.Cmd {
	ctx, w := s.runs.fetcher.ctx, s.runs.fetcher.w
	return func() tea.Msg {
		run, err := w.Jobs.GetRun(ctx, jobs.GetRunRequest{RunId: runID})
		if err != nil {
			if errors.Is(err, apierr.ErrResourceDoesNotExist) {
				err = fmt.Errorf("run %d not found", runID)
			} else {
				err = fmt.Errorf("failed to fetch run: %w", err)
			}
			return detailMsg{title: title, err: err}
		}
		body, err := render(ctx, w, run, runID, taskKeyOfTaskRun(run, taskRunID))
		return detailMsg{title: title, body: body, err: err}
	}
}

// taskKeyOfTaskRun is the key of the run's task with the given task run id, or
// "" (the first AI runtime task) when none has it.
func taskKeyOfTaskRun(run *jobs.Run, taskRunID string) string {
	id, err := strconv.ParseInt(taskRunID, 10, 64)
	if err != nil {
		return ""
	}
	for _, t := range run.Tasks {
		if t.RunId == id {
			return t.TaskKey
		}
	}
	return ""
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

// summaryColors are the colors of a pool's summary cells: a queue above zero
// is highlighted.
func summaryColors(p poolWorkloadsData) []cmdio.Color {
	queued := colN11
	if p.QueuedWorkloads != nil && *p.QueuedWorkloads > 0 {
		queued = colAmber
	}
	return []cmdio.Color{colN11, colN11, colN11, colN11, colN11, queued}
}

// heading is the pools' summary, as the printed view shows it, with the
// selected pool marked like the selected row and the notes of pools whose
// workloads are not all shown.
func (s poolsSource) heading() string {
	widths := make([]int, len(poolSummaryHeader))
	right := make([]bool, len(poolSummaryHeader))
	for i, name := range poolSummaryHeader {
		widths[i] = lipgloss.Width(name)
	}
	for _, p := range s.pools {
		for i, text := range poolSummaryCells(p) {
			widths[i] = max(widths[i], lipgloss.Width(textutil.EscapeControlOneLine(text)))
		}
	}
	muted := make([]cmdio.Color, len(poolSummaryHeader))
	for i := range muted {
		muted[i] = colN9
	}
	lines := []string{s.renderLine(poolSummaryHeader, widths, muted, right, false)}
	for _, p := range s.pools {
		lines = append(lines, s.renderLine(poolSummaryCells(p), widths, summaryColors(p), right, p.ID == s.selected))
	}
	faint := s.styles.r.NewStyle().Foreground(colN9)
	for _, p := range s.pools {
		if note := poolNoteText(p); note != "" {
			lines = append(lines, faint.Render("   "+textutil.EscapeControlOneLine(p.ID)+": "+note))
		}
	}
	// A blank line between the summary and the table.
	return strings.Join(lines, "\n") + "\n \n"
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
