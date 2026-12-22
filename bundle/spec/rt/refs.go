package rt

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
)

// The reference grammar (spec §5, X1). The grammar is libs/dyn/dynvar (ref.go): the first segment
// starts with a letter, later segments may start with a digit, and a segment may hold an index. The
// vectors of libs/dyn/dynvar/testdata are the test of this grammar (refs_test.go). The resolution
// itself needs the typed tree, so it is in the engine (engine/refs.go).
//
// This file is the one place of the runtime that holds a regular expression: the grammar is fixed,
// so it is compiled once, as the generated code compiles its own patterns.

const (
	refRoot = `_*\p{L}+([-_]*[\p{L}\p{N}]+)*`
	refSeg  = `_*[\p{L}\p{N}]+([-_]*[\p{L}\p{N}]+)*`
)

var refRE = sync.OnceValue(func() *regexp.Regexp {
	return regexp.MustCompile(`\$\{(` + refRoot + `(\.` + refSeg + `(\[[0-9]+\])*)*(\[[0-9]+\])*)\}`)
})

// MaxResolveRounds is how many rounds of resolution run (Go resolve_variable_references.go:37).
const MaxResolveRounds = 11

// RefMatch is one reference of a string: the span of its "${...}" text and its path.
type RefMatch struct {
	Start, End int
	Path       string
}

// HasRefText is the cheap test that a string may hold a reference: every reference has "${".
func HasRefText(s string) bool {
	return strings.Contains(s, "${")
}

// RefMatches are the references of s, in order. A reference preceded by "$" is an escaped literal
// ("$${x}" is not a reference, X1) and is not listed.
func RefMatches(s string) []RefMatch {
	if !HasRefText(s) {
		return nil
	}
	var out []RefMatch
	for _, m := range refRE().FindAllStringSubmatchIndex(s, -1) {
		if m[0] > 0 && s[m[0]-1] == '$' {
			continue
		}
		out = append(out, RefMatch{Start: m[0], End: m[1], Path: s[m[2]:m[3]]})
	}
	return out
}

// Refs are the paths of the references of s, in order, not counting escaped ones.
func Refs(s string) []string {
	var out []string
	for _, m := range RefMatches(s) {
		out = append(out, m.Path)
	}
	return out
}

// IsPure reports whether s is one reference and nothing else: its value takes the type of the value
// it names (X3), which an embedded reference does not.
func IsPure(s string) bool {
	loc := refRE().FindStringIndex(s)
	return loc != nil && loc[0] == 0 && loc[1] == len(s)
}

// RefSeg is one segment of a reference path: a key, or an index when IsIndex is set.
type RefSeg struct {
	Key     string
	Index   int
	IsIndex bool
}

// RefSegs splits a reference path into its segments: "a.b[0].c" is a, b, [0], c. The path is one the
// grammar accepts, so every index is a decimal number.
func RefSegs(path string) []RefSeg {
	var out []RefSeg
	for part := range strings.SplitSeq(path, ".") {
		key, rest, _ := strings.Cut(part, "[")
		out = append(out, RefSeg{Key: key})
		for rest != "" {
			num, after, _ := strings.Cut(rest, "]")
			i, _ := strconv.Atoi(num)
			out = append(out, RefSeg{Index: i, IsIndex: true})
			rest = strings.TrimPrefix(after, "[")
		}
	}
	return out
}

// RefPath is the text of a path of segments, the reverse of RefSegs.
func RefPath(segs []RefSeg) string {
	var sb strings.Builder
	for i, s := range segs {
		switch {
		case s.IsIndex:
			sb.WriteString("[" + strconv.Itoa(s.Index) + "]")
		case i > 0:
			sb.WriteString("." + s.Key)
		default:
			sb.WriteString(s.Key)
		}
	}
	return sb.String()
}

// maxSuggestDistance is the edit distance within which a key is suggested for a key that does not
// exist (Go libs/dyn/suggest.go).
const maxSuggestDistance = 2

// Suggest are the keys within maxSuggestDistance edits of name, nearest first. Keys at the same
// distance keep the order they are given in.
func Suggest(keys []string, name string) []string {
	var out []string
	dist := map[string]int{}
	for _, k := range keys {
		if d := levenshtein(name, k); d <= maxSuggestDistance {
			dist[k] = d
			out = append(out, k)
		}
	}
	slices.SortStableFunc(out, func(a, b string) int { return dist[a] - dist[b] })
	return out
}

// levenshtein is the edit distance of two strings, by bytes.
func levenshtein(a, b string) int {
	prev := make([]int, len(b)+1)
	curr := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := range len(a) {
		curr[0] = i + 1
		for j := range len(b) {
			cost := 1
			if a[i] == b[j] {
				cost = 0
			}
			curr[j+1] = min(curr[j]+1, prev[j+1]+1, prev[j]+cost)
		}
		prev, curr = curr, prev
	}
	return prev[len(b)]
}
