package cmdio

import (
	"strings"

	"github.com/charmbracelet/x/ansi"
)

// expandTabsFromCol replaces each tab in s with the spaces to the next tab
// stop, every 8 columns, as a terminal moves the cursor, for text that starts
// at column startCol. Columns are display columns, counted per rune as Bubble
// Tea counts them: a wide character takes two and an escape sequence none.
func expandTabsFromCol(s string, startCol int) string {
	if !strings.Contains(s, "\t") {
		return s
	}
	var b strings.Builder
	col := startCol
	for i, part := range strings.Split(s, "\t") {
		if i > 0 {
			n := 8 - col%8
			b.WriteString(strings.Repeat(" ", n))
			col += n
		}
		b.WriteString(part)
		col += ansi.StringWidthWc(part)
	}
	return b.String()
}
