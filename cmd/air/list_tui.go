package aircmd

import (
	"fmt"
	"io"
	"strconv"
	"strings"

	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/databricks/cli/libs/browser"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/cmdio/teainput"
	"github.com/databricks/cli/libs/textutil"
	"github.com/spf13/cobra"
)

// renderListText renders the table for text output: an inline navigable table in
// a terminal (paging in older runs on demand), otherwise printed once. JSON is
// handled by the caller.
func renderListText(cmd *cobra.Command, f *runFetcher, limit int, activeOnly bool) error {
	ctx := cmd.Context()
	out := cmd.OutOrStdout()

	r, color := cmdio.NewRenderer(ctx, out)

	// Navigate only with a full color TTY and no explicit --limit (which means
	// "just print these N"). Everything else — piped, NO_COLOR, --limit — prints
	// once.
	interactive := color &&
		cmdio.IsPagerSupported(ctx) &&
		!cmd.Flags().Changed("limit")

	if interactive {
		first, err := f.next(listPageRows)
		if err != nil {
			return err
		}
		if len(first) == 0 {
			warnIfTruncated(ctx, f)
			_, err := io.WriteString(out, emptyListMessage(activeOnly))
			return err
		}
		_, err = cmdio.NewTeaProgram(
			newListModel(r, f, first, color),
			cmd.InOrStdin(),
			out,
			nil,
			append(cmdio.TeaContextOptions(ctx, out),
				tea.WithContext(ctx),
				tea.WithColorProfile(r.Profile()),
			)...,
		).Run()
		if err != nil {
			return err
		}
		warnIfTruncated(ctx, f)
		return nil
	}

	rows, err := f.next(limit)
	if err != nil {
		return err
	}
	warnIfTruncated(ctx, f)
	if len(rows) == 0 {
		_, err = io.WriteString(out, emptyListMessage(activeOnly))
		return err
	}
	_, err = io.WriteString(r.Writer(out), staticListTable(r, rows, color))
	return err
}

func emptyListMessage(activeOnly bool) string {
	if activeOnly {
		return "No active runs found. Use --all-status to include runs that are no longer active.\n"
	}
	return "No runs found.\n"
}

// staticListTable renders the whole table once, with no selection — used when
// piped or non-interactive.
func staticListTable(r *cmdio.Renderer, rows []listRow, links bool) string {
	if len(rows) == 0 {
		return "No runs found.\n"
	}
	styles := newListStyles(r)
	cols := computeListCols(rows)
	var b strings.Builder
	b.WriteString(styles.renderHeader(cols))
	b.WriteByte('\n')
	for _, row := range rows {
		b.WriteString(styles.renderRow(cols, row, false, links))
		b.WriteByte('\n')
	}
	return b.String()
}

// Mode constants for the TUI.
const (
	modeList   = 0
	modeDetail = 1
)

// detailMsg carries fetched run details or error.
type detailMsg struct {
	title string
	body  string
	err   error
}

// tableCols is a source's computed column layout. The table itself only needs
// the titles of the columns a narrow terminal has hidden, for the hint line.
type tableCols interface {
	hiddenNames() []string
}

// rowAction is what a key does on the selected row: it runs cmd and, when
// detailTitle is set, opens the detail pane under that title for cmd's
// detailMsg to fill in. With reload set, cmd answers with a reloadMsg and the
// hint shows loading until it does.
type rowAction struct {
	detailTitle string
	reload      bool
	cmd         tea.Cmd
}

// tableSource supplies the interactive table's rows, columns and per-row
// actions. R is the row type and C the source's column layout.
type tableSource[R any, C tableCols] interface {
	// next returns up to n more rows. more reports whether a later call can
	// return any, so a source that loads all its rows up front returns false.
	next(n int) ([]R, error)
	more() bool

	// layout sizes the columns for rows in a terminal width cells wide. A width
	// of 0 means the size is unknown and gives the natural widths.
	layout(rows []R, width int) C
	renderHeader(cols C) string
	renderRow(cols C, row R, selected bool) string

	// action returns what key does on the selected row, and false when the key
	// does nothing there (for example the details key on a row that has no
	// details). row is nil when the table has no rows. Only keys the table does
	// not use itself reach it: q, esc, ctrl+c, the arrows, j/k, g/G, home and end
	// are taken for navigation and quitting.
	action(key string, row *R) (rowAction, bool)

	// heading is shown above the table, and above the empty text; "" for none.
	heading() string
	// legend is the hint line's key legend: in full, and as the keys alone.
	legend() (full, short string)
	// emptyText is shown in place of the table when there are no rows.
	emptyText() string
}

