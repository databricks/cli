// Package interp is a tree-walking reference interpreter for the behavioral spec in
// bundle/spec/initialize.dspec. It runs the whole spec from the dspec AST, over a generic value tree,
// and is used only by tests and tools: the shipped CLI never imports it.
//
// The evaluation model is spec §0: every field has one final value, final(F) = rewrite(resolve(
// default(input(F)))), computed on demand and memoized. A path read in an expression is a read of
// the final value (a graph edge); in an input rule it is the value as written. The stage cut of the
// corpus (load, target, init) keeps the rules of the phase the generator gives them (gen/rules.go:
// load, select, post), so the interpreter and the typed engine stop at the same points.
package interp

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"runtime"
	"slices"
	"strings"

	"github.com/databricks/cli/bundle/spec/dspec"
	"github.com/databricks/cli/bundle/spec/engine"
	"github.com/databricks/cli/bundle/spec/rt"
	"github.com/databricks/cli/libs/diag"
)

// Rule identifies the spec rule that emitted a diagnostic, as the typed engine does.
type Rule struct {
	Line   int
	Marker string
}

// Diag is a diagnostic of the interpreter: its severity, summary, the path it is about, where a file
// wrote the value, and the rule that emitted it.
type Diag struct {
	Severity diag.Severity
	Summary  string
	// Detail is the detail paragraph of the diagnostic (the detail clause of its rule); "" for none.
	Detail string
	Path   path
	// More are the further paths of a diagnostic that is reported at several (a check with an at clause).
	More []path
	// AtRoot says that an empty Path is the root of the config; without it an empty Path is no path.
	AtRoot bool
	Loc    Loc
	Rule   Rule
	// elem is the index (from 1) of the element a list check reported: two elements with one text are two facts.
	elem int
	// ofRefs marks an error of the reference kernel (X4, X7): it does not stop the checks of Initialize.
	ofRefs bool
	// ofEffect marks the error of a field whose value is a failure (E-effect).
	ofEffect bool
}

// phase is the stage at which a rule runs (see the package comment).
type phase int

const (
	phaseLoad phase = iota
	phaseSelect
	phasePost
)

// rule is one executable rule line of the spec.
type rule struct {
	Rule
	kind   string
	header string
	pats   []pattern
	guard  dspec.Expr // nil when the rule has no when clause
	at     dspec.Expr // the at clause of a check: the paths it reports at; nil when it has none
	noPath bool       // the annotation `path: none`: the diagnostic has no path
	noLoc  bool       // the annotation `location: none`: the diagnostic names no place in a file
	stop   string     // the annotation `stop: entry|user|root|last`: where the rule stands when an error ends Initialize (G5)
	// pythonSkip is the annotation `python: skip`: not applied to a value a Python mutator wrote (§9)
	pythonSkip bool
	body        dspec.Expr // nil for a drop with no body (it is true)
	sev         byte       // E, W or R of a check or a managed rule; E when there is none
	// msgParts and msgExprs are the message: its literal parts and the holes between them.
	msgParts []string
	msgExprs []dspec.Expr
	// detParts and detExprs are the detail clause, in the same form; nil when the rule has none.
	detParts []string
	detExprs []dspec.Expr
	phase    phase
	// deferredSkip is set for a check with deferred: skip; it is queued for plan time, not run here.
	deferredSkip bool
}

// Interp runs the spec on one bundle.
type Interp struct {
	// Stop is the stop point Initialize ended at ("entry" or "user", spec G5), "" when it ran to its end.
	Stop   string
	inputs engine.Inputs
	// typed is false when the files are not read against the schema (see newInterp).
	typed bool
	// dir is the folder of the bundle: the spec's bundle_root, found from the working directory of the
	// run (cwd) and the environment (L1). Until it is found (rootKnown) it is the working directory.
	dir       string
	cwd       string
	rootKnown bool
	// windows says the paths of the run are those of Windows (a drive path is absolute, a backslash is a
	// separator). It is the OS of the machine; a test sets it to feed the paths of Windows through the rules.
	windows bool
	// specSrc is the source of the spec, for the run of the load stage that gives the load checks.
	specSrc string
	stage   engine.Stage
	lets    map[string]dspec.Def
	// given are the lets whose value the caller gave (NewWithLets).
	given  map[string]*Value
	funcs  map[string]dspec.Def
	parsed map[string]dspec.Expr
	rules  []*rule
	// aliasReports are the reports of old names that wait for their when clause (reportAliases).
	aliasReports []aliasReport
	// resourceTypes are the resource types (the let resource_groups): a header that starts with one is
	// relative to resources.
	resourceTypes map[string]bool
	// aliases are the alias rules: the old names that the load folds into their fields.
	aliases []*aliasRule
	// tree is the merged input tree as the files wrote it (after the load and the normalization).
	tree *Value
	// fileTree is the value of the file being read against the schema: a rule of the load reads it.
	fileTree *Value
	// inl is the inlining of complex variables into the fields of L9 (L9a), computed once for the
	// selected target; nil until a field of L9 is read at target selection.
	inl *inlineState
	// omitValues is set while a value is normalized for a field of L9a: its warnings give no value.
	omitValues bool
	// pythonWrites are the values the Python mutators wrote (§9, epoch 2), by path; absent for a key
	// they removed.
	pythonWrites map[string]*Value
	// pythonKeys are the keys they added to a map, by the path of the map
	pythonKeys map[string][]string
	// memoF and memoR hold the final value and the value before rewrite (@resolved) of a path.
	memoF map[string]*Value
	memoR map[string]*Value
	// pre is the input of a field: the value of the files after its input rule, before its default
	// (F@userconfig after the load, and "." of a default).
	pre map[string]*Value
	// unexpanded is the input of a list an expand rule replaced: what F@userconfig of the list reads.
	// unexpandedResolved is that list with its references resolved, the "." of the expand rule: what
	// F@resolved of the list reads.
	unexpanded         map[string]*Value
	unexpandedResolved map[string]*Value
	busy               map[string]bool
	// cyclic are the fields on a cycle of references (X4); stringCycle is set when one runs through
	// strings only (an error), warnedDeep when the warning of the last round is given.
	cyclic      map[string]bool
	roundMemo   map[string]*Value
	stringCycle bool
	warnedDeep  bool
	// layers are the input layers of the fields (layerOf); lbusy marks one being computed; overlay holds
	// the input that a parent layer gave a child.
	layers  map[string]layerRes
	lbusy   map[string]bool
	overlay map[string]*Value
	stack   []string
	// Fired counts, by spec line, how often a rule applied: a check or an alias that reported, a drop
	// whose guard held, any other rule whose expression gave the value of its field. A rule that never
	// fires over a corpus is not exercised by it.
	Fired map[int]int
	// Marks counts, by Δ marker, how often a rule that writes a value, or a kernel statement, that carries
	// the marker applied (X7 Δ52: a reference that stays as written). The marker of a check is on its
	// diagnostics; a written value has none, so a comparison reads the marker here.
	Marks map[string]int
	// Unsupported counts the rules and fields that a builtin or effect the interpreter does not model
	// stopped, by reason. They are left out of the output, not reported as differences.
	Unsupported map[string]int
	Diags       []Diag
	// includeFiles are the files the include entries named, relative to the bundle root.
	includeFiles []string
	// modes are the modes of the references seen (refMode).
	modes map[string]string
	// refSite is the field whose references are being resolved (resolveRefs).
	refSite path
	// failedSeen are the reasons of the failures the check being evaluated tested with failed().
	failedSeen []string
	// defs counts the files that define each path, and fileResources lists the resources each file
	// defines (the builtins defs and file_resources).
	defs          map[string]int
	fileResources map[string][]*Value
	// rootIncludes is the number of include entries the root file wrote.
	rootIncludes int
	// managedFields are the fields a managed rule gave a value, for the report of the values files wrote.
	managedFields []managedField
	// loadFailed is set when a file could not be read (L2): the tree is not a bundle and no rule runs.
	loadFailed bool
	// skippedLines are the executable rules the stage does not run, by reason (for the report).
	skipped map[string]int
}

// New parses the spec source, loads the bundle of a run in the working directory dir and returns the
// interpreter for stage. The bundle folder is the spec's bundle_root: dir when it holds a root file,
// else the folder the environment names or the nearest one above dir that has one (L1). The rules that
// the stage runs are the ones of its phases; the others are not compiled for it.
func New(specSrc, dir string, stage engine.Stage, in engine.Inputs) (*Interp, error) {
	return newInterp(specSrc, dir, stage, in, true, nil)
}

