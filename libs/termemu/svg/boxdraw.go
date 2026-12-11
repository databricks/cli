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
// see it, but makes the glyph transparent and draws the shape as layers of the span's
// background. The shape is laid out with the text, so a column is the font's 1ch, as
// it is for the characters around it. A character not covered here is drawn from the
// font.

// boxArms holds, for each rune from U+2500 to U+257F, its arms in the order up, right,
// down, left: 0 none, 1 light, 2 heavy, 3 double. "." marks a rune drawn from the font:
// dashed lines, diagonals, and lines that mix single and double strokes. The arcs
// (U+256D-U+2570) are drawn by arcCSS. Derived from the Unicode character names.
const boxArms = "0101020210102020................................0110021001200220" +
	"0011001200210022110012002100220010011002200120021110121021101120" +
	"2120221012202220101110122011102120212012102220220111011202110212" +
	"0121012202210222110111021201120221012102220122021111111212111212" +
	"211111212121211222111122122122121222212222212222................" +
	"03033030........0330........0033........3300........3003........" +
	"3330........3033........0333........3303........3333............" +
	"................000110000100001000022000020000200201102001022010"

// Stroke widths and the distance of each line of a double stroke from the cell's
// center, in tenths of a pixel. A shape that reaches an edge of its cell paints
// boxBleed past it, so two cells that meet at a fraction of a pixel leave no seam.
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

// boxRect is one filled rectangle of a shape. Its vertical extent is in tenths of a
// pixel from the top of the row.
type boxRect struct {
	x0, x1 boxX
	y0, y1 int
}

// boxShape is how a character is drawn: rectangles, or a rounded corner.
type boxShape struct {
	rects []boxRect
	arc   rune
}

// fullWidth reports whether every rectangle spans the whole cell, so a run of the
// character is one span whose layers stretch to its width.
func (s boxShape) fullWidth() bool {
	return s.arc == 0 && !slices.ContainsFunc(s.rects, func(r boxRect) bool {
		return r.x0 != boxLeft || r.x1 != boxRight
	})
}

// boxShapeOf returns the shape of r, and false when r is drawn from the font.
func boxShapeOf(r rune) (boxShape, bool) {
	switch {
	case r >= 0x256D && r <= 0x2570:
		return boxShape{arc: r}, true
	case r >= 0x2500 && r <= 0x257F:
		arms := boxArms[(r-0x2500)*4:][:4]
		if arms[0] == '.' {
			return boxShape{}, false
		}
		return boxShape{rects: lineRects(arms)}, true
	case r >= 0x2580 && r <= 0x259F:
		rects := blockRects(r)
		return boxShape{rects: rects}, rects != nil
	}
	return boxShape{}, false
}

// The arms of a line character, in boxArms order.
const (
	armUp = iota
	armRight
	armDown
	armLeft
)

