package main

import (
	"bytes"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/printer"
	"go/token"
	"go/types"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
)

const (
	kindDefault = "default"
	kindRewrite = "rewrite"
	kindSet     = "set"
	kindCheck   = "check"
	kindLet     = "let"
	kindEffect  = "effect"
	kindOutput  = "output"
)

const (
	stageFinal     = ""
	stageDefaulted = "defaulted"
	stageRaw       = "raw"
)

type param struct {
	name string
	typ  string
}

// rule is a function with //spec: directives.
type rule struct {
	fn   string
	pos  token.Position
	kind string
	// file is the file the rule is in, without .go; index its position among all rules.
	file  string
	index int
	// targets of a default, a rewrite or a check: the rule applies to each; targetText is the
	// path as the directive writes it, {a, b} alternatives and all.
	targets    []string
	targetText string
	// own is the parameter that is the rule's field (ownStage: the stage it reads, for a check);
	// ownPresence the one that is whether the field is set, which runs the rule when it is not.
	own, ownStage, ownPresence string
	// result is the type of the first result; resultSource what the comment after it names, the
	// field a default, a rewrite or a set writes. returnsValue: the first result is not
	// diag.Diagnostics.
	result, resultSource string
	returnsValue         bool
	// output is the field of bundle.Bundle an output rule sets.
	output string
	params []param
	// args holds the //spec:arg directives by parameter.
	args map[string]string
	// second is the type of the second result: "", "bool", "diag.Diagnostics" or "[][]int".
	second string
	// third is the type of a third result, diag.Diagnostics after the sources of a rewrite that
	// rebuilds a list: "" otherwise.
	third string
	// inPlace: a rewrite that returns no value changes its field through a pointer to it.
	inPlace bool
	// table is the directive of a table line (reject, deprecated, unresolved): a check with no
	// function, which the generator writes for each of its fields; detail is the rest of the line.
	table  string
	detail string
	// source is the function's signature and body, for finding two rules that are the same.
	source string
	// final: a default, a rewrite or a set on resources that runs in the Final stage, after the
	// Python code, for a value the Python models must not see (//spec:final).
	final bool
	// disable lists the commands the rule does not run in (//spec:disable): those that only
	// read or remove a deployment, for checks of what they need not deploy.
	disable []string
	// sync: an effect that runs on the goroutine of the rules.
	sync bool
	// locations: how a check's diagnostics are located (//spec:locations): "exact", the locations
	// of their own path only, not of the nearest field above it that has some; "effective", only the
	// location of the value that is in effect, not those of the definitions it overrides.
	locations string
}

// candidate is a function without a kind directive: a let or an effect if a rule names it.
type candidate struct {
	fn       *ast.FuncDecl
	file     int
	comments map[int]string
}

