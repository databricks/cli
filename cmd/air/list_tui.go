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

// listModel is the inline, navigable runs table. It lazily pages older runs from
// the fetcher as the cursor nears the end of the loaded rows. fetcher is nil for
// a fixed, non-paging table (e.g. in tests).
type listModel struct {
	rows    []listRow
	styles  listStyles
	cols    listCols
	links   bool
	fetcher *runFetcher
	loading bool
	loadErr error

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

func newListModel(r *cmdio.Renderer, f *runFetcher, rows []listRow, links bool) listModel {
	vp := viewport.New()
	vp.SetHorizontalStep(detailHorizontalStep)
	return listModel{
		rows:     rows,
		styles:   newListStyles(r),
		cols:     computeListCols(rows),
		links:    links,
		fetcher:  f,
		mode:     modeList,
		viewport: vp,
	}
}

func (m listModel) Init() tea.Cmd { return nil }

// moreRowsMsg carries a lazily fetched batch of rows, or the error that ended paging.
type moreRowsMsg struct {
	rows []listRow
	err  error
}

// fetchCmd pulls the next batch of rows in the background; sets loading so only
// one runs at a time, and returns the updated model with the fetch command.
func (m listModel) fetchCmd() (listModel, tea.Cmd) {
	m.loading = true
	f := m.fetcher
	return m, func() tea.Msg {
		rows, err := f.next(listPageRows)
		return moreRowsMsg{rows: rows, err: err}
	}
}

// maybeFetch starts a fetch when the cursor nears the end of the loaded rows and
// more runs may still exist.
func (m listModel) maybeFetch() (listModel, tea.Cmd) {
	if m.fetcher == nil || m.loading || m.loadErr != nil || m.fetcher.exhausted {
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
// more than fits below the header and hint.
func (m listModel) visibleCount() int {
	n := min(listPageRows, len(m.rows))
	if m.height > 0 {
		n = min(n, m.height-3)
	}
	return max(1, n)
}

func (m listModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.height = msg.Height
		m.width = msg.Width
		m.cols = layoutListCols(m.rows, m.width)
		m.viewport.SetWidth(msg.Width)
		m.viewport.SetHeight(max(msg.Height-3, 1))
		m.viewport.SetContent(m.wrappedDetail())
		m.offset = m.clampedOffset()
		return m.maybeFetch()

	case moreRowsMsg:
		m.loading = false
		if msg.err != nil {
			m.loadErr = msg.err
			return m, nil
		}
		m.rows = append(m.rows, msg.rows...)
		// A new page can only widen the natural columns, so the layout moves one
		// way as pages load: a column may compact or disappear, never reappear.
		m.cols = layoutListCols(m.rows, m.width)
		m.offset = m.clampedOffset()
		// A page with no matches but more to scan: keep paging so the cursor isn't
		// stuck at the end of the loaded rows.
		if len(msg.rows) == 0 && !m.fetcher.exhausted {
			return m.fetchCmd()
		}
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
			m.cursor = min(m.cursor+m.visibleCount(), len(m.rows)-1)
		case "left":
			m.cursor = max(m.cursor-m.visibleCount(), 0)
		case "home", "g":
			m.cursor = 0
		case "end", "G":
			m.cursor = len(m.rows) - 1
		case "enter":
			// Open the selected run's MLflow page in the browser.
			if m.fetcher != nil && len(m.rows) > 0 {
				if url := m.rows[m.cursor].MLflowURL; url != "" && url != "-" {
					return m, m.openURL(url)
				}
			}
		case "i":
			// Open the run details pane; the fetch fills it in.
			if m.fetcher != nil && len(m.rows) > 0 {
				m.mode = modeDetail
				m.detailLoading = true
				m.detailTitle = "Run Details"
				runID, _ := parseRunID(m.rows[m.cursor].RunID)
				return m, m.fetchRunDetail(runID, m.rows[m.cursor].taskKey())
			}
		case "L", "l":
			// Open the logs snapshot pane; the fetch fills it in.
			if m.fetcher != nil && len(m.rows) > 0 {
				m.mode = modeDetail
				m.detailLoading = true
				m.detailTitle = "Logs Snapshot"
				runID, _ := parseRunID(m.rows[m.cursor].RunID)
				return m, m.fetchRunLogs(runID, m.rows[m.cursor].taskKey())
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
func (m listModel) wrappedDetail() string {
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
func (m listModel) clampedOffset() int {
	visible := m.visibleCount()
	offset := min(m.offset, m.cursor)
	if m.cursor >= offset+visible {
		offset = m.cursor - visible + 1
	}
	return max(offset, 0)
}

func (m listModel) View() tea.View { return tea.NewView(m.render()) }

func (m listModel) render() string {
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

	if len(m.rows) == 0 {
		return m.styles.r.NewStyle().Foreground(colN9).Render("No runs found.") + "\n"
	}

	visible := m.visibleCount()
	lines := []string{m.styles.renderHeader(m.cols)}
	for i := m.offset; i < m.offset+visible && i < len(m.rows); i++ {
		row := m.rows[i]
		// Experiment names often share a prefix and differ at the end, so a
		// shrunk cell keeps the end. The one-shot table keeps the start, so its
		// output stays as scripts already see it.
		row.Experiment = truncateStart(row.Experiment, m.cols.experiment)
		lines = append(lines, m.styles.renderRow(m.cols, row, i == m.cursor, m.links))
	}
	lines = append(lines, m.renderHint())
	return strings.Join(lines, "\n") + "\n"
}

// Key legends for the hint line: the full one, and the keys alone for when the
// full one leaves no room for the rest of the hint.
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
func (m listModel) renderHint() string {
	faint := m.styles.r.NewStyle().Foreground(colN7)
	hidden := m.cols.hiddenNames()
	variants := []struct {
		legend string
		note   string
	}{
		{hintLegend, hiddenNote(hidden, true)},
		{hintLegendShort, hiddenNote(hidden, true)},
		{hintLegendShort, hiddenNote(hidden, false)},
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
func (m listModel) hintText(legend, note string, widest bool) string {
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

// fetchRunDetail returns a tea.Cmd that fetches the details of the run's task
// in the background.
func (m listModel) fetchRunDetail(runID int64, taskKey string) tea.Cmd {
	ctx := m.fetcher.ctx
	w := m.fetcher.w
	return func() tea.Msg {
		body, err := runDetailText(ctx, w, runID, taskKey)
		if err != nil {
			return detailMsg{title: "Run Details", err: err}
		}
		return detailMsg{title: "Run Details", body: body}
	}
}

// fetchRunLogs returns a tea.Cmd that fetches a log snapshot in the background.
func (m listModel) fetchRunLogs(runID int64, taskKey string) tea.Cmd {
	ctx := m.fetcher.ctx
	w := m.fetcher.w
	return func() tea.Msg {
		body, err := runLogsSnapshot(ctx, w, runID, taskKey)
		if err != nil {
			return detailMsg{title: "Logs Snapshot", err: err}
		}
		return detailMsg{title: "Logs Snapshot", body: body}
	}
}

// openURL opens a URL in the user's default browser, best-effort.
func (m listModel) openURL(url string) tea.Cmd {
	ctx := m.fetcher.ctx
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
