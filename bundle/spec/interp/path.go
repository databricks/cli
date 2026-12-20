package interp

import (
	"fmt"
	"strconv"
	"strings"
)

// seg is one step of a concrete path: a map key, or a list index.
type seg struct {
	Key   string
	Idx   int
	IsIdx bool
}

// path is a concrete path of the tree, such as resources.jobs.j.tasks[0].task_key.
type path []seg

// parsePath reads a concrete path written as the spec and the diagnostics write it. "" is the root.
func parsePath(s string) path {
	if s == "" {
		return nil
	}
	var out path
	for part := range strings.SplitSeq(s, ".") {
		name, after, found := strings.Cut(part, "[")
		idxs := ""
		if found {
			idxs = "[" + after
		}
		if name != "" {
			out = append(out, seg{Key: name})
		}
		for idxs != "" {
			j := strings.IndexByte(idxs, ']')
			n, _ := strconv.Atoi(idxs[1:j])
			out = append(out, seg{Idx: n, IsIdx: true})
			idxs = idxs[j+1:]
		}
	}
	return out
}

// String is the dotted form, with list indexes in brackets.
func (p path) String() string {
	var b strings.Builder
	for i, s := range p {
		switch {
		case s.IsIdx:
			fmt.Fprintf(&b, "[%d]", s.Idx)
		case i > 0:
			b.WriteByte('.')
			b.WriteString(s.Key)
		default:
			b.WriteString(s.Key)
		}
	}
	return b.String()
}

// with returns p extended by one segment; p is not changed.
func (p path) with(s seg) path {
	out := make(path, len(p), len(p)+1)
	copy(out, p)
	return append(out, s)
}

// key returns the last key segment of p, or "" when it ends in a list index or is empty. It is the
// spec's `key` (the enclosing map key).
func (p path) key() string {
	if len(p) == 0 || p[len(p)-1].IsIdx {
		return ""
	}
	return p[len(p)-1].Key
}

// tokKind is the kind of one step of a header pattern.
type tokKind uint8

const (
	tokKey    tokKind = iota // a literal key
	tokAnyKey                // *: any map key
	tokAnyIdx                // [*]: any list index
	tokDeep                  // **: zero or more steps of any kind
)

type tok struct {
	kind tokKind
	name string
}

// pattern is one header of the spec after brace expansion: the steps a path must match.
type pattern []tok

// expandHeader turns a field header into its patterns: a top-level comma separates headers, and a
// {a,b} group expands into one pattern per alternative (LANG "A field header may use *, [*], {a,b}").
// The type after " : " is removed.
func expandHeader(h string) []string {
	if i := strings.Index(h, " : "); i >= 0 {
		h = h[:i]
	}
	var out []string
	for _, part := range splitTop(h, ',') {
		for _, d := range expandDagger(strings.TrimSpace(part)) {
			out = append(out, expandBraces(d)...)
		}
	}
	return out
}

// splitTop splits s at sep where no { } group is open.
func splitTop(s string, sep byte) []string {
	var out []string
	depth, start := 0, 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '{':
			depth++
		case '}':
			depth--
		case sep:
			if depth == 0 {
				out = append(out, s[start:i])
				start = i + 1
			}
		}
	}
	return append(out, s[start:])
}

// The dagger (†) marks a header that also names a for_each task: X[*]†.Y is X[*].Y and
// X[*].for_each_task.task.Y, one pattern each (the spec's convention for tasks of a job).
func expandDagger(s string) []string {
	before, after, ok := strings.Cut(s, "†")
	if !ok {
		return []string{s}
	}
	return []string{before + after, before + ".for_each_task.task" + after}
}

func expandBraces(s string) []string {
	i := strings.IndexByte(s, '{')
	if i < 0 {
		return []string{s}
	}
	j := strings.IndexByte(s[i:], '}')
	if j < 0 {
		return []string{s}
	}
	j += i
	var out []string
	for alt := range strings.SplitSeq(s[i+1:j], ",") {
		out = append(out, expandBraces(s[:i]+strings.TrimSpace(alt)+s[j+1:])...)
	}
	return out
}