// inferNamed makes each candidate that a rule names as a parameter, without a //spec:arg for it,
// a let or an effect, and adds it to its file's rules. A candidate with //spec: directives that no
// rule names is an error.
func inferNamed(fset *token.FileSet, perFile [][]*rule, fileNames []string, candidates map[string]candidate) error {
	var pending []*rule
	for _, fileRules := range perFile {
		pending = append(pending, fileRules...)
	}
	for len(pending) > 0 {
		r := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		for _, p := range r.params {
			c, ok := candidates[p.name]
			if !ok || r.args[p.name] != "" {
				continue
			}
			delete(candidates, p.name)
			kind := kindLet
			if res := c.fn.Type.Results; res.NumFields() == 2 && types.ExprString(res.List[len(res.List)-1].Type) == "error" {
				kind = kindEffect
			}
			nr, err := parseRule(fset, c.fn, fileNames[c.file], kind, c.comments)
			if err != nil {
				return err
			}
			perFile[c.file] = append(perFile[c.file], nr)
			pending = append(pending, nr)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(candidates)) {
		fn := candidates[name].fn
		if fn.Doc == nil {
			continue
		}
		for _, c := range fn.Doc.List {
			if strings.HasPrefix(c.Text, "//spec:") {
				return fmt.Errorf("%s: %s: //spec: directives without a kind directive, and no rule names it as a parameter", fset.Position(fn.Pos()), name)
			}
		}
	}
	return nil
}

// entry is a //spec:entry directive: a function that runs only the rules that compute what it
// names, for a command that needs those and not the rest of initialize.
type entry struct {
	name string
	pos  token.Position
	// targets are configuration paths, fields of bundle.Bundle (capitalized) and checks (by
	// function name).
	targets []string
}

func parseRules(dir string) ([]*rule, []entry, error) {
	files, err := os.ReadDir(dir)
	if err != nil {
		return nil, nil, err
	}
	fset := token.NewFileSet()
	var rules []*rule
	var entries []entry
	// perFile holds the rules of each file; candidates the functions without a kind directive,
	// which are lets or effects if a rule names them as a parameter.
	var perFile [][]*rule
	var fileNames []string
	candidates := map[string]candidate{}
	var names []string
	var parsed []*ast.File
	for _, e := range files {
		name := e.Name()
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") || name == "rules_generated.go" || name == "rules.go" {
			continue
		}
		f, err := parser.ParseFile(fset, filepath.Join(dir, name), nil, parser.ParseComments)
		if err != nil {
			return nil, nil, err
		}
		names, parsed = append(names, name), append(parsed, f)
	}
	for i, f := range parsed {
		name := names[i]
		var fileRules []*rule
		// Every //spec: comment is a table or entry line, or in the doc comment of a function.
		used := map[token.Pos]bool{}
		for _, decl := range f.Decls {
			if fn, ok := decl.(*ast.FuncDecl); ok && fn.Doc != nil {
				for _, c := range fn.Doc.List {
					used[c.Pos()] = true
				}
			}
		}
		for _, cg := range f.Comments {
			for _, c := range cg.List {
				if strings.HasPrefix(c.Text, "//spec:") && !used[c.Pos()] && !isFileDirective(c.Text) {
					return nil, nil, fmt.Errorf("%s: %s is not in the doc comment of a function", fset.Position(c.Pos()), strings.Fields(c.Text)[0])
				}
				if r, err := parseTable(fset.Position(c.Pos()), strings.TrimSuffix(name, ".go"), c.Text); r != nil || err != nil {
					if err != nil {
						return nil, nil, err
					}
					fileRules = append(fileRules, r)
					continue
				}
				rest, ok := strings.CutPrefix(c.Text, "//spec:entry ")
				if !ok {
					continue
				}
				en := entry{pos: fset.Position(c.Pos())}
				en.name, rest, _ = strings.Cut(strings.TrimSpace(rest), " ")
				for t := range strings.SplitSeq(rest, ",") {
					if t = strings.TrimSpace(t); t != "" {
						en.targets = append(en.targets, t)
					}
				}
				if len(en.targets) == 0 {
					return nil, nil, fmt.Errorf("%s: //spec:entry needs a name and what it computes", en.pos)
				}
				entries = append(entries, en)
			}
		}
		// The line comments by line: a parameter on a line of its own names what it reads in one.
		comments := map[int]string{}
		for _, cg := range f.Comments {
			for _, c := range cg.List {
				if after, ok := strings.CutPrefix(c.Text, "//"); ok {
					comments[fset.Position(c.Pos()).Line] = strings.TrimSpace(after)
				}
			}
		}
		for _, decl := range f.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Recv != nil {
				continue
			}
			r, err := parseRule(fset, fn, strings.TrimSuffix(name, ".go"), inferKind(fn), comments)
			if err != nil {
				return nil, nil, err
			}
			if r != nil {
				fileRules = append(fileRules, r)
			} else {
				candidates[fn.Name.Name] = candidate{fn: fn, file: len(perFile), comments: comments}
			}
		}
		perFile = append(perFile, fileRules)
		fileNames = append(fileNames, strings.TrimSuffix(name, ".go"))
	}
	if err := inferNamed(fset, perFile, fileNames, candidates); err != nil {
		return nil, nil, err
	}
	for _, fileRules := range perFile {
		// The rules of a file, //spec:reject lines among them, keep their order in it.
		slices.SortStableFunc(fileRules, func(a, b *rule) int { return a.pos.Offset - b.pos.Offset })
		for _, r := range fileRules {
			r.index = len(rules)
			rules = append(rules, r)
		}
	}
	// Two rules of a kind that do the same are one rule with both paths.
	same := map[string]*rule{}
	for _, r := range rules {
		if r.source == "" {
			continue
		}
		k := r.kind + " " + strings.Join(slices.Sorted(maps.Keys(r.args)), ",") + " " + r.source
		var kSb168 strings.Builder
		for _, name := range slices.Sorted(maps.Keys(r.args)) {
			kSb168.WriteString(" " + name + "=" + r.args[name])
		}
		k += kSb168.String()
		if prev := same[k]; prev != nil {
			return nil, nil, r.errorf("does the same as %s: give one rule both paths", prev.fn)
		}
		same[k] = r
	}
	return rules, entries, nil
}

