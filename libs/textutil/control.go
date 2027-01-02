package textutil

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"
)

// EscapeControl returns s with terminal control characters replaced by
// JSON-style escapes such as `\u001b` or `\r`. Use it on text the CLI did not
// write itself (API responses and error messages, names of remote objects)
// before printing it as text, so that whoever chose the text cannot move the
// cursor, clear the screen, retitle the window, write the clipboard or
// overwrite a line of output on the terminal of whoever reads it.
//
// C0 and C1 control characters and DEL are escaped, and a byte that is not
// valid UTF-8 becomes `�`. That is more than the JSON encoder escapes: it
// leaves DEL and C1 as they are, which this writes as `\u007f` and `\u0085`.
// Newline and tab are kept, and CRLF becomes a newline, so the result has no
// control character other than those two. The escape is visible rather than
// dropped so that an error naming an object shows the name it has. JSON output
// must not go through this: the JSON encoder has its own escaping.
func EscapeControl(s string) string {
	return escapeControl(s, false)
}

// EscapeControlOneLine is [EscapeControl] for a value shown in a one-line slot
// such as a table cell: line breaks and tabs are escaped too, because they
// would start a new row or column.
func EscapeControlOneLine(s string) string {
	if strings.ContainsAny(s, "\r\n\t") {
		s = strings.NewReplacer("\r", `\r`, "\n", `\n`, "\t", `\t`).Replace(s)
	}
	return escapeControl(s, false)
}

// EscapeControlKeepColors is [EscapeControl] for text the CLI composed from its
// own text and other values, where colors are on: SGR sequences (colors and
// text styles, ESC [ ... m) are kept, because the CLI's own styling is already
// part of the string. A style that is still on at the end of a line or a
// tab-separated table cell is reset there, so that a value cannot hide what is
// printed after it; the CLI's own styling ends on the line or cell it starts on
// (see cmdio's color helpers). Prefer EscapeControl on the individual values where
// the caller has them, and where the CLI adds no colors.
func EscapeControlKeepColors(s string) string {
	return escapeControl(s, true)
}

// EscapeControlStripColors is [EscapeControlKeepColors] for text the CLI
// composed where colors are off: SGR sequences are removed rather than shown as
// escapes, as cmdio's writers do for a stream without color. The CLI's own
// styles can be in the string even then (lipgloss styles always emit SGR), and
// they should not reach the reader as text.
func EscapeControlStripColors(s string) string {
	s = escapeControl(s, true)
	if !strings.Contains(s, "\x1b") {
		return s
	}
	// Every escape sequence left is SGR: escapeControl escaped all others.
	var b strings.Builder
	for i := 0; i < len(s); {
		if n := sgrLen(s[i:]); n > 0 {
			i += n
			continue
		}
		b.WriteByte(s[i])
		i++
	}
	return b.String()
}

// IsControlOnly reports whether s has control characters or terminal escape
// sequences and nothing else but whitespace. Escaping such a value would show
// only escapes, so where an empty value means there is none, as a missing name
// or message, treat this one as missing too.
func IsControlOnly(s string) bool {
	stripped := ansi.Strip(s)
	hasControl := len(stripped) != len(s)
	for _, r := range stripped {
		switch {
		case unicode.IsControl(r):
			hasControl = true
		case !unicode.IsSpace(r):
			return false
		}
	}
	return hasControl
}

func escapeControl(s string, keepColors bool) string {
	var b strings.Builder
	// s[flushed:i] is text that needs no escaping and is not in b yet.
	flushed := 0
	// Whether the last SGR sequence kept turned a color or style on.
	styled := false
	changed := false
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		invalid := r == utf8.RuneError && size == 1
		keep := size
		switch {
		case invalid:
			keep = 0
		case (r == '\n' || r == '\t') && styled:
			b.WriteString(s[flushed:i])
			b.WriteString(sgrReset)
			flushed = i
			styled = false
			changed = true
		case r == '\n' || r == '\t':
		case r == '\x1b' && keepColors:
			keep = sgrLen(s[i:])
			if keep > 0 {
				styled = s[i:i+keep] != sgrReset && s[i:i+keep] != "\x1b[m"
			}
		case unicode.IsControl(r):
			keep = 0
		}
		if keep > 0 {
			i += keep
			continue
		}

		b.WriteString(s[flushed:i])
		switch {
		case invalid:
			b.WriteString(`�`)
		case r == '\r' && strings.HasPrefix(s[i+1:], "\n"):
			// CRLF: only the newline that follows is kept.
		case r == '\r':
			b.WriteString(`\r`)
		case r == '\b':
			b.WriteString(`\b`)
		case r == '\f':
			b.WriteString(`\f`)
		default:
			fmt.Fprintf(&b, `\u%04x`, r)
		}
		i += size
		flushed = i
		changed = true
	}
	if !changed && !styled {
		return s
	}
	b.WriteString(s[flushed:])
	if styled {
		b.WriteString(sgrReset)
	}
	return b.String()
}

const sgrReset = "\x1b[0m"

// sgrLen returns the length of the SGR sequence (ESC [ parameters m) that s
// starts with, or 0 if s starts with anything else.
func sgrLen(s string) int {
	if !strings.HasPrefix(s, "\x1b[") {
		return 0
	}
	for i := 2; i < len(s); i++ {
		c := s[i]
		if c == 'm' {
			return i + 1
		}
		if (c < '0' || c > '9') && c != ';' && c != ':' {
			return 0
		}
	}
	return 0
}
