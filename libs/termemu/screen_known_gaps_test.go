package termemu

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// The tests in this file pin where cvt v1.0.1 differs from xterm. Each one
// states the xterm behavior in its comment and asserts what cvt does today. A
// cvt upgrade that fixes a case fails its test, and the expectation is updated
// then. Cases where cvt matches xterm are not here.

// xterm: ED 1 erases from the top of the screen through the cursor, so the rows
// above the cursor's row are blank and the cursor's row keeps the columns after
// the cursor. The cursor is at row 1, column 1, so "bbb" keeps its last column.
// cvt clears the whole cursor row.
func TestKnownGapEraseDisplayFromStartClearsWholeRow(t *testing.T) {
	snap := feed(t, 10, 3, "aaa\r\nbbb\r\nccc\x1b[2;2H\x1b[1J")
	assert.Equal(t, "\n\nccc", snap.Text())
}

// xterm: CSI u restores the cursor that CSI s saved, so the cursor returns to
// (row 4, column 9). cvt saves on CSI s, the same as ESC 7, but has no handler
// for CSI u, so the cursor stays at the home position the second CUP set.
// Restoring with nothing saved is the same gap: xterm restores the initial
// saved position, home, and cvt leaves the cursor where it is.
func TestKnownGapSCORestoreCursorIsNoop(t *testing.T) {
	snap := feed(t, 10, 5, "\x1b[5;10H\x1b[s\x1b[1;1H\x1b[u")
	assert.Equal(t, Position{Col: 0, Row: 0}, snap.Cursor)

	snap = feed(t, 10, 5, "\x1b[5;10H\x1b[u")
	assert.Equal(t, Position{Col: 9, Row: 4}, snap.Cursor)
}

// xterm reads an explicit 0 count as the default, 1, so each sequence below does
// one unit of its work where cvt does none. The setup leaves the cursor at row 1,
// column 1, on the "e" of "def". The row comments give what xterm does with the
// count 1.
func TestKnownGapExplicitZeroCountDoesNothing(t *testing.T) {
	const setup = "abc\r\ndef\r\nghi\x1b[2;2H"
	const grid = "abc\ndef\nghi"
	here := Position{Col: 1, Row: 1}
	tests := []struct {
		name, seq string
		text      string
		pos       Position
	}{
		// xterm repeats the last printed character once.
		{"REP", "\x1b[0b", grid, here},
		// xterm inserts one blank at the cursor.
		{"ICH", "\x1b[0@", grid, here},
		// xterm deletes the cell at the cursor.
		{"DCH", "\x1b[0P", grid, here},
		// xterm inserts one line at the cursor row.
		{"IL", "\x1b[0L", grid, here},
		// xterm deletes the cursor row.
		{"DL", "\x1b[0M", grid, here},
		// xterm scrolls the screen up one line.
		{"SU", "\x1b[0S", grid, here},
		// xterm scrolls the screen down one line.
		{"SD", "\x1b[0T", grid, here},
		// xterm moves to the next tab stop, column 8.
		{"CHT", "\x1b[0I", grid, here},
		// xterm moves to the previous tab stop, column 0.
		{"CBT", "\x1b[0Z", grid, here},
		// xterm moves the cursor up one row, to row 0.
		{"CUU", "\x1b[0A", grid, here},
		// xterm moves the cursor down one row, to row 2.
		{"CUD", "\x1b[0B", grid, here},
		// xterm moves the cursor right one column, to column 2.
		{"CUF", "\x1b[0C", grid, here},
		// xterm moves the cursor left one column, to column 0.
		{"CUB", "\x1b[0D", grid, here},
		// xterm moves to column 0 of row 2. cvt moves to column 0 and keeps the row.
		{"CNL", "\x1b[0E", grid, Position{Col: 0, Row: 1}},
		// xterm moves to column 0 of row 0. cvt moves to column 0 and keeps the row.
		{"CPL", "\x1b[0F", grid, Position{Col: 0, Row: 1}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			snap := feed(t, 10, 5, setup+tt.seq)
			assert.Equal(t, tt.text, snap.Text())
			assert.Equal(t, tt.pos, snap.Cursor)
		})
	}
}

// xterm: a wide glyph that ends at the right margin leaves the cursor on the
// last column, column 3, with the wrap pending. cvt sets the pending wrap but
// leaves the cursor on the glyph's first cell, so a cursor report or a relative
// move starts one column to the left.
func TestKnownGapWideGlyphAtMarginLeavesCursorOnFirstCell(t *testing.T) {
	snap := feed(t, 4, 1, "ab世")
	assert.Equal(t, "ab世", snap.Text())
	assert.Equal(t, Position{Col: 2, Row: 0}, snap.Cursor)
}
