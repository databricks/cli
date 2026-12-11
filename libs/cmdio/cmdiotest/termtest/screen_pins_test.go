package termtest

import (
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/termemu"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// pinCols and pinRows are the harness screen size, so the expectations below
// fail at the same coordinates on every run.
const (
	pinCols = cmdio.TestTerminalWidth
	pinRows = cmdio.TestTerminalHeight
)

// pinRender feeds input chunks to a screen the way the harness feeds a program's
// output: with the LF mapping newScreen sets, so LF returns to column 0.
func pinRender(chunks ...string) *termemu.Snapshot {
	return pinRenderMode(true, chunks...)
}

// pinRenderMode is pinRender with the LF mapping on or off. Off is the
// bubbletea-on-Windows setting, where LF moves down but keeps the column.
func pinRenderMode(lfMapping bool, chunks ...string) *termemu.Snapshot {
	var opts []termemu.ScreenOption
	if lfMapping {
		opts = append(opts, termemu.WithLFMapping())
	}
	s := termemu.NewScreen(pinCols, pinRows, opts...)
	defer func() { _ = s.Close() }()
	for _, c := range chunks {
		_, _ = s.Write([]byte(c))
	}
	return s.FlushSnapshot(false)
}

// pinRow is row i of the snapshot with trailing spaces stripped.
func pinRow(snap *termemu.Snapshot, i int) string {
	var b strings.Builder
	for _, c := range snap.Cells[i] {
		if c.Width != 0 {
			b.WriteString(c.Content)
		}
	}
	return strings.TrimRight(b.String(), " ")
}

// pinPos asserts the cursor sits at (row, col), zero-based.
func pinPos(t *testing.T, snap *termemu.Snapshot, row, col int) {
	t.Helper()
	assert.Equal(t, row, snap.Cursor.Row, "row")
	assert.Equal(t, col, snap.Cursor.Col, "col")
}

func TestScreenPin_PrintPlain(t *testing.T) {
	s := pinRender("hello")
	assert.Equal(t, "hello", pinRow(s, 0))
	pinPos(t, s, 0, 5)
}

func TestScreenPin_PrintUTF8(t *testing.T) {
	s := pinRender("café✔█")
	assert.Equal(t, "café✔█", pinRow(s, 0))
	pinPos(t, s, 0, 6)
}

func TestScreenPin_PrintAtRightMarginWraps(t *testing.T) {
	s := pinRender(strings.Repeat("x", pinCols) + "Y")
	assert.Equal(t, strings.Repeat("x", pinCols), pinRow(s, 0))
	assert.Equal(t, "Y", pinRow(s, 1))
	pinPos(t, s, 1, 1)
}

func TestScreenPin_PrintAfterCursorMoveOverwrites(t *testing.T) {
	// Moving into an existing line and writing replaces the cell at the cursor.
	s := pinRender("hello\x1b[1;3Hp")
	assert.Equal(t, "heplo", pinRow(s, 0))
	pinPos(t, s, 0, 3)
}

func TestScreenPin_Backspace(t *testing.T) {
	s := pinRender("abc\b")
	pinPos(t, s, 0, 2)
	assert.Equal(t, "abc", pinRow(s, 0))
}

func TestScreenPin_BackspaceAtCol0IsNoop(t *testing.T) {
	pinPos(t, pinRender("\b"), 0, 0)
}

func TestScreenPin_TabAdvancesToNextEighthColumn(t *testing.T) {
	cases := []struct {
		col      int
		expected int
	}{
		{0, 8},
		{1, 8},
		{7, 8},
		{8, 16},
		{9, 16},
		{63, 64},
		{64, 72},
		{72, 80},
		{116, pinCols - 1}, // clamped: the stop at 120 is past the last column
		{pinCols - 1, pinCols - 1},
	}
	for _, tc := range cases {
		// CHA moves to 0-based col tc.col; the tab then runs from there.
		s := pinRender("\x1b[" + strconv.Itoa(tc.col+1) + "G\t")
		assert.Equal(t, tc.expected, s.Cursor.Col, "from col %d", tc.col)
	}
}

func TestScreenPin_LineFeed(t *testing.T) {
	s := pinRender("ab\ncd")
	assert.Equal(t, "ab", pinRow(s, 0))
	assert.Equal(t, "cd", pinRow(s, 1))
	pinPos(t, s, 1, 2)
}

func TestScreenPin_LineFeedWithoutLNM(t *testing.T) {
	// bubbletea v2 on Windows doesn't map LF to CR LF, so the column stays.
	s := pinRenderMode(false, "ab\ncd")
	assert.Equal(t, "ab", pinRow(s, 0))
	assert.Equal(t, "  cd", pinRow(s, 1))
	pinPos(t, s, 1, 4)
}

func TestScreenPin_LineFeedScrollsAtBottom(t *testing.T) {
	s := pinRender("top\x1b[" + strconv.Itoa(pinRows) + ";1Hbottom\n")
	pinPos(t, s, pinRows-1, 0)
	assert.Empty(t, pinRow(s, 0))
	assert.Equal(t, "bottom", pinRow(s, pinRows-2))
	assert.Empty(t, pinRow(s, pinRows-1))
}

func TestScreenPin_CarriageReturn(t *testing.T) {
	s := pinRender("hello\rWORLD")
	assert.Equal(t, "WORLD", pinRow(s, 0))
	pinPos(t, s, 0, 5)
}

func TestScreenPin_CRLFThenPrint(t *testing.T) {
	s := pinRender("line1\r\nline2")
	assert.Equal(t, "line1", pinRow(s, 0))
	assert.Equal(t, "line2", pinRow(s, 1))
	pinPos(t, s, 1, 5)
}

func TestScreenPin_CursorUp(t *testing.T) {
	// CUU only changes the row; the column is preserved.
	pinPos(t, pinRender("a\r\nb\r\nc\x1b[2A"), 0, 1)
}

func TestScreenPin_CursorUpClampsAtTop(t *testing.T) {
	pinPos(t, pinRender("\x1b[99A"), 0, 0)
}

func TestScreenPin_CursorDownAndVPR(t *testing.T) {
	for _, final := range []byte{'B', 'e'} {
		pinPos(t, pinRender("\x1b[3"+string(final)), 3, 0)
	}
}

func TestScreenPin_CursorDownClampsAtBottom(t *testing.T) {
	pinPos(t, pinRender("\x1b[99B"), pinRows-1, 0)
}

func TestScreenPin_CursorForwardAndHPR(t *testing.T) {
	for _, final := range []byte{'C', 'a'} {
		pinPos(t, pinRender("\x1b[5"+string(final)), 0, 5)
	}
}

func TestScreenPin_CursorBack(t *testing.T) {
	pinPos(t, pinRender("hello\x1b[3D"), 0, 2)
}

func TestScreenPin_CursorNextLine(t *testing.T) {
	pinPos(t, pinRender("hello\x1b[1E"), 1, 0)
}

func TestScreenPin_CursorPreviousLine(t *testing.T) {
	pinPos(t, pinRender("\n\nx\x1b[2F"), 0, 0)
}

func TestScreenPin_CursorToColumn(t *testing.T) {
	// CHA 'G' and HPA '`' are equivalent.
	for _, final := range []byte{'G', '`'} {
		pinPos(t, pinRender("hello\x1b[3"+string(final)), 0, 2)
	}
}

func TestScreenPin_CursorToColumnDefaultsToOne(t *testing.T) {
	pinPos(t, pinRender("hello\x1b[G"), 0, 0)
}

func TestScreenPin_CursorToRow(t *testing.T) {
	pinPos(t, pinRender("\x1b[5d"), 4, 0)
}

func TestScreenPin_CursorPosition(t *testing.T) {
	cases := []struct {
		seq      string
		row, col int
	}{
		{"\x1b[H", 0, 0},
		{"\x1b[5;10H", 4, 9},
		{"\x1b[5;10f", 4, 9},
	}
	for _, tc := range cases {
		pinPos(t, pinRender(tc.seq), tc.row, tc.col)
	}
}

func TestScreenPin_CursorPositionClamps(t *testing.T) {
	pinPos(t, pinRender("\x1b[999;999H"), pinRows-1, pinCols-1)
}

func TestScreenPin_EraseLineToEnd(t *testing.T) {
	s := pinRender("hello world\x1b[7G\x1b[0K")
	assert.Equal(t, "hello", pinRow(s, 0))
}

func TestScreenPin_EraseLineFromStart(t *testing.T) {
	s := pinRender("hello world\x1b[7G\x1b[1K")
	assert.Equal(t, "       orld", pinRow(s, 0))
}

func TestScreenPin_EraseLineWhole(t *testing.T) {
	assert.Empty(t, pinRow(pinRender("hello\x1b[2K"), 0))
}

func TestScreenPin_EraseLineDefaultsToZero(t *testing.T) {
	assert.Equal(t, "he", pinRow(pinRender("hello\x1b[3G\x1b[K"), 0))
}

func TestScreenPin_EraseDisplayToEnd(t *testing.T) {
	s := pinRender("aaa\r\nbbb\r\nccc\x1b[2;2H\x1b[0J")
	assert.Equal(t, "aaa", pinRow(s, 0))
	assert.Equal(t, "b", pinRow(s, 1))
	assert.Empty(t, pinRow(s, 2))
}

func TestScreenPin_EraseDisplayWhole(t *testing.T) {
	for _, n := range []string{"2", "3"} {
		s := pinRender("aaa\nbbb\x1b[" + n + "J")
		assert.Empty(t, pinRow(s, 0))
		assert.Empty(t, pinRow(s, 1))
	}
}

func TestScreenPin_EraseCharacter(t *testing.T) {
	s := pinRender("abcdef\x1b[3G\x1b[2X")
	assert.Equal(t, "ab  ef", pinRow(s, 0))
	pinPos(t, s, 0, 2)
}

func TestScreenPin_InsertCharacter(t *testing.T) {
	s := pinRender("abcd\x1b[2G\x1b[2@")
	assert.Equal(t, "a  bcd", pinRow(s, 0))
	pinPos(t, s, 0, 1)
}

func TestScreenPin_InsertCharacterDropsPastMargin(t *testing.T) {
	s := pinRender(strings.Repeat("x", pinCols-1) + "Y\x1b[1G\x1b[@")
	assert.Equal(t, " "+strings.Repeat("x", pinCols-1), pinRow(s, 0))
}

func TestScreenPin_DeleteCharacter(t *testing.T) {
	s := pinRender("abcdef\x1b[2G\x1b[2P")
	assert.Equal(t, "adef", pinRow(s, 0))
	pinPos(t, s, 0, 1)
}

func TestScreenPin_InsertMode(t *testing.T) {
	// IRM shifts the text after the cursor right for each printed cell, and
	// with IRM off Z overwrites the b that was shifted to the cursor.
	s := pinRender("abc\x1b[2G\x1b[4hXY\x1b[4lZ")
	assert.Equal(t, "aXYZc", pinRow(s, 0))
	pinPos(t, s, 0, 4)
}

func TestScreenPin_InsertLine(t *testing.T) {
	s := pinRender("one\r\ntwo\r\nthree\x1b[2;3H\x1b[L")
	assert.Equal(t, "one", pinRow(s, 0))
	assert.Empty(t, pinRow(s, 1))
	assert.Equal(t, "two", pinRow(s, 2))
	assert.Equal(t, "three", pinRow(s, 3))
	pinPos(t, s, 1, 0)
}

func TestScreenPin_DeleteLine(t *testing.T) {
	s := pinRender("one\r\ntwo\r\nthree\x1b[1;1H\x1b[M")
	assert.Equal(t, "two", pinRow(s, 0))
	assert.Equal(t, "three", pinRow(s, 1))
	assert.Empty(t, pinRow(s, 2))
}

func TestScreenPin_ScrollUpAndDown(t *testing.T) {
	s := pinRender("one\r\ntwo\x1b[S")
	assert.Equal(t, "two", pinRow(s, 0))
	assert.Empty(t, pinRow(s, 1))
	s = pinRender("one\r\ntwo\x1b[S", "\x1b[2T")
	assert.Empty(t, pinRow(s, 0))
	assert.Empty(t, pinRow(s, 1))
	assert.Equal(t, "two", pinRow(s, 2))
}

func TestScreenPin_ScrollRegion(t *testing.T) {
	// Region rows 2-3; DECSTBM homes the cursor.
	s := pinRender("a\r\nb\r\nc\r\nd", "\x1b[2;3r")
	pinPos(t, s, 0, 0)
	// LF at the region's bottom margin scrolls only the region.
	s = pinRender("a\r\nb\r\nc\r\nd", "\x1b[2;3r", "\x1b[3;1H\n")
	assert.Equal(t, "a", pinRow(s, 0))
	assert.Equal(t, "c", pinRow(s, 1))
	assert.Empty(t, pinRow(s, 2))
	assert.Equal(t, "d", pinRow(s, 3))
	pinPos(t, s, 2, 0)
}

func TestScreenPin_ReverseIndex(t *testing.T) {
	s := pinRender("a\r\nb\x1bM")
	pinPos(t, s, 0, 1)
	// At the top margin RI scrolls the screen down instead.
	s = pinRender("a\r\nb\x1bM", "\x1bM")
	pinPos(t, s, 0, 1)
	assert.Empty(t, pinRow(s, 0))
	assert.Equal(t, "a", pinRow(s, 1))
	assert.Equal(t, "b", pinRow(s, 2))
}

func TestScreenPin_TabStopForwardAndBack(t *testing.T) {
	s := pinRender("\x1b[2I")
	pinPos(t, s, 0, 16)
	s = pinRender("\x1b[2I", "x\x1b[Z")
	pinPos(t, s, 0, 16)
	s = pinRender("\x1b[2I", "x\x1b[Z", "\x1b[2Z")
	pinPos(t, s, 0, 0)
}

func TestScreenPin_RepeatPreviousCharacter(t *testing.T) {
	s := pinRender("a-\x1b[3b!")
	assert.Equal(t, "a----!", pinRow(s, 0))
	pinPos(t, s, 0, 6)
}

func TestScreenPin_RepeatBeforeAnyPrintIsNoop(t *testing.T) {
	s := pinRender("\x1b[3b")
	assert.Empty(t, pinRow(s, 0))
	pinPos(t, s, 0, 0)
}

func TestScreenPin_RepeatAfterResetIsNoop(t *testing.T) {
	// RIS is the terminal's reset; a REP after it must not repeat the rune
	// printed before it.
	s := pinRender("hello\x1bc\x1b[2b")
	assert.Empty(t, pinRow(s, 0))
	pinPos(t, s, 0, 0)
}

func TestScreenPin_SaveAndRestoreCursorDEC(t *testing.T) {
	pinPos(t, pinRender("\x1b[5;10H\x1b7\x1b[1;1H\x1b8"), 4, 9)
}

func TestScreenPin_WriteIsAdditive(t *testing.T) {
	// Bytes split across writes must match one write: escape sequences keep
	// their state at the boundary.
	s := pinRender("\x1b[5;", "10Hhello")
	pinPos(t, s, 4, 14)
	assert.Equal(t, "         hello", pinRow(s, 4))
}

func TestScreenPin_ResetClearsGridAndCursor(t *testing.T) {
	s := pinRender("hello\x1bc")
	for i := range pinRows {
		assert.Empty(t, pinRow(s, i), "row %d", i)
	}
	pinPos(t, s, 0, 0)
}

func TestScreenPin_SGRIsIgnored(t *testing.T) {
	s := pinRender("\x1b[1;31;42mhello\x1b[0m")
	assert.Equal(t, "hello", pinRow(s, 0))
	pinPos(t, s, 0, 5)
}

func TestScreenPin_DECPrivateModesAreIgnored(t *testing.T) {
	s := pinRender("\x1b[?25l\x1b[?2004hhello\x1b[?2004l\x1b[?25h")
	assert.Equal(t, "hello", pinRow(s, 0))
	pinPos(t, s, 0, 5)
}

func TestScreenPin_OSCIsIgnored(t *testing.T) {
	s := pinRender("\x1b]0;title\x07after")
	assert.Equal(t, "after", pinRow(s, 0))
	pinPos(t, s, 0, 5)
}

func TestScreenPin_PrefixedCSIsAreIgnored(t *testing.T) {
	// Kitty keyboard push/pop/query, modifyOtherKeys, and DECRQM must not be
	// mistaken for SCO restore-cursor ('u') or SGR.
	s := pinRender("ab\x1b[s\x1b[1;5Hcd" +
		"\x1b[>1u\x1b[<u\x1b[<1u\x1b[?u\x1b[=1;1u" +
		"\x1b[>4;2m\x1b[?2026$p\x1b[?2027$p")
	assert.Equal(t, "ab  cd", pinRow(s, 0))
	pinPos(t, s, 0, 6)
}

// TestScreenPin_RendersCapturedV2Stream replays bytes bubbletea v2 wrote and
// checks the screen against the golden v1 produces for the same step.
func TestScreenPin_RendersCapturedV2Stream(t *testing.T) {
	golden, err := os.ReadFile("../testdata/TestSelectBaseline_VimNavOutsideSearch/04-after-l-pagedown.golden")
	require.NoError(t, err)

	s := pinRender(v2SelectPageDownStream)
	lines := make([]string, pinRows)
	for i := range lines {
		lines[i] = pinRow(s, i)
	}
	got := strings.TrimRight(strings.Join(lines, "\n"), "\n")
	assert.Equal(t, strings.TrimRight(string(golden), "\n"), got)
}

// v2SelectPageDownStream is the byte stream charm.land/bubbletea/v2 v2.1.1
// wrote for TestSelectBaseline_VimNavOutsideSearch up to its
// 04-after-l-pagedown step. It starts with the prefixed CSIs v2 sends at
// startup.
const v2SelectPageDownStream = "\x1b[?2026$p\x1b[?2027$p\x1b[?25l\x1b[?2004h\x1b[>4;2m\x1b[>1u\x1b[?u\r\x1b[J" +
	"Use the arrow keys to navigate: ↓ ↑ → ←  and / toggles search\n" +
	"? Pick one:\n" +
	"  > item-01 (id01)\n" +
	"\x1b[4Citem-02 (id02)\n" +
	"\x1b[4Citem-03 (id03)\n" +
	"\x1b[4Citem-04 (id04)\n" +
	"↓   item-05 (id05)\r\x1b[4A↑ > item-06 (id06\n" +
	"\x1b[10C7 (id07\n" +
	"\x1b[10C8 (id08\n" +
	"\x1b[10C9 (id09\n" +
	"\x1b[9C10 (id10"