// reloadMsg replaces the table's source and rows at once, for a source whose
// action reloads everything it shows. On err the table keeps what it shows.
type reloadMsg[R any, C tableCols] struct {
	source tableSource[R, C]
	rows   []R
	err    error
}

// tableModel is the inline, navigable table. It lazily pages more rows from its
// source as the cursor nears the end of the loaded rows.
type tableModel[R any, C tableCols] struct {
	rows    []R
	styles  listStyles
	cols    C
	source  tableSource[R, C]
	loading bool
	loadErr error
	// reloadErr is the error of the last reload, shown above the rows it kept;
	// the next reload clears it.
	reloadErr error

	cursor int
	offset int // index of the first visible row
	height int // terminal height, for windowing
	width  int // terminal width, for fitting the flexible columns; 0 until known

	mode          int            // modeList or modeDetail
	viewport      viewport.Model // for detail pane
	detailTitle   string         // title of detail pane
	detailLoading bool           // loading detail
	detailContent string         // rendered detail content
}

// detailHorizontalStep is how many columns ←/→ pan the detail pane.
const detailHorizontalStep = 8

func newTableModel[R any, C tableCols](r *cmdio.Renderer, source tableSource[R, C], rows []R) tableModel[R, C] {
	vp := viewport.New()
	vp.SetHorizontalStep(detailHorizontalStep)
	return tableModel[R, C]{
		rows:     rows,
		styles:   newListStyles(r),
		cols:     source.layout(rows, 0),
		source:   source,
		mode:     modeList,
		viewport: vp,
	}
}

// listModel is the `air list` table: the shared table over Jobs runs.
type listModel = tableModel[listRow, listCols]

func newListModel(r *cmdio.Renderer, f *runFetcher, rows []listRow, links bool) listModel {
	return newTableModel(r, runsSource{styles: newListStyles(r), fetcher: f, links: links}, rows)
}

func (m tableModel[R, C]) Init() tea.Cmd { return nil }

// rowsMsg carries a lazily fetched batch of rows, or the error that ended paging.
type rowsMsg[R any] struct {
	rows []R
	err  error
}

// moreRowsMsg is a batch of runs for the `air list` table.
type moreRowsMsg = rowsMsg[listRow]

// fetchCmd pulls the next batch of rows in the background; sets loading so only
// one runs at a time, and returns the updated model with the fetch command.
func (m tableModel[R, C]) fetchCmd() (tableModel[R, C], tea.Cmd) {
	m.loading = true
	s := m.source
	return m, func() tea.Msg {
		rows, err := s.next(listPageRows)
		return rowsMsg[R]{rows: rows, err: err}
	}
}

// maybeFetch starts a fetch when the cursor nears the end of the loaded rows and
// more rows may still exist.
func (m tableModel[R, C]) maybeFetch() (tableModel[R, C], tea.Cmd) {
	if m.loading || m.loadErr != nil || !m.source.more() {
		return m, nil
	}
	if m.cursor < len(m.rows)-m.visibleCount() {
		return m, nil
	}
	return m.fetchCmd()
}

// listPageRows is the most rows shown per page.
const listPageRows = 20

// visibleCount is how many rows a page shows: at most listPageRows, and never
// more than fits below the heading, header and hint.
func (m tableModel[R, C]) visibleCount() int {
	n := min(listPageRows, len(m.rows))
	if m.height > 0 {
		n = min(n, m.height-3-m.headingLines())
	}
	return max(1, n)
}

func (m tableModel[R, C]) headingLines() int { return len(m.headingRows()) }

// headingRows are the source's heading and the last reload's error, cut to
// the terminal width so neither wraps.
func (m tableModel[R, C]) headingRows() []string {
	var lines []string
	if h := m.source.heading(); h != "" {
		lines = strings.Split(strings.TrimRight(h, "\n"), "\n")
	}
	if m.reloadErr != nil {
		// The error carries the server's message; on one line, so the heading keeps its height.
		lines = append(lines, m.styles.r.NewStyle().Foreground(colRed).Render("Could not reload: "+textutil.EscapeControlOneLine(m.reloadErr.Error())))
	}
	if m.width > 0 {
		for i, line := range lines {
			lines[i] = truncate(line, m.width)
		}
	}
	return lines
}