// NewWithLets is New with the values of some lets of the spec given by the caller (a bool, a string or
// an int64 each): a test gives a let that reads the machine, such as in_workspace, where the machine of the
// test cannot be what the rule needs.
func NewWithLets(specSrc, dir string, stage engine.Stage, in engine.Inputs, lets map[string]any) (*Interp, error) {
	given := map[string]*Value{}
	for name, v := range lets {
		switch x := v.(type) {
		case bool:
			given[name] = Bool(x)
		case string:
			given[name] = Str(x)
		case int64:
			given[name] = Int(x)
		default:
			return nil, fmt.Errorf("let %s: a value of type %T cannot be given", name, v)
		}
	}
	return newInterp(specSrc, dir, stage, in, true, given)
}

// newInterp is New; typed says whether the files are read against the schema of the bundle config (L2).
// A test of the rule kinds runs a small spec over fields the schema does not have, without it.
func newInterp(specSrc, dir string, stage engine.Stage, in engine.Inputs, typed bool, given map[string]*Value) (*Interp, error) {
	f := dspec.Parse(specSrc)
	_, known := dspec.Statuses(f)
	it := &Interp{
		inputs:             in,
		typed:              typed,
		dir:                rt.SlashPath(dir),
		cwd:                dir,
		windows:            runtime.GOOS == "windows",
		specSrc:            specSrc,
		given:              given,
		Marks:              map[string]int{},
		stage:              stage,
		lets:               map[string]dspec.Def{},
		funcs:              map[string]dspec.Def{},
		parsed:             map[string]dspec.Expr{},
		memoF:              map[string]*Value{},
		memoR:              map[string]*Value{},
		pre:                map[string]*Value{},
		unexpanded:         map[string]*Value{},
		unexpandedResolved: map[string]*Value{},
		busy:               map[string]bool{},
		cyclic:             map[string]bool{},
		roundMemo:          map[string]*Value{},
		layers:             map[string]layerRes{},
		lbusy:              map[string]bool{},
		overlay:            map[string]*Value{},
		Fired:              map[int]int{},
		Unsupported:        map[string]int{},
		skipped:            map[string]int{},
		modes:              map[string]string{},
		defs:               map[string]int{},
		fileResources:      map[string][]*Value{},
	}
	for _, d := range f.Lets {
		it.lets[d.Name] = d
	}
	for _, d := range f.Funcs {
		if !d.Prose {
			it.funcs[d.Name] = d
		}
	}
	it.compileRules(f, specSrc, known)
	// L1: the bundle folder is found from the working directory (a relative path is taken from it while
	// the folder is not known); every later relative path is taken from the bundle folder.
	if d, ok := it.lets["bundle_root"]; ok {
		if root, ok := it.evalDef(&ctx{in: it}, d).Text(); ok {
			it.dir = root
		}
	}
	it.rootKnown = true
	it.loadTree()
	if stage == engine.StageInit {
		it.setCurrentUser()
	}
	return it, nil
}

// stringSet is the value of a let that is a list of strings, as a set.
func (in *Interp) stringSet(let string) map[string]bool {
	out := map[string]bool{}
	d, ok := in.lets[let]
	if !ok {
		return out
	}
	for _, e := range in.evalDef(&ctx{in: in}, d).Elems {
		if s, ok := e.Text(); ok {
			out[s] = true
		}
	}
	return out
}

// parse parses an expression of the spec, memoized by its text.
func (in *Interp) parse(src string) (dspec.Expr, error) {
	if e, ok := in.parsed[src]; ok {
		return e, nil
	}
	_, known := dspec.Statuses(&dspec.File{})
	for n := range in.funcs {
		known[n] = true
	}
	e, err := dspec.ParseExpr(src, known)
	if err != nil {
		return nil, err
	}
	in.parsed[src] = e
	return e, nil
}

// compileRules turns the executable rules of the spec into interpreter rules. A rule the interpreter
// does not run is counted by reason: English, an expansion (a named step), an alias (refs only), a
// deferred skip, or a rule that does not parse.
func (in *Interp) compileRules(f *dspec.File, src string, known map[string]bool) {
	inInput := inputSection(src)
	in.resourceTypes = in.stringSet("resource_groups")
	for _, res := range dspec.Classify(f) {
		r := res.Rule
		if r.Kind == "let" {
			continue
		}
		if res.Status == dspec.E {
			in.skipped["english: "+res.Reason]++
			continue
		}
		if p := dspec.Phase(r.Text); p != "" {
			// a rule of a later phase is not of load, target selection or initialize
			in.skipped["phase: "+p]++
			continue
		}
		if r.Kind == "alias" {
			in.compileAlias(r)
			continue
		}
		ru, err := in.compileRule(r, inInput(r.Line), known)
		if err != nil {
			in.skipped["does not parse: "+err.Error()]++
			continue
		}
		if ru != nil {
			in.rules = append(in.rules, ru)
		}
	}
}

// compileRule parses one rule: its body, its when guard, its severity and message, and its phase.
func (in *Interp) compileRule(r dspec.Rule, inInput bool, known map[string]bool) (*rule, error) {
	ru := &rule{
		Line: r.Line, Marker: dspec.Marker(r.Text),
		noPath:      dspec.NoPath(r.Text),
		noLoc:       dspec.NoLocation(r.Text),
		stop:        dspec.Stop(r.Text),
		pythonSkip: dspec.PythonSkip(r.Text),
		kind:        r.Kind,
		header:      r.Field,
		sev:         'E',
	}
	for _, h := range expandHeader(r.Field, in.resourceTypes) {
		if strings.ContainsAny(h, " \t") {
			// A header with a space is a form of the spec that names no path (alerts.* with file_path).
			in.skipped["header with a space: not a path"]++
			return nil, nil
		}
		ru.pats = append(ru.pats, compilePattern(h))
	}
	lines := strings.Split(r.Text, "\n")
	var body []string
	for _, l := range lines {
		if s, _ := dspec.Severity(l); s != 0 {
			ru.sev = s
		}
		if dspec.Deferred(l) == "skip" {
			ru.deferredSkip = true
		}
		body = append(body, dspec.SplitTail(l))
	}
	var guard string
	text := strings.TrimSpace(strings.Join(body, " "))
	msg, detail := messageOf(lines)
	var err error
	if ru.msgParts, ru.msgExprs, err = compileTemplate(msg, known); err != nil {
		return nil, err
	}
	if ru.detParts, ru.detExprs, err = compileTemplate(detail, known); err != nil {
		return nil, err
	}
	// The at clause of a check: the paths it reports at.
	text, at := dspec.SplitAt(r.Kind, text)
	if at != "" {
		e, err := in.parseIn(at, known)
		if err != nil {
			return nil, err
		}
		ru.at = e
	}
	// A guard is the when clause. A drop may have no body, so its text is the clause alone.
	if rest, ok := strings.CutPrefix(text, "when "); ok {
		guard, text = rest, ""
	} else if i := strings.Index(text, " when "); i >= 0 {
		guard = strings.TrimSpace(text[i+len(" when "):])
		text = strings.TrimSpace(text[:i])
	}
	if guard != "" {
		g, err := in.parseIn(guard, known)
		if err != nil {
			return nil, err
		}
		ru.guard = g
	}
	if text != "" {
		b, err := in.parseIn(text, known)
		if err != nil {
			return nil, err
		}
		ru.body = b
	} else if r.Kind != "drop" {
		return nil, errors.New("no expression")
	}
	name, _, _ := strings.Cut(r.Field, " : ")
	ru.phase = phaseOf(r, inInput, name)
	return ru, nil
}

// messageOf is the message of a rule and its detail clause: the text after its severity letter, on the
// line that has one. A check's message follows E, W or R; a rule with no severity has none.
func messageOf(lines []string) (msg, detail string) {
	for _, l := range lines {
		if s, m := dspec.Severity(l); s != 0 {
			return m, dspec.Detail(l)
		}
	}
	return "", ""
}

// compileTemplate parses a message or a detail: its literal parts and the expressions of its holes.
func compileTemplate(text string, known map[string]bool) (parts []string, exprs []dspec.Expr, err error) {
	if text == "" {
		return nil, nil, nil
	}
	parts, holes, err := dspec.Template(text)
	if err != nil {
		return nil, nil, err
	}
	for _, e := range holes {
		ex, err := dspec.ParseExpr(e, known)
		if err != nil {
			return nil, nil, fmt.Errorf("message hole %q: %w", e, err)
		}
		exprs = append(exprs, ex)
	}
	return parts, exprs, nil
}