// parseRule parses a function and its //spec: directives. A function without a kind directive is
// not a rule (nil), unless inferred names its kind: a let or an effect a rule names.
func parseRule(fset *token.FileSet, fn *ast.FuncDecl, file, inferred string, comments map[int]string) (*rule, error) {
	r := &rule{fn: fn.Name.Name, pos: fset.Position(fn.Pos()), file: file, args: map[string]string{}, kind: inferred}
	var src bytes.Buffer
	if err := printer.Fprint(&src, fset, &ast.FuncLit{Type: fn.Type, Body: fn.Body}); err != nil {
		return nil, err
	}
	r.source = src.String()
	var doc []*ast.Comment
	if fn.Doc != nil {
		doc = fn.Doc.List
	}
	for _, c := range doc {
		directive, ok := strings.CutPrefix(c.Text, "//spec:")
		if !ok {
			continue
		}
		kind, rest, _ := strings.Cut(directive, " ")
		rest = strings.TrimSpace(rest)
		if kind == "locations" {
			if rest != "exact" && rest != "effective" {
				return nil, r.errorf("//spec:locations takes exact or effective")
			}
			r.locations = rest
			continue
		}
		if kind == "final" {
			if rest != "" {
				return nil, r.errorf("//spec:final takes no arguments")
			}
			r.final = true
			continue
		}
		if kind == "disable" {
			for c := range strings.SplitSeq(rest, ",") {
				if c = strings.TrimSpace(c); c != "" {
					r.disable = append(r.disable, c)
				}
			}
			if len(r.disable) == 0 {
				return nil, r.errorf("//spec:disable needs the commands")
			}
			continue
		}
		if kind == kindLet || kind == kindEffect && rest == "" {
			return nil, r.errorf("//spec:%s is inferred: a function a rule names as a parameter is an effect if it returns an error, a let otherwise", kind)
		}
		if slices.Contains([]string{kindDefault, kindRewrite, kindSet, kindCheck}, kind) {
			return nil, r.errorf("//spec:%s is inferred: name the function default..., rewrite..., set... or check...; the comment of its first parameter names the field", kind)
		}
		if kind == "arg" {
			return nil, r.errorf("//spec:arg is replaced by a comment after the parameter, on a line of its own")
		}
		if !slices.Contains([]string{kindEffect, kindOutput}, kind) {
			return nil, r.errorf("unknown directive //spec:%s", kind)
		}
		if r.kind != "" {
			return nil, r.errorf("//spec:%s on a %s: its name already makes it one", kind, r.kind)
		}
		r.kind = kind
		switch kind {
		case kindCheck:
			// A check without a path reports its diagnostics as they are.
			if rest == "" {
				break
			}
			targets, err := expandAlternatives(rest)
			if err != nil {
				return nil, r.errorf("%v", err)
			}
			r.targets, r.targetText = targets, rest
		case kindDefault, kindRewrite, kindSet:
			targets, err := expandAlternatives(rest)
			if err != nil {
				return nil, r.errorf("%v", err)
			}
			r.targets, r.targetText = targets, rest
		case kindEffect:
			if rest != "sync" {
				return nil, r.errorf("//spec:effect takes sync only: an effect is named by its function")
			}
			r.sync = true
		case kindOutput:
			r.output = rest
			if r.output == "" || strings.Contains(r.output, " ") {
				return nil, r.errorf("//spec:output takes the field of bundle.Bundle it sets, and nothing else")
			}
		}
	}
	if r.kind == "" {
		return nil, nil
	}
	for _, field := range fn.Type.Params.List {
		if len(field.Names) == 0 {
			return nil, r.errorf("unnamed parameter")
		}
		for _, name := range field.Names {
			r.params = append(r.params, param{name: name.Name, typ: types.ExprString(field.Type)})
		}
		// A parameter on a line of its own names what it reads in the comment after it: a path,
		// presence(<path>), b.<Field>, env.<NAME> or updates b.<Field>. Text after that explains it.
		line := fset.Position(field.End()).Line
		comment, ok := comments[line]
		if !ok || line == fset.Position(fn.Pos()).Line {
			continue
		}
		source, rest := splitTableLine(comment)
		if source == "updates" {
			// updates b.X: the bundle field the rule changes, through a pointer to it.
			field, _ := splitTableLine(rest)
			source = "updates " + strings.TrimRight(field, ":,;")
		}
		source = strings.TrimRight(source, ":,;")
		for _, name := range field.Names {
			if _, ok := r.args[name.Name]; ok {
				return nil, r.errorf("%s has both a //spec:arg and a comment", name.Name)
			}
			r.args[name.Name] = source
		}
	}
	// hasX bool, without a comment, is the presence of what parameter x reads.
	for _, p := range r.params {
		rest, ok := strings.CutPrefix(p.name, "has")
		if !ok || rest == "" || !unicode.IsUpper(rune(rest[0])) || p.typ != "bool" || r.args[p.name] != "" {
			continue
		}
		base := strings.ToLower(rest[:1]) + rest[1:]
		if source := r.args[base]; source != "" && !strings.HasPrefix(source, "b.") && !strings.HasPrefix(source, "updates ") && !strings.HasPrefix(source, "env.") && !strings.HasPrefix(source, "presence") {
			r.args[p.name] = "presence(" + source + ")"
		}
	}
	if err := r.parseResultComments(fset, fn, comments); err != nil {
		return nil, err
	}
	if err := r.ownField(); err != nil {
		return nil, err
	}
	for name := range r.args {
		if !r.has(name) {
			return nil, r.errorf("//spec:arg names %q, which is not a parameter", name)
		}
	}
	// A parameter the body does not read is a leftover, or a switch the generator would have to know.
	used := map[string]bool{}
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		if id, ok := n.(*ast.Ident); ok {
			used[id.Name] = true
		}
		return true
	})
	for _, p := range r.params {
		if p.name != "_" && !used[p.name] {
			return nil, r.errorf("parameter %s is not used", p.name)
		}
	}
	return r, r.parseResults(fn.Type.Results)
}