func (m tableModel[R, C]) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.height = msg.Height
		m.width = msg.Width
		m.cols = m.source.layout(m.rows, m.width)
		m.viewport.SetWidth(msg.Width)
		m.viewport.SetHeight(max(msg.Height-3, 1))
		m.viewport.SetContent(m.wrappedDetail())
		m.offset = m.clampedOffset()
		return m.maybeFetch()

	case rowsMsg[R]:
		m.loading = false
		if msg.err != nil {
			m.loadErr = msg.err
			return m, nil
		}
		m.rows = append(m.rows, msg.rows...)
		// A new page can only widen the natural columns, so the layout moves one
		// way as pages load: a column may compact or disappear, never reappear.
		m.cols = m.source.layout(m.rows, m.width)
		m.offset = m.clampedOffset()
		// A page with no matches but more to scan: keep paging so the cursor isn't
		// stuck at the end of the loaded rows.
		if len(msg.rows) == 0 && m.source.more() {
			return m.fetchCmd()
		}
		return m, nil

	case reloadMsg[R, C]:
		m.loading = false
		m.reloadErr = msg.err
		if msg.err != nil {
			m.offset = m.clampedOffset()
			return m, nil
		}
		m.loadErr = nil
		m.source, m.rows = msg.source, msg.rows
		m.cols = m.source.layout(m.rows, m.width)
		m.cursor = max(min(m.cursor, len(m.rows)-1), 0)
		m.offset = m.clampedOffset()
		return m, nil

	case detailMsg:
		// The fetch is async: if the user pressed esc back to the list before it
		// resolved, drop the late result rather than snapping them into a pane
		// they already dismissed.
		if m.mode != modeDetail {
			return m, nil
		}
		m.detailLoading = false
		if msg.err != nil {
			m.detailContent = "Error: " + textutil.EscapeControl(msg.err.Error())
		} else {
			m.detailContent = msg.body
		}
		m.detailTitle = msg.title
		m.viewport.SetContent(m.wrappedDetail())
		m.viewport.GotoTop()
		m.viewport.SetXOffset(0)
		return m, nil

	case tea.KeyPressMsg:
		// Detail pane key handling.
		if m.mode == modeDetail {
			switch teainput.KeyName(msg) {
			case "esc", "q":
				m.mode = modeList
				return m, nil
			case "ctrl+c":
				return m, tea.Quit
			default:
				// Delegate scrolling keys to the viewport.
				var cmd tea.Cmd
				m.viewport, cmd = m.viewport.Update(msg)
				return m, cmd
			}
		}

		// List pane key handling.
		switch teainput.KeyName(msg) {
		case "q", "ctrl+c":
			return m, tea.Quit
		case "esc":
			return m, tea.Quit
		case "up", "k":
			if m.cursor > 0 {
				m.cursor--
			}
		case "down", "j":
			if m.cursor < len(m.rows)-1 {
				m.cursor++
			}
		case "right":
			m.cursor = max(min(m.cursor+m.visibleCount(), len(m.rows)-1), 0)
		case "left":
			m.cursor = max(m.cursor-m.visibleCount(), 0)
		case "home", "g":
			m.cursor = 0
		case "end", "G":
			m.cursor = max(len(m.rows)-1, 0)
		default:
			// Every other key belongs to the source, as an action on the selected row.
			var row *R
			if len(m.rows) > 0 {
				row = &m.rows[m.cursor]
			}
			if a, ok := m.source.action(teainput.KeyName(msg), row); ok {
				// One load at a time: a reload waits for the page or reload in flight.
				if a.reload && m.loading {
					return m, nil
				}
				if a.detailTitle != "" {
					m.mode = modeDetail
					m.detailLoading = true
					m.detailTitle = a.detailTitle
				}
				if a.reload {
					m.loading = true
				}
				return m, a.cmd
			}
		}
		m.offset = m.clampedOffset()
		return m.maybeFetch()
	}
	return m, nil
}

// wrappedDetail is the detail text with long lines wrapped to the pane width,
// since the viewport clips them at the pane edge. Box rows and URLs stay on one
// row, because wrapping would break the box borders or the link; ←/→ pans to
// their clipped ends.
func (m tableModel[R, C]) wrappedDetail() string {
	lines := strings.Split(m.detailContent, "\n")
	for i, line := range lines {
		plain := strings.TrimSpace(ansi.Strip(line))
		if strings.IndexAny(plain, "╭│╰") == 0 || strings.Contains(plain, "://") {
			continue
		}
		lines[i] = ansi.Wrap(line, m.viewport.Width(), "")
	}
	return strings.Join(lines, "\n")
}

