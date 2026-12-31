package sqlcli

// ReadDollarTag inspects s[start] (which must be '$') and returns the tag
// between the two dollar signs and the index right after the closing first
// '$' of $tag$. If the construct doesn't look like a valid dollar-quote
// opener, returns ("", start) so the caller can fall through.
//
// Tag rule: a Postgres dollar-quote tag is an unquoted identifier — first
// char is ASCII letter or underscore, subsequent chars are letter/digit/
// underscore. We reject anything outside that grammar so e.g. `$1`
// (parameter placeholder) and `$foo-bar$ ... $foo-bar$` (PG parses as two
// statements because `-` is not a tag char) are NOT treated as dollar
// quotes by this scanner. Empty tag is valid: `$$` is a marker, `$$body$$`
// is the body.
func ReadDollarTag(s string, start, end int) (string, int) {
	i := start + 1
	for i < end {
		c := s[i]
		if c == '$' {
			return s[start+1 : i], i + 1
		}
		// First tag char must be a letter or underscore.
		if i == start+1 {
			if !isTagStart(c) {
				return "", start
			}
			i++
			continue
		}
		// Subsequent tag chars: letter, digit, or underscore.
		if !isTagCont(c) {
			return "", start
		}
		i++
	}
	return "", start
}

func isTagStart(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '_'
}

func isTagCont(c byte) bool {
	return isTagStart(c) || (c >= '0' && c <= '9')
}
