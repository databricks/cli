// Package dspec parses the dspec rule language (bundle/spec/LANG.md) and classifies its rules.
//
// The classification is a port of bundle/spec/check.py, which is the definition: a rule is X
// (executable), R (executable but resting on an English let or function) or E (English). Tests
// compare the two on initialize.dspec.
package dspec

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Kinds are the rule keywords, check.py KINDS. "let" is handled separately.
var Kinds = []string{"input", "default", "fill", "xform", "expand", "drop", "managed", "check", "alias"}

var (
	kindAlt    = strings.Join(Kinds, "|")
	kindRE     = regexp.MustCompile(`^(` + kindAlt + `)\b\s*(.*)$`)
	inlineRE   = regexp.MustCompile(`^(.*?\S)\s{2,}(` + kindAlt + `)\b\s*(.*)$`)
	deltaRE    = regexp.MustCompile(`\s*Δ\d+[a-z]?`)
	deferRE    = regexp.MustCompile(`\s*deferred:\s*(skip|keep|error)`)
	phaseRE    = regexp.MustCompile(`\s*phase:\s*(plan|validate|deploy)\b`)
	bothRE     = regexp.MustCompile(`\s*both:\s*old\b`)
	noPathRE   = regexp.MustCompile(`\s*path:\s*none\b`)
	noLocRE    = regexp.MustCompile(`\s*location:\s*none\b`)
	stopRE     = regexp.MustCompile(`\s*stop:\s*(entry|user|root|last)\b`)
	detailRE   = regexp.MustCompile(`\s{2,}detail:(\s|$)`)
	mutatedRE  = regexp.MustCompile(`\s*mutated:\s*skip\b`)
	excRE      = regexp.MustCompile(`\s*\(§10 E\d+\)`)
	sevRE      = regexp.MustCompile(`\s{2,}([EWR])(\s|$)`)
	whenRE     = regexp.MustCompile(`\bwhen\b`)
	atRE       = regexp.MustCompile(`\sat\s`)
	nonFieldRE = regexp.MustCompile(`^([A-Z]{1,2}\d+|net|fs|proc)\s`)
	funcHdrRE  = regexp.MustCompile(`^([a-z_][a-z0-9_]*)\s*(\([^)]*\))?\s*(=)?\s*(.*)$`)
)

// Rule is one rule or let line. Text holds the body after the keyword with continuation lines joined
// by "\n", as check.py rules() yields it; for a let it is the expression after "=".
type Rule struct {
	Line  int
	Kind  string // one of Kinds, or "let"
	Field string // the field header the rule belongs to ("" for a let or a line outside a field)
	Text  string
}

// Def is a let or a function of the FUNCTIONS section. Expr is "" for a function defined in prose
// (Known is then false); Params is the argument list for a function.
type Def struct {
	Name   string
	Params []string
	Expr   string
	Line   int
	IsFunc bool
	Prose  bool
}

// File is a parsed dspec file.
type File struct {
	Rules []Rule
	Lets  []Def
	Funcs []Def
}

// Status is the classification of a rule: X executable, R executable but resting on English,
// E English.
type Status byte

const (
	X Status = 'X'
	R Status = 'R'
	E Status = 'E'
)

// Result is the classification of one rule.
type Result struct {
	Rule   Rule
	Status Status
	Reason string
}

// splitTail drops the annotations of a rule line: Δn, deferred:, (§10 En) and the severity with its
// message, which starts at the first run of two or more spaces followed by E, W or R.
func splitTail(text string) string {
	text = deltaRE.ReplaceAllString(text, "")
	text = deferRE.ReplaceAllString(text, "")
	text = phaseRE.ReplaceAllString(text, "")
	text = bothRE.ReplaceAllString(text, "")
	text = noPathRE.ReplaceAllString(text, "")
	text = noLocRE.ReplaceAllString(text, "")
	text = stopRE.ReplaceAllString(text, "")
	text = mutatedRE.ReplaceAllString(text, "")
	text = excRE.ReplaceAllString(text, "")
	if m := sevRE.FindStringIndex(text); m != nil {
		text = text[:m[0]]
	}
	return strings.TrimSpace(text)
}

