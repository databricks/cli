package aircmd

import (
	"errors"
	"io"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/cmdio/teainput"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// testPoolRow is a workload on a GPU Pool: a second kind of row, with its own
// columns, that the table shows from a source other than the runs fetcher. A
// notebook row has no details and no logs.
type testPoolRow struct {
	pos, run, kind, owner, priority, gpus, status, message string
}

func (r testPoolRow) cells() []string {
	return []string{r.pos, r.run, r.kind, r.owner, r.priority, r.gpus, r.status, r.message}
}

var testPoolTitles = []string{"POS", "RUN", "KIND", "OWNER", "PRIORITY", "GPUS", "STATUS", "MESSAGE"}

func testPoolRows() []testPoolRow {
	const waiting = "Waiting for GPU Pool capacity"
	return []testPoolRow{
		{pos: "-", run: "8841", kind: "job", owner: "bob@example.com", priority: "NORMAL", gpus: "8", status: "RUNNING"},
		{pos: "1", run: "8850", kind: "job", owner: "alice@example.com", priority: "HIGH", gpus: "8", status: "QUEUED", message: waiting},
		{pos: "2", run: "nb-41c", kind: "notebook", owner: "cara@example.com", priority: "NORMAL", gpus: "8", status: "QUEUED", message: waiting},
		{pos: "3", run: "8846", kind: "job", owner: "dan@example.com", priority: "PREEMPTABLE", gpus: "8", status: "QUEUED", message: waiting},
	}
}

// testPoolCols is the pool source's layout: one width per column, and whether a
// narrow terminal has dropped MESSAGE, the last column.
type testPoolCols struct {
	widths      []int
	hideMessage bool
}

func (c testPoolCols) shown() int {
	if c.hideMessage {
		return len(c.widths) - 1
	}
	return len(c.widths)
}

func (c testPoolCols) hiddenNames() []string {
	return testPoolTitles[c.shown():]
}

func (c testPoolCols) tableWidth() int {
	w := 1
	for _, width := range c.widths[:c.shown()] {
		w += width + 2
	}
	return w
}

// testPoolSource serves pool rows. pending holds the batches a later page
// returns; with none, the table is fixed. A page fails with err when it is set.
// summary is the heading, and reloaded the rows the r key reloads to.
type testPoolSource struct {
	styles   listStyles
	pending  [][]testPoolRow
	err      error
	summary  string
	reloaded []testPoolRow
}

func (s *testPoolSource) next(int) ([]testPoolRow, error) {
	if s.err != nil {
		return nil, s.err
	}
	rows := s.pending[0]
	s.pending = s.pending[1:]
	return rows, nil
}

func (s *testPoolSource) more() bool { return len(s.pending) > 0 }

func (s *testPoolSource) layout(rows []testPoolRow, width int) testPoolCols {
	c := testPoolCols{widths: make([]int, len(testPoolTitles))}
	for i, title := range testPoolTitles {
		c.widths[i] = lipgloss.Width(title)
	}
	for _, row := range rows {
		for i, text := range row.cells() {
			c.widths[i] = max(c.widths[i], lipgloss.Width(text))
		}
	}
	c.hideMessage = width > 0 && c.tableWidth() > width
	return c
}

func (s *testPoolSource) renderHeader(cols testPoolCols) string {
	cells := []string{" "}
	for i, title := range testPoolTitles[:cols.shown()] {
		cells = append(cells, pad(title, cols.widths[i], false))
	}
	return strings.TrimRight(strings.Join(cells, "  "), " ")
}

func (s *testPoolSource) renderRow(cols testPoolCols, row testPoolRow, selected bool) string {
	base := s.styles.r.NewStyle()
	gutter := " "
	if selected {
		gutter = "▸"
	}
	cells := []string{gutter}
	for i, text := range row.cells()[:cols.shown()] {
		cells = append(cells, s.styles.cell(base, text, cols.widths[i], colN11, false, false, ""))
	}
	return strings.TrimRight(strings.Join(cells, "  "), " ")
}

func (s *testPoolSource) action(key string, selected *testPoolRow) (rowAction, bool) {
	if key == "r" {
		next := &testPoolSource{styles: s.styles, summary: s.summary + " (reloaded)"}
		rows := s.reloaded
		return rowAction{reload: true, cmd: func() tea.Msg {
			if rows == nil {
				return reloadMsg[testPoolRow, testPoolCols]{err: errors.New("reload failed")}
			}
			return reloadMsg[testPoolRow, testPoolCols]{source: next, rows: rows}
		}}, true
	}
	if selected == nil || selected.kind == "notebook" {
		return rowAction{}, false
	}
	row := *selected
	switch key {
	case "i":
		return s.detail("Run Details", "details of run "+row.run), true
	case "L", "l":
		return s.detail("Logs Snapshot", "logs of run "+row.run), true
	}
	return rowAction{}, false
}

func (s *testPoolSource) detail(title, body string) rowAction {
	return rowAction{detailTitle: title, cmd: func() tea.Msg {
		return detailMsg{title: title, body: body}
	}}
}

func (s *testPoolSource) heading() string { return s.summary }

func (s *testPoolSource) legend() (full, short string) {
	return "↑/↓ navigate · ←/→ page · i info · L logs · q quit", "↑/↓ ←/→ i L q"
}

func (s *testPoolSource) emptyText() string { return "No workloads found." }

type testPoolModel = tableModel[testPoolRow, testPoolCols]

func newTestPoolModel(t *testing.T, rows []testPoolRow, pending ...[]testPoolRow) testPoolModel {
	return newTestPoolModelFrom(t, &testPoolSource{pending: pending}, rows)
}

func newTestPoolModelFrom(t *testing.T, s *testPoolSource, rows []testPoolRow) testPoolModel {
	r, _ := cmdio.NewRenderer(cmdio.MockDiscard(t.Context()), io.Discard)
	s.styles = newListStyles(r)
	return newTableModel[testPoolRow, testPoolCols](r, s, rows)
}

// updatePoolModel runs one update through the tea.Model interface, as the program does.
func updatePoolModel(t *testing.T, m testPoolModel, msg tea.Msg) (testPoolModel, tea.Cmd) {
	t.Helper()
	next, cmd := m.Update(msg)
	return next.(testPoolModel), cmd
}

// plainViewLines is the rendered view as plain text lines, without trailing pad.
func plainViewLines(view string) []string {
	lines := strings.Split(strings.TrimRight(ansi.Strip(view), "\n"), "\n")
	for i, line := range lines {
		lines[i] = strings.TrimRight(line, " ")
	}
	return lines
}

func TestTableModelRendersPoolRows(t *testing.T) {
	m, cmd := updatePoolModel(t, newTestPoolModel(t, testPoolRows()), tea.WindowSizeMsg{Width: 200, Height: 24})
	assert.Nil(t, cmd, "a source with no more rows is never asked for a page")

	assert.Equal(t, []string{
		"   POS  RUN     KIND      OWNER              PRIORITY     GPUS  STATUS   MESSAGE",
		"▸  -    8841    job       bob@example.com    NORMAL       8     RUNNING",
		"   1    8850    job       alice@example.com  HIGH         8     QUEUED   Waiting for GPU Pool capacity",
		"   2    nb-41c  notebook  cara@example.com   NORMAL       8     QUEUED   Waiting for GPU Pool capacity",
		"   3    8846    job       dan@example.com    PREEMPTABLE  8     QUEUED   Waiting for GPU Pool capacity",
		"↑/↓ navigate · ←/→ page · i info · L logs · q quit  ·  row 1/4",
	}, plainViewLines(m.render()))

	// The cursor moves over every row, the notebook row included.
	m, _ = updatePoolModel(t, m, teainput.Press("end"))
	assert.Equal(t, 3, m.cursor)
	lines := plainViewLines(m.render())
	assert.True(t, strings.HasPrefix(lines[4], "▸  3    8846"), lines[4])
	assert.Contains(t, lines[5], "row 4/4")
}

func TestTableModelRowActionsComeFromTheSource(t *testing.T) {
	m, _ := updatePoolModel(t, newTestPoolModel(t, testPoolRows()), tea.WindowSizeMsg{Width: 200, Height: 24})

	// A job row has details and logs: the key opens the pane under the source's
	// title and the source's command fills it in.
	m, _ = updatePoolModel(t, m, teainput.Type("j"))
	for key, want := range map[string]struct{ title, body string }{
		"i": {
			title: "Run Details",
			body:  "details of run 8850",
		},
		"l": {
			title: "Logs Snapshot",
			body:  "logs of run 8850",
		},
		"L": {
			title: "Logs Snapshot",
			body:  "logs of run 8850",
		},
	} {
		opened, cmd := updatePoolModel(t, m, teainput.Type(key))
		require.Equal(t, modeDetail, opened.mode, key)
		assert.True(t, opened.detailLoading, key)
		assert.Equal(t, want.title, opened.detailTitle, key)
		require.NotNil(t, cmd, key)

		filled, _ := updatePoolModel(t, opened, cmd())
		assert.False(t, filled.detailLoading, key)
		view := filled.render()
		assert.Contains(t, view, want.title, key)
		assert.Contains(t, view, want.body, key)
	}

	// Enter is not an action of this source, so it does nothing on any row.
	same, cmd := updatePoolModel(t, m, teainput.Press("enter"))
	assert.Equal(t, modeList, same.mode)
	assert.Nil(t, cmd)

	// A notebook row has no details and no logs: the keys leave the list as it is.
	m, _ = updatePoolModel(t, m, teainput.Type("j"))
	require.Equal(t, "notebook", m.rows[m.cursor].kind)
	for _, key := range []string{"i", "l", "L"} {
		same, cmd := updatePoolModel(t, m, teainput.Type(key))
		assert.Equal(t, modeList, same.mode, key)
		assert.False(t, same.detailLoading, key)
		assert.Nil(t, cmd, key)
		assert.Equal(t, plainViewLines(m.render()), plainViewLines(same.render()), key)
	}
}

func TestTableModelHintNamesTheSourcesHiddenColumns(t *testing.T) {
	m, _ := updatePoolModel(t, newTestPoolModel(t, testPoolRows()), tea.WindowSizeMsg{Width: 80, Height: 24})
	require.Equal(t, []string{"MESSAGE"}, m.cols.hiddenNames())

	lines := plainViewLines(m.render())
	require.Len(t, lines, 6)
	assert.Equal(t, "   POS  RUN     KIND      OWNER              PRIORITY     GPUS  STATUS", lines[0])
	assert.NotContains(t, strings.Join(lines[:5], "\n"), "Waiting for GPU Pool capacity")
	// The full legend and the note do not fit in 80 cells, so the hint falls
	// back to the source's short legend.
	assert.Equal(t, "↑/↓ ←/→ i L q  ·  row 1/4  ·  hidden: MESSAGE", lines[5])
	for _, line := range lines {
		assert.LessOrEqual(t, ansi.StringWidth(line), 80, line)
	}
}

func TestTableModelEmptyTextComesFromTheSource(t *testing.T) {
	m := newTestPoolModel(t, nil)
	assert.Equal(t, []string{
		"No workloads found.",
		"↑/↓ navigate · ←/→ page · i info · L logs · q quit",
	}, plainViewLines(m.render()))
}

func TestTableModelEmptyShowsLoadingThenTheError(t *testing.T) {
	// While the first page loads the table says so, and a failed page replaces
	// that with the error rather than the empty text.
	s := &testPoolSource{pending: [][]testPoolRow{testPoolRows()}}
	m, fetch := updatePoolModel(t, newTestPoolModelFrom(t, s, nil), tea.WindowSizeMsg{Width: 200, Height: 24})
	require.NotNil(t, fetch)
	assert.Equal(t, "Loading…", plainViewLines(m.render())[0])

	s.err = errors.New("boom")
	m, _ = updatePoolModel(t, m, fetch())
	assert.Equal(t, "Could not load: boom", plainViewLines(m.render())[0])
}

func TestTableModelEscapesControlCharactersInTheLoadError(t *testing.T) {
	// The error carries the server's message, which the view prints in place.
	s := &testPoolSource{pending: [][]testPoolRow{testPoolRows()}}
	m, fetch := updatePoolModel(t, newTestPoolModelFrom(t, s, nil), tea.WindowSizeMsg{Width: 200, Height: 24})
	require.NotNil(t, fetch)
	s.err = errors.New("boom\x1b]0;title\x07\x1b[2J\nnext")
	m, _ = updatePoolModel(t, m, fetch())
	view := m.render()
	assert.NotContains(t, view, "\x1b]")
	assert.NotContains(t, view, "\x1b[2J")
	assert.Equal(t, `Could not load: boom\u001b]0;title\u0007\u001b[2J\nnext`, plainViewLines(view)[0])
}

func TestTableModelHeadingAndReload(t *testing.T) {
	// The heading sits above the table and takes its lines from the page.
	rows := testPoolRows()
	s := &testPoolSource{summary: "pool-a  GPU_8xH100\npool-b  GPU_1xA10", reloaded: rows[:2]}
	m, _ := updatePoolModel(t, newTestPoolModelFrom(t, s, rows), tea.WindowSizeMsg{Width: 200, Height: 7})
	lines := plainViewLines(m.render())
	assert.Equal(t, []string{"pool-a  GPU_8xH100", "pool-b  GPU_1xA10"}, lines[:2])
	assert.Len(t, lines, 6, "two heading lines, the header, two rows and the hint")

	// r reloads source and rows at once; the cursor stays on a row.
	m, _ = updatePoolModel(t, m, teainput.Press("end"))
	m, cmd := updatePoolModel(t, m, teainput.Type("r"))
	require.NotNil(t, cmd)
	assert.True(t, m.loading)
	_, again := updatePoolModel(t, m, teainput.Type("r"))
	assert.Nil(t, again, "a second reload waits for the first")
	m, _ = updatePoolModel(t, m, cmd())
	assert.False(t, m.loading)
	require.Len(t, m.rows, 2)
	assert.Equal(t, 1, m.cursor)
	assert.Equal(t, "pool-a  GPU_8xH100", plainViewLines(m.render())[0])
	assert.Equal(t, "pool-b  GPU_1xA10 (reloaded)", plainViewLines(m.render())[1])

	// A failed reload keeps what is shown and says why below the heading. The
	// reloaded source has no reload rows, so its next reload fails.
	m, cmd = updatePoolModel(t, m, teainput.Type("r"))
	m, _ = updatePoolModel(t, m, cmd())
	require.Len(t, m.rows, 2)
	lines = plainViewLines(m.render())
	assert.Equal(t, "Could not reload: reload failed", lines[2])
	assert.NotContains(t, lines[len(lines)-1], "(load failed)")
	assert.Len(t, lines, 6, "the error line takes a row's place")
}

func TestTableModelSourceKeysWorkWithoutRows(t *testing.T) {
	// A source key that needs no row, such as a reload, works on an empty table.
	s := &testPoolSource{reloaded: testPoolRows()}
	m, cmd := updatePoolModel(t, newTestPoolModelFrom(t, s, nil), teainput.Type("r"))
	require.NotNil(t, cmd)
	m, _ = updatePoolModel(t, m, cmd())
	assert.Len(t, m.rows, 4)
	// A row key on an empty table does nothing.
	_, cmd = updatePoolModel(t, newTestPoolModel(t, nil), teainput.Type("i"))
	assert.Nil(t, cmd)
}

func TestTableModelPagesFromTheSource(t *testing.T) {
	rows := testPoolRows()
	m := newTestPoolModel(t, rows[:2], rows[2:])

	// The cursor is within a page of the end, so the table asks for more.
	m, cmd := updatePoolModel(t, m, tea.WindowSizeMsg{Width: 200, Height: 24})
	require.NotNil(t, cmd)
	assert.True(t, m.loading)

	m, cmd = updatePoolModel(t, m, cmd())
	assert.Nil(t, cmd, "the source has no more rows")
	assert.False(t, m.loading)
	require.Len(t, m.rows, 4)
	assert.Equal(t, "nb-41c", m.rows[2].run)
	assert.Contains(t, plainViewLines(m.render())[3], "nb-41c  notebook")
}

func TestTableModelCursorStaysOnARowWhenRowsArriveLater(t *testing.T) {
	// The table starts empty and its rows arrive with the first page.
	rows := testPoolRows()
	m, fetch := updatePoolModel(t, newTestPoolModel(t, nil, rows), tea.WindowSizeMsg{Width: 200, Height: 24})
	require.NotNil(t, fetch)

	// While the page loads, no key may move the cursor off the empty table.
	for _, key := range []string{"end", "right", "left", "home", "up", "down"} {
		m, _ = updatePoolModel(t, m, teainput.Press(key))
		assert.Equal(t, 0, m.cursor, key)
	}
	m, _ = updatePoolModel(t, m, teainput.Type("G"))
	assert.Equal(t, 0, m.cursor, "G")

	// Once the rows are in, the cursor is on the first one and its keys work.
	m, _ = updatePoolModel(t, m, fetch())
	require.Len(t, m.rows, 4)
	assert.True(t, strings.HasPrefix(plainViewLines(m.render())[1], "▸  -    8841"))
	m, cmd := updatePoolModel(t, m, teainput.Type("i"))
	assert.Equal(t, modeDetail, m.mode)
	assert.NotNil(t, cmd)
}
