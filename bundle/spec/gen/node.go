package main

import (
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/databricks/cli/bundle/spec/dspec"
)

// goLiteral is a spec string as a Go string literal. Spec strings have no escapes: a regex is
// written raw, so a raw Go string holds it unchanged.
func goLiteral(inner string) string {
	if !strings.Contains(inner, "`") {
		return "`" + inner + "`"
	}
	return strconv.Quote(inner)
}

// nodePath resolves a node pattern to a path. Each "*" is a map key slot and each "[*]" an element
// slot of the list before it; the slots are named in order, k0, k1, ... for keys and i0, i1, ... for
// elements, and returned in path order.
func (c *compiler) nodePath(pattern string) (*ppath, []string, error) {
	segs := strings.Split(pattern, ".")
	p := &ppath{}
	u := c.schema.Units["config.Root"]
	var slots []string
	nKeys, nElems := 0, 0
	for i, s := range segs {
		if s == "*" {
			if i == 0 || p.segs[len(p.segs)-1].field == nil || p.segs[len(p.segs)-1].field.Kind != KMap {
				return nil, nil, fmt.Errorf("%s: * is not a map key", pattern)
			}
			k := fmt.Sprintf("k%d", nKeys)
			nKeys++
			slots = append(slots, k)
			p.segs = append(p.segs, pseg{isKey: true, key: k})
			u = p.segs[len(p.segs)-2].field.Elem.Unit
			p.unit = u
			continue
		}
		name, isElems := strings.CutSuffix(s, "[*]")
		if u == nil {
			return nil, nil, fmt.Errorf("%s: %q follows a list of strings, which has no fields", pattern, name)
		}
		f := fieldByJSON(u, name)
		if f == nil {
			return nil, nil, fmt.Errorf("%s: no field %q in the slice", pattern, name)
		}
		p.segs = append(p.segs, pseg{field: f, owner: u})
		if isElems {
			if f.Kind != KList {
				return nil, nil, fmt.Errorf("%s: [*] is not on a list", pattern)
			}
			k := fmt.Sprintf("i%d", nElems)
			nElems++
			slots = append(slots, k)
			p.segs = append(p.segs, pseg{isIdx: true, key: k})
			u = nil
			if f.Elem.Kind == KObj {
				u = f.Elem.Unit
			}
			p.unit = u
			continue
		}
		if f.Kind == KObj {
			u = f.Unit
			p.unit = u
		} else {
			p.unit = nil
		}
	}
	last := p.segs[len(p.segs)-1]
	p.leaf = nil
	switch {
	case last.isIdx:
		// an element of a list of strings is a leaf; an element of a list of objects is an object
		if list := p.segs[len(p.segs)-2].field; list.Elem.Kind == KString {
			p.leaf = list.Elem
		}
	case last.field != nil && last.field.Kind != KObj:
		p.leaf = last.field
	}
	return p, slots, nil
}

// fieldTy is the Go type of a scalar field, for the rule values: the base type of the field.
func fieldTy(f *Field) string {
	switch f.Kind {
	case KString:
		return "string"
	case KBool:
		return "bool"
	case KInt:
		return "int64"
	case KFloat:
		return "float64"
	case KAny:
		return "any"
	default:
		// other kinds need no action here
	}
	return ""
}

// compileNode writes the function of one node. Its key slots are parameters, and a wildcard node
// loops over its keys in runRules.
func (c *compiler) compileNode(n *nodeRules) (out string, err error) {
	// The accessor generators panic on a shape they cannot express; report it as the node's error.
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("%v", r)
		}
	}()
	path, keys, err := c.nodePath(n.pattern)
	if err != nil {
		return "", err
	}
	fieldName := strings.Split(n.pattern, ".")
	field := fieldName[len(fieldName)-1]
	this := c.pathVal(path)
	sc := &scope{this: &this, vars: map[string]val{}, fieldName: field}
	if len(keys) > 0 {
		sc.keyArgs = keys
		sc.typ = resourceTypeOf(n.pattern)
		for _, s := range path.segs {
			if s.isKey {
				sc.key = s.key
			}
		}
		if len(path.segs) > 1 {
			parentSegs := path.segs[:len(path.segs)-1]
			sc.parent = &ppath{segs: parentSegs, unit: unitOfSegs(parentSegs)}
		}
		sc.res, sc.task = contextPaths(path, n.pattern)
	}
	curAnchors = c.anchorsOf(path)
	defer func() { curAnchors = nil }()
	var params []string
	for _, k := range keys {
		params = append(params, slotDecl(k))
	}
	params = append(params, anchorParams()...)
	// A rule the skeleton cannot compile is left out with its reason, and is then an uncovered rule
	// (uncovered.txt), so one rule does not stop the generation of the others. What the rule read
	// before it failed orders nothing.
	var code strings.Builder
	var kept []dspec.Result
	for _, r := range n.rules {
		reads, refReads, preReads, strReads := maps.Clone(c.reads), maps.Clone(c.refReads), maps.Clone(c.preReads), maps.Clone(c.strReads)
		text, err := c.compileRule(sc, r)
		if err != nil {
			c.reads, c.refReads, c.preReads, c.strReads = reads, refReads, preReads, strReads
			skipCompiled(n.pattern, r, err)
			continue
		}
		kept = append(kept, r)
		code.WriteString(text)
	}
	n.rules = kept
	var body strings.Builder
	fmt.Fprintf(&body, "// %s runs the rules of %s (spec lines", fnName(n), n.pattern)
	for _, r := range n.rules {
		fmt.Fprintf(&body, " %d", r.Rule.Line)
	}
	body.WriteString(").\n")
	fmt.Fprintf(&body, "func (s *state) %s(%s) {\n%s}\n\n", fnName(n), strings.Join(params, ", "), code.String())
	return body.String(), nil
}

