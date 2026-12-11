package svg

import (
	"encoding/xml"
	"errors"
	"io"
	"regexp"
	"strings"
	"testing"

	"github.com/databricks/cli/libs/termemu"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// svgScreen returns the snapshot of a cols by rows screen that input has drawn.
func svgScreen(t *testing.T, cols, rows int, input string) *termemu.Snapshot {
	t.Helper()
	s := termemu.NewScreen(cols, rows)
	_, err := s.Write([]byte(input))
	require.NoError(t, err)
	return s.FlushSnapshot(false)
}

// styledInput draws a bold red run, a reverse run, a faint run, an underline, a
// background bar and a wide glyph, so every part of a row the image styles is present.
const styledInput = "\x1b[1;31mred\x1b[0m plain \x1b[7mrev\x1b[0m \x1b[2mdim\x1b[0m " +
	"\x1b[4;32mline\x1b[0m \x1b[44mbar\x1b[0m 世 wide\r\nsecond row"

func svgDoc(t *testing.T, snap *termemu.Snapshot, th Theme) string {
	t.Helper()
	doc, err := Snapshot(snap, th)
	require.NoError(t, err)
	return doc
}

func TestSVGWellFormed(t *testing.T) {
	snap := svgScreen(t, 40, 6, styledInput)
	for _, th := range []Theme{ThemeDark, ThemeLight} {
		dec := xml.NewDecoder(strings.NewReader(svgDoc(t, snap, th)))
		dec.Strict = true
		for {
			_, err := dec.Token()
			if errors.Is(err, io.EOF) {
				break
			}
			require.NoError(t, err, "theme %d", th)
		}
	}
}

// The rows of the image, as the XML reads them: the character data of each row's
// div, in order.
func svgRowsOf(t *testing.T, doc string) []string {
	t.Helper()
	var rows []string
	var cur *strings.Builder
	dec := xml.NewDecoder(strings.NewReader(doc))
	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			return rows
		}
		require.NoError(t, err)
		switch tok := tok.(type) {
		case xml.StartElement:
			if tok.Name.Local != "div" {
				continue
			}
			for _, a := range tok.Attr {
				if a.Name.Local == "style" && strings.HasPrefix(a.Value, "height:") {
					cur = &strings.Builder{}
				}
			}
		case xml.CharData:
			if cur != nil {
				cur.Write(tok)
			}
		case xml.EndElement:
			if tok.Name.Local == "div" && cur != nil {
				rows = append(rows, cur.String())
				cur = nil
			}
		}
	}
}

func TestSVGRowsDrawTheScreen(t *testing.T) {
	snap := svgScreen(t, 40, 6, styledInput)
	rows := svgRowsOf(t, svgDoc(t, snap, ThemeDark))
	var want []string
	for line := range strings.SplitSeq(snap.Text(), "\n") {
		want = append(want, strings.TrimRight(line, " "))
	}
	// The text leaves out the blank rows at the end, and the image draws every row.
	for len(want) < snap.Rows {
		want = append(want, "")
	}
	got := make([]string, len(rows))
	for i, r := range rows {
		got[i] = strings.TrimRight(r, " ")
	}
	assert.Equal(t, want, got)
	assert.Contains(t, got[0], "red plain rev dim line bar 世 wide")
}

func TestSVGEscapesText(t *testing.T) {
	snap := svgScreen(t, 20, 2, "a<b>&c")
	doc := svgDoc(t, snap, ThemeDark)
	assert.Contains(t, doc, "a&lt;b&gt;&amp;c")
	assert.Equal(t, "a&amp;&lt;&gt;", svgText("a&<>"))
	assert.Equal(t, "�", svgText("\x01"))
}

// The file holds no entity other than the three text escapes.
func TestSVGHasNoOtherEntity(t *testing.T) {
	snap := svgScreen(t, 40, 3, "<tag> & 'quoted' \"text\" ]]> 42")
	for _, m := range regexp.MustCompile(`&[A-Za-z0-9#]+;`).FindAllString(svgDoc(t, snap, ThemeDark), -1) {
		assert.Contains(t, []string{"&amp;", "&lt;", "&gt;"}, m)
	}
}

// A number outside the viewBox must end in a letter, so a numeric replacement, which
// matches a whole number, cannot match inside it. The text, the viewBox, the namespace
// and the colors are not attributes of that kind and are removed first.
func TestSVGNumbersCarryUnits(t *testing.T) {
	snap := svgScreen(t, 40, 6, styledInput)
	doc := svgDoc(t, snap, ThemeDark)
	markup := regexp.MustCompile(`viewBox="[^"]*"`).ReplaceAllString(doc, "")
	markup = regexp.MustCompile(`http://www\.w3\.org/[^"]*`).ReplaceAllString(markup, "")
	markup = regexp.MustCompile(`#[0-9a-f]{6}`).ReplaceAllString(markup, "")
	markup = regexp.MustCompile(`>[^<]*<`).ReplaceAllString(markup, "><")
	assert.NotRegexp(t, `\d(?:[^\da-z]|$)`, markup)
}

