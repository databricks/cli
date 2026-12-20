package rt

import (
	"maps"
	"regexp"
	"slices"
	"strings"
	"sync"
)

// The reference kernel (spec §5, X1 and X4): the ${...} references of a string are replaced by the
// text of their values. The grammar is libs/dyn/dynvar (ref.go): the first segment starts with a
// letter, later segments may start with a digit, and a segment may hold an index. The vectors of
// libs/dyn/dynvar/testdata are the test of this grammar (refs_test.go).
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

// RefLookup gives the text of the value at a reference path ("bundle.name", "variables.x.value").
// It returns ok false when the path is not one the lookup knows: the reference then stays as
// written. An absent text is a value with no text, and it stays as written too.
type RefLookup func(path string) (text Opt[string], ok bool)

// ResolveOnce replaces each reference of v that lookup gives a text for, in one pass over v. A
// reference preceded by "$" is an escaped literal ("$${x}" is not a reference, X1). It reports
// the new text.
func ResolveOnce(v string, lookup RefLookup) string {
	if !strings.Contains(v, "${") {
		return v
	}
	var sb strings.Builder
	pos, changed := 0, false
	for _, m := range refRE().FindAllStringSubmatchIndex(v, -1) {
		start, end := m[0], m[1]
		if start > 0 && v[start-1] == '$' {
			continue
		}
		text, ok := lookup(v[m[2]:m[3]])
		if !ok || !text.Ok {
			continue
		}
		sb.WriteString(v[pos:start])
		sb.WriteString(text.V)
		pos = end
		changed = true
	}
	if !changed {
		return v
	}
	sb.WriteString(v[pos:])
	return sb.String()
}

// Refs are the paths of the references of s, in order, not counting escaped ones.
func Refs(s string) []string {
	var out []string
	for _, m := range refRE().FindAllStringSubmatchIndex(s, -1) {
		if m[0] > 0 && s[m[0]-1] == '$' {
			continue
		}
		out = append(out, s[m[2]:m[3]])
	}
	return out
}

// IsPure reports whether s is one reference and nothing else: its value takes the type of the value
// it names (X3), which an embedded reference does not.
func IsPure(s string) bool {
	loc := refRE().FindStringIndex(s)
	return loc != nil && loc[0] == 0 && loc[1] == len(s)
}

// ResolveText is ResolveOnce over the rounds of one string: it repeats the pass until the text no
// longer changes, or until MaxResolveRounds passes have run. The engine uses it when a rule writes
// a string, so that the value a rule reads is resolved; the whole tree is resolved by the rounds of
// the engine.
func ResolveText(v Opt[string], lookup RefLookup) Opt[string] {
	if !v.Ok {
		return v
	}
	text := v.V
	for range MaxResolveRounds {
		next := ResolveOnce(text, lookup)
		if next == text {
			break
		}
		text = next
	}
	return Some(text)
}

// ResolveAny resolves the references of a free-form value: the strings inside a map or a list of
// it, at any depth. It reports the new value and whether any string changed. A container is copied
// only when one of its strings changes, so the value it came from is not modified.
func ResolveAny(v any, lookup RefLookup) (any, bool) {
	switch x := v.(type) {
	case string:
		nv := ResolveOnce(x, lookup)
		return nv, nv != x
	case map[string]any:
		var out map[string]any
		for k, e := range x {
			ne, changed := ResolveAny(e, lookup)
			if changed {
				if out == nil {
					out = maps.Clone(x)
				}
				out[k] = ne
			}
		}
		if out == nil {
			return v, false
		}
		return out, true
	case []any:
		var out []any
		for i, e := range x {
			ne, changed := ResolveAny(e, lookup)
			if changed {
				if out == nil {
					out = slices.Clone(x)
				}
				out[i] = ne
			}
		}
		if out == nil {
			return v, false
		}
		return out, true
	}
	return v, false
}