// skipCompiled takes a rule that failed to compile for a pattern out of the compiled rules and
// prints why.
func skipCompiled(pattern string, r dspec.Result, err error) {
	fmt.Printf("not compiled: spec line %d for %s: %v\n", r.Rule.Line, pattern, err)
	pats := slices.DeleteFunc(compiledPatterns[r.Rule.Line], func(p string) bool { return p == pattern })
	compiledPatterns[r.Rule.Line] = pats
	if len(pats) == 0 {
		delete(compiledPatterns, r.Rule.Line)
		delete(compiledLines, r.Rule.Line)
	}
}

// unitOfSegs is the struct a path of segments ends at: the element of a map when the last segment
// is a key, else the object of the last field.
func unitOfSegs(segs []pseg) *Unit {
	last := segs[len(segs)-1]
	if last.isKey || last.isIdx {
		return segs[len(segs)-2].field.Elem.Unit
	}
	return last.field.Unit
}

// resourceTypeOf is the resource type of a pattern under resources, for the "group" name.
func resourceTypeOf(pattern string) string {
	parts := strings.Split(pattern, ".")
	if len(parts) >= 2 && parts[0] == "resources" {
		return parts[1]
	}
	return ""
}

// pathVal is a path as a value.
func (c *compiler) pathVal(p *ppath) val {
	v := val{path: p}
	if p.leaf != nil {
		v.ty = fieldTy(p.leaf)
	}
	return v
}

