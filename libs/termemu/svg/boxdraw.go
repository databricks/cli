package svg

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// A terminal draws box-drawing (U+2500-U+257F) and block (U+2580-U+259F) characters
// itself, filling the cell, so lines join across rows whatever the row height. A
// browser draws them from the font, which leaves gaps when the row is taller than the
// glyph. So a snapshot keeps the character in its row's text, where the replacements
// see it, but makes the glyph transparent and draws the shape with at most two solid
// boxes, the span's ::before and ::after. They are laid out with the text, so a column
// is the font's 1ch, as it is for the characters around it. Solid boxes, unlike
// background images, stay visible when a viewer scales the image down. A character
// whose shape needs more boxes is drawn from the font.

// boxArms holds, for each rune from U+2500 to U+257F, its arms in the order up, right,
// down, left: 0 none, 1 light, 2 heavy, 3 double. "." marks a rune drawn from the font:
// dashed lines, diagonals, and lines that mix single and double strokes. The arcs
// (U+256D-U+2570) are drawn as rounded corners. Derived from the Unicode character
// names.
const boxArms = "0101020210102020................................0110021001200220" +
	"0011001200210022110012002100220010011002200120021110121021101120" +
	"2120221012202220101110122011102120212012102220220111011202110212" +
	"0121012202210222110111021201120221012102220122021111111212111212" +
	"211111212121211222111122122122121222212222212222................" +
	"03033030........0330........0033........3300........3003........" +
	"3330........3033........0333........3303........3333............" +
	"................000110000100001000022000020000200201102001022010"

// Stroke widths and the distance of each line of a double stroke from the cell's
// center, in tenths of a pixel. A box that reaches an edge of its cell runs boxBleed
// past it, so two cells that meet at a fraction of a pixel leave no seam.
const (
	boxLight      = 10
	boxHeavy      = 20
	boxDoubleStep = 15
	boxBleed      = 5
)

// boxX is a horizontal position in a cell: eighths of the cell plus an offset in
// tenths of a pixel. The cell is 1ch wide, which only the viewer's font knows.
type boxX struct{ eighths, off int }

var boxLeft, boxRight = boxX{0, 0}, boxX{8, 0}

// at orders positions in a cell for merging. Merged pieces are near the center, so it
// compares two offsets from the center, which order the same in any column, or an
// offset with an edge. Offsets stay under half of any monospace font's column, so a
// nominal 7 px column orders them as every font does.
func (x boxX) at() int { return x.eighths*svgCellW/8 + x.off }

func minX(a, b boxX) boxX {
	if b.at() < a.at() {
		return b
	}
	return a
}

func maxX(a, b boxX) boxX {
	if b.at() > a.at() {
		return b
	}
	return a
}

// boxPiece is one box of a shape. Its vertical extent is in tenths of a pixel from
// the top of the row. A piece without borders is filled; one with borders draws only
// those sides, boxLight wide, rounded to the whole box when round is set.
type boxPiece struct {
	x0, x1  boxX
	y0, y1  int
	borders []string
	round   bool
}

// fullWidth reports whether p spans its cell, so a run of the character can be one
// span with the piece stretched across it.
func (p boxPiece) fullWidth() bool { return p.x0 == boxLeft && p.x1 == boxRight }

// boxShapeOf returns the pieces of r, and false when r is drawn from the font.
func boxShapeOf(r rune) ([]boxPiece, bool) {
	var pieces []boxPiece
	switch {
	case r >= 0x256D && r <= 0x2570:
		pieces = []boxPiece{arcPiece(r)}
	case r >= 0x2500 && r <= 0x257F:
		if arms := boxArms[(r-0x2500)*4:][:4]; arms[0] != '.' {
			pieces = linePieces(arms)
		}
	case r >= 0x2580 && r <= 0x259F:
		pieces = blockPieces(r)
	}
	return pieces, len(pieces) > 0 && len(pieces) <= 2
}

// fullWidth reports whether every piece of a shape spans its cell.
func fullWidth(pieces []boxPiece) bool {
	return !slices.ContainsFunc(pieces, func(p boxPiece) bool { return !p.fullWidth() })
}