// compilePattern parses one expanded header such as resources.jobs.*.tasks[*].task_key.
func compilePattern(h string) pattern {
	var out pattern
	for part := range strings.SplitSeq(h, ".") {
		name, after, found := strings.Cut(part, "[")
		rest := ""
		if found {
			rest = "[" + after
		}
		switch name {
		case "":
		case "*":
			out = append(out, tok{kind: tokAnyKey})
		case "**":
			out = append(out, tok{kind: tokDeep})
		default:
			out = append(out, tok{kind: tokKey, name: name})
		}
		for rest != "" {
			if strings.HasPrefix(rest, "[*]") {
				out = append(out, tok{kind: tokAnyIdx})
				rest = rest[3:]
				continue
			}
			// A literal index is not a header form; it is kept as a literal step.
			j := strings.IndexByte(rest, ']')
			if j < 0 {
				out = append(out, tok{kind: tokKey, name: rest})
				break
			}
			out = append(out, tok{kind: tokKey, name: rest[:j+1]})
			rest = rest[j+1:]
		}
	}
	return out
}

// match reports whether the concrete path p matches the pattern.
func (pt pattern) match(p path) bool {
	return matchFrom(pt, p)
}

func matchFrom(pt pattern, p path) bool {
	if len(pt) == 0 {
		return len(p) == 0
	}
	t := pt[0]
	if t.kind == tokDeep {
		for i := 0; i <= len(p); i++ {
			if matchFrom(pt[1:], p[i:]) {
				return true
			}
		}
		return false
	}
	if len(p) == 0 {
		return false
	}
	s := p[0]
	switch t.kind {
	case tokKey:
		if s.IsIdx || s.Key != t.name {
			return false
		}
	case tokAnyKey:
		if s.IsIdx {
			return false
		}
	case tokAnyIdx:
		if !s.IsIdx {
			return false
		}
	default:
	}
	return matchFrom(pt[1:], p[1:])
}

// literals counts the literal steps of a pattern: the more literal, the more specific.
func (pt pattern) literals() int {
	n := 0
	for _, t := range pt {
		if t.kind == tokKey {
			n++
		}
	}
	return n
}

// literalChild is the key that pt names under prefix by a literal step: for bundle.git.branch under
// bundle it is "git". A step that is a wildcard names no key, and neither does a pattern that does not
// reach past prefix.
func (pt pattern) literalChild(prefix path) (string, bool) {
	if len(pt) <= len(prefix) || !matchFrom(pt[:len(prefix)], prefix) {
		return "", false
	}
	t := pt[len(prefix)]
	if t.kind != tokKey || strings.ContainsAny(t.name, "[]") {
		return "", false
	}
	return t.name, true
}

// paths returns the concrete paths of out that pt matches. A literal step names its key whether or
// not out has it, so that a rule on a field no file wrote is still found. A deep step walks any
// depth.
func (pt pattern) paths(out *Value) []path {
	var res []path
	var walk func(i int, p path, v *Value)
	walk = func(i int, p path, v *Value) {
		if i == len(pt) {
			res = append(res, p)
			return
		}
		if v == nil {
			v = Abs
		}
		t := pt[i]
		switch t.kind {
		case tokKey:
			walk(i+1, p.with(seg{Key: t.name}), v.Get(t.name))
		case tokAnyKey:
			if v.K == mapv {
				for _, k := range v.Keys {
					walk(i+1, p.with(seg{Key: k}), v.Fields[k])
				}
			}
		case tokAnyIdx:
			if v.K == list {
				for j, e := range v.Elems {
					walk(i+1, p.with(seg{Idx: j, IsIdx: true}), e)
				}
			}
		case tokDeep:
			walk(i+1, p, v)
			if v.K == mapv {
				for _, k := range v.Keys {
					walk(i, p.with(seg{Key: k}), v.Fields[k])
				}
			}
			if v.K == list {
				for j, e := range v.Elems {
					walk(i, p.with(seg{Idx: j, IsIdx: true}), e)
				}
			}
		}
	}
	walk(0, nil, out)
	return res
}

// lastWildKey is the key of a field for the spec's `key`: the map key that the last * step of pt bound
// to in p. A pattern with no * (or with **, which has no fixed step) names the field's own key.
func (pt pattern) lastWildKey(p path) string {
	key := ""
	hasDeep := false
	for _, t := range pt {
		if t.kind == tokDeep {
			hasDeep = true
		}
	}
	if !hasDeep && len(pt) == len(p) {
		for i, t := range pt {
			if t.kind == tokAnyKey {
				key = p[i].Key
			}
		}
		if key != "" {
			return key
		}
	}
	return p.key()
}
