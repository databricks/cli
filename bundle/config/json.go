package config

import (
	"fmt"
	"strconv"
	"unicode/utf16"
)

// ReadableJSON rewrites the surrogate pair escapes of a JSON file, such as
// \ud83d\ude00, as the single escape YAML reads, \U0001F600: the YAML parser
// that reads .json files rejects an escaped surrogate.
func ReadableJSON(raw []byte) []byte {
	var out []byte
	last := 0
	for i := 0; i < len(raw); i++ {
		if raw[i] != '\\' {
			continue
		}
		if r, ok := surrogatePairAt(raw[i:]); ok {
			out = append(out, raw[last:i]...)
			out = fmt.Appendf(out, `\U%08X`, r)
			last = i + 12
			i += 11
			continue
		}
		// Skip the escaped character, so that the second backslash of \\ starts nothing.
		i++
	}
	if out == nil {
		return raw
	}
	return append(out, raw[last:]...)
}

func surrogatePairAt(b []byte) (rune, bool) {
	if len(b) < 12 || b[1] != 'u' || b[6] != '\\' || b[7] != 'u' {
		return 0, false
	}
	hi, err := strconv.ParseUint(string(b[2:6]), 16, 16)
	if err != nil {
		return 0, false
	}
	lo, err := strconv.ParseUint(string(b[8:12]), 16, 16)
	if err != nil {
		return 0, false
	}
	r := utf16.DecodeRune(rune(hi), rune(lo))
	return r, r != '\uFFFD'
}