// parseIn parses an expression with the known names of the spec.
func (in *Interp) parseIn(src string, known map[string]bool) (dspec.Expr, error) {
	e, err := dspec.ParseExpr(src, known)
	if err != nil {
		return nil, fmt.Errorf("%q: %w", src, err)
	}
	return e, nil
}

// phaseOf is the stage a rule runs in, as the generator classes it (gen/rules.go selectRules).
func phaseOf(r dspec.Rule, inInput bool, header string) phase {
	selectFields := map[string]bool{"bundle.target": true, "bundle.environment": true, "bundle.mode": true, "bundle.cluster_id": true}
	pre := r.Kind == "input" || inInput
	switch {
	case header == "bundle.cluster_id" && (r.Kind == "rewrite" || r.Kind == "check"):
		// the cluster override is of Initialize (Go OverrideCompute); the target selection gives the
		// field its input only
		return phasePost
	case selectFields[header] || pre && textHasAny(r.Text, "merge(value", "tgt", "target_name", "bundle.target"):
		return phaseSelect
	case pre:
		return phaseLoad
	}
	return phasePost
}

func textHasAny(s string, subs ...string) bool {
	for _, sub := range subs {
		if strings.Contains(s, sub) {
			return true
		}
	}
	return false
}

// inputSection returns whether a line of the spec is in the INPUT section (§3) or in a "### input"
// subsection of §8. The generator uses the same spans.
func inputSection(src string) func(line int) bool {
	type span struct{ from, to int }
	var spans []span
	open := 0
	for i, l := range strings.Split(src, "\n") {
		n := i + 1
		switch {
		case strings.HasPrefix(l, "## 3 "):
			open = n
		case strings.HasPrefix(l, "## 4 ") && open > 0:
			spans = append(spans, span{open, n})
			open = 0
		case strings.HasPrefix(l, "### input"):
			open = n
		case strings.HasPrefix(l, "### ") && open > 0:
			spans = append(spans, span{open, n})
			open = 0
		}
	}
	return func(line int) bool {
		for _, sp := range spans {
			if line >= sp.from && line < sp.to {
				return true
			}
		}
		return false
	}
}

// active reports whether a rule runs at the stage: load runs the load phase, target adds the select
// phase, init runs everything.
func (in *Interp) active(r *rule) bool {
	switch in.stage {
	case engine.StageLoad:
		return r.phase == phaseLoad
	case engine.StageTarget:
		return r.phase != phasePost
	default:
	}
	return true
}

// matching returns the active rules of kind whose header matches p, the most literal first; ties keep
// file order.
func (in *Interp) matching(p path, kind string) []*rule {
	var out []*rule
	for _, r := range in.rules {
		if r.kind != kind || !in.active(r) {
			continue
		}
		if matchAny(r.pats, p) && (!r.pythonSkip || !in.pythonWrote(p)) {
			out = append(out, r)
		}
	}
	// Stable insertion sort by literal count, descending.
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && literalsOf(out[j]) > literalsOf(out[j-1]); j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}

func literalsOf(r *rule) int {
	best := 0
	for _, pt := range r.pats {
		if n := pt.literals(); n > best {
			best = n
		}
	}
	return best
}

func matchAny(pats []pattern, p path) bool {
	for _, pt := range pats {
		if pt.match(p) {
			return true
		}
	}
	return false
}

// bindings are the context names of a field that are values: key, group and field (LANG §0). key is the
// map key that the rule's last wildcard bound, so for resources.*.* it is the resource key.
func bindings(r *rule, p path) map[string]*Value {
	b := map[string]*Value{"field": Str(p.String())}
	for _, pt := range r.pats {
		if pt.match(p) {
			if k := pt.lastWildKey(p); k != "" {
				b["key"] = Str(k)
			}
			break
		}
	}
	if len(p) >= 3 && p[0].Key == "resources" && !p[0].IsIdx && !p[1].IsIdx && !p[2].IsIdx {
		b["group"] = Str(p[1].Key)
	}
	return b
}

// namedPaths are the context names of a field that are paths: res, the enclosing resource, and task,
// the enclosing task (the innermost one: a for_each task's own task).
func namedPaths(p path) map[string]path {
	n := map[string]path{}
	if len(p) >= 3 && p[0].Key == "resources" && !p[0].IsIdx && !p[1].IsIdx && !p[2].IsIdx {
		n["res"] = p[:3]
	}
	for i, v := range slices.Backward(p) {
		if v.IsIdx && i > 0 && p[i-1].Key == "tasks" {
			t := p[:i+1]
			if len(p) > i+2 && p[i+1].Key == "for_each_task" && p[i+2].Key == "task" {
				t = p[:i+3]
			}
			n["task"] = t
			break
		}
	}
	return n
}

// written is the value of a path as the files wrote it (the input tree), absent when none.
func (in *Interp) written(p path) *Value {
	v := in.tree
	if in.fileTree != nil {
		v = in.fileTree
	}
	for _, s := range p {
		if v == nil {
			return Abs
		}
		if s.IsIdx {
			if v.K != list || s.Idx < 0 || s.Idx >= len(v.Elems) {
				return Abs
			}
			v = v.Elems[s.Idx]
			continue
		}
		v = v.Get(s.Key)
	}
	if v == nil {
		return Abs
	}
	return v
}

// userValue is F@userconfig after the load: the input of the field (the value of the files after the
// target merge) when a file wrote it, else absent. A value a rule wrote has no location.
func (in *Interp) userValue(p path) *Value {
	if in.lbusy[p.String()] {
		return in.written(p)
	}
	in.layerOf(p)
	v, ok := in.pre[p.String()]
	if !ok {
		v = in.written(p)
	}
	if u, ok := in.unexpanded[p.String()]; ok {
		v = u
	}
	if u, ok := in.underManaged(p); ok {
		v = u
	}
	if v.IsFail() {
		return v
	}
	if !v.IsSet() || v.Loc.File == "" {
		return Abs
	}
	return v
}

// underManaged is the value a file wrote at p when p is below a managed field: the CLI's value has
// replaced that field, and what the files wrote below it is still its input (LANG "Managed").
func (in *Interp) underManaged(p path) (*Value, bool) {
	for n := len(p) - 1; n > 0; n-- {
		l, ok := in.layers[p[:n].String()]
		if !ok || !l.managed {
			continue
		}
		in.layerOf(p[:n-1])
		v := in.inputOf(p[:n])
		for _, s := range p[n:] {
			if s.IsIdx {
				if v.K != list || s.Idx >= len(v.Elems) {
					return Abs, true
				}
				v = v.Elems[s.Idx]
				continue
			}
			v = v.Get(s.Key)
		}
		return v, true
	}
	return nil, false
}

// final is the final value of a path (spec §0). A cycle is reported and the value is a failure.
func (in *Interp) final(p path) *Value {
	key := p.String()
	if v, ok := in.memoF[key]; ok {
		return v
	}
	if in.busy[key] {
		// A rule that reads its own field sees the input value (the pre-default value).
		in.Diags = append(in.Diags, Diag{Severity: diag.Error, Summary: "E-cycle: " + strings.Join(append(in.stack, key), " -> "), Path: p, Rule: Rule{}})
		return Fail("cycle at " + key)
	}
	in.busy[key] = true
	in.stack = append(in.stack, key)
	resolved, final := in.compute(p)
	in.stack = in.stack[:len(in.stack)-1]
	delete(in.busy, key)
	in.memoF[key] = final
	in.memoR[key] = resolved
	return final
}

// resolved is the value of a path after default and resolve, before rewrite (@resolved).
func (in *Interp) resolved(p path) *Value {
	// The rewrite of a field may read its own resolved value (it is "."), so the value is kept as soon
	// as it is known, before the rewrite runs.
	// of a list an expand rule replaced: the list the rule read
	if v, ok := in.unexpandedResolved[p.String()]; ok {
		return v
	}
	if v, ok := in.memoR[p.String()]; ok {
		return v
	}
	in.final(p)
	if v, ok := in.unexpandedResolved[p.String()]; ok {
		return v
	}
	if v, ok := in.memoR[p.String()]; ok {
		return v
	}
	if v, ok := in.pre[p.String()]; ok {
		return v
	}
	return Abs
}

