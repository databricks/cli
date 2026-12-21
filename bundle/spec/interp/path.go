package interp

import (
	"regexp"
	"slices"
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

// The text of a path is that of libs/structs/structpath, which Go prints in a diagnostic: keys joined by
// dots, a list index as [n], and a key that holds a character of the syntax (or is empty) as ['key'],
// a quote in it doubled: resources.jobs['a.b'].tasks[0]. It is the one form a path has as text: the memo
// keys of the interpreter, `field`, the paths `defs`, `at` and `schema` take, and the paths of an `at`
// clause. A reference (${a.b[0].c}) is in the same syntax without quoted keys.

// parsePath reads the text of a path. "" is the root. Text that is not a path (a bracket that holds
// neither an index nor a quoted key) is read up to that point.
func parsePath(s string) path {
	var out path
	for i := 0; i < len(s); {
		switch {
		case s[i] == '.':
			i++
		case strings.HasPrefix(s[i:], "['"):
			var key strings.Builder
			j := i + 2
			for ; j < len(s); j++ {
				if s[j] != '\'' {
					key.WriteByte(s[j])
					continue
				}
				if j+1 < len(s) && s[j+1] == '\'' {
					key.WriteByte('\'')
					j++
					continue
				}
				break
			}
			if !strings.HasPrefix(s[j:], "']") {
				return out
			}
			out = append(out, seg{Key: key.String()})
			i = j + 2
		case s[i] == '[':
			j := strings.IndexByte(s[i:], ']')
			if j < 0 {
				return out
			}
			n, err := strconv.Atoi(s[i+1 : i+j])
			if err != nil {
				return out
			}
			out = append(out, seg{Idx: n, IsIdx: true})
			i += j + 1
		default:
			j := strings.IndexAny(s[i:], ".[")
			if j < 0 {
				j = len(s) - i
			}
			out = append(out, seg{Key: s[i : i+j]})
			i += j
		}
	}
	return out
}

// quotedKeyChars are the characters a key cannot hold in dot form (structpath isReservedFieldChar).
const quotedKeyChars = ",\"`.[]' {}"

// String is the text of the path.
func (p path) String() string {
	var b strings.Builder
	for i, s := range p {
		switch {
		case s.IsIdx:
			b.WriteByte('[')
			b.WriteString(strconv.Itoa(s.Idx))
			b.WriteByte(']')
		case s.Key == "" || strings.ContainsAny(s.Key, quotedKeyChars):
			b.WriteString("['")
			b.WriteString(strings.ReplaceAll(s.Key, "'", "''"))
			b.WriteString("']")
		default:
			if i > 0 {
				b.WriteByte('.')
			}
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

// expandHeader turns a field header into its patterns (LANG "Rule forms"): a {a,b} group expands into
// one pattern per alternative, innermost group first, so groups nest; a comma outside a group separates
// headers; the type after " : " is removed. A header that starts with a resource type is relative to
// resources, as the bundle YAML nests it (jobs.*.name is resources.jobs.*.name).
func expandHeader(h string, resourceTypes map[string]bool) []string {
	if i := strings.Index(h, " : "); i >= 0 {
		h = h[:i]
	}
	var out []string
	for _, alt := range expandBraces(strings.TrimSpace(h)) {
		for part := range strings.SplitSeq(alt, ",") {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			for _, p := range expandDagger(part) {
				if first, _, _ := strings.Cut(p, "."); resourceTypes[first] {
					p = "resources." + p
				}
				// A header outside a nested group comes once per alternative of the group; it is one pattern.
				if !slices.Contains(out, p) {
					out = append(out, p)
				}
			}
		}
	}
	return out
}

// The dagger (†) marks a header that also names a for_each task: X[*]†.Y is X[*].Y and
// X[*].for_each_task.task.Y, one pattern each (the spec's convention for tasks of a job).
func expandDagger(s string) []string {
	before, after, ok := strings.Cut(s, "†")
	if !ok {
		return []string{s}
	}
	var out []string
	for _, rest := range expandDagger(after) {
		out = append(out, before+rest, before+".for_each_task.task"+rest)
	}
	return out
}

var braceRE = regexp.MustCompile(`\{([^{}]*)\}`)

// expandBraces expands the innermost brace group of a header into its alternatives, recursively.
func expandBraces(h string) []string {
	loc := braceRE.FindStringSubmatchIndex(h)
	if loc == nil {
		return []string{h}
	}
	var out []string
	for alt := range strings.SplitSeq(h[loc[2]:loc[3]], ",") {
		out = append(out, expandBraces(h[:loc[0]]+strings.TrimSpace(alt)+h[loc[1]:])...)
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