// parseResultComments reads the comment after the first result, on a line of its own, and checks
// that a second bool result is named present: whether the field is set.
func (r *rule) parseResultComments(fset *token.FileSet, fn *ast.FuncDecl, comments map[int]string) error {
	res := fn.Type.Results
	if res.NumFields() == 0 {
		return nil
	}
	r.returnsValue = types.ExprString(res.List[0].Type) != "diag.Diagnostics"
	if res.Opening.IsValid() && fset.Position(res.List[0].End()).Line > fset.Position(res.Opening).Line {
		if c, ok := comments[fset.Position(res.List[0].End()).Line]; ok {
			r.resultSource, _ = splitTableLine(c)
		}
	}
	if r.kind == kindOutput || len(res.List) < 2 && res.NumFields() < 2 {
		return nil
	}
	if len(res.List) == 3 && types.ExprString(res.List[1].Type) == "[][]int" && (len(res.List[1].Names) == 0 || res.List[1].Names[0].Name != "sources") {
		return r.errorf("the second result, a [][]int, gives the old element of each new one: name it sources")
	}
	last := res.List[len(res.List)-1]
	if types.ExprString(last.Type) == "[][]int" && (len(last.Names) == 0 || last.Names[len(last.Names)-1].Name != "sources") {
		return r.errorf("the second result, a [][]int, gives the old element of each new one: name it sources")
	}
	if types.ExprString(last.Type) == "bool" && r.kind != kindCheck {
		if len(last.Names) == 0 || last.Names[len(last.Names)-1].Name != "present" {
			return r.errorf("the second result, a bool, says whether the field is set: name it present")
		}
	}
	return nil
}