// Severity returns the severity letter and message of one rule line, with the annotations
// removed first. It is 0 when the line has no severity. The message is the summary of the
// diagnostic: a detail clause is not part of it (Detail).
func Severity(line string) (sev byte, msg string) {
	sev, msg, _ = message(line)
	return sev, msg
}

// Detail returns the text of the detail clause of one rule line (`detail: <text>` after the message),
// or "" when it has none. Like the message it may hold {expr} holes and "\n".
func Detail(line string) string {
	_, _, detail := message(line)
	return detail
}

// message splits the text after the severity letter of a rule line into the summary and the detail.
func message(line string) (sev byte, summary, detail string) {
	line = deltaRE.ReplaceAllString(line, "")
	line = deferRE.ReplaceAllString(line, "")
	line = phaseRE.ReplaceAllString(line, "")
	line = bothRE.ReplaceAllString(line, "")
	line = noPathRE.ReplaceAllString(line, "")
	line = noLocRE.ReplaceAllString(line, "")
	line = stopRE.ReplaceAllString(line, "")
	line = mutatedRE.ReplaceAllString(line, "")
	line = excRE.ReplaceAllString(line, "")
	m := sevRE.FindStringSubmatchIndex(line)
	if m == nil {
		return 0, "", ""
	}
	sev, summary = line[m[2]], line[m[3]:]
	if d := detailRE.FindStringIndex(summary); d != nil {
		summary, detail = summary[:d[0]], strings.TrimSpace(summary[d[1]:])
	}
	return sev, strings.TrimSpace(summary), detail
}

// Template splits a message into its literal parts and the expressions of its {expr} holes. parts has
// one element more than exprs: the text before each hole and the text after the last one. A "${...}"
// is text, as Go writes it in its messages, not a hole. A "\n" in the message is a newline, and "\{"
// and "\}" are braces.
func Template(msg string) (parts, exprs []string, err error) {
	var buf strings.Builder
	for i := 0; i < len(msg); i++ {
		switch msg[i] {
		case '$':
			if j := strings.IndexByte(msg[i:], '}'); i+1 < len(msg) && msg[i+1] == '{' && j > 0 {
				buf.WriteString(msg[i : i+j+1])
				i += j
				continue
			}
			buf.WriteByte('$')
		case '{':
			j := strings.IndexByte(msg[i:], '}')
			if j < 0 {
				return nil, nil, fmt.Errorf("message %q: { without }", msg)
			}
			parts = append(parts, buf.String())
			buf.Reset()
			exprs = append(exprs, strings.TrimSpace(msg[i+1:i+j]))
			i += j
		case '}':
			return nil, nil, fmt.Errorf("message %q: } without {", msg)
		case '\\':
			// "\n" is a newline: a Go message of several lines is written on the rule's one line.
			// "\{" and "\}" are the braces themselves, not a hole.
			if i+1 < len(msg) && msg[i+1] == 'n' {
				buf.WriteByte('\n')
				i++
				continue
			}
			if i+1 < len(msg) && (msg[i+1] == '{' || msg[i+1] == '}') {
				buf.WriteByte(msg[i+1])
				i++
				continue
			}
			buf.WriteByte('\\')
		default:
			buf.WriteByte(msg[i])
		}
	}
	return append(parts, buf.String()), exprs, nil
}

// Marker returns the Δ marker of a rule's text (Δ6a), or "" when it has none.
func Marker(text string) string {
	return strings.TrimSpace(deltaRE.FindString(text))
}

// Phase returns the phase a rule is marked for ("plan", "validate" or "deploy"), or "" for a rule of
// the phases this spec is about (load, target selection, initialize). text may hold several lines.
func Phase(text string) string {
	if m := phaseRE.FindStringSubmatch(text); m != nil {
		return m[1]
	}
	return ""
}