// compileRule is one rule of a node, by kind.
func (c *compiler) compileRule(sc *scope, r dspec.Result) (out string, err error) {
	defer func() {
		if rec := recover(); rec != nil {
			err = fmt.Errorf("%q: %v", strings.TrimSpace(r.Rule.Text), rec)
		}
	}()
	text := r.Rule.Text
	c.severalNodes = strings.Contains(r.Rule.Field, "{")
	if strings.Contains(text, "merge(value,") && r.Rule.Kind == "input" {
		// the target merge is an input; a rewrite that merges pairs into a map is compiled below
		return c.mergeRule(sc, r)
	}
	body, guard, at, sev, msg, err := splitRuleAt(r.Rule.Kind, text)
	if err != nil {
		return "", err
	}
	head := fmt.Sprintf("\t// spec line %d: %s\n", r.Rule.Line, strings.ReplaceAll(strings.Split(text, "\n")[0], "\n", " "))
	var g string
	if guard != "" {
		gv, err := c.parseAndEval(guard, sc)
		if err != nil {
			return "", fmt.Errorf("guard: %w", err)
		}
		g = c.truthy(gv)
	}
	wrap := func(s string) string {
		if g == "" {
			return s
		}
		return fmt.Sprintf("\tif %s {\n%s\t}\n", g, indent(s))
	}
	kind := r.Rule.Kind
	if e, err := dspec.ParseExpr(body, c.known); kind == "rewrite" && err == nil {
		if _, isMap := e.(*dspec.MapLit); isMap {
			// a rewrite whose value is an object literal writes the object key by key, as a managed object is
			// written, and reports nothing (Go annotate_jobs.go replaces the block of a file silently)
			kind = "managed"
		}
	}
	switch kind {
	case "managed":
		// a managed value replaces a user value: E-managed (or W, with the CLI value kept) when one is set
		var sets string
		e, err := dspec.ParseExpr(body, c.known)
		if err != nil {
			return "", err
		}
		if ml, isMap := e.(*dspec.MapLit); isMap {
			// a managed object: each key is written with its own value, as the CLI sets it (Go annotate_jobs.go).
			// The object is created when it is absent: a setter does not create its parent.
			alloc, err := c.objectLiteral(sc, &dspec.MapLit{})
			if err != nil {
				return "", err
			}
			sets = fmt.Sprintf("if !%s {\n%s}\n", c.presentExpr(sc), indent(alloc))
			var setsBuf strings.Builder
			for i, k := range ml.Keys {
				child, err := c.childScope(sc, k)
				if err != nil {
					return "", err
				}
				v, err := c.eval(ml.Vals[i], child)
				if err != nil {
					return "", err
				}
				setsBuf.WriteString(c.setStmt(child, v) + c.resolveStmt(child))
			}
			sets += setsBuf.String()
		} else {
			v, err := c.eval(e, sc)
			if err != nil {
				return "", err
			}
			sets = c.setStmt(sc, v) + c.resolveStmt(sc)
		}
		if sev != 0 {
			if msg == "" {
				msg = fmt.Sprintf("spec line %d", r.Rule.Line)
			}
			userSet, err := c.parseAndEval("is_present(value@userconfig)", sc)
			if err != nil {
				return "", err
			}
			m, err := c.msgExpr(msg, sc)
			if err != nil {
				return "", err
			}
			detail, err := c.detailStmt(r.Rule, sc)
			if err != nil {
				return "", err
			}
			if detail != "" {
				detail = "\t" + detail
			}
			sets = fmt.Sprintf("if %s {\n\ts.report(%s, %s, %s, Pos{}, %s)\n%s}\n", c.truthy(userSet), ruleLit(r.Rule), severityGo(sev), m, c.pathParts(sc), detail) + sets
		}
		return head + wrap(sets), nil
	case "fill":
		// fill of a struct: the keys of the map are added when the struct exists and the key is absent
		// (spec §0 fill; the parent is not created). Only a map literal over an object is compiled.
		e, err := dspec.ParseExpr(body, c.known)
		if err != nil {
			return "", err
		}
		ml, isMap := e.(*dspec.MapLit)
		if isMap && sc.this.path.leaf != nil && sc.this.path.leaf.Kind == KMap {
			// a map of scalars: the literal keys that are absent are added (map_scalar.go)
			fill, err := c.fillScalarMap(sc, ml)
			if err != nil {
				return "", err
			}
			return head + wrap(fill), nil
		}
		if !isMap && sc.this.path.segs[len(sc.this.path.segs)-1].field.Kind == KList {
			// a fill of pairs into a keyed list: a pair whose key is absent is appended (list_pairs.go)
			sink, err := c.keyedListSink(sc)
			if err != nil {
				return "", err
			}
			fill, err := c.pairStream(e, sc, sink)
			if err != nil {
				return "", err
			}
			return head + wrap(fill), nil
		}
		if !isMap && sc.this.path.leaf != nil && sc.this.path.leaf.Kind == KMap {
			// a fill from a stream of pairs (cloud_tags): each pair whose key is absent is added (fill_pairs.go)
			sink, err := c.scalarMapSink(sc)
			if err != nil {
				return "", err
			}
			fill, err := c.pairStream(e, sc, sink)
			if err != nil {
				return "", err
			}
			return head + wrap(fill), nil
		}
		if !isMap || sc.this.path.unit == nil {
			return "", errors.New("fill is compiled for a map literal over a struct only")
		}
		var sets string
		var setsBuf strings.Builder
		for i, k := range ml.Keys {
			child, err := c.childScope(sc, k)
			if err != nil {
				return "", err
			}
			v, err := c.eval(ml.Vals[i], child)
			if err != nil {
				return "", err
			}
			fmt.Fprintf(&setsBuf, "if !%s {\n%s}\n", c.presentExpr(child), indent(c.setStmt(child, v)+c.resolveStmt(child)))
		}
		sets += setsBuf.String()
		return head + wrap(fmt.Sprintf("if %s {\n%s}\n", c.presentExpr(sc), indent(sets))), nil
	case "input", "rewrite":
		if e, err := dspec.ParseExpr(body, c.known); err == nil && sc.this.path != nil && sc.this.path.leaf != nil && sc.this.path.leaf.Kind == KMap && isMergeInto(e) {
			// a map of scalars merged with pairs: the entries are written in place (fill_pairs.go)
			merged, err := c.mergeStmts(e, sc)
			if err != nil {
				return "", err
			}
			return head + wrap(merged), nil
		}
		v, err := c.parseAndEval(body, sc)
		if err != nil {
			return "", err
		}
		if r.Rule.Kind == "rewrite" && len(sc.this.path.keyArgs()) == 0 && listWithMetas(sc.this.path) {
			head += savePreMark(sc.this.path.shape())
		}
		c.inputSet = r.Rule.Kind == "input"
		set := c.setStmt(sc, v)
		c.inputSet = false
		if p := sc.this.path; r.Rule.Kind == "rewrite" && g == "" && p != nil && p.leaf != nil && (p.leaf.Kind == KInt || p.leaf.Kind == KBool || p.leaf.Kind == KFloat) {
			// A rewrite does not apply to a field of a type other than string whose value is still one
			// whole reference (spec §0): the typed field holds a zero there. A guarded rewrite tests the
			// value it reads; one without a guard is skipped by the meta of the field.
			meta, err := c.fieldMetaOf(p)
			if err != nil {
				return "", err
			}
			set = fmt.Sprintf("if !s.%s(%s).hasRef() {\n%s}\n", meta, strings.Join(p.keyArgs(), ", "), indent(set))
		}
		return head + wrap(set+c.resolveStmt(sc)), nil
	case "default":
		e, err := dspec.ParseExpr(body, c.known)
		if err != nil {
			return "", err
		}
		if ml, isMap := e.(*dspec.MapLit); isMap && sc.this.path.leaf != nil && sc.this.path.leaf.Kind == KMap {
			// a map of structs: {k: {}} adds each key with an empty struct
			obj, err := c.objectMapDefault(sc, ml)
			if err != nil {
				return "", err
			}
			// a map has no presence of its own: the default applies to a map with no keys (the rule's guard)
			return head + wrap(fmt.Sprintf("if len(%s(%s).V) == 0 {\n%s}\n", c.keysFunc(sc.this.path), strings.Join(sc.this.path.keyArgs(), ", "), indent(obj))), nil
		}
		if ml, isMap := e.(*dspec.MapLit); isMap {
			// a struct default: {k: v} is the struct with those fields set
			obj, err := c.objectLiteral(sc, ml)
			if err != nil {
				return "", err
			}
			return head + wrap(fmt.Sprintf("if !%s {\n%s}\n", c.presentExpr(sc), indent(obj))), nil
		}
		v, err := c.eval(e, sc)
		if err != nil {
			return "", err
		}
		c.defaultSet = true
		set := c.setStmt(sc, v) + c.resolveStmt(sc)
		c.defaultSet = false
		cond := "!" + c.presentExpr(sc)
		// An optional string that a rule left empty is not there for a default: Go's defaults test the
		// key of the dynamic value, which an empty string of the typed struct does not make (the name
		// of a job with no name and no prefix gets "Untitled"). An empty string a file wrote is there.
		if p := sc.this.path; p.leaf != nil && p.leaf.Kind == KString && p.leaf.OmitEmpty && !p.user && !p.pre {
			written := *p
			written.user = true
			cond = fmt.Sprintf("(!%[1]s.Ok || (%[1]s.V == \"\" && !%[2]s.Ok))", c.getterCall(p), c.getterCall(&written))
		}
		return head + wrap(fmt.Sprintf("if %s {\n%s}\n", cond, indent(set))), nil
	case "drop":
		return head + wrap(c.clearStmt(sc)), nil
	case "check":
		v, err := c.parseAndEval(body, sc)
		if err != nil {
			return "", err
		}
		if sev == 0 {
			return "", errors.New("check without a severity")
		}
		sevName := severityGo(sev)
		if msg == "" {
			msg = fmt.Sprintf("spec line %d", r.Rule.Line)
		}
		m, err := c.msgExpr(msg, sc)
		if err != nil {
			return "", err
		}
		cond := "!" + c.truthy(v)
		// deferred: skip: a value that still holds a reference is not known now, so its check is
		// left to plan time. A value without one is checked here.
		if isDeferredSkip(r.Rule.Text) && sc.this != nil && sc.this.path != nil && sc.this.path.leaf != nil && sc.this.path.leaf.Kind == KString {
			cond = fmt.Sprintf("!rt.HasRefText(%s.V) && %s", c.getterCall(sc.this.path), cond)
		}
		parts := c.pathParts(sc)
		if at != "" {
			if parts, err = atParts(at); err != nil {
				return "", err
			}
		}
		detail, err := c.detailStmt(r.Rule, sc)
		if err != nil {
			return "", err
		}
		if detail != "" {
			detail = "\t\t" + detail
		}
		fail := fmt.Sprintf("\tif %s {\n\t\ts.report(%s, %s, %s, Pos{}, %s)\n%s\t}\n", cond, ruleLit(r.Rule), sevName, m, parts, detail)
		return head + wrap(fail), nil
	}
	return "", fmt.Errorf("kind %s is not in the slice", r.Rule.Kind)
}

