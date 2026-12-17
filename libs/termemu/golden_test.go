package termemu

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/databricks/cli/libs/testdiff"
	"github.com/stretchr/testify/require"
)

// describe renders a snapshot as text plus one line per non-default style run,
// so a golden shows colors and attributes that the plain text hides. A row with
// a wide glyph also gets a line of cell widths, one digit per cell, where 0 is
// the continuation of the glyph to its left: the text alone cannot show a width
// regression that keeps the same characters.
func describe(s *Snapshot) string {
	var b strings.Builder
	fmt.Fprintf(&b, "size %dx%d cursor %d,%d visible=%t alt=%t\n", s.Cols, s.Rows, s.Cursor.Col, s.Cursor.Row, s.CursorVisible, s.AltScreen)
	for i, row := range s.Scrollback {
		fmt.Fprintf(&b, "scrollback %02d |%s|\n", i, rowText(row))
		writeWidths(&b, "scrollback", i, row)
	}
	for i, row := range s.Cells {
		fmt.Fprintf(&b, "row %02d |%s|\n", i, rowText(row))
		writeWidths(&b, "row", i, row)
	}
	for i, row := range s.Cells {
		start := 0
		for start < len(row) {
			end := start
			for end+1 < len(row) && row[end+1].Style == row[start].Style {
				end++
			}
			if row[start].Style != (Style{}) {
				fmt.Fprintf(&b, "style row %02d cols %d-%d %s\n", i, start, end, styleString(row[start].Style))
			}
			start = end + 1
		}
	}
	return b.String()
}

// writeWidths writes the cell widths of row as digits, on a line of their own,
// and only when the row holds a wide glyph or a continuation cell.
func writeWidths(b *strings.Builder, kind string, i int, row []Cell) {
	plain := true
	for _, c := range row {
		if c.Width != 1 {
			plain = false
		}
	}
	if plain {
		return
	}
	fmt.Fprintf(b, "widths %s %02d |", kind, i)
	for _, c := range row {
		fmt.Fprintf(b, "%d", c.Width)
	}
	b.WriteString("|\n")
}

func rowText(row []Cell) string {
	var b strings.Builder
	for _, c := range row {
		if c.Width != 0 {
			b.WriteString(c.Content)
		}
	}
	return b.String()
}

func styleString(st Style) string {
	var parts []string
	if st.Fg != (Color{}) {
		parts = append(parts, "fg="+colorString(st.Fg))
	}
	if st.Bg != (Color{}) {
		parts = append(parts, "bg="+colorString(st.Bg))
	}
	for _, attr := range []struct {
		on   bool
		name string
	}{
		{st.Bold, "bold"},
		{st.Faint, "faint"},
		{st.Italic, "italic"},
		{st.Blink, "blink"},
		{st.Reverse, "reverse"},
		{st.Strike, "strike"},
	} {
		if attr.on {
			parts = append(parts, attr.name)
		}
	}
	if st.Underline != UnderlineNone {
		parts = append(parts, fmt.Sprintf("underline=%d", st.Underline))
	}
	return strings.Join(parts, " ")
}

func colorString(c Color) string {
	switch c.Kind {
	case ColorANSI:
		return fmt.Sprintf("ansi:%d", c.Index)
	case ColorIndexed:
		return fmt.Sprintf("idx:%d", c.Index)
	case ColorRGB:
		return fmt.Sprintf("rgb:%02x%02x%02x", c.R, c.G, c.B)
	case ColorDefault:
		return "default"
	}
	panic("unknown color kind")
}

// checkGolden compares got with testdata/<name>.golden. With -update the file
// is rewritten instead; goldens are reviewed by hand before they are committed.
// Both sides are compared with newlines normalized: git autocrlf checks goldens
// out with CRLF on Windows, and the screen text always uses LF.
func checkGolden(t *testing.T, name, got string) {
	t.Helper()
	path := filepath.Join("testdata", name+".golden")
	if testdiff.OverwriteMode {
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
		require.NoError(t, os.WriteFile(path, []byte(got), 0o644))
		return
	}
	want, err := os.ReadFile(path)
	require.NoError(t, err, "run with -update to create the golden")
	testdiff.AssertEqualTexts(t, path, "actual", testdiff.NormalizeNewlines(string(want)), testdiff.NormalizeNewlines(got))
}

// escapeControls spells out control bytes, so that a golden shows exactly which
// terminators and escape introducers a reply used.
func escapeControls(s string) string {
	var b strings.Builder
	for i := range len(s) {
		if c := s[i]; c < 0x20 || c == 0x7f {
			fmt.Fprintf(&b, `\x%02x`, c)
		} else {
			b.WriteByte(c)
		}
	}
	return b.String()
}