// The arms of a line character, in boxArms order.
const (
	armUp = iota
	armRight
	armDown
	armLeft
)

// linePieces draws the arms of a line character. A single arm runs from its edge past
// the center by half the widest arm across it, so corners and junctions are square,
// and arms in line merge into one piece. A double line is two parallel lines and a
// double corner two nested corners; other double shapes need more than two pieces.
func linePieces(arms string) []boxPiece {
	cy := svgRowH / 2
	at := func(off int) boxX { return boxX{4, off} }
	weight := func(d int) byte { return arms[d] - '0' }
	if strings.Contains(arms, "3") {
		const g, w = boxDoubleStep, boxLight
		has := func(d int) bool { return weight(d) == 3 }
		var pieces []boxPiece
		switch arms {
		case "0303": // ═
			for _, s := range []int{-g, g} {
				pieces = append(pieces, boxPiece{x0: boxLeft, x1: boxRight, y0: cy + s - w/2, y1: cy + s + w/2})
			}
		case "3030": // ║
			for _, s := range []int{-g, g} {
				pieces = append(pieces, boxPiece{x0: at(s - w/2), x1: at(s + w/2), y0: 0, y1: svgRowH})
			}
		case "0330", "0033", "3300", "3003": // ╔ ╗ ╚ ╝
			// A corner's outer line is on the side away from its arms, so its offset from
			// the center is the opposite sign of the arm.
			sx, sy, hSide, vSide := 1, 1, "left", "top"
			if has(armLeft) {
				sx, hSide = -1, "right"
			}
			if has(armUp) {
				sy, vSide = -1, "bottom"
			}
			for _, d := range []int{-g, g} {
				p := boxPiece{borders: []string{hSide, vSide}}
				x, y := at(sx*d-w/2), cy+sy*d-w/2
				if sx == -1 {
					x = at(sx*d + w/2)
				}
				if sy == -1 {
					y = cy + sy*d + w/2
				}
				if sx == 1 {
					p.x0, p.x1 = x, boxRight
				} else {
					p.x0, p.x1 = boxLeft, x
				}
				if sy == 1 {
					p.y0, p.y1 = y, svgRowH
				} else {
					p.y0, p.y1 = 0, y
				}
				pieces = append(pieces, p)
			}
		}
		return pieces
	}
	width := func(d int) int { return []int{0, boxLight, boxHeavy}[weight(d)] }
	upDown := max(width(armUp), width(armDown)) / 2
	leftRight := max(width(armLeft), width(armRight)) / 2
	var pieces []boxPiece
	if w := width(armUp); w > 0 {
		pieces = append(pieces, boxPiece{x0: at(-w / 2), x1: at(w / 2), y0: 0, y1: cy + leftRight})
	}
	if w := width(armDown); w > 0 {
		pieces = append(pieces, boxPiece{x0: at(-w / 2), x1: at(w / 2), y0: cy - leftRight, y1: svgRowH})
	}
	if w := width(armLeft); w > 0 {
		pieces = append(pieces, boxPiece{x0: boxLeft, x1: at(upDown), y0: cy - w/2, y1: cy + w/2})
	}
	if w := width(armRight); w > 0 {
		pieces = append(pieces, boxPiece{x0: at(-upDown), x1: boxRight, y0: cy - w/2, y1: cy + w/2})
	}
	return mergePieces(pieces)
}

// arcPiece draws a rounded corner as the border of a box from the cell's center to the
// two edges it joins, rounded to the whole box: ╭ joins down and right, ╮ down and
// left, ╯ up and left, ╰ up and right.
func arcPiece(r rune) boxPiece {
	h, cy := boxLight/2, svgRowH/2
	p := boxPiece{x0: boxLeft, x1: boxX{4, h}, y0: 0, y1: cy + h, borders: []string{"right", "bottom"}, round: true}
	if r == 0x256D || r == 0x2570 {
		p.x0, p.x1, p.borders[0] = boxX{4, -h}, boxRight, "left"
	}
	if r == 0x256D || r == 0x256E {
		p.y0, p.y1, p.borders[1] = cy-h, svgRowH, "top"
	}
	return p
}

