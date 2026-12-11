package svg

import (
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/databricks/cli/libs/termemu"
)

// The image is one row of HTML per screen row, in a foreignObject, so a run's
// background and a wide glyph are styles on the span that holds its text. They move
// with the text when a replacement changes its length, which a rectangle at a cell
// position would not.
//
// A run is a maximal stretch of cells with one effective style. Text in the default
// style is written bare, and any other run is one span, so a value the program drew
// in one style is one contiguous piece of the file. Inside a run, a wide glyph and a
// box-drawing or block character get spans of their own. A value that crosses a style
// change is split, and the harness does not replace it.
//
// A snapshot image is the size of its screen, blank rows included: the canvas allots
// svgCellW per column and svgRowH per row. Text advances by the viewer's monospace
// font, which is close to svgCellW but not exact, so a wide glyph is given the width
// of two of the font's characters (2ch) rather than two canvas cells, and the text
// after it stays on the same columns as the rows without one. A replay is as wide as
// its widest screen, and places every character on its cell (replay.go).
//
// Coordinates are in tenths of a pixel, and the root's viewBox maps them to the
// declared pixel size. That keeps the 11.5 px font free of a decimal point: a
// replacement rule for a short number matches a whole number, so it would match
// the whole part of "11.5px" and rewrite the font size.
const (
	svgUnit     = 10
	svgCellW    = 7 * svgUnit
	svgRowH     = 15 * svgUnit
	svgPad      = 12 * svgUnit
	svgFontSize = 11.5 * svgUnit
	// svgFaintWeight is the share of the text color a faint run keeps, in tenths;
	// the rest is the background it sits on.
	svgFaintWeight = 6
	svgFontStack   = `ui-monospace, Menlo, Consolas, "DejaVu Sans Mono", "Noto Sans Mono CJK SC", "Sarasa Mono SC", monospace`
)

// writeScreen draws the rows of a screen from top and returns the y below them.
// The cursor is not drawn: a styled cell would split the text it sits in, and the
// SVG goldens do not show it. Every row is drawn, blank ones too, so the image is the
// terminal's size.
func writeScreen(b *strings.Builder, p *palette, top, cols int, rows [][]termemu.Cell) int {
	end := len(rows)
	if end == 0 {
		return top
	}
	// Each row is one source line, so a line filter that matches one row removes that row
	// alone. The white-space is pre on the row, not on the container: between two blocks
	// a newline in a normal container makes no line box, while in a pre container it
	// would add a row's height between the rows.
	var body strings.Builder
	used := map[rune]bool{}
	for _, row := range rows[:end] {
		fmt.Fprintf(&body, `<div style="height:%s;white-space:pre">`, px(svgRowH))
		for _, r := range svgRowRuns(p, row) {
			writeRun(&body, p, r, used)
		}
		body.WriteString("</div>\n")
	}
	fmt.Fprintf(b, `<foreignObject x=%s y=%s width=%s height=%s><div xmlns="http://www.w3.org/1999/xhtml" style='font-family:%s;font-size:%s;line-height:%s;color:%s'>%s`+"\n",
		quote(px(svgPad)), quote(px(top)), quote(px(cols*svgCellW)), quote(px(end*svgRowH)),
		svgFontStack, px(svgFontSize), px(svgRowH), hexColor(p.fg), boxCSS(used))
	b.WriteString(body.String())
	b.WriteString("</div></foreignObject>\n")
	return top + end*svgRowH
}

// writeRun writes one run. Text in the default style is written bare. Any other
// run is one span, and a wide glyph also gets the width of two of the font's
// characters, so the row keeps the font's grid whatever the font makes of the glyph.
// Box-drawing and block characters are drawn as shapes (writeText), and the ones
// drawn are added to used.
func writeRun(b *strings.Builder, p *palette, r svgRun, used map[rune]bool) {
	if r.plain(p) {
		writeText(b, r.text, used)
		return
	}
	if r.wide {
		decl := cssDeclarations(r) + ";display:inline-block;width:" + strconv.Itoa(r.cells) + "ch"
		fmt.Fprintf(b, `<span style="%s">%s</span>`, decl, svgText(r.text))
		return
	}
	fmt.Fprintf(b, `<span style="%s">`, cssDeclarations(r))
	writeText(b, r.text, used)
	b.WriteString("</span>")
}

// svgRun is a maximal span of cells with one effective style, or one wide glyph,
// which never merges with a neighbor.
type svgRun struct {
	svgStyle
	text  string
	cells int // width in cells
	wide  bool
}