// NoPath reports whether a rule has the annotation `path: none`: its diagnostic is reported without a
// path, as Go reports it.
func NoPath(text string) bool {
	return noPathRE.MatchString(text)
}

// NoLocation reports whether a rule has the annotation `location: none`: its diagnostic names no place
// in a file, as Go reports it.
func NoLocation(text string) bool {
	return noLocRE.MatchString(text)
}

// Stop returns the stop point a rule is marked for ("entry", "user", "root" or "last"), or "": the rule is
// of the steps Go runs before it writes anything, before the workspace root has its default, or before
// the root is written out; "last" is a rule of the steps after Go's last check, which no error lets run. An error of such a rule
// ends Initialize there (spec G5).
func Stop(text string) string {
	if m := stopRE.FindStringSubmatch(text); m != nil {
		return m[1]
	}
	return ""
}

// MutatedSkip reports whether a rule has the annotation `mutated: skip`: it is of the steps a resource
// gets once, when it enters the tree, and does not apply to a value a Python mutator wrote.
func MutatedSkip(text string) bool {
	return mutatedRE.MatchString(text)
}

// BothOld reports whether an alias rule has the annotation `both: old`: the value written under the old
// name is the value of the field also when the field itself is written.
func BothOld(text string) bool {
	return bothRE.MatchString(text)
}

// Deferred returns the deferred mode ("skip", "keep" or "error") of one rule line, or "".
func Deferred(line string) string {
	if m := deferRE.FindStringSubmatch(line); m != nil {
		return m[1]
	}
	return ""
}

// Parse reads a dspec file: its rules and lets, and the definitions of the FUNCTIONS section.
func Parse(src string) *File {
	f := &File{Rules: rules(src)}
	f.Lets, f.Funcs = definitions(src)
	return f
}

// rules is check.py rules(): one entry per rule or let, continuation lines joined.
func rules(src string) []Rule {
	var out []Rule
	var cur *Rule
	inField := false
	field := ""
	// headerOpen is set while a field header is not complete: a {a, b} group may run over several lines.
	headerOpen := false
	flush := func() {
		if cur != nil {
			out = append(out, *cur)
			cur = nil
		}
	}
	for n, raw := range strings.Split(src, "\n") {
		line := strings.TrimRightFunc(raw, unicode.IsSpace)
		s := strings.TrimSpace(line)
		lineNo := n + 1
		if s == "" || strings.HasPrefix(s, "#") {
			flush()
			continue
		}
		indented := line[0] == ' '
		if indented && headerOpen {
			field += " " + s
			headerOpen = openBraces(field) > 0
			continue
		}
		headerOpen = false
		if !indented {
			flush()
			if strings.HasPrefix(s, "let ") {
				_, expr, _ := strings.Cut(s[4:], "=")
				cur = &Rule{Line: lineNo, Kind: "let", Text: strings.TrimSpace(expr)}
				inField = false
				continue
			}
			inField = !nonFieldRE.MatchString(s)
			if !inField {
				field = ""
				continue
			}
			if m := inlineRE.FindStringSubmatch(s); m != nil {
				field = m[1]
				cur = &Rule{Line: lineNo, Kind: m[2], Field: field, Text: m[3]}
			} else {
				field = s
				headerOpen = openBraces(field) > 0
			}
			continue
		}
		var m []string
		if inField {
			m = kindRE.FindStringSubmatch(s)
		}
		if m == nil && inField && strings.HasPrefix(s, ".") {
			if mi := inlineRE.FindStringSubmatch(s); mi != nil {
				flush()
				cur = &Rule{Line: lineNo, Kind: mi[2], Field: mi[1], Text: mi[3]}
				continue
			}
		}
		if m != nil {
			flush()
			cur = &Rule{Line: lineNo, Kind: m[1], Field: field, Text: m[2]}
		} else if cur != nil {
			cur.Text += "\n" + s
		}
	}
	flush()
	return out
}