// msgExpr is the Go string expression of a message: its literal text, with each {expr} hole replaced by
// the text of the value of that expression in the rule's scope (Go's fmt text for the same value).
func (c *compiler) msgExpr(msg string, sc *scope) (string, error) {
	parts, exprs, err := dspec.Template(msg)
	if err != nil {
		return "", err
	}
	if len(exprs) == 0 {
		return msgText(msg), nil
	}
	var pieces []string
	for i, part := range parts {
		if part != "" {
			pieces = append(pieces, msgText(part))
		}
		if i == len(exprs) {
			break
		}
		if text, ok := c.constHole(exprs[i], sc); ok {
			pieces = append(pieces, msgText(text))
			continue
		}
		v, err := c.parseAndEval(exprs[i], sc)
		if err != nil {
			return "", fmt.Errorf("message hole {%s}: %w", exprs[i], err)
		}
		if v.path == nil && v.opt == "" {
			return "", fmt.Errorf("message hole {%s} is not a scalar", exprs[i])
		}
		pieces = append(pieces, fmt.Sprintf("rt.Text(%s).V", c.opt(v)))
	}
	return strings.Join(pieces, " + "), nil
}

// constHoleRE is a hole that reads an entry of a let by a segment of the node's own path.
var constHoleRE = regexp.MustCompile(`^(\w+)\[segments\(field\)\[(\d+)\]\]$`)

