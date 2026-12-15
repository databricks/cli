// Package sqltext inspects Databricks SQL text without parsing it. It knows
// only the lexical structure that decides where a statement starts and ends:
// whitespace, comments, and quoted literals and identifiers.
package sqltext

import "strings"

// asciiSpace is the whitespace that separates SQL tokens.
const asciiSpace = " \t\n\v\f\r"

// TrimQuery returns the query q as the backend stores it for a view: without
// the leading whitespace and comments or the trailing whitespace, comments,
// and statement-terminating semicolons around it. The query itself is kept
// byte for byte, line endings included, because the backend stores it that
// way. A semicolon or comment marker inside a quoted string or identifier is
// part of the query, including raw strings such as r'a\' and dollar-quoted
// strings such as $$a$$ or $tag$a$tag$. It returns "" when q holds no query.
func TrimQuery(q string) string {
	start, end := -1, 0
	for i := 0; i < len(q); {
		c := q[i]
		switch {
		case strings.IndexByte(asciiSpace, c) >= 0:
			i++
		case strings.HasPrefix(q[i:], "--"):
			i = skipLineComment(q, i)
		case strings.HasPrefix(q[i:], "/*"):
			i = skipBlockComment(q, i)
		case c == ';':
			// A semicolon ends the query only when nothing but whitespace,
			// comments, and other semicolons follows it.
			if start < 0 {
				start = i
			}
			i++
		default:
			if start < 0 {
				start = i
			}
			i = skipToken(q, i)
			end = i
		}
	}
	if start < 0 || end <= start {
		return ""
	}
	return q[start:end]
}

// skipLineComment returns the index after the "--" comment at i and its line
// break (\n, \r\n, or a bare \r, all of which end a line comment in Spark SQL).
func skipLineComment(q string, i int) int {
	j := strings.IndexAny(q[i:], "\r\n")
	if j < 0 {
		return len(q)
	}
	end := i + j + 1
	if q[i+j] == '\r' && end < len(q) && q[end] == '\n' {
		end++
	}
	return end
}

// skipBlockComment returns the index after the "/*" comment at i. Block
// comments nest. An unterminated comment runs to the end of q.
func skipBlockComment(q string, i int) int {
	depth := 0
	for i < len(q) {
		switch {
		case strings.HasPrefix(q[i:], "/*"):
			depth++
			i += 2
		case strings.HasPrefix(q[i:], "*/"):
			depth--
			i += 2
			if depth == 0 {
				return i
			}
		default:
			i++
		}
	}
	return len(q)
}

// skipToken returns the index after the character at i or, when a quoted
// literal or identifier starts at i, after that literal or identifier.
func skipToken(q string, i int) int {
	switch c := q[i]; {
	case c == '\'' || c == '"':
		return skipQuoted(q, i, true)
	case c == '`':
		return skipQuoted(q, i, false)
	case (c == 'r' || c == 'R') && i+1 < len(q) && (q[i+1] == '\'' || q[i+1] == '"') && (i == 0 || !isIdentifierChar(q[i-1])):
		return skipRawString(q, i+1)
	case c == '$':
		if tag, ok := dollarTag(q, i); ok {
			if j := strings.Index(q[i+len(tag):], tag); j >= 0 {
				return i + len(tag) + j + len(tag)
			}
			return len(q)
		}
	}
	return i + 1
}

// dollarTag returns the opening tag, such as "$$" or "$tag$", of the
// dollar-quoted string at i.
func dollarTag(q string, i int) (string, bool) {
	for j := i + 1; j < len(q); j++ {
		switch {
		case q[j] == '$':
			return q[i : j+1], true
		case !isIdentifierChar(q[j]):
			return "", false
		}
	}
	return "", false
}

func isIdentifierChar(c byte) bool {
	return c == '_' || '0' <= c && c <= '9' || 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z'
}

// skipQuoted returns the index after the string literal or quoted identifier
// at i. A doubled quote character stays inside it, and so does a character
// escaped with a backslash when backslashEscapes is set. An unterminated
// literal runs to the end of q.
func skipQuoted(q string, i int, backslashEscapes bool) int {
	quote := q[i]
	for i++; i < len(q); i++ {
		switch q[i] {
		case '\\':
			if backslashEscapes {
				i++
			}
		case quote:
			if i+1 < len(q) && q[i+1] == quote {
				i++
				continue
			}
			return i + 1
		}
	}
	return len(q)
}

// skipRawString returns the index after the raw string literal whose opening
// quote is at i. A raw string has no escapes: neither a backslash nor a
// doubled quote, so it ends at the first quote character that matches the
// opening one (a second literal immediately following it is scanned as its own
// token). An unterminated literal runs to the end of q.
func skipRawString(q string, i int) int {
	if j := strings.IndexByte(q[i+1:], q[i]); j >= 0 {
		return i + 1 + j + 1
	}
	return len(q)
}
