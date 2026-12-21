package structpath

import (
	"regexp"
	"strings"
	"sync"
)

// anyReference matches a ${...} reference anywhere in a string.
var anyReference = sync.OnceValue(func() *regexp.Regexp {
	return regexp.MustCompile(`\$\{(` + rootVarDef + `(\.` + baseVarDef + `(\[[0-9]+\])*)*(\[[0-9]+\])*)\}`)
})

// Reference is one ${...} reference in a string.
type Reference struct {
	// Start and End are the byte offsets [Start, End) of the "${...}" text. Substitute by
	// offset: an escaped occurrence of the same text may come earlier in the string.
	Start, End int

	// Path is the text between the braces.
	Path string
}

// References returns the references in s, in order. A reference preceded by "$" is an
// escaped literal ("$${foo}") and is not one of them.
func References(s string) []Reference {
	if !strings.Contains(s, "${") {
		return nil
	}
	var out []Reference
	for _, m := range anyReference().FindAllStringSubmatchIndex(s, -1) {
		if isEscapedAt(s, m[0]) {
			continue
		}
		out = append(out, Reference{Start: m[0], End: m[1], Path: s[m[2]:m[3]]})
	}
	return out
}

// ContainsReference reports whether s has at least one reference that is not escaped,
// that is, whether it still needs resolution.
func ContainsReference(s string) bool {
	if !strings.Contains(s, "${") {
		return false
	}
	for _, m := range anyReference().FindAllStringIndex(s, -1) {
		if !isEscapedAt(s, m[0]) {
			return true
		}
	}
	return false
}

func isEscapedAt(s string, start int) bool {
	return start > 0 && s[start-1] == '$'
}

// UnescapeReferences turns escaped references into literal ones ("$${x}" -> "${x}"). Call
// it when building a value to send to the API: the extra "$" exists only to hide the
// reference from bundle variable resolution.
func UnescapeReferences(s string) string {
	return strings.ReplaceAll(s, "$${", "${")
}

// ReplaceReference substitutes every unescaped occurrence of reference (a full "${...}"
// string) in s with value. Escaped occurrences stay, so strings.ReplaceAll is not a
// substitute: it would also rewrite the literal.
func ReplaceReference(s, reference, value string) string {
	var sb strings.Builder
	for pos := 0; ; {
		i := strings.Index(s[pos:], reference)
		if i < 0 {
			sb.WriteString(s[pos:])
			return sb.String()
		}
		start := pos + i
		sb.WriteString(s[pos:start])
		if isEscapedAt(s, start) {
			sb.WriteString(reference)
		} else {
			sb.WriteString(value)
		}
		pos = start + len(reference)
	}
}