// inputOf is the input of a field: the value its parent's layer gave it (a default or a fill of the
// parent may create it), else the value as the files wrote it.
func (in *Interp) inputOf(p path) *Value {
	if v, ok := in.overlay[p.String()]; ok {
		return v
	}
	// A parent whose layer is known gives all of its children: one it does not have is absent, even
	// where the files have a value at that path (an expand or a fold moved the elements of a list), and
	// an absent parent has no children.
	if len(p) > 0 {
		if _, ok := in.layers[p[:len(p)-1].String()]; ok {
			return Abs
		}
	}
	return in.written(p)
}

// layerOf is the input layer of a field: its managed value, or else its input rule, its default and
// its fill keys. A rule of a field runs only when the parent of the field exists (LANG "Existence"):
// only a fill with an entry to add creates it (fillBelow). A managed field has no input, so it does
// not wait for the layer of its parent; for the others the layer of the parent comes first, since it
// gives the field its input. A layer is computed once; the children of the result are given to them
// as their inputs.
func (in *Interp) layerOf(p path) layerRes {
	key := p.String()
	if l, ok := in.layers[key]; ok {
		return l
	}
	if in.lbusy[key] {
		// A rule of the field's layer reads the field: it sees the input value, as a self-read does.
		if v, ok := in.pre[key]; ok {
			return layerRes{v: v}
		}
		return layerRes{v: Fail("cycle at " + key)}
	}
	in.lbusy[key] = true
	parentExists := len(p) == 0 || in.exists(p[:len(p)-1])
	var res layerRes
	var managedBy *rule
	if r := in.managedRule(p, parentExists); r != nil {
		// The CLI value wins; a user value is reported.
		raw := in.written(p)
		in.pre[key] = raw
		res = layerRes{v: in.runValue(r, p, raw, false), managed: true}
		managedBy = r
	} else {
		// The parent's layer gives this field its input. A parent whose own layer is in progress (its
		// input rule reads this field) gives nothing yet, and the field reads the file's value.
		if len(p) > 0 && !in.lbusy[p[:len(p)-1].String()] {
			in.layerOf(p[:len(p)-1])
		}
		raw := in.inputOf(p)
		if r := in.pick(p, "input", raw); r != nil && r.phase == phaseSelect && len(p) == 1 && inlinesField(p[0].Key) {
			// L9a: the merge of the target reads the variables it inlines, not their references
			raw = in.inlinedInput(p, raw)
		}
		inp := raw
		if r := in.pick(p, "input", raw); r != nil {
			inp = in.runValue(r, p, raw, true)
			if inp.IsFail() && r.phase == phaseSelect && len(p) == 1 && strings.HasPrefix(inp.Msg, "cannot merge ") {
				// N2: a kind mismatch in the merge of the target has the text of Go's target override
				t, _ := in.final(parsePath("bundle.target")).Text()
				inp = Fail(fmt.Sprintf("failed to perform target override for target=%s: failed to merge target=%s field=%s: %s", t, t, p[0].Key, inp.Msg))
			}
			if r.phase == phaseSelect && len(p) == 1 && p[0].Key == "resources" && !inp.IsFail() {
				// L9b: the merged resources may make an inlined variable sensitive
				inp = in.checkInlinedSensitive(inp)
			}
		}
		if in.stage == engine.StageInit && inp.K == list && !underTargets(p) {
			inp = in.foldKeyed(p, inp)
		}
		if inp.K == list && parentExists && !underTargets(p) {
			// expand: the elements are replaced by generated ones before any rule of an element runs.
			// "." is the list with its references resolved.
			if r := in.pick(p, "expand", inp); r != nil {
				before := in.resolveDeep(p, inp)
				if out := in.runValue(r, p, before, false); out.K == list || out.IsFail() {
					in.unexpanded[key] = inp
					in.unexpandedResolved[key] = before
					inp = out
				}
			}
		}
		if in.stage == engine.StageInit && !underTargets(p) {
			inp = in.rewriteWorkspacePrefix(p, inp)
		}
		if w, ok := in.pythonWrite(p, inp); ok {
			// §9, epoch 2: the value a Python mutator wrote is the input of the field
			raw, inp = w, w
		}
		in.pre[key] = inp
		res = layerRes{v: inp}
		// A default or a fill of this field may read one of its children (the alert file is named by
		// file_path): the child then has the input this field has now, a target's value included, and
		// not the value of the first file.
		in.giveChildren(p, inp)
		if !inp.IsFail() && parentExists && !underTargets(p) {
			res.v = in.defaultAndFill(p, raw, inp)
			if !res.v.IsSet() && !isPureRef(raw) && in.fillBelow(p) {
				res.v = &Value{K: mapv, Fields: map[string]*Value{}}
			}
		}
	}
	delete(in.lbusy, key)
	in.layers[key] = res
	in.giveChildren(p, res.v)
	if managedBy != nil {
		in.managedFields = append(in.managedFields, managedField{managedBy, p})
	}
	return res
}

// managedField is a field a managed rule gave its value.
type managedField struct {
	rule *rule
	path path
}

// reportManaged reports the managed fields that a file wrote a value for: the input of the field, which
// a target may have written (the layer of its parent merges the target in). It runs when the tree is
// computed: a managed field does not wait for the layer of its parent.
func (in *Interp) reportManaged() {
	for _, m := range in.managedFields {
		p := m.path
		if len(p) > 0 {
			in.layerOf(p[:len(p)-1])
		}
		raw := in.inputOf(p)
		// A user "" is no user value (Go InitializeVolumePaths rejects a non-empty one).
		if raw.IsSet() && raw.Loc.File != "" && raw.V != "" {
			in.managedDiag(m.rule, p, raw)
		}
	}
	in.managedFields = nil
}

// resolveDeep is a value with the references of its strings resolved, and nothing else done to it: no
// rule of a field below runs. An expand reads its list this way.
func (in *Interp) resolveDeep(p path, v *Value) *Value {
	switch v.K {
	case mapv:
		out := &Value{K: mapv, Fields: map[string]*Value{}, Loc: v.Loc, KeyLoc: v.KeyLoc}
		for _, k := range v.Keys {
			out.Set(k, in.resolveDeep(p, v.Fields[k]))
		}
		return out
	case list:
		out := &Value{K: list, Loc: v.Loc}
		for _, e := range v.Elems {
			out.Elems = append(out.Elems, in.resolveDeep(p, e))
		}
		return out
	case scalar:
		if in.stage == engine.StageInit {
			return in.resolveRefs(p, v)
		}
	default:
	}
	return v
}

// managedRule is the managed rule of p whose guard holds, when the parent of p exists.
func (in *Interp) managedRule(p path, parentExists bool) *rule {
	if !parentExists || len(in.matching(p, "managed")) == 0 {
		return nil
	}
	return in.pick(p, "managed", in.written(p))
}

// underTargets reports whether p is a field of a target (targets.** or its old name). A target is
// input only: it is merged into the tree and dropped (L9, L10), so its fields get no default, are not
// resolved and have no rewrite; the fields they are merged into do.
func underTargets(p path) bool {
	return len(p) > 1 && (p[0].Key == "targets" || p[0].Key == "environments")
}

// exists reports whether the field p exists (LANG "Existence"): a file or a rule of p gave it a value,
// or it is a struct field of the schema under a parent that exists (Go has a value there whether or
// not a file wrote it: bundle.git, presets, workspace). A field of a pointer type, a map key and a
// list element exist only with a value.
func (in *Interp) exists(p path) bool {
	if len(p) == 0 || !in.typed {
		return true
	}
	if t, isField := typeAt(p); isField && t.Kind() == reflect.Struct {
		return in.exists(p[:len(p)-1])
	}
	return in.layerOf(p).v.IsSet()
}