// openBraces is the number of { groups of a header that are not closed yet.
func openBraces(s string) int {
	return strings.Count(s, "{") - strings.Count(s, "}")
}

// definitions is check.py definitions(): the lets and the FUNCTIONS section entries.
func definitions(src string) ([]Def, []Def) {
	var lets, funcs []Def
	letIdx := map[string]int{}
	funcIdx := map[string]int{}
	// cur is the definition that continuation lines extend: a let, or a function with a body.
	var cur *Def
	inF := false
	for n, raw := range strings.Split(src, "\n") {
		line := strings.TrimRightFunc(raw, unicode.IsSpace)
		s := strings.TrimSpace(line)
		if strings.HasPrefix(line, "## ") {
			inF = strings.Contains(line, "FUNCTIONS")
			cur = nil
			continue
		}
		if s == "" || strings.HasPrefix(s, "#") {
			cur = nil
			continue
		}
		if line[0] != ' ' {
			cur = nil
			if strings.HasPrefix(s, "let ") {
				name, expr, _ := strings.Cut(s[4:], "=")
				name = strings.TrimSpace(name)
				d := Def{Name: name, Expr: strings.TrimSpace(expr), Line: n + 1}
				if i, ok := letIdx[name]; ok {
					lets[i] = d
					cur = &lets[i]
				} else {
					letIdx[name] = len(lets)
					lets = append(lets, d)
					cur = &lets[len(lets)-1]
				}
			} else if inF {
				if name, params, prose, expr, ok := funcHeader(s); ok {
					d := Def{Name: name, Params: params, Expr: expr, Line: n + 1, IsFunc: true, Prose: prose}
					if i, dup := funcIdx[name]; dup {
						funcs[i] = d
						cur = &funcs[i]
					} else {
						funcIdx[name] = len(funcs)
						funcs = append(funcs, d)
						cur = &funcs[len(funcs)-1]
					}
				}
			}
			continue
		}
		if cur != nil && cur.IsFunc && strings.HasPrefix(s, cur.Name+"(") {
			// An example line of the function, not part of its body.
			cur = nil
			continue
		}
		if cur != nil && !cur.Prose {
			cur.Expr += " " + s
		}
	}
	return lets, funcs
}

// funcHeader matches check.py FUNC_DEF_RE. prose is true when the line names a function but has no
// "=", so its body is English; "==" does not count as "=".
func funcHeader(s string) (name string, params []string, prose bool, expr string, ok bool) {
	m := funcHdrRE.FindStringSubmatchIndex(s)
	if m == nil {
		return "", nil, false, "", false
	}
	name = s[m[2]:m[3]]
	if m[4] >= 0 {
		for p := range strings.SplitSeq(s[m[4]+1:m[5]-1], ",") {
			if p = strings.TrimSpace(p); p != "" {
				params = append(params, p)
			}
		}
	}
	hasEq := m[6] >= 0
	if hasEq && m[6]+1 < len(s) && s[m[6]+1] == '=' {
		hasEq = false
	}
	if !hasEq {
		return name, params, true, "", true
	}
	return name, params, false, s[m[8]:m[9]], true
}

// usesName is check.py uses(): name occurs as a whole word, not as a field of another value.
func usesName(expr, name string) bool {
	for i := 0; ; {
		j := strings.Index(expr[i:], name)
		if j < 0 {
			return false
		}
		at := i + j
		end := at + len(name)
		before, _ := utf8.DecodeLastRuneInString(expr[:at])
		after, _ := utf8.DecodeRuneInString(expr[end:])
		if (!isWordRune(before) && before != '.') && !isWordRune(after) {
			return true
		}
		i = at + 1
	}
}

func isWordRune(r rune) bool {
	return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r)
}