// constEntryRE is one entry of a map literal of strings.
var constEntryRE = regexp.MustCompile(`(\w+):\s*"([^"]*)"`)

// constHole is the text of a hole that is known when the rule is compiled: an entry of a let that
// is a map literal of strings, named by a segment of the path of a node without keys (the name of
// the variable an auth field is read from, in the detail of its rule).
func (c *compiler) constHole(expr string, sc *scope) (string, bool) {
	m := constHoleRE.FindStringSubmatch(strings.TrimSpace(expr))
	if m == nil || sc.this == nil || sc.this.path == nil {
		return "", false
	}
	def, ok := c.lets[m[1]]
	segs := strings.Split(sc.this.path.shape(), ".")
	n, _ := strconv.Atoi(m[2])
	if !ok || n >= len(segs) || strings.ContainsAny(segs[n], "*[") || !strings.HasPrefix(strings.TrimSpace(def.Expr), "{") {
		return "", false
	}
	for _, e := range constEntryRE.FindAllStringSubmatch(def.Expr, -1) {
		if e[1] == segs[n] {
			return e[2], true
		}
	}
	return "", false
}

// msgText is the Go string of the literal text of a message: `\n` in the spec is a newline (LANG.md),
// since a rule is written on one line.
func msgText(text string) string {
	text = strings.ReplaceAll(text, `\n`, "\n")
	text = strings.ReplaceAll(text, `\{`, "{")
	return fmt.Sprintf("%q", strings.ReplaceAll(text, `\}`, "}"))
}

// ruleLit is the engine.Rule of a spec rule: its line and its Δ marker, the id of its diagnostics.
func ruleLit(r dspec.Rule) string {
	return "Rule" + ruleFields(r)
}

// ruleFields are the fields of the engine's Rule for a spec rule, as a composite literal without its
// type.
func ruleFields(r dspec.Rule) string {
	notes := ""
	if dspec.NoPath(r.Text) {
		notes += ", NoPath: true"
	}
	if dspec.NoLocation(r.Text) {
		notes += ", NoLocation: true"
	}
	if stop := dspec.Stop(r.Text); stop != "" {
		notes += ", Stop: Stop" + strings.ToUpper(stop[:1]) + stop[1:]
	}
	return fmt.Sprintf("{Line: %d, Marker: %q%s}", r.Line, dspec.Marker(r.Text), notes)
}

// stepRuleFields are the fields of a rule a step reports with: those of ruleFields and the text of
// the detail clause, which report gives the diagnostic when it has no hole. A generated rule
// evaluates its detail itself (detailStmt).
func stepRuleFields(r dspec.Rule) string {
	f := ruleFields(r)
	if d := dspec.Detail(r.Text); d != "" {
		// the holes of the detail stand between NUL bytes: Rule.detail fills them
		parts, exprs, err := dspec.Template(d)
		if err != nil {
			panic(fmt.Sprintf("line %d: detail: %v", r.Line, err))
		}
		var text strings.Builder
		for i, part := range parts {
			part = strings.ReplaceAll(part, `\n`, "\n")
			part = strings.ReplaceAll(part, `\{`, "{")
			text.WriteString(strings.ReplaceAll(part, `\}`, "}"))
			if i < len(exprs) {
				text.WriteString("\x00" + strings.TrimSpace(exprs[i]) + "\x00")
			}
		}
		f = strings.TrimSuffix(f, "}") + fmt.Sprintf(", Detail: %q}", text.String())
	}
	return f
}