// defaultAndFill applies the default of a field that is absent (not to a whole reference) and then
// its fill: the entries of the fill value that the field does not have are added. An absent field is
// created by its fill when the fill has an entry to add (Go: `if x == nil { x = make(...) }`).
func (in *Interp) defaultAndFill(p path, raw, inp *Value) *Value {
	if isPureRef(raw) {
		return inp
	}
	if !inp.IsSet() {
		for _, r := range in.matching(p, "default") {
			if !in.guardOK(r, p, inp) {
				continue
			}
			// A default that gives no value writes nothing: a null another field wrote (run_as: with no
			// value) is not a null written here.
			if d := in.runValue(r, p, inp, false); d.IsSet() || d.IsFail() {
				inp = d
			}
			break
		}
	}
	if inp.IsFail() || inp.K == scalar {
		return inp
	}
	for _, r := range in.matching(p, "fill") {
		if !in.guardOK(r, p, inp) {
			continue
		}
		m := in.runValue(r, p, inp, false)
		switch {
		case m.IsFail():
			return m
		case m.K == mapv && len(m.Keys) > 0 && inp.K != list:
			out := &Value{K: mapv, Fields: map[string]*Value{}, Loc: inp.Loc, KeyLoc: inp.KeyLoc}
			for _, k := range inp.Keys {
				out.Set(k, inp.Fields[k])
			}
			for _, k := range m.Keys {
				if _, ok := out.Fields[k]; !ok {
					out.Set(k, m.Fields[k])
				}
			}
			inp = out
		case m.K == list && len(m.Elems) > 0 && inp.K != mapv:
			inp = in.fillList(p, inp, m)
		}
	}
	return inp
}

// fillBelow reports whether a fill of a field below the absent field p has an entry to add, so that p
// is made for it (LANG "Existence"): the header of the fill names p and every step from p down to its
// own field by a literal key. A map key or a list element that a * stands for is never made.
func (in *Interp) fillBelow(p path) bool {
	for _, r := range in.rules {
		if r.kind != "fill" || !in.active(r) {
			continue
		}
		for _, pt := range r.pats {
			if len(pt) <= len(p) || len(p) == 0 || !matchFrom(pt[:len(p)], p) {
				continue
			}
			f := p
			literal := true
			for _, t := range pt[len(p)-1:] {
				if t.kind != tokKey || strings.ContainsAny(t.name, "[]") {
					literal = false
					break
				}
			}
			if !literal {
				continue
			}
			for _, t := range pt[len(p):] {
				f = f.with(seg{Key: t.name})
			}
			if (r.pythonSkip && in.pythonWrote(f)) || !in.guardOK(r, f, Abs) {
				continue
			}
			m := in.ctxFor(r, f, Abs, false).eval(r.body)
			if (m.K == mapv && len(m.Keys) > 0) || (m.K == list && len(m.Elems) > 0) {
				return true
			}
		}
	}
	return false
}

// fillList is fill for a keyed list: the elements of m whose key no element of the list has are
// appended. The key is the one of the merge class of the field, else "key" (a list of {key, value}).
func (in *Interp) fillList(p path, l, m *Value) *Value {
	key := "key"
	if class := in.mergeClassOf(p); strings.HasPrefix(class, "keyed(") {
		key = strings.TrimSuffix(strings.TrimPrefix(class, "keyed("), ")")
	}
	out := &Value{K: list, Loc: l.Loc, Elems: append([]*Value(nil), l.Elems...)}
	for _, e := range m.Elems {
		has := false
		for _, x := range out.Elems {
			if elemKey(x, key) == elemKey(e, key) {
				has = true
				break
			}
		}
		if !has {
			out.Elems = append(out.Elems, e)
		}
	}
	return out
}

// giveChildren records the children of a layer as the inputs of those fields.
func (in *Interp) giveChildren(p path, v *Value) {
	switch v.K {
	case mapv:
		for _, k := range v.Keys {
			in.overlay[p.with(seg{Key: k}).String()] = v.Fields[k]
		}
	case list:
		for i, e := range v.Elems {
			in.overlay[p.with(seg{Idx: i, IsIdx: true}).String()] = e
		}
	default:
	}
}

// layerRes is the input layer of a field: its value, and whether a managed rule set it.
type layerRes struct {
	v       *Value
	managed bool
}

// compute runs the layers of one field: its input layer, then resolve, rewrite and drop. It returns the
// value before rewrite and the final value.
func (in *Interp) compute(p path) (resolved, final *Value) {
	key := p.String()
	lr := in.layerOf(p)
	if lr.v.IsFail() {
		return lr.v, in.origin(lr.v, key)
	}
	if lr.managed || underTargets(p) {
		return lr.v, in.origin(lr.v, key)
	}
	if len(p) > 0 && !in.exists(p[:len(p)-1]) {
		// No rule of a field runs when its parent does not exist.
		return lr.v, lr.v
	}
	res := in.resolveLayer(p, lr.v)
	if in.typed && isPureRef(lr.v) && (res.K == mapv || res.K == list) && p[0].Key == "resources" {
		// A map or a list substituted for a whole reference in a resource is the input of the fields
		// below it: Go resolves the references of the resources before the steps that give them their
		// defaults (process_static_resources.go:44), so the rules of those fields run on it.
		in.giveChildren(p, res)
		res = in.resolveLayer(p, res)
	}
	if res.IsFail() {
		return res, in.origin(res, key)
	}
	final = res
	in.memoR[key] = res
	if in.keptWholeRef(p, res) {
		// §0: no rewrite; a drop applies only to a field of a pointer type
		if t, _ := typeAt(p); t != nilType && t.Kind() == reflect.Pointer && in.dropRule(p, res) != nil {
			return res, Abs
		}
		return res, res
	}
	if r := in.pick(p, "rewrite", res); r != nil {
		final = in.runValue(r, p, res, false)
	}
	if in.dropRule(p, final) != nil {
		final = Abs
	}
	return res, in.origin(final, key)
}

// keptWholeRef reports whether v is one whole reference that is not resolved now, in a field of a type
// other than string (spec §0): no rewrite and no drop applies to it. Go's typed mutators see the zero
// value of such a field, and what they write is discarded for the reference when the typed tree is
// read back (libs/dyn/convert/from_typed.go: struct, map, slice, bool, int and float keep a pure
// reference; a string takes the typed text).
func (in *Interp) keptWholeRef(p path, v *Value) bool {
	if !in.typed || !isPureRef(v) || !in.isDeferred(v) {
		return false
	}
	t, _ := typeAt(p)
	t = deref(t)
	return t != nilType && t.Kind() != reflect.String && t.Kind() != reflect.Interface
}

// origin stamps a failure created at this field, so that E-effect is reported once, at its origin.
func (in *Interp) origin(v *Value, key string) *Value {
	if v.IsFail() && v.Origin == "" {
		v.Origin = key
	}
	return v
}

// isPureRef is a string written as one whole ${...} reference. A default does not apply to it.
func isPureRef(v *Value) bool {
	return v.K == scalar && v.Raw != "" && rt.IsPure(v.Raw)
}

// pick is the most specific active rule of kind that matches p and whose guard holds, or nil. dot is the
// value of "." in the guard.
func (in *Interp) pick(p path, kind string, dot *Value) *rule {
	for _, r := range in.matching(p, kind) {
		if kind == "input" && onlyDeep(r.pats) {
			continue
		}
		if in.guardOK(r, p, dot) {
			return r
		}
	}
	return nil
}

// onlyDeep is a header of the form ** : the normalization that runs on every leaf at load, not an
// input of one field.
func onlyDeep(pats []pattern) bool {
	for _, pt := range pats {
		if len(pt) != 1 || pt[0].kind != tokDeep {
			return false
		}
	}
	return true
}

// dropRule is the drop rule of p whose guard holds, or nil.
func (in *Interp) dropRule(p path, dot *Value) *rule {
	for _, r := range in.matching(p, "drop") {
		if in.guardOK(r, p, dot) {
			in.Fired[r.Line]++
			return r
		}
	}
	return nil
}

// ctxFor is the evaluation context of a rule of the field p whose dot is dot.
func (in *Interp) ctxFor(r *rule, p path, dot *Value, input bool) *ctx {
	return &ctx{in: in, field: p, hasField: true, dot: dot, input: input, phase: r.phase, bind: bindings(r, p), named: namedPaths(p)}
}

// guardOK evaluates the when clause of r: true when there is none. A guard that fails or is not a
// bool does not hold.
func (in *Interp) guardOK(r *rule, p path, dot *Value) bool {
	if r.guard == nil {
		return true
	}
	v := in.ctxFor(r, p, dot, r.kind == "input").eval(r.guard)
	b, ok := boolOf(v)
	return ok && b
}