// A wide glyph takes two of the font's characters, so the text after it keeps the
// columns of a row without one, whatever the font's advance is.
func TestSVGWideGlyphTakesTwoCells(t *testing.T) {
	doc := svgDoc(t, svgScreen(t, 20, 2, "世"), ThemeDark)
	assert.Contains(t, doc, `<span style="color:#d4d4d4;display:inline-block;width:2ch">世</span>`)
}

// The cursor is not drawn, so a cursor inside a path changes none of the text: the
// path stays one piece of the file, and so does the text after it.
func TestSVGCursorInsidePathKeepsItContiguous(t *testing.T) {
	const path = "/tmp/acc/TestX/001/config"
	snap := svgScreen(t, 60, 4, "Pick a profile in "+path+"\r\n\x1b[48;5;24m> prod\x1b[0m\x1b[1;22H")
	doc := svgDoc(t, snap, ThemeDark)
	assert.NotContains(t, doc, "box-shadow")
	assert.Contains(t, doc, "Pick a profile in "+path)
}

// A path in one style, followed by a highlighted run, is one contiguous piece of the
// file.
func TestSVGPathStaysContiguousBeforeHighlight(t *testing.T) {
	const path = "/tmp/acc/TestX/001/config"
	doc := svgDoc(t, svgScreen(t, 60, 2, "\x1b[1mdir "+path+"\x1b[0m \x1b[48;5;24m> prod\x1b[0m"), ThemeDark)
	assert.Contains(t, doc, `<span style="color:#d4d4d4;font-weight:bold">dir `+path+`</span>`)
}

// Text in the default style is written bare, with no span, and a run that differs only
// in an unrendered attribute or in a color equal to the default is the same run.
func TestSVGRunsAreEffectiveStyle(t *testing.T) {
	bare := svgDoc(t, svgScreen(t, 20, 2, "plain"), ThemeDark)
	assert.Contains(t, bare, `<div style="height:150px;white-space:pre">plain</div>`)

	merged := svgDoc(t, svgScreen(t, 20, 2, "\x1b[31mA\x1b[0m\x1b[31mB\x1b[39m\x1b[5mC"), ThemeDark)
	assert.Contains(t, merged, `<span style="color:#cd3131">AB</span>C`)

	// The page color as a background, and an explicit default foreground, are no style.
	defaults := svgDoc(t, svgScreen(t, 20, 2, "\x1b[48;2;30;30;30mx\x1b[0m\x1b[39my"), ThemeDark)
	assert.Contains(t, defaults, `<div style="height:150px;white-space:pre">xy</div>`)

	// Reversed colors that come out as the page's are plain text: white on black,
	// reversed on the light page, is black on white, so the run does not split.
	reversed := svgDoc(t, svgScreen(t, 20, 2, "\x1b[7;38;2;255;255;255;48;2;0;0;0mA\x1b[0mB"), ThemeLight)
	assert.Contains(t, reversed, `<div style="height:150px;white-space:pre">AB</div>`)
}

func TestSVGBackgroundIsSpanStyle(t *testing.T) {
	doc := svgDoc(t, svgScreen(t, 20, 2, "\x1b[44mbar\x1b[0m"), ThemeDark)
	assert.Contains(t, doc, `<span style="color:#d4d4d4;background-color:#2472c8">bar</span>`)
}

func TestSVGFaintBlendsIntoTheBackground(t *testing.T) {
	doc := svgDoc(t, svgScreen(t, 20, 2, "\x1b[2mx"), ThemeDark)
	// 0xd4 at 60% over 0x1e: 0xd4*6/10 + 0x1e*4/10 = 0x8b.
	assert.Contains(t, doc, "color:#8b8b8b")
}

func TestSVGThemesSetThePage(t *testing.T) {
	snap := svgScreen(t, 20, 2, "x")
	assert.Contains(t, svgDoc(t, snap, ThemeDark), `fill="#1e1e1e"/>`)
	light := svgDoc(t, snap, ThemeLight)
	assert.Contains(t, light, `fill="#ffffff"/>`)
	assert.Contains(t, light, `color:#000000`)
}

// An image is as wide as its screen, so a narrow screen has no empty margin to its
// right and a wide one is not cut off.
func TestSVGIsAsWideAsTheScreen(t *testing.T) {
	assert.Contains(t, svgDoc(t, svgScreen(t, 80, 1, "x"), ThemeDark), `width="584px"`, "2 margins of 12 pixels plus 80 cells of 7")
	assert.Contains(t, svgDoc(t, svgScreen(t, 200, 1, "x"), ThemeDark), `width="1424px"`, "2 margins of 12 pixels plus 200 cells of 7")
}
