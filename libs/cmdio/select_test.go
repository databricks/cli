package cmdio

import (
	"strings"
	"testing"

	"github.com/databricks/cli/libs/cmdio/teainput"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSelectModelNoColor(t *testing.T) {
	opts := SelectOptions{Label: "Pick", Items: []Tuple{{"a", "1"}}}

	m, err := newSelectModel(opts, true)
	require.NoError(t, err)
	assert.Contains(t, m.render(), ansiBlue)

	// NO_COLOR drops the blue "?" but keeps bold/underline on the cursor row.
	m, err = newSelectModel(opts, false)
	require.NoError(t, err)
	v := m.render()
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

	assert.True(t, hasSGR(runWithKeys(t, false, "Pick", "\r", run), ansiBlue))

	// NO_COLOR: the prompt still runs, without the blue "?", but the cursor
	// row keeps its bold and underline.
	out := runWithKeys(t, true, "Pick", "\r", run)
	assert.False(t, hasSGR(out, ansiBlue))
	assert.True(t, hasSGR(out, ansiBold))
	assert.True(t, hasSGR(out, ansiUnderline))
}

// A paste is text, not keys: outside search it neither moves the cursor nor
// opens search, and inside search it is appended literally, "/" included.
func TestSelectPaste(t *testing.T) {
	items := []Tuple{{"alpha", "1"}, {"beta", "2"}, {"gamma", "3"}}
	opts := SelectOptions{
		Label: "Pick",
		Items: items,
		Searcher: func(input string, idx int) bool {
			return strings.Contains(strings.ToLower(items[idx].Name), strings.ToLower(input))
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

// A paste that starts with a line break has no first line to add. It must not
// reset the match cursor, or Enter would choose a different item.
func TestSelectPasteWithoutFirstLineKeepsCursor(t *testing.T) {
	items := []Tuple{{"alpha", "1"}, {"beta", "2"}, {"gamma", "3"}}
	opts := SelectOptions{
		Label: "Pick",
		Items: items,
		Searcher: func(input string, idx int) bool {
			return strings.Contains(strings.ToLower(items[idx].Name), strings.ToLower(input))
		},
	}
	m, err := newSelectModel(opts, false)
	require.NoError(t, err)
	m.searchActive = true
	m.appendFilter("a")
	m.cursorDown()
	require.Equal(t, 1, m.cursor)

	next, _ := m.Update(teainput.Paste("\nfoo"))
	m = next.(*selectModel)
	assert.Equal(t, 1, m.cursor, "a paste with no first line must not move the cursor")
	assert.Equal(t, "a", m.filter)
}

func TestSelectModelEscapesControlCharacters(t *testing.T) {
	const raw = "a\x1b]0;t\x07\x1b[2J\rb"
	const escaped = `a\u001b]0;t\u0007\u001b[2J\rb`
	opts := SelectOptions{
		Label: "Pick " + raw,
		// An item the caller styled itself keeps its colors.
		Items: []Tuple{{ansiGreen + "●" + ansiReset + " first " + raw, "1"}, {"second " + raw, "2"}},
		// Templates built from a value, as bundle init does with a description.
		Selected: "Chosen " + raw + ": {{.Name}}",
	}
	m, err := newSelectModel(opts, false)
	require.NoError(t, err)

	for _, submitted := range []bool{false, true} {
		m.submitted = submitted
		v := m.render()
		assert.NotContains(t, v, "\x1b]")
		assert.NotContains(t, v, "\x1b[2J")
		assert.NotContains(t, v, "\x07")
		assert.NotContains(t, v, "\r")
		assert.Contains(t, v, ansiGreen+"●"+ansiReset+" first "+escaped)
		assert.NotContains(t, v, "template error")
		if submitted {
			assert.Contains(t, v, "Chosen "+escaped)
		} else {
			assert.Contains(t, v, "Pick "+escaped)
			assert.Contains(t, v, "second "+escaped)
		}
	}
}

func TestSelectModelEscapesControlCharactersInTemplateErrors(t *testing.T) {
	// The error quotes the action that failed as it is written in the template,
	// here with a color code and a clear-screen sequence in a string.
	const failing = "{{index \"a\x1b[31m\x1b[2J\" 99}}"
	const escaped = `<index "a\u001b[31m\u001b[2J" 99>`
	opts := SelectOptions{
		Label:         "Pick",
		Items:         []Tuple{{"first", "1"}, {"second", "2"}},
		LabelTemplate: failing,
		Active:        failing,
		Inactive:      failing,
		Selected:      failing,
	}
	m, err := newSelectModel(opts, true)
	require.NoError(t, err)

	v := m.render()
	assert.NotContains(t, v, "\x1b[31m")
	assert.NotContains(t, v, "\x1b[2J")
	assert.Contains(t, v, "[label template error: ")
	// The label, the active item and the inactive item.
	assert.Equal(t, 3, strings.Count(v, escaped))

	m.submitted = true
	v = m.render()
	assert.NotContains(t, v, "\x1b[31m")
	assert.Contains(t, v, "[selected template error: ")
	assert.Equal(t, 1, strings.Count(v, escaped))
}

func TestPromptFunctionsStyleEachLine(t *testing.T) {
	// A style left on at the end of a line is reset there when the prompt is
	// written, so each line of a multi-line value gets the style by itself.
	bold := promptFuncMap(false)["bold"].(func(any) string)
	assert.Equal(t, ansiBold+"one"+ansiReset, bold("one"))
	assert.Equal(t, ansiBold+"one"+ansiReset+"\n"+ansiBold+"two"+ansiReset, bold("one\ntwo"))

	opts := SelectOptions{Label: "Pick", Items: []Tuple{{"one\ntwo", "1"}}}
	m, err := newSelectModel(opts, false)
	require.NoError(t, err)
	// The active item is underlined; it is shown as the tuple it is.
	assert.Contains(t, m.render(), ansiUnderline+"{one"+ansiReset+"\n"+ansiUnderline+"two 1}"+ansiReset)
}