// lineRects draws the arms of a line character. A single arm runs from its edge past
// the center by half the widest arm across it, so corners and junctions are square.
// Each line of a double arm stops at the crossing arm on its side, or runs on to the
// arm that continues it, or turns into the crossing arm on the other side.
func lineRects(arms string) []boxRect {
	cy := svgRowH / 2
	weight := func(d int) byte { return arms[d] - '0' }
	at := func(off int) boxX { return boxX{4, off} }
	var rects []boxRect
	if !strings.Contains(arms, "3") {
		width := func(d int) int { return []int{0, boxLight, boxHeavy}[weight(d)] }
		upDown := max(width(armUp), width(armDown)) / 2
		leftRight := max(width(armLeft), width(armRight)) / 2
		if w := width(armUp); w > 0 {
			rects = append(rects, boxRect{at(-w / 2), at(w / 2), 0, cy + leftRight})
		}
		if w := width(armDown); w > 0 {
			rects = append(rects, boxRect{at(-w / 2), at(w / 2), cy - leftRight, svgRowH})
		}
		if w := width(armLeft); w > 0 {
			rects = append(rects, boxRect{boxLeft, at(upDown), cy - w/2, cy + w/2})
		}
		if w := width(armRight); w > 0 {
			rects = append(rects, boxRect{at(-upDown), boxRight, cy - w/2, cy + w/2})
		}
		return mergeRects(rects)
	}
	const g, w = boxDoubleStep, boxLight
	has := func(d int) bool { return weight(d) == 3 }
	// reach is how far past the center, toward the edge it starts from, a line of an
	// arm ends: before the crossing arm on its side, at the center when the arm goes
	// on straight, or over the crossing arm on the other side. Negative is short of the
	// center.
	reach := func(near, straight, far int) int {
		switch {
		case has(near):
			return -(g - w/2)
		case has(straight):
			return 0
		case has(far):
			return g + w/2
		}
		return 0
	}
	for _, side := range []int{-1, 1} {
		// Side -1 is the upper line of a horizontal arm and the left line of a vertical
		// one, and the crossing arms on that side are up and left.
		hNear, hFar := armUp, armDown
		vNear, vFar := armLeft, armRight
		if side == 1 {
			hNear, hFar, vNear, vFar = hFar, hNear, vFar, vNear
		}
		y0, y1 := cy+side*g-w/2, cy+side*g+w/2
		x0, x1 := at(side*g-w/2), at(side*g+w/2)
		if has(armRight) {
			rects = append(rects, boxRect{at(-reach(hNear, armLeft, hFar)), boxRight, y0, y1})
		}
		if has(armLeft) {
			rects = append(rects, boxRect{boxLeft, at(reach(hNear, armRight, hFar)), y0, y1})
		}
		if has(armDown) {
			rects = append(rects, boxRect{x0, x1, cy - reach(vNear, armUp, vFar), svgRowH})
		}
		if has(armUp) {
			rects = append(rects, boxRect{x0, x1, 0, cy + reach(vNear, armDown, vFar)})
		}
	}
	return mergeRects(rects)
}

// mergeRects joins rectangles of one band that meet end to end, so a straight line
// of two arms is one rectangle across the cell or down it.
func mergeRects(rects []boxRect) []boxRect {
	for i, a := range rects {
		for j, b := range rects {
			switch {
			case i == j:
				continue
			case a.y0 == b.y0 && a.y1 == b.y1 && a.x1 == b.x0:
				rects[i].x1 = b.x1
			case a.x0 == b.x0 && a.x1 == b.x1 && a.y1 == b.y0:
				rects[i].y1 = b.y1
			default:
				continue
			}
			return mergeRects(slices.Delete(rects, j, j+1))
		}
	}
	return rects
}

