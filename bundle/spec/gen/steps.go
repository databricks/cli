package main

import (
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/databricks/cli/bundle/spec/dspec"
)

// A step is a rule implementation written by hand: a method of the engine's state, in a file of the
// engine that is not generated. The spec stays the definition: the step names the rules it
// implements, and the reference interpreter and the corpus check it against them. A step is declared
// in the doc comment of its method:
//
//	//spec:claims <rule id>             one line per rule the step implements
//	//spec:claims <rule id> @ <path>    the rule for one field of its header; the generator compiles the others
//	//spec:reads <path> <path> ...      the fields it reads, as a spec header writes them
//	//spec:writes <path> <path> ...     the fields it writes
//	//spec:before <path> <path> ...     the fields whose rules run after the step (an expand of a list
//	                                    runs before the rules of its elements)
//	//spec:phase select                 the phase it runs in; post (after target selection) when not given
//	//spec:calls <function> ...         functions of the spec over strings that the step calls: the generator
//	                                    writes each as the method fn_<function> (stepFuncs)
//
// The generator calls the step once, where its reads and writes place it among the generated nodes
// of its phase.

// stepDecl is the declaration of one step.
type stepDecl struct {
	fn     string
	file   string
	phase  string
	claims []string
	reads  []string
	writes []string
	before []string
	calls  []string
}

// stepDecls are the declared steps of the engine, set by run before the rules are emitted.
var stepDecls []*stepDecl

// headerCutRE ends the path of a field header: the type after " : ", or a note after two spaces.
var headerCutRE = regexp.MustCompile(`\s+:\s|\s{2,}`)

// ruleIDs gives every rule of a field a stable id: "<field header>#<kind>#<n>", where n counts the
// rules of that header and kind in file order. A line number would change with every edit above
// the rule; this id changes only when a rule of the same field and kind is added before it.
func ruleIDs(results []dspec.Result) map[int]string {
	ids := map[int]string{}
	seen := map[string]int{}
	for _, r := range results {
		if r.Rule.Kind == "let" || r.Rule.Field == "" {
			continue
		}
		base := headerPath(r.Rule.Field) + "#" + r.Rule.Kind
		seen[base]++
		ids[r.Rule.Line] = fmt.Sprintf("%s#%d", base, seen[base])
	}
	return ids
}

// headerPath is the path of a field header, without its type and notes.
func headerPath(header string) string {
	if loc := headerCutRE.FindStringIndex(header); loc != nil {
		header = header[:loc[0]]
	}
	return strings.TrimSpace(header)
}

// nearestID is the rule id closest to id by edit distance, as a hint for an id that no longer
// exists: a header that was rewritten renames the ids of its rules.
func nearestID(ids map[int]string, id string) string {
	best, bestDist := "", -1
	for _, line := range slices.Sorted(maps.Keys(ids)) {
		if d := editDistance(ids[line], id); bestDist < 0 || d < bestDist {
			best, bestDist = ids[line], d
		}
	}
	return best
}

// editDistance is the Levenshtein distance of two strings, by bytes.
func editDistance(a, b string) int {
	row := make([]int, len(b)+1)
	for j := range row {
		row[j] = j
	}
	for i := 1; i <= len(a); i++ {
		prev := row[0]
		row[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			prev, row[j] = row[j], min(row[j]+1, row[j-1]+1, prev+cost)
		}
	}
	return row[len(b)]
}

// loadSteps reads the step declarations of the hand-written files of the engine.
func loadSteps(dir string) ([]*stepDecl, error) {
	files, err := filepath.Glob(filepath.Join(dir, "*.go"))
	if err != nil {
		return nil, err
	}
	slices.Sort(files)
	var out []*stepDecl
	for _, path := range files {
		name := filepath.Base(path)
		if strings.HasPrefix(name, "gen_") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ParseComments|parser.SkipObjectResolution)
		if err != nil {
			return nil, err
		}
		for _, d := range f.Decls {
			fd, ok := d.(*ast.FuncDecl)
			if !ok || fd.Doc == nil {
				continue
			}
			st := &stepDecl{fn: fd.Name.Name, file: name, phase: phasePost}
			for _, c := range fd.Doc.List {
				directive, ok := strings.CutPrefix(c.Text, "//spec:")
				if !ok {
					continue
				}
				word, rest, _ := strings.Cut(directive, " ")
				switch word {
				case "claims":
					st.claims = append(st.claims, strings.TrimSpace(rest))
				case "reads":
					st.reads = append(st.reads, strings.Fields(rest)...)
				case "writes":
					st.writes = append(st.writes, strings.Fields(rest)...)
				case "before":
					st.before = append(st.before, strings.Fields(rest)...)
				case "calls":
					st.calls = append(st.calls, strings.Fields(rest)...)
				case "phase":
					st.phase = strings.TrimSpace(rest)
					if _, ok := phaseRank[st.phase]; !ok {
						return nil, fmt.Errorf("%s: step %s: unknown phase %q", name, st.fn, st.phase)
					}
				default:
					return nil, fmt.Errorf("%s: %s: unknown directive //spec:%s", name, st.fn, word)
				}
			}
			if len(st.claims) == 0 && len(st.reads) == 0 && len(st.writes) == 0 && len(st.before) == 0 {
				continue
			}
			if len(st.claims) == 0 {
				return nil, fmt.Errorf("%s: step %s needs a //spec:claims line", name, st.fn)
			}
			if fd.Recv == nil || fd.Type.Params.NumFields() != 0 {
				return nil, fmt.Errorf("%s: step %s must be a method of state without parameters", name, st.fn)
			}
			out = append(out, st)
		}
	}
	return out, nil
}