// inferKind is the kind a function's name gives it: defaultX, rewriteX, setX and checkX.
func inferKind(fn *ast.FuncDecl) string {
	for _, k := range []string{kindDefault, kindRewrite, kindSet, kindCheck} {
		if rest, ok := strings.CutPrefix(fn.Name.Name, k); ok && rest != "" && unicode.IsUpper(rune(rest[0])) {
			return k
		}
	}
	return ""
}

// ownField takes the field of a default, a rewrite, a set or a check from the comment of its first
// parameter: the path there is the field, and the parameter its value (presence(<path>): whether it
// is set, which also runs the rule when it is not). A check whose first parameter names no path
// runs once.
func (r *rule) ownField() error {
	if r.table != "" || len(r.targets) > 0 || !slices.Contains([]string{kindDefault, kindRewrite, kindSet, kindCheck}, r.kind) {
		return nil
	}
	// A rule that returns a value names the field it writes in the comment of that result; a
	// parameter with the same path is the field's value before the rule, and its presence one
	// with presence or hasX.
	if r.kind != kindCheck && r.returnsValue {
		path := r.resultSource
		if !isConfigPath(path) {
			return r.errorf("a %s names the field it writes in a comment after its result, on a line of its own", r.kind)
		}
		if err := r.setTargets(path); err != nil {
			return err
		}
		for _, p := range r.params {
			switch r.args[p.name] {
			case "presence", "presence(" + path + ")":
				r.ownPresence = p.name
				delete(r.args, p.name)
			case path:
				r.own = p.name
				delete(r.args, p.name)
			}
		}
		switch {
		case r.kind == kindDefault && (r.own != "" || r.ownPresence != ""):
			return r.errorf("a default runs on an unset field: it does not read it")
		case r.kind == kindRewrite && r.ownPresence != "":
			return r.errorf("a rewrite runs on a present field only: name it set... to run it always")
		}
		return nil
	}
	if r.resultSource != "" {
		return r.errorf("only a default, a rewrite or a set names a field on its result")
	}
	// A check, and a rewrite in place, name their field in the comment of their first parameter,
	// after ctx as Go has it.
	params := r.params
	if len(params) > 0 && params[0].name == "ctx" {
		params = params[1:]
	}
	if len(params) == 0 {
		if r.kind == kindCheck {
			return nil
		}
		return r.errorf("a rewrite in place names its field in the comment of its first parameter")
	}
	first := params[0].name
	source := r.args[first]
	path, present := strings.CutPrefix(source, "presence(")
	if present {
		path = strings.TrimSuffix(path, ")")
	}
	path, stage, _ := strings.Cut(path, "@")
	if !isConfigPath(path) {
		if r.kind == kindCheck {
			return nil
		}
		return r.errorf("a rewrite in place names its field in the comment of its first parameter")
	}
	if err := r.setTargets(path); err != nil {
		return err
	}
	delete(r.args, first)
	for _, p := range params[1:] {
		switch r.args[p.name] {
		case "presence", "presence(" + source + ")":
			r.ownPresence = p.name
			delete(r.args, p.name)
		case path:
			r.own = p.name
			delete(r.args, p.name)
		}
	}
	if r.kind == kindRewrite && (present || r.ownPresence != "") {
		return r.errorf("a rewrite runs on a present field only: name it set... to run it always")
	}
	if present {
		r.ownPresence, r.ownStage = first, stage
	} else {
		r.own, r.ownStage = first, stage
	}
	return nil
}