// blockRects draws a block element in eighths of the cell, and returns nil for the
// shades (U+2591-U+2593), which are drawn from the font.
func blockRects(r rune) []boxRect {
	rect := func(x0, y0, x1, y1 int) boxRect {
		return boxRect{boxX{x0, 0}, boxX{x1, 0}, (svgRowH*y0 + 4) / 8, (svgRowH*y1 + 4) / 8}
	}
	switch {
	case r == 0x2580:
		return []boxRect{rect(0, 0, 8, 4)}
	case r >= 0x2581 && r <= 0x2588:
		return []boxRect{rect(0, 8-int(r-0x2580), 8, 8)}
	case r >= 0x2589 && r <= 0x258F:
		return []boxRect{rect(0, 0, 8-int(r-0x2588), 8)}
	case r == 0x2590:
		return []boxRect{rect(4, 0, 8, 8)}
	case r == 0x2594:
		return []boxRect{rect(0, 0, 8, 1)}
	case r == 0x2595:
		return []boxRect{rect(7, 0, 8, 8)}
	case r >= 0x2596:
		// Quadrants, as bits: upper left 1, upper right 2, lower left 4, lower right 8.
		bits := []int{4, 8, 1, 13, 9, 7, 11, 2, 6, 14}[r-0x2596]
		var rects []boxRect
		for q, quad := range [][4]int{{0, 0, 4, 4}, {4, 0, 8, 4}, {0, 4, 4, 8}, {4, 4, 8, 8}} {
			if bits&(1<<q) != 0 {
				rects = append(rects, rect(quad[0], quad[1], quad[2], quad[3]))
			}
		}
		return mergeRects(rects)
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

// boxCSS returns the style rules for the characters in used, in rune order.
func boxCSS(used map[rune]bool) string {
	if len(used) == 0 {
		return ""
	}
	var b strings.Builder
	// Each layer is one rectangle of the text color, so the gradient is declared once.
	// The padding is where a shape bleeds into its neighbors; the negative margin keeps
	// the cell's advance at 1ch, and the layers are placed from the content box.
	fmt.Fprintf(&b, "<style>.bx{display:inline-block;width:1ch;height:%s;vertical-align:top;position:relative;-webkit-text-fill-color:transparent;text-decoration:inherit;padding:%s;margin:-%s;background-origin:content-box;--l:linear-gradient(currentColor,currentColor);background-repeat:no-repeat}",
		px(svgRowH), px(boxBleed), px(boxBleed))
	for _, r := range slices.Sorted(maps.Keys(used)) {
		s, _ := boxShapeOf(r)
		if s.arc != 0 {
			b.WriteString(arcCSS(r))
			continue
		}
		images, positions, sizes := make([]string, len(s.rects)), make([]string, len(s.rects)), make([]string, len(s.rects))
		for i, rc := range s.rects {
			rc = bleed(rc)
			width := cssX(boxX{rc.x1.eighths - rc.x0.eighths, rc.x1.off - rc.x0.off})
			if s.fullWidth() {
				// The layer repeats across the span, its bleed included, so a run of the
				// character is one span whatever its width.
				rc.x0, width = boxLeft, px(boxLight)
			}
			images[i] = "var(--l)"
			positions[i] = cssX(rc.x0) + " " + px(rc.y0)
			sizes[i] = width + " " + px(rc.y1-rc.y0)
		}
		repeat := ""
		if s.fullWidth() {
			repeat = ";background-repeat:repeat-x"
		}
		fmt.Fprintf(&b, ".u%04x{background-image:%s;background-position:%s;background-size:%s%s}", r,
			strings.Join(images, ","), strings.Join(positions, ","), strings.Join(sizes, ","), repeat)
	}
	b.WriteString("</style>")
	return b.String()
}

// bleed moves the sides of rc that lie on an edge of the cell boxBleed past it.
func bleed(rc boxRect) boxRect {
	if rc.x0 == boxLeft {
		rc.x0.off -= boxBleed
	}
	if rc.x1 == boxRight {
		rc.x1.off += boxBleed
	}
	if rc.y0 == 0 {
		rc.y0 -= boxBleed
	}
	if rc.y1 == svgRowH {
		rc.y1 += boxBleed
	}
	return rc
}

// arcCSS draws a rounded corner as the border of a box from the cell's center to the
// two edges it joins, rounded to the whole box: ╭ joins down and right, ╮ down and
// left, ╯ up and left, ╰ up and right.
// The box is placed from the padding edge, boxBleed outside the cell, and runs
// boxBleed past the two edges it joins.
func arcCSS(r rune) string {
	h, cy := boxLight/2, svgRowH/2
	right, bottom := r == 0x256D || r == 0x2570, r == 0x256D || r == 0x256E
	left, top, hSide, vSide := "0px", "0px", "right", "bottom"
	if right {
		left, hSide = cssX(boxX{4, boxBleed - h}), "left"
	}
	if bottom {
		top, vSide = px(boxBleed+cy-h), "top"
	}
	width, height := cssX(boxX{4, h + boxBleed}), px(cy+h+boxBleed)
	return fmt.Sprintf(`.u%04x::before{content:"";position:absolute;box-sizing:border-box;left:%s;top:%s;width:%s;height:%s;border-%s:%s solid;border-%s:%s solid;border-%s-%s-radius:%s %s}`,
		r, left, top, width, height, hSide, px(boxLight), vSide, px(boxLight), vSide, hSide, width, height)
}

// writeText writes s, a run's text, escaped, with each covered character in a span
// that draws its shape (see boxCSS), and records the characters it drew in used. A
// run of one character whose shape spans the whole cell is one span. A character
// followed by a mark is drawn from the font, since the mark belongs to its cell.
func writeText(b *strings.Builder, s string, used map[rune]bool) {
	start := 0
	for i := 0; i < len(s); {
		r, n := utf8.DecodeRuneInString(s[i:])
		shape, ok := boxShapeOf(r)
		if !ok || joinsPrevious(s[i+n:]) {
			i += n
			continue
		}
		b.WriteString(svgText(s[start:i]))
		count := 1
		for shape.fullWidth() && strings.HasPrefix(s[i+count*n:], string(r)) && !joinsPrevious(s[i+(count+1)*n:]) {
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