// detailStmt is the statement that gives the diagnostic just reported the detail of the rule's
// detail clause, or "" when the rule has none.
func (c *compiler) detailStmt(r dspec.Rule, sc *scope) (string, error) {
	d := dspec.Detail(r.Text)
	if d == "" {
		return "", nil
	}
	e, err := c.msgExpr(d, sc)
	if err != nil {
		return "", fmt.Errorf("detail: %w", err)
	}
	return fmt.Sprintf("s.detail(%s)\n", e), nil
}

// severityGo is the diagnostic severity of a spec severity letter. R is a recommendation: Go's production
// target checks use diag.Recommendation (validate_target_mode.go:160).
func severityGo(sev byte) string {
	return map[byte]string{'E': "diag.Error", 'W': "diag.Warning", 'R': "diag.Recommendation"}[sev]
}

// indent adds a tab to every line of a statement block.
func indent(s string) string {
	var sb strings.Builder
	for _, l := range strings.SplitAfter(s, "\n") {
		if l != "" {
			sb.WriteString("\t" + l)
		}
	}
	return sb.String()
}

// splitRule separates a rule into its expression, guard, severity and message. Annotations are
// removed the way the classifier removes them, so both read the same expression.
func splitRule(kind, text string) (body, guard string, sev byte, msg string, err error) {
	body, guard, _, sev, msg, err = splitRuleAt(kind, text)
	return body, guard, sev, msg, err
}

// atParts is the path a check with an at clause is reported at, as the arguments of report: the
// clause is the empty list (the check has no path, as Go reports some errors) or one path as text.
// A clause that computes its paths is not in the slice.
func atParts(at string) (string, error) {
	if strings.ReplaceAll(at, " ", "") == "[]" {
		return "", nil
	}
	path, err := strconv.Unquote(at)
	if err != nil || path == "" || strings.ContainsAny(path, "[]*") {
		return "", fmt.Errorf("the at clause %s is not in the slice", at)
	}
	var parts []string
	for name := range strings.SplitSeq(path, ".") {
		parts = append(parts, strconv.Quote(name))
	}
	return strings.Join(parts, ", "), nil
}

// splitRuleAt is splitRule with the at clause of a check (LANG.md "Rule forms"), "" when it has none.
func splitRuleAt(kind, text string) (body, guard, at string, sev byte, msg string, err error) {
	var clean []string
	for l := range strings.SplitSeq(text, "\n") {
		if s, m := dspec.Severity(l); s != 0 {
			sev, msg = s, m
		}
		clean = append(clean, dspec.SplitTail(l))
	}
	joined := strings.TrimSpace(strings.Join(clean, " "))
	joined, at = dspec.SplitAt(kind, joined)
	// a rule without an expression (drop) starts with its guard
	if rest, ok := strings.CutPrefix(joined, "when "); ok {
		return "", strings.TrimSpace(rest), at, sev, msg, nil
	}
	if i := strings.Index(joined, " when "); i >= 0 {
		guard = strings.TrimSpace(joined[i+len(" when "):])
		joined = strings.TrimSpace(joined[:i])
	}
	return joined, guard, at, sev, msg, nil
}

func (c *compiler) parseAndEval(src string, sc *scope) (val, error) {
	e, err := dspec.ParseExpr(src, c.known)
	if err != nil {
		return val{}, fmt.Errorf("%q: %w", src, err)
	}
	return c.eval(e, sc)
}

// presentExpr is the Go bool that this node's value is set: a leaf's getter, or an object's presence.
func (c *compiler) presentExpr(sc *scope) string {
	p := sc.this.path
	if p.leaf == nil {
		return c.hasFunc(p) + "(" + strings.Join(p.keyArgs(), ", ") + ")"
	}
	return c.getterCall(p) + ".Ok"
}