// Statuses is check.py statuses(): for each let and function, whether it is executable, including
// everything it rests on. known is the builtins plus every defined function.
func Statuses(f *File) (ok, known map[string]bool) {
	known = map[string]bool{}
	for k := range Builtins {
		known[k] = true
	}
	for _, d := range f.Funcs {
		known[d.Name] = true
	}
	ok = map[string]bool{}
	type entry struct{ name, expr string }
	var all []entry
	for _, d := range f.Lets {
		all = append(all, entry{d.Name, d.Expr})
	}
	for _, d := range f.Funcs {
		if d.Prose {
			ok[d.Name] = false
			continue
		}
		all = append(all, entry{d.Name, d.Expr})
	}
	for _, e := range all {
		_, err := ParseExpr(e.expr, known)
		ok[e.name] = err == nil
	}
	for changed := true; changed; {
		changed = false
		for _, e := range all {
			if !ok[e.name] {
				continue
			}
			for d := range ok {
				if d != e.name && !ok[d] && usesName(e.expr, d) {
					ok[e.name] = false
					changed = true
					break
				}
			}
		}
	}
	return ok, known
}

// SplitAt splits the at clause off the text of a check (LANG "Rule forms"): the expression after the
// last " at " gives the paths the check reports at. The builtin at(path) is a call and has no space
// after its name, so it is no clause. at is "" when the rule has none.
func SplitAt(kind, body string) (rest, at string) {
	if kind != "check" {
		return body, ""
	}
	locs := atRE.FindAllStringIndex(body, -1)
	if len(locs) == 0 {
		return body, ""
	}
	last := locs[len(locs)-1]
	return strings.TrimSpace(body[:last[0]]), strings.TrimSpace(body[last[1]:])
}

// isExecutable is check.py is_executable.
func isExecutable(kind, text string, known map[string]bool) (bool, string) {
	lines := strings.Split(text, "\n")
	rest := make([]string, 0, len(lines))
	for _, l := range lines[1:] {
		rest = append(rest, splitTail(l))
	}
	body := strings.TrimSpace(strings.Join(append([]string{splitTail(lines[0])}, rest...), " "))
	body, at := SplitAt(kind, body)
	if at != "" {
		if _, err := ParseExpr(at, known); err != nil {
			return false, "at clause: " + err.Error()
		}
	}
	var guard *string
	if loc := whenRE.FindStringIndex(body); loc != nil {
		g := strings.TrimSpace(body[loc[1]:])
		guard = &g
		body = strings.TrimSpace(body[:loc[0]])
	}
	if kind == "drop" && body == "" {
		body = "true"
	}
	if kind == "managed" && body == "" {
		return false, "no expression"
	}
	if _, err := ParseExpr(body, known); err != nil {
		return false, err.Error()
	}
	if guard != nil {
		if _, err := ParseExpr(*guard, known); err != nil {
			return false, err.Error()
		}
	}
	return true, ""
}

// Classify returns the X, R or E status of every rule of f, in file order.
func Classify(f *File) []Result {
	ok, known := Statuses(f)
	out := make([]Result, 0, len(f.Rules))
	for _, r := range f.Rules {
		out = append(out, classifyRule(r, ok, known))
	}
	return out
}

func classifyRule(r Rule, ok, known map[string]bool) Result {
	good, why := isExecutable(r.Kind, r.Text, known)
	if !good {
		return Result{Rule: r, Status: E, Reason: why}
	}
	var parts []string
	for l := range strings.SplitSeq(r.Text, "\n") {
		parts = append(parts, splitTail(l))
	}
	body := strings.Join(parts, " ")
	var weak []string
	for d := range ok {
		if !ok[d] && usesName(body, d) {
			weak = append(weak, d)
		}
	}
	if len(weak) > 0 {
		slices.Sort(weak)
		return Result{Rule: r, Status: R, Reason: "rests on " + strings.Join(weak, ", ")}
	}
	return Result{Rule: r, Status: X}
}

// SplitTail is the expression part of one rule line: the annotations (Δn, deferred:, §10) and the
// severity with its message are removed. The classifier and the generator both use it.
func SplitTail(line string) string { return splitTail(line) }
