package structvar

import (
	"bytes"
	"encoding/json"
	"strings"
)

// JSONStringScanner tells whether JSON text ends inside a string literal. It is
// given growing prefixes of the same text and scans each byte once.
type JSONStringScanner struct {
	scanned  int
	inString bool
	// skipNext is set after a backslash in a string: the next byte is escaped.
	skipNext bool
}

// InsideString reports whether prefix ends inside a JSON string literal. Each call
// must pass a prefix that extends the one passed before.
func (j *JSONStringScanner) InsideString(prefix string) bool {
	for ; j.scanned < len(prefix); j.scanned++ {
		switch {
		case j.skipNext:
			j.skipNext = false
		case prefix[j.scanned] == '\\' && j.inString:
			j.skipNext = true
		case prefix[j.scanned] == '"':
			j.inString = !j.inString
		}
	}
	return j.inString
}

// JSONEscape returns s escaped as the contents of a JSON string. It escapes only
// what JSON requires: escaping HTML characters or U+2028 and U+2029, as
// json.Marshal does, changes no value but would change the text of documents
// that are valid today, and with it their hash in state.
func JSONEscape(s string) string {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(s)
	b := bytes.TrimSuffix(buf.Bytes(), []byte("\n"))
	return unescapeLineSeparators(string(b[1 : len(b)-1]))
}

// unescapeLineSeparators turns the \u2028 and \u2029 escapes the encoder always
// writes back into the characters. It walks escape by escape, so the text of an
// escaped backslash followed by "u2028" is left alone.
func unescapeLineSeparators(s string) string {
	if !strings.Contains(s, `\u202`) {
		return s
	}
	var sb strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] != '\\' || i+1 >= len(s) {
			sb.WriteByte(s[i])
			continue
		}
		switch {
		case strings.HasPrefix(s[i:], `\u2028`):
			sb.WriteRune('\u2028')
			i += len(`\u2028`) - 1
		case strings.HasPrefix(s[i:], `\u2029`):
			sb.WriteRune('\u2029')
			i += len(`\u2029`) - 1
		default:
			sb.WriteString(s[i : i+2])
			i++
		}
	}
	return sb.String()
}