// runValue evaluates the body of r for the field p with dot as "." (input: the as-written reads).
func (in *Interp) runValue(r *rule, p path, dot *Value, input bool) *Value {
	if r.body == nil {
		return Bool(true)
	}
	in.Fired[r.Line]++
	if r.Marker != "" {
		in.Marks[r.Marker]++
	}
	return in.ctxFor(r, p, dot, input).eval(r.body).settled()
}

// managedDiag reports a user value of a managed field with the severity and the message of the rule.
// A rule without them is silent: the CLI's value replaces the user's, as Go overwrites the field.
func (in *Interp) managedDiag(r *rule, p path, raw *Value) {
	if len(r.msgParts) == 0 {
		return
	}
	sev := diag.Error
	if r.sev == 'W' {
		sev = diag.Warning
	}
	c := in.ctxFor(r, p, raw, false)
	d := Diag{Severity: sev, Summary: in.message(c, r), Path: p, Loc: raw.Loc, Rule: r.Rule}
	in.report(c, r, d)
}

// resolveLayer is resolve (spec §5) for a leaf, and the children of a container: each child is its
// final value, and an absent container keeps only the children that have a value.
func (in *Interp) resolveLayer(p path, v *Value) *Value {
	switch v.K {
	case mapv:
		out := &Value{K: mapv, Fields: map[string]*Value{}, Loc: v.Loc, Null: v.Null, KeyLoc: v.KeyLoc}
		for _, k := range in.childKeys(p, v) {
			in.emitChild(out, p.with(seg{Key: k}))
		}
		return out
	case list:
		out := &Value{K: list, Loc: v.Loc}
		for i := range v.Elems {
			c := in.final(p.with(seg{Idx: i, IsIdx: true}))
			if c.IsFail() || c.IsSet() {
				out.Elems = append(out.Elems, c)
			}
		}
		return out
	case absent:
		// An absent field has children only when it exists all the same (a struct of the schema): the
		// rules of its children run, and the ones that give a value make it a map.
		if !in.exists(p) {
			return v
		}
		out := NewMap()
		for _, k := range in.childKeysOfAbsent(p) {
			in.emitChild(out, p.with(seg{Key: k}))
		}
		if len(out.Keys) == 0 {
			return v
		}
		return out
	case scalar:
		// References are resolved in Initialize; the load and the target selection keep them as written.
		if in.stage != engine.StageInit {
			return v
		}
		r := in.resolveRefs(p, v)
		if r != v && isPureRef(v) && !r.IsFail() {
			// X8: the value a whole reference took is read against the type of this field
			return in.normalizeSubstituted(p, r)
		}
		return r
	default:
	}
	return v
}

// childKeys are the children of a map value: the keys the files wrote and the keys the rules name.
func (in *Interp) childKeys(p path, v *Value) []string {
	keys := append([]string(nil), v.Keys...)
	seen := map[string]bool{}
	for _, k := range keys {
		seen[k] = true
	}
	for _, k := range in.literalChildren(p) {
		if !seen[k] {
			seen[k] = true
			keys = append(keys, k)
		}
	}
	return keys
}

// literalChildren are the keys that a rule names under p by a literal step, such as git under bundle
// for bundle.git.branch. A rule with a wildcard at that step names no key.
func (in *Interp) literalChildren(p path) []string {
	var out []string
	seen := map[string]bool{}
	for _, r := range in.rules {
		if !in.active(r) {
			continue
		}
		for _, pt := range r.pats {
			if k, ok := pt.literalChild(p); ok && !seen[k] {
				seen[k] = true
				out = append(out, k)
			}
		}
	}
	return out
}

// checkPass runs the checks of one phase: every active check whose header matches a path of the output
// is evaluated on the final value, and the ones that fail are reported (LANG check).
func (in *Interp) checkPass(out *Value, phaseAt phase) {
	in.checkPassAt(out, phaseAt, "")
}

// checkPassAt runs the checks of a phase that are marked for the stop point stop ("" for the checks
// without a mark).
func (in *Interp) checkPassAt(out *Value, phaseAt phase, stop string) {
	for _, r := range in.rules {
		if r.kind != "check" || r.phase != phaseAt || r.stop != stop || !in.active(r) {
			continue
		}
		for _, pt := range r.pats {
			for _, p := range pt.paths(out) {
				if _, isLet := in.lets[p.String()]; !isLet && len(p) > 0 && !in.exists(p[:len(p)-1]) {
					continue
				}
				v := in.checkedValue(out, p)
				// deferred: skip: a value that is not known yet (it holds a reference that is not
				// resolved now) is checked at plan time; a known value is checked now.
				if r.deferredSkip && in.isDeferred(v) {
					continue
				}
				in.checkOne(r, p, v)
			}
		}
	}
}

// isDeferred reports whether a value is not known in this phase: a string with a reference that is
// not resolved now (spec §1 Tmpl and T?).
func (in *Interp) isDeferred(v *Value) bool {
	s, ok := v.V.(string)
	if !ok || v.K != scalar {
		return false
	}
	for _, r := range rt.Refs(s) {
		if in.refMode(r) != "resolve" {
			return true
		}
	}
	return false
}

// checkedValue is the value a check reads as "." at p: the output value, or for a field that is a let
// of the spec (root_file, sync.root) the value of the let, which is not part of the output.
func (in *Interp) checkedValue(out *Value, p path) *Value {
	if d, ok := in.lets[p.String()]; ok {
		return in.evalDef(&ctx{in: in, field: p, hasField: true, bind: bindings(&rule{}, p), named: namedPaths(p)}, d)
	}
	return valueAt(out, p)
}

// valueAt is the output value at a path, absent when the output has none.
func valueAt(out *Value, p path) *Value {
	v := out
	for _, s := range p {
		if v == nil {
			return Abs
		}
		if s.IsIdx {
			if v.K != list || s.Idx >= len(v.Elems) {
				return Abs
			}
			v = v.Elems[s.Idx]
			continue
		}
		v = v.Get(s.Key)
	}
	return v
}

func (in *Interp) checkOne(r *rule, p path, dot *Value) {
	c := in.ctxFor(r, p, dot, false)
	if r.guard != nil {
		g, ok := boolOf(c.eval(r.guard))
		if !ok || !g {
			return
		}
	}
	if r.body == nil {
		return
	}
	// A check that fails is reported; one that holds, or is poisoned, is not.
	in.failedSeen = nil
	v := c.eval(r.body)
	if v.K == list {
		// A check whose expression is a list reports once per element; "each" is the element.
		for i, e := range v.Elems {
			ec := c.with(map[string]*Value{"each": e})
			in.Fired[r.Line]++
			// an element that is a value of the field is reported at its own path: of the final value, or
			// of the value the check read through an accessor (a list before its expansion)
			at, loc := p, in.placeOf(p, dot)
			for _, of := range []func() *Value{func() *Value { return dot }, func() *Value { return in.resolved(p) }, func() *Value { return in.userValue(p) }} {
				if sub, ok := pathOf(of(), e, p); ok {
					at, loc = sub, e.Loc
					break
				}
			}
			d := Diag{Severity: severityOf(r.sev), Summary: in.message(ec, r), Path: at, Loc: loc, Rule: r.Rule, elem: i + 1}
			in.reportAt(ec, r, &d, p, dot)
			in.report(ec, r, d)
		}
		return
	}
	holds, isBool := boolOf(v)
	if v.IsFail() || !isBool || holds {
		return
	}
	in.Fired[r.Line]++
	// A failure this check tested with failed() is reported by it, and not again as E-effect.
	if seen := in.failedSeen; len(seen) > 0 {
		in.Diags = slices.DeleteFunc(in.Diags, func(d Diag) bool { return d.ofEffect && slices.Contains(seen, d.Summary) })
	}
	d := Diag{Severity: severityOf(r.sev), Summary: in.message(c, r), Path: p, Loc: in.placeOf(p, dot), Rule: r.Rule}

	in.reportAt(c, r, &d, p, dot)
	in.report(c, r, d)
}

// report gives a diagnostic of a rule: with the rule's detail, without a path for `path: none` and
// without a location for `location: none`.
func (in *Interp) report(c *ctx, r *rule, d Diag) {
	d.Detail = in.text(c, r.detParts, r.detExprs)
	if r.noPath {
		d.Path, d.More = nil, nil
	}
	if r.noLoc {
		d.Loc = Loc{}
	}
	in.Diags = append(in.Diags, d)
}