func (r *rule) setTargets(path string) error {
	targets, err := expandAlternatives(path)
	if err != nil {
		return r.errorf("%v", err)
	}
	r.targets, r.targetText = targets, path
	return nil
}

// isConfigPath reports whether a comment's source is a path of the configuration.
func isConfigPath(path string) bool {
	return path != "" && !strings.HasPrefix(path, "b.") && !strings.HasPrefix(path, "env.") && !strings.HasPrefix(path, "presence") &&
		(strings.Contains(path, ".") || slices.Contains(topLevelFields, path))
}

// topLevelFields are the sections of the configuration that are paths of one word.
var topLevelFields = []string{"bundle", "workspace", "artifacts", "include", "permissions", "presets", "resources", "sync", "variables", "targets", "run_as", "experimental", "scripts", "environments", "python"}

func (r *rule) parseResults(results *ast.FieldList) error {
	n := results.NumFields()
	if n > 0 {
		r.result = types.ExprString(results.List[0].Type)
	}
	if r.kind == kindCheck {
		if n != 1 || types.ExprString(results.List[0].Type) != "diag.Diagnostics" {
			return r.errorf("a check returns diag.Diagnostics")
		}
		return nil
	}
	// A rewrite without a value edits the field in place; it may still report diagnostics.
	if r.kind == kindRewrite && (n == 0 || n == 1 && types.ExprString(results.List[0].Type) == "diag.Diagnostics") {
		r.inPlace = true
		if n == 1 {
			r.second = "diag.Diagnostics"
		}
		return nil
	}
	if n == 0 || n > 3 {
		return r.errorf("a rule returns a value, and optionally a bool or diag.Diagnostics")
	}
	if n == 2 {
		r.second = types.ExprString(results.List[len(results.List)-1].Type)
	}
	if n == 3 {
		// A rewrite that rebuilds a list reports diagnostics as well: (T, sources [][]int, diag.Diagnostics).
		r.second = types.ExprString(results.List[1].Type)
		r.third = types.ExprString(results.List[2].Type)
		if r.kind != kindRewrite || r.second != "[][]int" || r.third != "diag.Diagnostics" {
			return r.errorf("only a rewrite returns (T, sources [][]int, diag.Diagnostics)")
		}
		return nil
	}
	allowed := map[string][]string{
		kindDefault: {"", "bool", "diag.Diagnostics"},
		kindRewrite: {"", "bool", "diag.Diagnostics", "[][]int"},
		kindSet:     {"", "bool", "diag.Diagnostics", "[][]int"},
		kindLet:     {"", "diag.Diagnostics"},
		kindEffect:  {"error"},
		kindOutput:  {"", "bool"},
	}[r.kind]
	if !slices.Contains(allowed, r.second) {
		return r.errorf("a %s rule cannot return %s as its second result", r.kind, r.second)
	}
	return nil
}

func (r *rule) has(name string) bool {
	return slices.ContainsFunc(r.params, func(p param) bool { return p.name == name })
}

func (r *rule) errorf(format string, a ...any) error {
	return fmt.Errorf("%s: %s: %s", r.pos, r.fn, fmt.Sprintf(format, a...))
}