// stepNodes are the steps as nodes of their phase, so that orderNodes places them. A step reads
// the fields it writes: it runs after the generated rules of the same field.
func stepNodes() []*nodeRules {
	var out []*nodeRules
	for _, st := range stepDecls {
		n := &nodeRules{pattern: "step." + st.fn, phase: st.phase, step: st, reads: map[string]bool{}}
		for _, h := range st.writes {
			n.writes = append(n.writes, expandHeader(h)...)
		}
		for _, h := range st.reads {
			n.stepReads = append(n.stepReads, expandHeader(h)...)
		}
		for _, h := range st.before {
			n.before = append(n.before, expandHeader(h)...)
		}
		for _, shape := range slices.Concat(n.stepReads, n.writes) {
			n.reads[shape] = true
		}
		out = append(out, n)
	}
	return out
}

// stepBody is the function of a step's node: it calls the step. The node has a function of its own
// so that the generator can make it run once and start it on demand, as it does for a generated
// node of the early stratum (strata.go).
func stepBody(n *nodeRules) string {
	return fmt.Sprintf("func (s *state) %s() {\n\ts.%s()\n}\n\n", fnName(n), n.step.fn)
}

// owned are the path patterns a node writes: its own pattern, or the writes of a step.
func (n *nodeRules) owned() []string {
	if n.step != nil {
		return n.writes
	}
	return []string{n.pattern}
}

// under reports whether path shape a is b or below it.
func under(a, b string) bool {
	return a == b || strings.HasPrefix(a, b+".") || strings.HasPrefix(a, b+"[")
}