// mergePieces joins filled pieces of one band that overlap or meet, so a straight line
// of two arms is one piece across the cell or down it.
func mergePieces(pieces []boxPiece) []boxPiece {
	for i, a := range pieces {
		for j, b := range pieces {
			switch {
			case i == j:
				continue
			case a.y0 == b.y0 && a.y1 == b.y1 && a.borders == nil && b.borders == nil && a.x0.at() <= b.x1.at() && b.x0.at() <= a.x1.at():
				pieces[i].x0, pieces[i].x1 = minX(a.x0, b.x0), maxX(a.x1, b.x1)
			case a.x0 == b.x0 && a.x1 == b.x1 && a.borders == nil && b.borders == nil && a.y0 <= b.y1 && b.y0 <= a.y1:
				pieces[i].y0, pieces[i].y1 = min(a.y0, b.y0), max(a.y1, b.y1)
			default:
				continue
			}
			return mergePieces(slices.Delete(pieces, j, j+1))
		}
	}
	return pieces
}

// blockPieces draws a block element in eighths of the cell, and returns nil for the
// shades (U+2591-U+2593), which are drawn from the font.
func blockPieces(r rune) []boxPiece {
	piece := func(x0, y0, x1, y1 int) boxPiece {
		return boxPiece{x0: boxX{x0, 0}, x1: boxX{x1, 0}, y0: (svgRowH*y0 + 4) / 8, y1: (svgRowH*y1 + 4) / 8}
	}
	switch {
	case r == 0x2580:
		return []boxPiece{piece(0, 0, 8, 4)}
	case r >= 0x2581 && r <= 0x2588:
		return []boxPiece{piece(0, 8-int(r-0x2580), 8, 8)}
	case r >= 0x2589 && r <= 0x258F:
		return []boxPiece{piece(0, 0, 8-int(r-0x2588), 8)}
	case r == 0x2590:
		return []boxPiece{piece(4, 0, 8, 8)}
	case r == 0x2594:
		return []boxPiece{piece(0, 0, 8, 1)}
	case r == 0x2595:
		return []boxPiece{piece(7, 0, 8, 8)}
	case r >= 0x2596:
		// Quadrants, as bits: upper left 1, upper right 2, lower left 4, lower right 8.
		// A three-quadrant block is a left or right half and an upper or lower half that
		// overlap, so no edge inside the cell can show as a seam.
		bits := []int{4, 8, 1, 13, 9, 7, 11, 2, 6, 14}[r-0x2596]
		var pieces []boxPiece
		for _, half := range [][2]int{{1 | 4, 0}, {2 | 8, 4}} {
			if bits&half[0] == half[0] {
				pieces = append(pieces, piece(half[1], 0, half[1]+4, 8))
				bits &^= half[0]
			}
		}
		for q, quad := range [][4]int{{0, 0, 4, 4}, {4, 0, 8, 4}, {0, 4, 4, 8}, {4, 4, 8, 8}} {
			switch {
			case bits&(1<<q) == 0:
			case len(pieces) > 0:
				pieces = append(pieces, piece(0, quad[1], 8, quad[3]))
			default:
				pieces = append(pieces, piece(quad[0], quad[1], quad[2], quad[3]))
			}
		}
		return pieces
	}
	return nil
}

// cssX writes a position, or a width, in CSS: eighths of 1ch plus an offset.
func cssX(x boxX) string {
	ch := ""
	if x.eighths != 0 {
		// No leading zero, so the number is never a bare whole number that a
		// replacement could match: .5ch, not 0.5ch.
		ch = strings.TrimPrefix(strconv.FormatFloat(float64(x.eighths)/8, 'f', -1, 64), "0") + "ch"
	}
	switch {
	case x.off == 0 && ch == "":
		return "0px"
	case x.off == 0:
		return ch
	case ch == "":
		return px(x.off)
	case x.off < 0:
		return "calc(" + ch + " - " + px(-x.off) + ")"
	}
	return "calc(" + ch + " + " + px(x.off) + ")"
}