// expandAlternatives turns "a.{b, c}.d" into ["a.b.d", "a.c.d"].
func expandAlternatives(s string) ([]string, error) {
	if s == "" {
		return nil, errors.New("missing path")
	}
	open := strings.Index(s, "{")
	if open < 0 {
		if strings.ContainsAny(strings.ReplaceAll(s, "[*]", ""), "}[] ") {
			return nil, fmt.Errorf("unsupported path %q", s)
		}
		return []string{s}, nil
	}
	end := strings.Index(s[open:], "}")
	if end < 0 {
		return nil, fmt.Errorf("unclosed { in %q", s)
	}
	var out []string
	for alt := range strings.SplitSeq(s[open+1:open+end], ",") {
		rest, err := expandAlternatives(s[:open] + strings.TrimSpace(alt) + s[open+end+1:])
		if err != nil {
			return nil, err
		}
		out = append(out, rest...)
	}
	return out, nil
}

// The table lines: checks that the generator writes for each field, with general messages.
const (
	// tableReject: the CLI sets the field; a value in the configuration is an error.
	tableReject = "reject"
	// tableDeprecated: the field is deprecated; a value warns, with the rest of the line as detail.
	tableDeprecated = "deprecated"
	// tableUnresolved: the field is read before the variables are resolved; a ${...} in it warns.
	tableUnresolved = "unresolved"
	// tableNoref: a ${...} in the field warns, with the rest of the line as the message.
	tableNoref = "noref"
	// tableMerge: the elements of the list with the same key are merged into one; the rest of the
	// line is the key field, then "sorted" (the merged list is in the order of the keys) or
	// "lowercase" (a key is compared in lowercase, and an absent one is "default").
	tableMerge = "merge"
)

// parseTable parses a table line: //spec:<table> <paths> [detail]. It returns nil for another
// comment.
func parseTable(pos token.Position, file, text string) (*rule, error) {
	directive, rest, _ := strings.Cut(strings.TrimPrefix(text, "//spec:"), " ")
	if !strings.HasPrefix(text, "//spec:") || !slices.Contains([]string{tableReject, tableDeprecated, tableUnresolved, tableNoref, tableMerge}, directive) {
		return nil, nil
	}
	r := &rule{fn: directive, kind: kindCheck, table: directive, pos: pos, file: file, args: map[string]string{}}
	if directive == tableMerge {
		// A merge writes its list: the rules on its elements run after it.
		r.kind = kindSet
	}
	paths, message := splitTableLine(strings.TrimSpace(rest))
	switch directive {
	case tableMerge:
		words := strings.Fields(message)
		if len(words) == 0 || len(words) > 2 || len(words) == 2 && words[1] != "sorted" && words[1] != "lowercase" {
			return nil, r.errorf("//spec:merge takes a list path, its key field, and sorted or lowercase")
		}
		r.detail = message
	case tableDeprecated, tableNoref:
		if message == "" {
			return nil, r.errorf("//spec:%s needs a path and a message", directive)
		}
		r.detail = message
	default:
		if message != "" {
			return nil, r.errorf("//spec:%s takes paths only: its message is general", directive)
		}
	}
	var err error
	if r.targets, err = expandAlternatives(paths); err != nil {
		return nil, r.errorf("%v", err)
	}
	// The field is read as written: a reference there is what the line reports.
	if directive == tableUnresolved || directive == tableNoref {
		r.params = []param{{name: "raw", typ: "string"}}
		r.args["raw"] = "value@raw"
	}
	return r, nil
}

// splitTableLine splits the paths of a table line from the message after them, at the first space
// outside a {...} of alternatives.
func splitTableLine(line string) (paths, message string) {
	depth := 0
	for i, c := range line {
		switch {
		case c == '{':
			depth++
		case c == '}':
			depth--
		case c == ' ' && depth == 0:
			return line[:i], strings.TrimSpace(line[i+1:])
		}
	}
	return line, ""
}

// isFileDirective reports whether text is a directive that stands on its own line: a table line
// or an entry.
func isFileDirective(text string) bool {
	directive, _, _ := strings.Cut(strings.TrimPrefix(text, "//spec:"), " ")
	return slices.Contains([]string{tableReject, tableDeprecated, tableUnresolved, tableNoref, tableMerge, "entry"}, directive)
}