// stepDeps adds the edges of the steps to deps. A step waits for every node that writes a field it
// reads or a field below it, and a node that reads a field a step writes waits for the step. An edge
// that would close a cycle is an error: the declaration and the generated order disagree.
func stepDeps(nodes []*nodeRules, deps map[string][]string) error {
	add := func(from, to *nodeRules) error {
		if from == to || slices.Contains(deps[from.pattern], to.pattern) {
			return nil
		}
		if reaches(deps, to.pattern, from.pattern, map[string]bool{}) {
			return fmt.Errorf("%s and %s wait for each other", from.pattern, to.pattern)
		}
		deps[from.pattern] = append(deps[from.pattern], to.pattern)
		return nil
	}
	for _, st := range nodes {
		if st.step == nil {
			continue
		}
		for _, other := range nodes {
			if other == st {
				continue
			}
			// The rules of a field the step runs before wait for it, whatever they read or write.
			isBefore := false
			for _, w := range other.owned() {
				for _, b := range st.before {
					isBefore = isBefore || under(w, b)
				}
			}
			if isBefore {
				if err := add(other, st); err != nil {
					return err
				}
				continue
			}
			// A field the step reads is final when the nodes of the field, of its parts and of the
			// objects that hold it have run. A field the step writes it reads as the generated rules
			// of that field and of its parts left it; a node that writes a list as a whole (a sort)
			// does not come before a step that writes a field of its elements.
			writesRead := false
			for _, w := range other.owned() {
				for _, r := range st.stepReads {
					writesRead = writesRead || under(w, r) || under(r, w)
				}
				for _, r := range st.writes {
					writesRead = writesRead || under(w, r)
				}
			}
			readsWrite := false
			for r := range other.reads {
				for _, w := range st.writes {
					readsWrite = readsWrite || under(r, w)
				}
			}
			sameField := false
			for _, w := range other.owned() {
				for _, sw := range st.writes {
					sameField = sameField || under(w, sw)
				}
			}
			if writesRead {
				if err := add(st, other); err != nil {
					return err
				}
			}
			// The generated rules of a field the step writes read that field too: the step follows
			// them, as the last rule of the field.
			if readsWrite && (!writesRead || !sameField) {
				if err := add(other, st); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// reaches reports whether node from waits, directly or not, for node to.
func reaches(deps map[string][]string, from, to string, seen map[string]bool) bool {
	if from == to {
		return true
	}
	if seen[from] {
		return false
	}
	seen[from] = true
	for _, d := range deps[from] {
		if reaches(deps, d, to, seen) {
			return true
		}
	}
	return false
}

// coverage is the state of every executable rule: compiled by the generator, claimed by a step, or
// neither (uncovered).
type coverage struct {
	ids map[int]string
	// stepRules are the rules the steps claim, whole or for one field, by spec line.
	stepRules map[int]dspec.Rule
	compiled  []int
	claimed   []int
	uncovered []int
}

// coveredRule reports whether a result is a rule the engine has to implement: an executable rule of
// a field. A let is inlined where it is used, and an expand is a named step of the kernel.
func coveredRule(r dspec.Result) bool {
	return r.Status == dspec.X && r.Rule.Kind != "let" && r.Rule.Kind != "expand" && r.Rule.Field != "" && dspec.Phase(r.Rule.Text) == ""
}

// laterPhase counts the executable rules that are marked for a phase after initialize (phase: plan,
// validate or deploy), by phase. They are outside this engine: not compiled, not claimed by a step
// and not in the list of uncovered rules.
func laterPhase(results []dspec.Result) map[string]int {
	out := map[string]int{}
	for _, r := range results {
		if p := dspec.Phase(r.Rule.Text); p != "" && r.Status == dspec.X {
			out[p]++
		}
	}
	return out
}

// cover checks the claims of the steps against the compiled rules. A claim of an unknown rule, a
// rule claimed twice and a rule both compiled and claimed are errors. compiled holds, by spec line,
// the node patterns a rule is compiled for: a rule whose header names several fields may be
// compiled for some and claimed, field by field, for others.
func cover(results []dspec.Result, compiled map[int][]string) (*coverage, error) {
	cov := &coverage{ids: ruleIDs(results), stepRules: map[int]dspec.Rule{}}
	lineOf := map[string]int{}
	for line, id := range cov.ids {
		lineOf[id] = line
	}
	byLine := map[int]dspec.Rule{}
	for _, r := range results {
		byLine[r.Rule.Line] = r.Rule
	}
	claimedBy := map[int]string{}
	claimedField := map[string]string{}
	var errs []error
	for _, st := range stepDecls {
		for _, claim := range st.claims {
			id, field, partial := strings.Cut(claim, " @ ")
			line, ok := lineOf[id]
			switch {
			case !ok:
				errs = append(errs, fmt.Errorf("step %s claims %q, which is not a rule of the spec; renamed? the nearest id is %q", st.fn, id, nearestID(cov.ids, id)))
			case partial:
				key := fmt.Sprintf("%d @ %s", line, field)
				switch {
				case !slices.Contains(expandHeader(byLine[line].Field), field):
					errs = append(errs, fmt.Errorf("step %s claims %q for %s, which its header does not name", st.fn, id, field))
				case slices.Contains(compiled[line], field) || claimedField[key] != "":
					errs = append(errs, fmt.Errorf("rule %q (line %d) is compiled or claimed twice for %s", id, line, field))
				default:
					claimedField[key] = st.fn
					cov.stepRules[line] = byLine[line]
					if len(compiled[line]) == 0 {
						claimedBy[line] = st.fn
					}
				}
			case claimedBy[line] != "":
				errs = append(errs, fmt.Errorf("rule %q is claimed by %s and by %s", id, claimedBy[line], st.fn))
			case len(compiled[line]) > 0:
				errs = append(errs, fmt.Errorf("rule %q (line %d) is compiled and claimed by %s", id, line, st.fn))
			default:
				claimedBy[line] = st.fn
				cov.stepRules[line] = byLine[line]
			}
		}
	}
	for _, r := range results {
		if !coveredRule(r) {
			// An expand is a named step of the spec, written in prose: a step may claim it, and it is
			// not counted among the executable rules.
			if claimedBy[r.Rule.Line] != "" && r.Rule.Kind != "expand" {
				errs = append(errs, fmt.Errorf("step %s claims %q, which is not an executable rule", claimedBy[r.Rule.Line], cov.ids[r.Rule.Line]))
			}
			continue
		}
		switch {
		case len(compiled[r.Rule.Line]) > 0:
			cov.compiled = append(cov.compiled, r.Rule.Line)
		case claimedBy[r.Rule.Line] != "":
			cov.claimed = append(cov.claimed, r.Rule.Line)
		default:
			cov.uncovered = append(cov.uncovered, r.Rule.Line)
		}
	}
	return cov, errors.Join(errs...)
}

// checkUncovered compares the uncovered rules with the allowlist file: one rule id per line, "#"
// starts a comment. A rule that is uncovered and not listed is an error, and so is a listed rule
// that is covered or gone, so the list is exact. An entry is added by hand when the spec gains a
// rule the generator cannot compile yet. shrink rewrites the file without the entries that are no
// longer uncovered; it never adds one.
func checkUncovered(cov *coverage, path string, shrink bool) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	uncovered := map[string]bool{}
	for _, line := range cov.uncovered {
		uncovered[cov.ids[line]] = true
	}
	known := map[string]bool{}
	for _, id := range cov.ids {
		known[id] = true
	}
	listed := map[string]bool{}
	var kept, stale []string
	for l := range strings.SplitSeq(strings.TrimRight(string(data), "\n"), "\n") {
		id := strings.TrimSpace(l)
		if id == "" || strings.HasPrefix(id, "#") {
			kept = append(kept, l)
			continue
		}
		listed[id] = true
		if uncovered[id] {
			kept = append(kept, l)
		} else {
			hint := "covered now"
			if _, ok := known[id]; !ok {
				hint = fmt.Sprintf("not a rule of the spec; renamed? the nearest id is %q", nearestID(cov.ids, id))
			}
			stale = append(stale, id+"    ("+hint+")")
		}
	}
	var missing []string
	for _, line := range cov.uncovered {
		if id := cov.ids[line]; !listed[id] {
			missing = append(missing, fmt.Sprintf("%s    (line %d)", id, line))
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("%d executable rules are neither compiled nor claimed by a step, and not in %s:\n  %s",
			len(missing), path, strings.Join(missing, "\n  "))
	}
	if len(stale) == 0 {
		return nil
	}
	if shrink {
		return os.WriteFile(path, []byte(strings.Join(kept, "\n")+"\n"), 0o644)
	}
	return fmt.Errorf("%d entries of %s are no longer uncovered; remove them (or run the generator with -shrink-uncovered):\n  %s",
		len(stale), path, strings.Join(stale, "\n  "))
}

// ownedFile is gen_owned.go: the fields and the rules the typed engine implements, for the corpus
// tool. Its comparison of the engine with the reference interpreter is restricted to them, so that a
// difference there is a bug of a step, of the generator or of the spec, not a rule not yet built.
func ownedFile(nodes []*nodeRules, cov *coverage) string {
	var fields []string
	for _, n := range nodes {
		// The node of a root section only merges the target's section into it: it does not own the
		// fields below.
		if n.step == nil && !strings.Contains(n.pattern, ".") {
			continue
		}
		fields = append(fields, n.owned()...)
	}
	slices.Sort(fields)
	fields = slices.Compact(fields)
	lines := slices.Concat(cov.compiled, cov.claimed)
	slices.Sort(lines)
	lines = slices.Compact(lines)
	var sb strings.Builder
	sb.WriteString("// OwnedFields are the path patterns of the fields that a compiled rule or a step writes.\n")
	sb.WriteString("var OwnedFields = []string{\n")
	for _, f := range fields {
		fmt.Fprintf(&sb, "\t%q,\n", f)
	}
	sb.WriteString("}\n\n")
	sb.WriteString("// OwnedRules are the spec lines of the rules that are compiled or claimed by a step.\n")
	sb.WriteString("var OwnedRules = map[int]bool{\n")
	for _, l := range lines {
		fmt.Fprintf(&sb, "\t%d: true, // %s\n", l, cov.ids[l])
	}
	sb.WriteString("}\n\n")
	sb.WriteString("// stepRules are the rules the steps claim, by rule id: a step reports its diagnostics with them.\n")
	sb.WriteString("var stepRules = map[string]Rule{\n")
	for _, l := range slices.Sorted(maps.Keys(cov.stepRules)) {
		fmt.Fprintf(&sb, "\t%q: {Line: %d, Marker: %q},\n", cov.ids[l], l, dspec.Marker(cov.stepRules[l].Text))
	}
	sb.WriteString("}\n")
	return sb.String()
}