// objectLiteral writes a struct default {k: v}: a new struct with those fields set, and its meta
// with those fields written. Only literal values are in the slice.
func (c *compiler) objectLiteral(sc *scope, ml *dspec.MapLit) (string, error) {
	p := sc.this.path
	if p.unit == nil || p.leaf != nil {
		return "", errors.New("a struct literal default needs an object field")
	}
	var fields, metaSets []string
	for i, k := range ml.Keys {
		f := fieldByJSON(p.unit, k)
		if f == nil || f.Kind == KObj || f.Kind == KList || f.Kind == KMap || f.Ptr {
			return "", fmt.Errorf("%s has no plain field %q in the slice", p.unit.Name, k)
		}
		lit, ok := ml.Vals[i].(*dspec.Lit)
		if !ok {
			return "", errors.New("a struct literal value must be a literal")
		}
		goVal := lit.Text
		if lit.Kind == dspec.LitStr {
			goVal = goLiteral(lit.Text[1 : len(lit.Text)-1])
		}
		fields = append(fields, fmt.Sprintf("%s: %s(%s)", f.Access, valType(f), goVal))
		metaSets = append(metaSets, fmt.Sprintf("mm.F[%s] = metaSet", c.emit.constName(p.unit, f)))
	}
	return fmt.Sprintf("obj := &%s{%s}\nmm := &%sMeta{Self: metaSet}\n%s\n%s(%s, obj, mm)\n",
		p.unit.GoType, strings.Join(fields, ", "), c.ident(p.unit), strings.Join(metaSets, "\n"), c.setObjFunc(p), strings.Join(p.keyArgs(), ", ")), nil
}

// childScope is the scope of field key of the object (or map entry) of sc: the same node, with the
// path extended by the field.
func (c *compiler) childScope(sc *scope, key string) (*scope, error) {
	p := sc.this.path
	if p.unit == nil {
		return nil, fmt.Errorf("%s has no fields: a map literal needs an object", key)
	}
	f := fieldByJSON(p.unit, key)
	if f == nil {
		return nil, fmt.Errorf("no field %q in the slice", key)
	}
	np := &ppath{segs: append(append([]pseg{}, p.segs...), pseg{field: f, owner: p.unit})}
	if f.Kind == KObj {
		np.unit = f.Unit
	} else {
		np.leaf = f
	}
	child := *sc
	this := c.pathVal(np)
	child.this = &this
	return &child, nil
}

// objectMapDefault writes a default of a root map of structs, {k: {}, ...}: each key is added with an
// empty struct, and its meta marks the entry as written. Only empty struct literals of a root map
// are in the slice; the map is written directly, since a setter cannot end at a map entry.
func (c *compiler) objectMapDefault(sc *scope, ml *dspec.MapLit) (string, error) {
	p := sc.this.path
	elem := p.leaf.Elem
	if len(p.segs) != 1 || elem == nil || elem.Unit == nil || !elem.Ptr {
		return "", errors.New("a map literal default needs a root map of struct pointers")
	}
	f := p.segs[0].field
	typ := elem.Unit.GoType
	metaType := c.ident(elem.Unit) + "Meta"
	var sb strings.Builder
	sb.WriteString(c.touch(p) + "\n")
	fmt.Fprintf(&sb, "if s.cfg.%s == nil {\n\ts.cfg.%s = map[string]*%s{}\n}\n", f.Access, f.Access, typ)
	fmt.Fprintf(&sb, "if s.root.%sMeta == nil {\n\ts.root.%sMeta = map[string]*%s{}\n}\n", f.Name, f.Name, metaType)
	for i, k := range ml.Keys {
		v, ok := ml.Vals[i].(*dspec.MapLit)
		if !ok || len(v.Keys) > 0 {
			return "", errors.New("a map literal default takes only empty struct values in the slice")
		}
		fmt.Fprintf(&sb, "s.cfg.%s[%s] = &%s{}\ns.root.%sMeta[%s] = &%s{Self: metaSet}\n",
			f.Access, goLiteral(k), typ, f.Name, goLiteral(k), metaType)
	}
	return sb.String(), nil
}

// pathParts are the path arguments of a diagnostic: the node's dotted path, with key values.
func (c *compiler) pathParts(sc *scope) string {
	var parts []string
	for _, s := range sc.this.path.segs {
		switch {
		case s.isKey:
			parts = append(parts, fmt.Sprintf("keyText(%s)", s.key))
		case s.isIdx:
			parts = append(parts, s.key)
		default:
			parts = append(parts, strconv.Quote(s.field.JSON))
		}
	}
	return strings.Join(parts, ", ")
}

// setStmt writes v into this node's path.
func (c *compiler) setStmt(sc *scope, v val) string {
	p := sc.this.path
	return fmt.Sprintf("%s(%s)\n", c.setFunc(p), argList(append(p.keyArgs(), c.convFor(p, v))...))
}

