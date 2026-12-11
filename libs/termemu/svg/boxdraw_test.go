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
// corner, and a line followed by a combining mark.
const boxSample = "╭──╮ ╔═╗ █▌▀▟ ┄░╒\r\n" +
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
	// A run of one character whose shape spans the cell is one span; a bar is not.
	assert.Contains(t, doc, `<span class="bx u2588">█</span><span class="bx u258c">▌</span>`)
	// Inside a styled run the shapes take the run's color and decoration.
	assert.Regexp(t, `<span style="[^"]*text-decoration:underline[^"]*"><span class="bx u251c">├</span>`, doc)
	// Drawn from the font: a dashed line, a shade, a mixed corner, and a line with a mark.
	assert.Contains(t, doc, "┄░╒")
	assert.Contains(t, doc, "─́")
	assert.NotContains(t, doc, "u2504")
	assert.NotContains(t, doc, "u2591")
	assert.NotContains(t, doc, "u2552")
}

// The style rules are written once per character used, in rune order, and only when
// a character is drawn.
func TestBoxStyleRulesCoverTheCharactersUsed(t *testing.T) {
	doc := svgDoc(t, svgScreen(t, 30, 3, boxSample), ThemeDark)
	style := regexp.MustCompile(`<style>(.*)</style>`).FindStringSubmatch(doc)
	require.NotNil(t, style)
	got := regexp.MustCompile(`\.u([0-9a-f]{4})[:{]`).FindAllStringSubmatch(style[1], -1)
	var used []string
	for _, m := range got {
		used = append(used, m[1])
	}
	assert.Equal(t, []string{"2500", "2502", "2503", "251c", "2524", "2550", "2551", "2554", "2557", "255a", "255d", "256d", "256e", "256f", "2570", "2580", "2588", "258c", "259f"}, used)

	assert.NotContains(t, svgDoc(t, svgScreen(t, 20, 2, "plain ┄ text"), ThemeDark), "<style>")
}

func TestBoxShapes(t *testing.T) {
	css := func(r rune) string { return boxCSS(map[rune]bool{r: true}) }
	one := func(pos, size string) string {
		return "{background-image:var(--l);background-position:" + pos + ";background-size:" + size
	}
	// A bar bleeds past the top and bottom of its cell, so stacked rows meet without a seam.
	assert.Contains(t, css('│'), ".u2502"+one("calc(.5ch - 5px) -5px", "10px 160px")+"}")
	assert.Contains(t, css('┃'), ".u2503"+one("calc(.5ch - 10px) -5px", "20px 160px")+"}")
	// A shape that spans the cell is a tile repeated across the span, bleed included.
	assert.Contains(t, css('─'), ".u2500"+one("0px 70px", "10px 10px")+";background-repeat:repeat-x}")
	assert.Contains(t, css('█'), ".u2588"+one("0px -5px", "10px 160px")+";background-repeat:repeat-x}")
	assert.Contains(t, css('▁'), ".u2581"+one("0px 131px", "10px 24px")+";background-repeat:repeat-x}")
	// A corner's arms overlap at the center, so the corner is square, and bleed only at
	// the edges they reach.
	assert.Contains(t, css('┌'), ".u250c{background-image:var(--l),var(--l);background-position:calc(.5ch - 5px) 70px,calc(.5ch - 5px) 70px;background-size:10px 85px,calc(.5ch + 10px) 10px}")
	assert.Contains(t, css('▌'), ".u258c"+one("-5px -5px", "calc(.5ch + 5px) 160px")+"}")
	assert.Contains(t, css('╭'), `.u256d::before{content:"";position:absolute;box-sizing:border-box;left:.5ch;top:75px;width:calc(.5ch + 10px);height:85px;border-left:10px solid;border-top:10px solid;border-top-left-radius:calc(.5ch + 10px) 85px}`)
}

// A double corner is two nested corners: the outer lines meet beyond the center and
// the inner ones short of it, as ╔ is drawn.
func TestBoxDoubleCorner(t *testing.T) {
	s, ok := boxShapeOf('╔')
	require.True(t, ok)
	assert.ElementsMatch(t, []boxRect{
		{boxX{4, -20}, boxRight, 55, 65},      // outer horizontal, from the outer vertical
		{boxX{4, -20}, boxX{4, -10}, 55, 150}, // outer vertical, from the outer horizontal
		{boxX{4, 10}, boxRight, 85, 95},       // inner horizontal, from the inner vertical
		{boxX{4, 10}, boxX{4, 20}, 85, 150},   // inner vertical, from the inner horizontal
	}, s.rects)
}

// Every covered character is drawn inside its cell. A column is at least 5 px in the
// fonts of the font stack, so an offset from the center stays in it.
func TestBoxShapesStayInTheirCell(t *testing.T) {
	const ch = 50
	x := func(p boxX) int { return p.eighths*ch/8 + p.off }
	covered := 0
	for r := rune(0x2500); r <= 0x259F; r++ {
		s, ok := boxShapeOf(r)
		if !ok {
			continue
		}
		covered++
		if s.arc != 0 {
			continue
		}
		require.NotEmpty(t, s.rects, "%U", r)
		for _, rc := range s.rects {
			assert.True(t, 0 <= x(rc.x0) && x(rc.x0) < x(rc.x1) && x(rc.x1) <= ch, "%U %+v", r, rc)
			assert.True(t, 0 <= rc.y0 && rc.y0 < rc.y1 && rc.y1 <= svgRowH, "%U %+v", r, rc)
		}
	}
	// 160 runes: dashes (12), lines mixing single and double strokes (18), diagonals (3)
	// and shades (3) come from the font.
	assert.Equal(t, 160-12-18-3-3, covered)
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