// placeOf is the location of a diagnostic at the field p, whose final value is v: the place of the value,
// else the place a file wrote the field at. Go keeps the location of a path through the writes of its
// mutators (convert.FromTyped copies the location of the value that was there), so a field a rule
// rewrote, or took out of the tree, is still reported where the file has it.
func (in *Interp) placeOf(p path, v *Value) Loc {
	if v.Loc.File != "" || in.stage == engine.StageLoad {
		return v.Loc
	}
	if u := in.userValue(p); u.Loc.File != "" {
		return u.Loc
	}
	// a key written with no value is a place too
	return in.written(p).Loc
}

// reportAt gives a diagnostic the paths of the rule's at clause: a path as text, or a list of them; a
// value of the field (dot, at p) in that list stands for its own path. The location is that of the
// value at the first path.
func (in *Interp) reportAt(c *ctx, r *rule, d *Diag, p path, dot *Value) {
	if r.at == nil {
		return
	}
	v := c.eval(r.at)
	var paths []path
	if s, ok := v.Text(); ok && v.K == scalar {
		paths = append(paths, parsePath(s))
	}
	for _, e := range v.Elems {
		if s, ok := e.Text(); ok {
			paths = append(paths, parsePath(s))
		} else if sub, ok := pathOf(dot, e, p); ok {
			paths = append(paths, sub)
		}
	}
	if len(paths) == 0 {
		return
	}
	d.Path, d.More = paths[0], paths[1:]
	if w := in.written(paths[0]); w.Loc.File != "" {
		d.Loc = w.Loc
	} else if in.stage != engine.StageLoad {
		// a value only the selected target writes
		if u := in.userValue(paths[0]); u.Loc.File != "" {
			d.Loc = u.Loc
		}
	}
}

// pathOf is the path of the value e inside the value v at p, when e is one of the values below v
// (the same value, not an equal one).
func pathOf(v, e *Value, p path) (path, bool) {
	switch v.K {
	case mapv:
		for _, k := range v.Keys {
			c := v.Fields[k]
			if c == e {
				return p.with(seg{Key: k}), true
			}
			if sub, ok := pathOf(c, e, p.with(seg{Key: k})); ok {
				return sub, true
			}
		}
	case list:
		for i, c := range v.Elems {
			if c == e {
				return p.with(seg{Idx: i, IsIdx: true}), true
			}
			if sub, ok := pathOf(c, e, p.with(seg{Idx: i, IsIdx: true})); ok {
				return sub, true
			}
		}
	default:
	}
	return nil, false
}

// RuleLines are the spec lines of the rules this stage runs, with the kind and the header of each: the
// rules a firing count is about.
func (in *Interp) RuleLines() map[int]string {
	out := map[int]string{}
	for _, r := range in.rules {
		if in.active(r) {
			out[r.Line] = r.kind + " " + r.header
		}
	}
	for _, a := range in.aliases {
		out[a.Line] = "alias " + a.old
	}
	return out
}

// severityOf is the severity of a rule's letter: E, W or R.
func severityOf(letter byte) diag.Severity {
	switch letter {
	case 'W':
		return diag.Warning
	case 'R':
		return diag.Recommendation
	}
	return diag.Error
}

// message fills the holes of a message with the text of their values (LANG: a string as it is, a
// bool or a number as its literal).
func (in *Interp) message(c *ctx, r *rule) string {
	return in.text(c, r.msgParts, r.msgExprs)
}

// text is a message or a detail with its holes filled in.
func (in *Interp) text(c *ctx, parts []string, exprs []dspec.Expr) string {
	var b strings.Builder
	for i, part := range parts {
		b.WriteString(part)
		if i < len(exprs) {
			v := c.eval(exprs[i])
			if s, ok := v.Text(); ok {
				b.WriteString(s)
			} else {
				b.WriteString(v.String())
			}
		}
	}
	return b.String()
}

// Output runs the rules of the stage and returns the final tree as plain data (maps, lists and
// scalars), and the diagnostics. Fields whose value is a failure of a builtin the interpreter does
// not model are left out and counted in Unsupported.
func (in *Interp) Output() (any, []Diag) {
	if in.loadFailed {
		return map[string]any{}, in.Diags
	}
	out := NewMap()
	for _, k := range in.topKeys() {
		v := in.final(path{{Key: k}})
		if v.IsFail() {
			in.noteFailure(v)
			continue
		}
		if v.IsSet() {
			out.Set(k, v)
		}
	}
	in.reportManaged()
	// L10: once a target is selected, the targets and environments leave the tree.
	if in.stage != engine.StageLoad && in.final(parsePath("bundle.target")).IsSet() {
		out.Delete("targets")
		if e := in.tree.Get("environments"); !referenceForTargets(path{{Key: "environments"}}, e) {
			out.Delete("environments")
		}
	}
	// Failures at fields the output reads: E-effect, reported at the field that made them.
	for key, v := range in.memoF {
		if v.IsFail() && v.Origin == key && !isUnsupported(v.Msg) {
			d := Diag{Severity: diag.Error, Summary: v.Msg, Path: parsePath(key), ofEffect: true}
			if strings.HasPrefix(v.Msg, "failed to perform target override ") {
				// N2: Go reports the failed merge of a target without a path
				d.Path = nil
			}
			in.Diags = append(in.Diags, d)
		}
	}
	// An error of the load or of the target selection stops the later phases, as the old pipeline
	// stops; an error of a reference (the kernel) does not stop the checks of Initialize.
	in.reportAliases()
	kernel := len(in.Diags)
	in.loadChecks(out)
	// The include list becomes the files it named once the load checks pass (the typed engine does the
	// same: the checks read the entries as written).
	if !hasError(in.Diags) && out.Get("include").K == list {
		// The entries after the root's own are the ones the included files wrote; they are kept.
		files := StrList(in.includeFiles)
		if extra := out.Get("include").Elems; len(extra) > in.rootIncludes {
			files.Elems = append(files.Elems, extra[in.rootIncludes:]...)
		}
		if len(files.Elems) == 0 {
			files = Abs
		}
		out.Set("include", files)
	}
	if !in.stopped(kernel) {
		in.checkPass(out, phaseSelect)
	}
	// G5: an error of the entry steps, or of the steps before the workspace root, ends Initialize there
	selected := in.stage == engine.StageInit && !hasError(in.Diags[kernel:])
	for _, stop := range stopPoints {
		if !in.stopped(kernel) {
			in.checkPassAt(out, phasePost, stop)
		}
		if selected {
			if tree, ok := in.stopTree(out, stop); ok {
				return tree, in.Diags
			}
		}
	}
	if !in.stopped(kernel) {
		in.checkPass(out, phasePost)
	}
	if in.stage == engine.StageInit {
		in.withoutLast(out)
	}
	in.Diags = dedupe(in.Diags)
	if in.stage == engine.StageInit {
		in.nativePaths(out)
	}
	return toPlain(out), in.Diags
}

// withoutLast is G5 for an error that is at no stop point: the rules marked `stop: last` are of the
// steps after Go's last check, so after an error they have not run. Their fields are as the files
// wrote them, and they report nothing. An error of the postinit hook is the exception: the hook runs
// after those steps.
func (in *Interp) withoutLast(out *Value) {
	last := map[int]bool{}
	hook := map[int]bool{}
	for _, r := range in.rules {
		last[r.Line] = r.stop == "last"
		hook[r.Line] = strings.HasPrefix(r.header, "experimental.scripts.postinit")
	}
	failed := false
	for _, d := range in.Diags {
		if d.Severity == diag.Error && !hook[d.Rule.Line] {
			failed = true
		}
	}
	if !failed {
		return
	}
	for _, r := range in.rules {
		if r.stop != "last" {
			continue
		}
		for _, pt := range r.pats {
			for _, p := range pt.paths(out) {
				parent := out
				for _, s := range p[:len(p)-1] {
					if s.IsIdx {
						parent = parent.Elems[s.Idx]
					} else {
						parent = parent.Get(s.Key)
					}
				}
				if parent.K != mapv {
					continue
				}
				if u := in.userValue(p); u.IsSet() && !u.IsFail() {
					parent.Set(p[len(p)-1].Key, u)
				} else {
					parent.Delete(p[len(p)-1].Key)
				}
			}
		}
	}
	in.Diags = slices.DeleteFunc(in.Diags, func(d Diag) bool { return last[d.Rule.Line] })
}

// stopPoints are the stop points of Initialize in their order (G5).
var stopPoints = []string{"entry", "user", "root"}