// convFor is v as the Opt the setter takes.
func (c *compiler) convFor(p *ppath, v val) string {
	if v.null {
		return "rt.Opt[" + goBase(p) + "]{}"
	}
	if v.path != nil {
		return c.getterCall(v.path)
	}
	if v.ty == "any" && fieldTy(p.leaf) != "any" {
		return fmt.Sprintf("rt.ToType[%s](%s)", goBase(p), v.opt)
	}
	if p.leaf != nil && p.leaf.Kind == KAny && v.ty != "any" {
		return fmt.Sprintf("rt.ToAny(%s)", v.opt)
	}
	return v.opt
}

// goBase is the Go base type of a leaf path, which the setters and getters use.
func goBase(p *ppath) string {
	if listWithMetas(p) {
		return "[]string"
	}
	if p.leaf == nil {
		return "any"
	}
	return fieldTy(p.leaf)
}

// clearStmt removes the value of this node's path.
func (c *compiler) clearStmt(sc *scope) string {
	p := sc.this.path
	if last := p.segs[len(p.segs)-1]; p.leaf == nil && last.field != nil && last.field.Kind == KObj {
		return fmt.Sprintf("%s(%s)\n", c.dropObjFunc(p), argList(p.keyArgs()...))
	}
	return fmt.Sprintf("%s(%s)\n", c.setFunc(p), argList(append(p.keyArgs(), "rt.Opt["+goBase(p)+"]{}")...))
}

// mergeRule is input merge(., tgt[key]): the selected target's struct for this field is merged into
// the root's, with the root's values as the earlier ones (spec §4). The target is found by the
// selected name, bundle.target, which the rule reads, so the merge runs after that node.
func (c *compiler) mergeRule(sc *scope, r dspec.Result) (string, error) {
	dst := sc.this.path
	if dst.leaf != nil || dst.unit == nil || len(dst.segs) != 1 {
		return "", errors.New("merge is only compiled for a top-level object")
	}
	root := c.schema.Units["config.Root"]
	targets := fieldByJSON(root, "targets")
	target := c.targetByName()
	src := &ppath{segs: []pseg{{field: targets, owner: root}, {isKey: true, key: target}}, unit: targets.Elem.Unit}
	field := fieldByJSON(targets.Elem.Unit, sc.fieldName)
	if field == nil || field.Kind != KObj {
		return "", fmt.Errorf("target field %s is not an object in the slice", sc.fieldName)
	}
	src.segs = append(src.segs, pseg{field: field, owner: targets.Elem.Unit})
	src.unit = field.Unit
	var sb strings.Builder
	fmt.Fprintf(&sb, "\t// spec line %d: merge with the selected target\n", r.Rule.Line)
	c.reads[src.shape()] = true
	fmt.Fprintf(&sb, "\tif st, sm := %s(%s); st != nil && sm != nil {\n", c.refFunc(src), strings.Join(src.keyArgs(), ", "))
	fmt.Fprintf(&sb, "\t\tdt, dm := %s(%s)\n", c.refFunc(dst), strings.Join(dst.keyArgs(), ", "))
	fmt.Fprintf(&sb, "\t\tmergeTyped(s.meta, dt, dm, st, sm)\n\t\t%s\n\t}\n", c.touch(dst))
	return sb.String(), nil
}

// targetByName is the selected target's name as an Opt: the value of bundle.target.
func (c *compiler) targetByName() string {
	root := c.schema.Units["config.Root"]
	bundle := fieldByJSON(root, "bundle")
	tgt := fieldByJSON(bundle.Unit, "target")
	p := &ppath{segs: []pseg{{field: bundle, owner: root}, {field: tgt, owner: bundle.Unit}}, leaf: tgt, unit: nil}
	return c.getterCall(p)
}

// argList joins Go arguments, skipping none: a path without keys has no key arguments.
func argList(args ...string) string {
	var out []string
	for _, a := range args {
		if a != "" {
			out = append(out, a)
		}
	}
	return strings.Join(out, ", ")
}

// resolveStmt resolves the ${...} references of a string leaf after it is written (spec X4: a
// default is resolved before its rewrite runs). Other paths have no references to resolve.
func (c *compiler) resolveStmt(sc *scope) string {
	p := sc.this.path
	if p.leaf == nil || p.leaf.Kind != KString {
		return ""
	}
	// A reference is read by name, not by a path in the code: the node depends on the values a
	// reference can name (the variables, and the bundle, workspace and presets), so it runs after them.
	c.refReads["variables.*.value"] = true
	for _, root := range []string{"bundle", "workspace", "presets"} {
		c.refReads[root] = true
	}
	return fmt.Sprintf("\t%s(%s)\n", c.resolveFunc(p), argList(p.keyArgs()...))
}
