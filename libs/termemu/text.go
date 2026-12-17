package termemu

import "strings"

// Text returns the visible rows joined by newlines. Trailing spaces are trimmed
// from each row, trailing blank rows are dropped, and there is no final newline.
func (s *Snapshot) Text() string {
	return joinRows(s.Cells)
}

// TextWithScrollback is Text with the scrollback rows before the visible rows.
// Without scrollback it equals Text.
func (s *Snapshot) TextWithScrollback() string {
	return joinRows(append(append([][]Cell(nil), s.Scrollback...), s.Cells...))
}

// Contains reports whether substr appears in Text. Rows are joined with
// newlines, so a substring that spans rows must include the newline.
func (s *Snapshot) Contains(substr string) bool {
	return strings.Contains(s.Text(), substr)
}

func joinRows(rows [][]Cell) string {
	lines := make([]string, len(rows))
	for i, row := range rows {
		var b strings.Builder
		for _, c := range row {
			// Width 0 is the continuation of a wide grapheme; its text is already
			// in the cell to its left.
			if c.Width != 0 {
				b.WriteString(c.Content)
			}
		}
		lines[i] = strings.TrimRight(b.String(), " ")
	}
	n := len(lines)
	for n > 0 && lines[n-1] == "" {
		n--
	}
	return strings.Join(lines[:n], "\n")
}