// pieceCSS writes the declarations of p. A side on an edge of the cell is moved
// boxBleed past it. A piece that spans the cell is anchored to both of the span's
// sides, so it stretches across a run of the character.
func pieceCSS(p boxPiece) string {
	if p.y0 == 0 {
		p.y0 -= boxBleed
	}
	if p.y1 == svgRowH {
		p.y1 += boxBleed
	}
	var b strings.Builder
	if p.fullWidth() {
		fmt.Fprintf(&b, "left:%s;right:%s;", px(-boxBleed), px(-boxBleed))
	} else {
		if p.x0 == boxLeft {
			p.x0.off -= boxBleed
		}
		if p.x1 == boxRight {
			p.x1.off += boxBleed
		}
		fmt.Fprintf(&b, "left:%s;width:%s;", cssX(p.x0), cssX(boxX{p.x1.eighths - p.x0.eighths, p.x1.off - p.x0.off}))
	}
	fmt.Fprintf(&b, "top:%s;height:%s;", px(p.y0), px(p.y1-p.y0))
	if len(p.borders) == 0 {
		b.WriteString("background:currentColor")
		return b.String()
	}
	for _, side := range p.borders {
		fmt.Fprintf(&b, "border-%s:%s solid;", side, px(boxLight))
	}
	if p.round {
		w := cssX(boxX{p.x1.eighths - p.x0.eighths, p.x1.off - p.x0.off})
		fmt.Fprintf(&b, "border-%s-%s-radius:%s %s", p.borders[1], p.borders[0], w, px(p.y1-p.y0))
	}
	return strings.TrimSuffix(b.String(), ";")
}

// boxCSS returns the style rules for the characters in used, in rune order.
func boxCSS(used map[rune]bool) string {
	if len(used) == 0 {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "<style>.bx{display:inline-block;width:1ch;height:%s;vertical-align:top;position:relative;-webkit-text-fill-color:transparent;text-decoration:inherit}.bx::before,.bx::after{position:absolute;box-sizing:border-box}", px(svgRowH))
	for _, r := range slices.Sorted(maps.Keys(used)) {
		pieces, _ := boxShapeOf(r)
		for i, p := range pieces {
			fmt.Fprintf(&b, `.u%04x::%s{content:"";%s}`, r, []string{"before", "after"}[i], pieceCSS(p))
		}
	}
	b.WriteString("</style>")
	return b.String()
}

// writeText writes s, a run's text, escaped, with each covered character in a span
// that draws its shape (see boxCSS), and records the characters it drew in used. A
// run of one character whose shape spans the cell is one span. A character followed
// by a mark is drawn from the font, since the mark belongs to its cell.
func writeText(b *strings.Builder, s string, used map[rune]bool) {
	start := 0
	for i := 0; i < len(s); {
		r, n := utf8.DecodeRuneInString(s[i:])
		pieces, ok := boxShapeOf(r)
		if !ok || joinsPrevious(s[i+n:]) {
			i += n
			continue
		}
		b.WriteString(svgText(s[start:i]))
		count := 1
		for fullWidth(pieces) && strings.HasPrefix(s[i+count*n:], string(r)) && !joinsPrevious(s[i+(count+1)*n:]) {
			count++
		}
		width := ""
		if count > 1 {
			width = fmt.Sprintf(` style="width:%dch"`, count)
		}
		fmt.Fprintf(b, `<span class="bx u%04x"%s>%s</span>`, r, width, strings.Repeat(string(r), count))
		used[r] = true
		i += count * n
		start = i
	}
	b.WriteString(svgText(s[start:]))
}

// joinsPrevious reports whether s starts with a rune that joins the one before it into
// one cell: a combining mark, a variation selector or a zero-width joiner.
func joinsPrevious(s string) bool {
	r, _ := utf8.DecodeRuneInString(s)
	return unicode.In(r, unicode.Mn, unicode.Me, unicode.Mc) || r == 0x200D || r >= 0xFE00 && r <= 0xFE0F
}