// plain reports whether r is drawn in the default style, so it needs no span.
func (r svgRun) plain(p *palette) bool {
	return !r.wide && r.fg == p.fg && !r.hasBG && !r.bold && !r.italic && !r.strike && r.underline == termemu.UnderlineNone
}

// svgStyle is the effective look of a run: the colors resolved to RGB, and only the
// attributes that draw. A color equal to the default is the default, and an
// underline color or a blink is not drawn, so neither splits a run.
type svgStyle struct {
	fg, bg    uint32
	hasBG     bool
	bold      bool
	italic    bool
	strike    bool
	underline termemu.Underline
}

// svgRowRuns splits a row into runs of one effective style, trimmed as keepWidth
// trims it. Continuation cells are not drawn: the glyph to their left covers them.
func svgRowRuns(p *palette, row []termemu.Cell) []svgRun {
	var runs []svgRun
	for _, c := range row[:keepWidth(row)] {
		if c.Width == 0 {
			continue
		}
		text := c.Content
		if text == "" {
			text = " "
		}
		st := resolveStyle(p, c.Style)
		if n := len(runs); n > 0 && c.Width == 1 && !runs[n-1].wide && runs[n-1].svgStyle == st {
			runs[n-1].text += text
			runs[n-1].cells++
			continue
		}
		runs = append(runs, svgRun{svgStyle: st, text: text, cells: c.Width, wide: c.Width != 1})
	}
	return runs
}

// keepWidth returns how many cells of row are rendered. Trailing blanks are
// dropped as Text does, except a styled blank still draws (a background bar, a
// reverse video).
func keepWidth(row []termemu.Cell) int {
	n := len(row)
	for n > 0 && isBlank(row[n-1]) {
		n--
	}
	return n
}

// isBlank reports whether trimming may drop c: a space with no style that draws.
// A continuation cell is not blank even though it has no content: it is the
// second column of the wide glyph before it, so dropping it would leave that
// glyph one column past the row's width.
func isBlank(c termemu.Cell) bool {
	if c.Width == 0 || c.Content != "" && c.Content != " " {
		return false
	}
	st := c.Style
	return st.Bg == termemu.Color{} && !st.Reverse && st.Underline == termemu.UnderlineNone && !st.Strike
}

// resolveStyle returns the effective style of st. Reverse video swaps the two, and a
// default that moves into the other slot takes the theme's color for it, since
// that slot no longer means "default". A background equal to the page is no
// background. Faint text is drawn at a share of its color over the background it
// sits on, which is what a terminal shows.
func resolveStyle(p *palette, st termemu.Style) svgStyle {
	fg := colorRGB(p, st.Fg, p.fg)
	bg, hasBG := colorRGB(p, st.Bg, p.bg), st.Bg.Kind != termemu.ColorDefault
	if st.Reverse {
		fg, bg, hasBG = colorRGB(p, st.Bg, p.bg), colorRGB(p, st.Fg, p.fg), true
	}
	// Tested after the swap, so a reversed cell whose colors come out as the page's is
	// drawn like plain text. Otherwise its span would split a value the plain text
	// keeps whole.
	if bg == p.bg {
		hasBG = false
	}
	if st.Faint {
		under := p.bg
		if hasBG {
			under = bg
		}
		fg = blend(fg, under)
	}
	return svgStyle{
		fg:        fg,
		bg:        bg,
		hasBG:     hasBG,
		bold:      st.Bold,
		italic:    st.Italic,
		strike:    st.Strike,
		underline: st.Underline,
	}
}

// colorRGB returns c as 0xRRGGBB, or def for the default color.
func colorRGB(p *palette, c termemu.Color, def uint32) uint32 {
	switch c.Kind {
	case termemu.ColorANSI:
		return p.ansi[c.Index]
	case termemu.ColorIndexed:
		return paletteRGB(&p.ansi, c.Index)
	case termemu.ColorRGB:
		return uint32(c.R)<<16 | uint32(c.G)<<8 | uint32(c.B)
	case termemu.ColorDefault:
	}
	return def
}

// blend returns fg at svgFaintWeight tenths over bg.
func blend(fg, bg uint32) uint32 {
	return blendChannel(fg, bg, 16)<<16 | blendChannel(fg, bg, 8)<<8 | blendChannel(fg, bg, 0)
}

// blendChannel returns the color channel at shift of fg at svgFaintWeight tenths over bg.
func blendChannel(fg, bg uint32, shift uint) uint32 {
	f := fg >> shift & 0xff
	b := bg >> shift & 0xff
	return (f*svgFaintWeight + b*(10-svgFaintWeight)) / 10
}

