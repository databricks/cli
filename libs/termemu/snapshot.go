package termemu

import (
	"image/color"
	"strings"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
)

// Snapshot is an immutable copy of a Screen at one generation.
type Snapshot struct {
	// Generation is the Screen generation the copy was taken at.
	Generation uint64
	// Cols and Rows are the screen size when the copy was taken.
	Cols, Rows int
	// Cells is indexed as Cells[row][col]; it has Rows rows of Cols cells.
	Cells [][]Cell
	// Scrollback holds lines that scrolled off the top, oldest first. It is nil
	// unless the snapshot was taken with SnapshotWithScrollback.
	Scrollback [][]Cell
	// Cursor is the zero-based cursor position.
	Cursor Position
	// CursorVisible is false while the program has hidden the cursor.
	CursorVisible bool
	// AltScreen reports whether the program is on the alternate screen.
	AltScreen bool
}

// Position is a zero-based screen coordinate.
type Position struct {
	Col, Row int
}

// Cell is one screen cell. Width 0 marks the continuation of a wide grapheme
// to its left; its Content is empty.
type Cell struct {
	Content string
	Width   int
	Style   Style
}

// Style is the rendition attributes of a cell.
type Style struct {
	Fg, Bg                                      Color
	Bold, Faint, Italic, Blink, Reverse, Strike bool
	Underline                                   Underline
}

// Underline is the underline style of a cell.
type Underline uint8

const (
	UnderlineNone Underline = iota
	UnderlineSingle
	UnderlineDouble
	UnderlineCurly
	UnderlineDotted
	UnderlineDashed
)

// ColorKind says which field of Color is meaningful.
type ColorKind uint8

const (
	// ColorDefault is the terminal's default foreground or background.
	ColorDefault ColorKind = iota
	// ColorANSI is one of the 16 ANSI colors, Index 0 to 15, set with the
	// 16-color form (30 to 37, 90 to 97).
	ColorANSI
	// ColorIndexed is a 256-color palette entry, Index 0 to 255, set with the
	// 256-color form (38;5;n). Entries 0 to 15 name the same colors as ColorANSI
	// but keep the form they were sent in.
	ColorIndexed
	// ColorRGB is a 24-bit color in R, G and B.
	ColorRGB
)

// Color is a cell color. Only the fields selected by Kind are set.
type Color struct {
	Kind    ColorKind
	Index   uint8
	R, G, B uint8
}

// The conversions below are the only place x/vt and ultraviolet types are
// visible. Attributes the plain Style does not model (rapid blink, underline
// color, hyperlinks) are dropped. Conceal is applied to the content instead:
// a concealed cell shows as blanks of its width, as it does on a terminal, so a
// wait cannot match text the program hid.

func convertCell(c *uv.Cell) Cell {
	cell := Cell{Content: c.Content, Width: c.Width, Style: convertStyle(c.Style)}
	if c.Style.Attrs&uv.AttrConceal != 0 && c.Width > 0 {
		cell.Content = strings.Repeat(" ", c.Width)
	}
	return cell
}

func convertLine(line uv.Line) []Cell {
	cells := make([]Cell, len(line))
	for i := range line {
		cells[i] = convertCell(&line[i])
	}
	return cells
}

func convertStyle(st uv.Style) Style {
	return Style{
		Fg:        convertColor(st.Fg),
		Bg:        convertColor(st.Bg),
		Bold:      st.Attrs&uv.AttrBold != 0,
		Faint:     st.Attrs&uv.AttrFaint != 0,
		Italic:    st.Attrs&uv.AttrItalic != 0,
		Blink:     st.Attrs&uv.AttrBlink != 0,
		Reverse:   st.Attrs&uv.AttrReverse != 0,
		Strike:    st.Attrs&uv.AttrStrikethrough != 0,
		Underline: convertUnderline(st.Underline),
	}
}

func convertUnderline(u ansi.Underline) Underline {
	switch u {
	case ansi.UnderlineSingle:
		return UnderlineSingle
	case ansi.UnderlineDouble:
		return UnderlineDouble
	case ansi.UnderlineCurly:
		return UnderlineCurly
	case ansi.UnderlineDotted:
		return UnderlineDotted
	case ansi.UnderlineDashed:
		return UnderlineDashed
	}
	return UnderlineNone
}

func convertColor(c color.Color) Color {
	switch c := c.(type) {
	case nil:
		return Color{Kind: ColorDefault}
	case ansi.BasicColor:
		return Color{Kind: ColorANSI, Index: uint8(c)}
	case ansi.IndexedColor:
		// A 256-color index stays ColorIndexed even below 16, so a program that
		// sends 38;5;1 is told apart from one that sends 31.
		return Color{Kind: ColorIndexed, Index: uint8(c)}
	}
	r, g, b, _ := c.RGBA()
	return Color{Kind: ColorRGB, R: uint8(r >> 8), G: uint8(g >> 8), B: uint8(b >> 8)}
}