// clampedOffset returns the scroll offset that keeps the cursor visible.
func (m tableModel[R, C]) clampedOffset() int {
	visible := m.visibleCount()
	offset := min(m.offset, m.cursor)
	if m.cursor >= offset+visible {
		offset = m.cursor - visible + 1
	}
	return max(offset, 0)
}

func (m tableModel[R, C]) View() tea.View { return tea.NewView(m.render()) }

func (m tableModel[R, C]) render() string {
	if m.mode == modeDetail {
		faint := m.styles.r.NewStyle().Foreground(colN7)
		lines := []string{m.detailTitle}
		if m.detailLoading {
			lines = append(lines, "Loading…")
		} else {
			lines = append(lines, m.viewport.View())
		}
		footer := faint.Render("↑/↓ scroll · ←/→ pan · esc back · q quit")
		lines = append(lines, footer)
		return strings.Join(lines, "\n")
	}

	lines := m.headingRows()
	if len(m.rows) == 0 {
		// The empty text only once no page is still on its way.
		text := m.source.emptyText()
		switch {
		case m.loadErr != nil:
			// The error carries the server's message.
			text = "Could not load: " + textutil.EscapeControlOneLine(m.loadErr.Error())
		case m.loading:
			text = "Loading…"
		}
		lines = append(lines, m.styles.r.NewStyle().Foreground(colN9).Render(text))
		if legend, _ := m.source.legend(); legend != "" {
			lines = append(lines, m.styles.r.NewStyle().Foreground(colN7).Render(legend))
		}
		return strings.Join(lines, "\n") + "\n"
	}

	visible := m.visibleCount()
	lines = append(lines, m.source.renderHeader(m.cols))
	for i := m.offset; i < m.offset+visible && i < len(m.rows); i++ {
		lines = append(lines, m.source.renderRow(m.cols, m.rows[i], i == m.cursor))
	}
	lines = append(lines, m.renderHint())
	return strings.Join(lines, "\n") + "\n"
}

// Key legends for the runs table's hint line: the full one, and the keys alone
// for when the full one leaves no room for the rest of the hint.
const (
	hintLegend      = "↑/↓ navigate · ←/→ page · ↵ mlflow · i info · L logs · q quit"
	hintLegendShort = "↑/↓ ←/→ ↵ i L q"
)

// renderHint is the faint one-line hint: the key legend, the cursor position,
// the paging state (loading / load failed) and, in a narrow terminal, the
// columns the layout has hidden. It must fit the terminal, or bubbletea cuts
// off its end, so it gives up detail in steps: the legend shrinks to its keys,
// then the hidden columns are counted instead of named, then the legend goes,
// and as a last resort the line is truncated.
func (m tableModel[R, C]) renderHint() string {
	faint := m.styles.r.NewStyle().Foreground(colN7)
	hidden := m.cols.hiddenNames()
	legend, legendShort := m.source.legend()
	variants := []struct {
		legend string
		note   string
	}{
		{legend, hiddenNote(hidden, true)},
		{legendShort, hiddenNote(hidden, true)},
		{legendShort, hiddenNote(hidden, false)},
		{"", hiddenNote(hidden, false)},
	}
	for _, v := range variants {
		if m.width <= 0 || lipgloss.Width(m.hintText(v.legend, v.note, true)) <= m.width {
			return faint.Render(m.hintText(v.legend, v.note, false))
		}
	}
	last := variants[len(variants)-1]
	return faint.Render(truncate(m.hintText(last.legend, last.note, false), m.width))
}

// hintText assembles the hint from its (possibly empty) legend and
// hidden-columns note. With widest set, the row counter and paging state take
// the widest form they have while pages load ("row N/N (loading…)"), so the
// choice of variant doesn't change as the cursor moves or a page loads. A load
// failure is permanent, so it is measured as is.
func (m tableModel[R, C]) hintText(legend, note string, widest bool) string {
	row, state := m.cursor+1, ""
	switch {
	case m.loadErr != nil:
		state = " (load failed)"
	case widest, m.loading:
		state = " (loading…)"
	}
	if widest {
		row = len(m.rows)
	}
	hint := fmt.Sprintf("row %d/%d%s%s", row, len(m.rows), state, note)
	if legend == "" {
		return hint
	}
	return legend + "  ·  " + hint
}