// cssDeclarations returns the CSS that draws r as a span: its colors and text
// attributes.
func cssDeclarations(r svgRun) string {
	decl := []string{"color:" + hexColor(r.fg)}
	if r.hasBG {
		decl = append(decl, "background-color:"+hexColor(r.bg))
	}
	if r.bold {
		decl = append(decl, "font-weight:bold")
	}
	if r.italic {
		decl = append(decl, "font-style:italic")
	}
	if deco := decorations(r.svgStyle); deco != "" {
		decl = append(decl, "text-decoration:"+deco)
	}
	if style := underlineStyle(r.underline); style != "" {
		decl = append(decl, "text-decoration-style:"+style)
	}
	return strings.Join(decl, ";")
}

// decorations returns the text-decoration keywords of st, or "" for none.
func decorations(st svgStyle) string {
	var deco []string
	if st.underline != termemu.UnderlineNone {
		deco = append(deco, "underline")
	}
	if st.strike {
		deco = append(deco, "line-through")
	}
	return strings.Join(deco, " ")
}

// underlineStyle is the CSS keyword for a non-single underline. Single is the
// decoration alone, so it needs no declaration.
func underlineStyle(u termemu.Underline) string {
	switch u {
	case termemu.UnderlineDouble:
		return "double"
	case termemu.UnderlineCurly:
		return "wavy"
	case termemu.UnderlineDotted:
		return "dotted"
	case termemu.UnderlineDashed:
		return "dashed"
	case termemu.UnderlineNone, termemu.UnderlineSingle:
		return ""
	}
	return ""
}

// svgDocument wraps the body in the root element, cols cells wide. The declared size
// is the canvas in pixels, and the viewBox is the same canvas in user units. The
// viewBox holds bare numbers because the syntax has no units, so a numeric replacement
// can reach it; the namespace URLs hold bare years for the same reason.
func svgDocument(p *palette, cols, bottom int, body string) string {
	width := 2*svgPad + cols*svgCellW
	height := bottom + svgPad
	var b strings.Builder
	fmt.Fprintf(&b, `<svg xmlns="http://www.w3.org/2000/svg" width="%s" height="%s" viewBox="0 0 %d %d" font-family='%s' font-size="%s" fill="%s">`+"\n",
		px(width/svgUnit), px(height/svgUnit), width, height, svgFontStack, px(svgFontSize), hexColor(p.fg))
	fmt.Fprintf(&b, `<rect width="%s" height="%s" fill="%s"/>`+"\n", px(width), px(height), hexColor(p.bg))
	b.WriteString(body)
	b.WriteString("</svg>\n")
	return b.String()
}

// Snapshot draws the screen as one standalone SVG document in theme th. The document
// has no scripts, no external references and no timestamps, so a screen renders to
// the same bytes every time.
//
// Text is escaped with the three entities XML needs in text: &amp;, &lt; and &gt;.
// The harness's replacement rules match a value anywhere in the file, so a value
// that occurs in an entity's name (a letter, "am", "lt", "gt", ...) rewrites the
// escape. The harness's own rules are not such values: they need a dash, a
// "dbapi" prefix or a version, and a numeric value is matched only as a whole number.
func Snapshot(snap *termemu.Snapshot, th Theme) (string, error) {
	if th < 0 || int(th) >= len(themePalettes) {
		return "", fmt.Errorf("unknown theme %d", int(th))
	}
	p := &themePalettes[th]
	var body strings.Builder
	bottom := writeScreen(&body, p, svgPad, snap.Cols, snap.Cells)
	return svgDocument(p, snap.Cols, bottom, body.String()), nil
}

// px writes a length in user units with its unit. The suffix ends a number with a
// letter, so a numeric replacement, which matches a whole number, cannot match
// inside it.
func px(n int) string {
	return strconv.Itoa(n) + "px"
}

// quote wraps an attribute value in double quotes.
func quote(s string) string {
	return `"` + s + `"`
}

func hexColor(c uint32) string {
	return fmt.Sprintf("#%06x", c)
}

var svgEscaper = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")

// svgText escapes s for XML text and replaces the characters XML 1.0 cannot carry
// with U+FFFD, since one control byte would make the whole image unreadable.
func svgText(s string) string {
	s = strings.Map(func(r rune) rune {
		if r == '\t' || r == '\n' || r == '\r' || (r >= 0x20 && r <= 0xD7FF) || (r >= 0xE000 && r <= 0xFFFD) || (r >= 0x10000 && r <= 0x10FFFF) {
			return r
		}
		return utf8.RuneError
	}, s)
	return svgEscaper.Replace(s)
}
