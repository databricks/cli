package svg

import (
	"encoding/xml"
	"errors"
	"io"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// boxSample has a rounded box with a heavy bar, a double box, blocks, a style run, and
// characters drawn from the font: a dashed line, a shade, a mixed single and double
// corner, a double tee, and a line followed by a combining mark.
const boxSample = "╭──╮ ╔═╗ ██▌▌▀▟ ┄░╒╦\r\n" +
	"┃ab│ ║x║ \x1b[44;4m├─┤\x1b[0m ─́\r\n" +
	"╰──╯ ╚═╝"

// The characters stay in the row's text, so the text of the image and the harness's
// replacements see the screen as it is.
func TestBoxCharactersKeepTheRowText(t *testing.T) {
	snap := svgScreen(t, 30, 3, boxSample)
	rows := svgRowsOf(t, svgDoc(t, snap, ThemeDark))
	for i, line := range strings.Split(snap.Text(), "\n") {
		assert.Equal(t, strings.TrimRight(line, " "), strings.TrimRight(rows[i], " "), "row %d", i)
	}
}

func TestBoxCharactersAreDrawnAsShapes(t *testing.T) {
	doc := svgDoc(t, svgScreen(t, 30, 3, boxSample), ThemeDark)
	assert.Contains(t, doc, `<span class="bx u256d">╭</span><span class="bx u2500" style="width:2ch">──</span><span class="bx u256e">╮</span>`)
	assert.Contains(t, doc, `<span class="bx u2503">┃</span>ab<span class="bx u2502">│</span>`)
	// A run of one character whose shape spans the cell is one span; a half block is not.
	assert.Contains(t, doc, `<span class="bx u2588" style="width:2ch">██</span><span class="bx u258c">▌</span><span class="bx u258c">▌</span>`)
	// Inside a styled run the shapes take the run's color and decoration.
	assert.Regexp(t, `<span style="[^"]*text-decoration:underline[^"]*"><span class="bx u251c">├</span>`, doc)
	// Drawn from the font: a dashed line, a shade, a mixed corner, and a line with a mark.
	assert.Contains(t, doc, "┄░╒╦")
	assert.Contains(t, doc, "─́")
	assert.NotContains(t, doc, "u2504")
	assert.NotContains(t, doc, "u2591")
	assert.NotContains(t, doc, "u2552")
	assert.NotContains(t, doc, "u2566")
}

// The style rules are written once per character used, in rune order, and only when
// a character is drawn.
func TestBoxStyleRulesCoverTheCharactersUsed(t *testing.T) {
	doc := svgDoc(t, svgScreen(t, 30, 3, boxSample), ThemeDark)
	style := regexp.MustCompile(`<style>(.*)</style>`).FindStringSubmatch(doc)
	require.NotNil(t, style)
	got := regexp.MustCompile(`\.u([0-9a-f]{4})::before`).FindAllStringSubmatch(style[1], -1)
	var used []string
	for _, m := range got {
		used = append(used, m[1])
	}
	assert.Equal(t, []string{"2500", "2502", "2503", "251c", "2524", "2550", "2551", "2554", "2557", "255a", "255d", "256d", "256e", "256f", "2570", "2580", "2588", "258c", "259f"}, used)

	assert.NotContains(t, svgDoc(t, svgScreen(t, 20, 2, "plain ┄ text"), ThemeDark), "<style>")
}

// Each piece is a solid box, filled or bordered, so it stays visible when a viewer
// scales the image down, and a side on an edge of the cell runs past it.
func TestBoxShapes(t *testing.T) {
	css := func(r rune) string { return boxCSS(map[rune]bool{r: true}) }
	assert.Contains(t, css('│'), `.u2502::before{content:"";left:calc(.5ch - 5px);width:10px;top:-5px;height:160px;background:currentColor}`)
	assert.Contains(t, css('┃'), `.u2503::before{content:"";left:calc(.5ch - 10px);width:20px;top:-5px;height:160px;background:currentColor}`)
	// A piece that spans the cell is anchored to both sides of the span, so a run of the
	// character is one span.
	assert.Contains(t, css('─'), `.u2500::before{content:"";left:-5px;right:-5px;top:70px;height:10px;background:currentColor}`)
	assert.Contains(t, css('█'), `.u2588::before{content:"";left:-5px;right:-5px;top:-5px;height:160px;background:currentColor}`)
	assert.Contains(t, css('▌'), `.u258c::before{content:"";left:-5px;width:calc(.5ch + 5px);top:-5px;height:160px;background:currentColor}`)
	// A corner's arms overlap at the center, so the corner is square.
	assert.Contains(t, css('┌'), `.u250c::before{content:"";left:calc(.5ch - 5px);width:10px;top:70px;height:85px;background:currentColor}`+
		`.u250c::after{content:"";left:calc(.5ch - 5px);width:calc(.5ch + 10px);top:70px;height:10px;background:currentColor}`)
	assert.Contains(t, css('╭'), `.u256d::before{content:"";left:calc(.5ch - 5px);width:calc(.5ch + 10px);top:70px;height:85px;border-left:10px solid;border-top:10px solid;border-top-left-radius:calc(.5ch + 10px) 85px}`)
	// A three-quadrant block is two halves that overlap in a quadrant, so no edge
	// inside the cell shows as a seam.
	assert.Contains(t, css('▜'), `.u259c::before{content:"";left:.5ch;width:calc(.5ch + 5px);top:-5px;height:160px;background:currentColor}`+
		`.u259c::after{content:"";left:-5px;right:-5px;top:-5px;height:80px;background:currentColor}`)
	assert.Contains(t, css('╔'), `.u2554::before{content:"";left:calc(.5ch - 20px);width:calc(.5ch + 25px);top:55px;height:100px;border-left:10px solid;border-top:10px solid}`)
}

// The arms of a cross merge into one bar each way, and a three-quadrant block is two
// overlapping halves, so each is two pieces.
func TestBoxPiecesMerge(t *testing.T) {
	for _, r := range "┼╋├▙▛▜▟═║╔╗╚╝" {
		p, ok := boxShapeOf(r)
		assert.True(t, ok, "%c", r)
		assert.Len(t, p, 2, "%c", r)
	}
	for _, r := range "─│━┃█▀▄▌▐╭╮╯╰" {
		p, ok := boxShapeOf(r)
		assert.True(t, ok, "%c", r)
		assert.Len(t, p, 1, "%c", r)
	}
}

// A double corner is two nested corners: the outer lines meet beyond the center and
// the inner ones short of it.
func TestBoxDoubleCorner(t *testing.T) {
	p, ok := boxShapeOf('╝')
	require.True(t, ok)
	assert.Equal(t, []boxPiece{
		{x0: boxLeft, x1: boxX{4, 20}, y0: 0, y1: 95, borders: []string{"right", "bottom"}},
		{x0: boxLeft, x1: boxX{4, -10}, y0: 0, y1: 65, borders: []string{"right", "bottom"}},
	}, p)
}

// Every covered character is drawn inside its cell with at most two pieces, the span's
// ::before and ::after. A column is at least 5 px in the fonts of the font stack, so
// an offset from the center stays in it.
func TestBoxShapesStayInTheirCell(t *testing.T) {
	const ch = 50
	x := func(p boxX) int { return p.eighths*ch/8 + p.off }
	covered := 0
	for r := rune(0x2500); r <= 0x259F; r++ {
		pieces, ok := boxShapeOf(r)
		if !ok {
			continue
		}
		covered++
		require.LessOrEqual(t, len(pieces), 2, "%U", r)
		for _, p := range pieces {
			assert.True(t, 0 <= x(p.x0) && x(p.x0) < x(p.x1) && x(p.x1) <= ch, "%U %+v", r, p)
			assert.True(t, 0 <= p.y0 && p.y0 < p.y1 && p.y1 <= svgRowH, "%U %+v", r, p)
		}
	}
	// Of 160 runes, these are drawn from the font: dashes (12), lines mixing single and
	// double strokes (18), diagonals (3), shades (3), junctions whose arms on one
	// axis differ in weight (28), and the double tees and cross (5), which need more than two pieces.
	assert.Equal(t, 160-12-18-3-3-28-5, covered)
}

// The style rules are well formed and hold no bare whole number, which a numeric
// replacement would rewrite.
func TestBoxCSSHasNoBareNumbers(t *testing.T) {
	all := map[rune]bool{}
	for r := rune(0x2500); r <= 0x259F; r++ {
		if _, ok := boxShapeOf(r); ok {
			all[r] = true
		}
	}
	css := boxCSS(all)
	assert.NotRegexp(t, `\b\d+\b`, css)

	doc := svgDoc(t, svgScreen(t, 30, 3, boxSample), ThemeLight)
	dec := xml.NewDecoder(strings.NewReader(doc))
	dec.Strict = true
	for {
		_, err := dec.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		require.NoError(t, err)
	}
}
