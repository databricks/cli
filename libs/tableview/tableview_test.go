package tableview

import (
	"strings"
	"testing"

	"charm.land/bubbles/v2/viewport"
	"github.com/databricks/cli/libs/cmdio/teainput"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRenderTableLines(t *testing.T) {
	columns := []string{"id", "name"}
	rows := [][]string{{"1", "alice"}, {"2", "bob"}}

	lines := renderTableLines(columns, rows)
	require.GreaterOrEqual(t, len(lines), 4)

	assert.Contains(t, lines[0], "id")
	assert.Contains(t, lines[0], "name")
	assert.Contains(t, lines[1], "──")
	assert.Contains(t, lines[2], "alice")
	assert.Contains(t, lines[3], "bob")
}

func TestRenderTableLinesEmpty(t *testing.T) {
	columns := []string{"id", "name"}
	var rows [][]string

	lines := renderTableLines(columns, rows)
	require.GreaterOrEqual(t, len(lines), 2)
	assert.Contains(t, lines[0], "id")
	assert.Contains(t, lines[1], "──")
}

func TestFindMatches(t *testing.T) {
	lines := []string{"header", "---", "alice", "bob", "alice again"}
	matches := findMatches(lines, "alice")
	assert.Equal(t, []int{2, 4}, matches)
}

func TestFindMatchesCaseInsensitive(t *testing.T) {
	lines := []string{"Alice", "BOB", "alice"}
	matches := findMatches(lines, "ALICE")
	assert.Equal(t, []int{0, 2}, matches)
}

func TestFindMatchesNoResults(t *testing.T) {
	lines := []string{"alice", "bob"}
	matches := findMatches(lines, "charlie")
	assert.Nil(t, matches)
}

func TestFindMatchesEmptyQuery(t *testing.T) {
	lines := []string{"alice", "bob"}
	matches := findMatches(lines, "")
	assert.Nil(t, matches)
}

func TestHighlightSearchEmptyQuery(t *testing.T) {
	result := model{}.highlightSearch("hello alice", "")
	assert.Equal(t, "hello alice", result)
}

func TestHighlightSearchWithMatch(t *testing.T) {
	result := model{}.highlightSearch("hello alice", "alice")
	assert.Contains(t, result, "alice")
	assert.Contains(t, result, "hello")
}

func TestHighlightSearchNoMatch(t *testing.T) {
	result := model{}.highlightSearch("hello bob", "alice")
	assert.Equal(t, "hello bob", result)
}

// readyModel constructs a model in the same shape Run produces, plus a viewport
// large enough that the cursor visibility logic does not need to scroll.
func readyModel(columns []string, rows [][]string, viewportHeight int) model {
	all := renderTableLines(columns, rows)
	m := model{
		header: all[:headerLines],
		lines:  all[headerLines:],
	}
	m.viewport = viewport.New(viewport.WithWidth(80), viewport.WithHeight(viewportHeight))
	m.viewport.SetContent(m.renderContent())
	m.ready = true
	return m
}

func TestViewKeepsHeaderAboveScrollableContent(t *testing.T) {
	columns := []string{"id", "name"}
	rows := [][]string{{"1", "alice"}, {"2", "bob"}, {"3", "carol"}}
	m := readyModel(columns, rows, 2)

	// Scroll the viewport down so the first data row falls below the top
	// of the viewport. Before the sticky-header change this would also push
	// the column header off-screen and never bring it back.
	m.viewport.SetYOffset(1)

	out := m.render()
	headerIdx := strings.Index(out, "id")
	carolIdx := strings.Index(out, "carol")
	require.NotEqual(t, -1, headerIdx, "View output must contain the column header")
	require.NotEqual(t, -1, carolIdx, "View output must contain the visible row after scrolling")
	assert.Less(t, headerIdx, carolIdx, "column header must render above the scrolled rows")
}

func TestModelDataRowCountExcludesHeader(t *testing.T) {
	m := readyModel([]string{"id"}, [][]string{{"1"}, {"2"}, {"3"}}, 5)
	assert.Equal(t, 3, m.dataRowCount())
}

func TestMoveCursorClampsAtZeroAndLast(t *testing.T) {
	m := readyModel([]string{"id"}, [][]string{{"1"}, {"2"}, {"3"}}, 5)
	m.moveCursor(-100)
	assert.Equal(t, 0, m.cursor, "cursor should clamp to first data row, not below")
	m.moveCursor(100)
	assert.Equal(t, 2, m.cursor, "cursor should clamp to last data row")
}

func TestSearchBackspaceRemovesWholeRune(t *testing.T) {
	m := readyModel([]string{"name"}, [][]string{{"café"}}, 5)
	m.searching = true
	m.searchInput = "café"

	next, _ := m.Update(teainput.Press("backspace"))
	assert.Equal(t, "caf", next.(model).searchInput)
}

func TestSearchPasteStopsAtLineBreak(t *testing.T) {
	m := readyModel([]string{"name"}, [][]string{{"item-1"}}, 5)
	m.searching = true

	next, _ := m.Update(teainput.Paste("item-1\n"))
	assert.Equal(t, "item-1", next.(model).searchInput)
}

// A text-only burst is not a key. The viewport matches the raw text as a key
// name, so forwarding it would scroll the view while the cursor stays put.
func TestTypedTextBurstDoesNotScrollViewport(t *testing.T) {
	m := readyModel([]string{"id"}, [][]string{{"1"}, {"2"}, {"3"}}, 2)

	next, _ := m.Update(teainput.Type("down"))
	got := next.(model)
	assert.Equal(t, 0, got.cursor)
	assert.Equal(t, 0, got.viewport.YOffset())
}
