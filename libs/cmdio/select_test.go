package cmdio

import (
	"strings"
	"testing"

	"github.com/databricks/cli/libs/cmdio/teainput"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// An empty bracketed paste in search mode resets the cursor to the first match,
// as it did before key decoding moved to teainput.
func TestSelectSearchEmptyPasteResetsCursor(t *testing.T) {
	items := []Tuple{{"a", "1"}, {"b", "2"}, {"c", "3"}}
	m, err := newSelectModel(SelectOptions{
		Label:             "Pick",
		Items:             items,
		StartInSearchMode: true,
		Searcher: func(input string, idx int) bool {
			return strings.Contains(items[idx].Name, input)
		},
	}, false)
	require.NoError(t, err)

	m.Update(teainput.Press("down"))
	require.Equal(t, 1, m.cursor)

	m.Update(teainput.Paste(""))
	assert.Equal(t, 0, m.cursor)
	assert.Empty(t, m.filter)
}

// Outside search mode a paste runs through the same per-rune shortcuts as
// typed text, so pasted "j" moves the cursor and pasted "/" opens search.
func TestSelectPasteOutsideSearchActsAsKeys(t *testing.T) {
	items := []Tuple{{"alpha", "1"}, {"beta", "2"}, {"gamma", "3"}}
	opts := SelectOptions{
		Label: "Pick",
		Items: items,
		Searcher: func(input string, idx int) bool {
			return strings.Contains(items[idx].Name, input)
		},
	}
	m, err := newSelectModel(opts, false)
	require.NoError(t, err)

	next, _ := m.Update(teainput.Paste("j"))
	m = next.(*selectModel)
	assert.Equal(t, 1, m.cursor)

	next, _ = m.Update(teainput.Paste("/"))
	m = next.(*selectModel)
	assert.True(t, m.searchActive)
}

func TestSelectModelNoColor(t *testing.T) {
	opts := SelectOptions{Label: "Pick", Items: []Tuple{{"a", "1"}}}

	m, err := newSelectModel(opts, true)
	require.NoError(t, err)
	assert.Contains(t, m.View(), ansiBlue)

	// NO_COLOR drops the blue "?" but keeps bold/underline on the cursor row.
	m, err = newSelectModel(opts, false)
	require.NoError(t, err)
	v := m.View()
	assert.NotContains(t, v, ansiBlue)
	assert.Contains(t, v, ansiBold)
	assert.Contains(t, v, ansiUnderline)
}

func TestRunSelectNoColor(t *testing.T) {
	opts := SelectOptions{Label: "Pick", Items: []Tuple{{"a", "1"}, {"b", "2"}}}
	run := func(c *cmdIO) error {
		_, err := RunSelect(InContext(t.Context(), c), opts)
		return err
	}

	assert.Contains(t, runWithKeys(t, false, "Pick", "\r", run), ansiBlue)

	// NO_COLOR: the prompt still runs, without the blue "?", but the cursor
	// row keeps its bold and underline.
	out := runWithKeys(t, true, "Pick", "\r", run)
	assert.NotContains(t, out, ansiBlue)
	assert.Contains(t, out, ansiBold)
	assert.Contains(t, out, ansiUnderline)
}

// A paste is text, not keys: outside search it neither moves the cursor nor
// opens search, and inside search it is appended literally, "/" included.
func TestSelectPaste(t *testing.T) {
	opts := SelectOptions{
		Label: "Pick",
		Items: []Tuple{{"alpha", "1"}, {"beta", "2"}, {"gamma", "3"}},
		Searcher: func(input string, idx int) bool {
			return strings.Contains(strings.ToLower(input), "a")
		},
	}
	m, err := newSelectModel(opts, false)
	require.NoError(t, err)

	next, _ := m.Update(teainput.Paste("j/"))
	m = next.(*selectModel)
	assert.Equal(t, 0, m.cursor, "a pasted j must not move the cursor")
	assert.False(t, m.searchActive, "a pasted / must not open search")
	assert.Empty(t, m.filter)

	next, _ = m.Update(teainput.Press("/"))
	m = next.(*selectModel)
	require.True(t, m.searchActive)

	next, _ = m.Update(teainput.Paste("b/x"))
	m = next.(*selectModel)
	assert.True(t, m.searchActive, "a pasted / inside search is literal")
	assert.Equal(t, "b/x", m.filter)

	next, _ = m.Update(teainput.Paste("y\nz"))
	m = next.(*selectModel)
	assert.Equal(t, "b/xy", m.filter, "a pasted line break ends the pasted text")
}