// stopTree is the output after an error of a rule marked with the stop point stop (G5): Go ends
// Initialize at that step, so the tree is that of the target selection (from `user` on: with the
// current user, the git details and the sync section, which the steps before it wrote; at `root`: with
// the default of the workspace root), and the diagnostics are those of the selection and of the rules
// up to the stop point. ok is false when no such rule reported an error.
func (in *Interp) stopTree(out *Value, stop string) (tree any, ok bool) {
	at := map[int]string{}
	for _, r := range in.rules {
		at[r.Line] = r.stop
	}
	upTo := func(d Diag) bool {
		s, isRule := at[d.Rule.Line]
		return isRule && s != "" && slices.Index(stopPoints, s) <= slices.Index(stopPoints, stop)
	}
	failed := false
	for _, d := range in.Diags {
		if d.Severity == diag.Error && upTo(d) {
			failed = true
		}
	}
	if !failed {
		return nil, false
	}
	sub, err := newInterp(in.specSrc, in.cwd, engine.StageTarget, in.inputs, in.typed, in.given)
	if err != nil {
		return nil, false
	}
	tree, ds := sub.Output()
	if m, isMap := tree.(map[string]any); isMap {
		assignVarFlags(m, in.inputs.Vars)
	}
	if m, isMap := tree.(map[string]any); isMap && stop != "entry" {
		fields := []string{"workspace.current_user", "bundle.git", "sync"}
		if stop == "root" {
			fields = append(fields, "workspace.root_path")
		}
		for _, f := range fields {
			p := parsePath(f)
			v := out
			for _, s := range p {
				v = v.Get(s.Key)
			}
			if f == "workspace.root_path" {
				// the root as its default gives it, before "~" is written out
				v = in.resolved(p)
			}
			if !v.IsSet() {
				continue
			}
			parent := m
			for _, s := range p[:len(p)-1] {
				next, isMap := parent[s.Key].(map[string]any)
				if !isMap {
					next = map[string]any{}
					parent[s.Key] = next
				}
				parent = next
			}
			parent[p[len(p)-1].Key] = toPlain(v)
		}
	}
	for _, d := range in.Diags {
		if upTo(d) {
			ds = append(ds, d)
		}
	}
	in.Diags, in.Stop = dedupe(ds), stop
	return tree, true
}

// assignVarFlags gives the variables of a tree of the target selection the values of --var, up to the
// first assignment that fails (G5): Go makes the assignments before Initialize (Root.InitializeVariables).
func assignVarFlags(tree map[string]any, vars []string) {
	variables, _ := tree["variables"].(map[string]any)
	for _, kv := range vars {
		name, val, ok := strings.Cut(kv, "=")
		v, defined := variables[name].(map[string]any)
		if !ok || !defined || v["type"] == "complex" || v["value"] != nil {
			return
		}
		v["value"] = val
	}
}

// loadChecks runs the checks of the load phase. A check reads the values at the end of its own phase,
// and the load ends before a target is selected (Go mutator.DefaultMutators), so at a later stage
// these checks run on the tree as loaded: a run of the load stage on the same bundle gives them.
func (in *Interp) loadChecks(out *Value) {
	if in.stage == engine.StageLoad {
		in.checkPass(out, phaseLoad)
		return
	}
	sub, err := newInterp(in.specSrc, in.cwd, engine.StageLoad, in.inputs, in.typed, in.given)
	if err != nil {
		return
	}
	subOut := NewMap()
	for _, k := range sub.topKeys() {
		if v := sub.final(path{{Key: k}}); v.IsSet() && !v.IsFail() {
			subOut.Set(k, v)
		}
	}
	from := len(sub.Diags)
	sub.checkPass(subOut, phaseLoad)
	in.Diags = append(in.Diags, sub.Diags[from:]...)
	for line, n := range sub.Fired {
		// the load rules that write a value fired in this run too; only the checks are new
		if in.Fired[line] == 0 {
			in.Fired[line] = n
		}
	}
}

// stopped reports whether an error stops the phases after it: an error of a check (the diagnostics
// from index from on), or an earlier one that is not of a reference.
func (in *Interp) stopped(from int) bool {
	for i, d := range in.Diags {
		if d.Severity == diag.Error && (i >= from || (!d.ofRefs && !strings.HasPrefix(d.Summary, "reference does not exist"))) {
			return true
		}
	}
	return false
}

func (in *Interp) noteFailure(v *Value) {
	if isUnsupported(v.Msg) {
		in.Unsupported[v.Msg]++
	}
}

func isUnsupported(msg string) bool { return strings.HasPrefix(msg, unsupported) }

func hasError(ds []Diag) bool {
	for _, d := range ds {
		if d.Severity == diag.Error {
			return true
		}
	}
	return false
}

// topKeys are the top-level keys of the output: the keys the files wrote and the top-level names the
// rules name.
func (in *Interp) topKeys() []string {
	return in.childKeys(nil, in.tree)
}

// toPlain converts a value to plain data for JSON comparison: maps, lists, strings, bools, numbers.
// Absent values are omitted by the caller; a failure does not reach here.
func toPlain(v *Value) any {
	switch v.K {
	case scalar:
		return v.V
	case list:
		out := make([]any, 0, len(v.Elems))
		for _, e := range v.Elems {
			out = append(out, toPlain(e))
		}
		return out
	case mapv:
		out := make(map[string]any, len(v.Keys))
		for _, k := range v.Keys {
			switch c := v.Fields[k]; {
			case c.IsSet():
				out[k] = toPlain(c)
			case c.Null:
				out[k] = nil
			}
		}
		return out
	default:
	}
	return nil
}

// dedupe keeps the first of the diagnostics that name the same rule, path and summary. Two patterns of
// one rule can reach the same path; the diagnostic is one fact.
func dedupe(ds []Diag) []Diag {
	seen := map[string]bool{}
	out := ds[:0]
	for _, d := range ds {
		k := fmt.Sprint(d.Rule.Line, "|", d.Path.String(), "|", d.More, "|", d.Summary, "|", d.Loc, "|", d.elem)
		if seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, d)
	}
	return out
}

// Parts is the path of a diagnostic as the diagnostics of the engine name it: a string for a map key,
// an int for a list element.
func (d Diag) Parts() []any {
	return pathParts(d.Path)
}

// MoreParts are the further paths of the diagnostic, each as Parts gives the first.
func (d Diag) MoreParts() [][]any {
	out := make([][]any, 0, len(d.More))
	for _, p := range d.More {
		out = append(out, pathParts(p))
	}
	return out
}

func pathParts(p path) []any {
	out := make([]any, 0, len(p))
	for _, s := range p {
		if s.IsIdx {
			out = append(out, s.Idx)
		} else {
			out = append(out, s.Key)
		}
	}
	return out
}

// setCurrentUser writes workspace.current_user as the workspace reports the user: the SDK's JSON of
// the user (populate_current_user.go). The old pipeline sets it just before Initialize, so it is set
// at the init stage only. A section a file wrote, in the root or in a target, is not read (spec §6,
// Δ57): the check of the field reports it from the places that define it.
func (in *Interp) setCurrentUser() {
	if in.inputs.User == nil || in.loadFailed {
		return
	}
	targets := in.written(parsePath("targets"))
	for _, k := range targets.Keys {
		if ws := targets.Fields[k].Get("workspace"); ws.K == mapv {
			ws.Delete("current_user")
		}
	}
	b, err := json.Marshal(in.inputs.User)
	if err != nil {
		return
	}
	var x any
	if err := json.Unmarshal(b, &x); err != nil {
		return
	}
	ws := in.tree.Get("workspace")
	if ws.K != mapv {
		ws = NewMap()
		in.tree.Set("workspace", ws)
	}
	ws.Set("current_user", fromGo(x))
}

// emitChild stores the final value of the child at cp in out. A failure is stored too, so that its
// field reports it.
func (in *Interp) emitChild(out *Value, cp path) {
	k := cp[len(cp)-1].Key
	c := in.final(cp)
	// An explicit null is kept: it is a key of its map (targets.dev with no value is a target).
	if c.IsFail() || c.IsSet() || c.Null {
		out.Set(k, c)
	}
}

// childKeysOfAbsent are the children of a field no file wrote: the keys that rules name under it.
func (in *Interp) childKeysOfAbsent(p path) []string {
	keys := in.literalChildren(p)
	seen := map[string]bool{}
	for _, k := range keys {
		seen[k] = true
	}
	return keys
}