// hiddenNote is the hint's hidden-columns note: "" when every column is shown,
// otherwise the hidden columns by name, or just their count when names is
// false.
func hiddenNote(hidden []string, names bool) string {
	switch {
	case len(hidden) == 0:
		return ""
	case names:
		return "  ·  hidden: " + strings.Join(hidden, ", ")
	case len(hidden) == 1:
		return "  ·  1 column hidden"
	default:
		return fmt.Sprintf("  ·  %d columns hidden", len(hidden))
	}
}

// runsSource is the `air list` table source: Jobs runs, paged from fetcher. A
// nil fetcher gives a fixed table with no paging and no row actions.
type runsSource struct {
	styles  listStyles
	fetcher *runFetcher
	links   bool
}

func (s runsSource) next(n int) ([]listRow, error) { return s.fetcher.next(n) }

func (s runsSource) more() bool { return s.fetcher != nil && !s.fetcher.exhausted }

func (s runsSource) layout(rows []listRow, width int) listCols {
	return layoutListCols(rows, width)
}

func (s runsSource) renderHeader(cols listCols) string { return s.styles.renderHeader(cols) }

func (s runsSource) renderRow(cols listCols, row listRow, selected bool) string {
	// Experiment names often share a prefix and differ at the end, so a
	// shrunk cell keeps the end. The one-shot table keeps the start, so its
	// output stays as scripts already see it.
	row.Experiment = truncateStart(row.Experiment, cols.experiment)
	return s.styles.renderRow(cols, row, selected, s.links)
}

func (s runsSource) action(key string, selected *listRow) (rowAction, bool) {
	if s.fetcher == nil || selected == nil {
		return rowAction{}, false
	}
	row := *selected
	switch key {
	case "enter":
		// Open the selected run's MLflow page in the browser.
		if url := row.MLflowURL; url != "" && url != "-" {
			return rowAction{cmd: s.openURL(url)}, true
		}
	case "i":
		// Open the run details pane; the fetch fills it in.
		runID, _ := parseRunID(row.RunID)
		return rowAction{detailTitle: "Run Details", cmd: s.fetchRunDetail(runID, row.taskKey())}, true
	case "L", "l":
		// Open the logs snapshot pane; the fetch fills it in.
		runID, _ := parseRunID(row.RunID)
		return rowAction{detailTitle: "Logs Snapshot", cmd: s.fetchRunLogs(runID, row.taskKey())}, true
	}
	return rowAction{}, false
}

func (s runsSource) heading() string { return "" }

func (s runsSource) legend() (full, short string) { return hintLegend, hintLegendShort }

func (s runsSource) emptyText() string { return "No runs found." }

// fetchRunDetail returns a tea.Cmd that fetches the details of the run's task
// in the background.
func (s runsSource) fetchRunDetail(runID int64, taskKey string) tea.Cmd {
	ctx := s.fetcher.ctx
	w := s.fetcher.w
	return func() tea.Msg {
		body, err := runDetailText(ctx, w, runID, taskKey)
		if err != nil {
			return detailMsg{title: "Run Details", err: err}
		}
		return detailMsg{title: "Run Details", body: body}
	}
}

// fetchRunLogs returns a tea.Cmd that fetches a log snapshot in the background.
func (s runsSource) fetchRunLogs(runID int64, taskKey string) tea.Cmd {
	ctx := s.fetcher.ctx
	w := s.fetcher.w
	return func() tea.Msg {
		body, err := runLogsSnapshot(ctx, w, runID, taskKey)
		if err != nil {
			return detailMsg{title: "Logs Snapshot", err: err}
		}
		return detailMsg{title: "Logs Snapshot", body: body}
	}
}

// openURL opens a URL in the user's default browser, best-effort.
func (s runsSource) openURL(url string) tea.Cmd {
	ctx := s.fetcher.ctx
	return func() tea.Msg {
		_ = browser.Open(ctx, url)
		return nil
	}
}

// parseRunID parses a run id string to int64. Rows carry a formatted int64, so
// this only fails on an unexpectedly malformed value.
func parseRunID(runIDStr string) (int64, error) {
	return strconv.ParseInt(runIDStr, 10, 64)
}
