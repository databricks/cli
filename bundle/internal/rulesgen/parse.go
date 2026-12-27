package main

import (
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"os"
	"path/filepath"
	"slices"
	"strings"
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
	// groups are the groups the rule is in: those of the //spec:group line above it in its file,
	// or one named after the file.
	groups []string
	// targets of a default, a rewrite or a check: the rule applies to each.
	targets []string
	// output is the field of bundle.Bundle an output rule sets.
	output string
	params []param
	// args holds the //spec:arg directives by parameter.
	args map[string]string
	// second is the type of the second result: "", "bool" or "diag.Diagnostics".
	second string
	// sync: an effect that runs on the goroutine of the rules.
	sync bool
	// exact: the diagnostics get the locations of their own path only, not of the nearest field
	// above it that has some (//spec:locations exact).
	exact bool
}

// sequence is the //spec:sequence directive: the groups in the order initialize runs them.
type sequence []string

// groupMarker is a //spec:group line: the rules below it, up to the next one, are in those groups.
type groupMarker struct {
	pos   token.Pos
	names []string
}

func parseRules(dir string) ([]*rule, sequence, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, nil, err
	}
	fset := token.NewFileSet()
	var rules []*rule
	var seq sequence
	for _, e := range entries {
		name := e.Name()
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") || name == "rules_generated.go" {
			continue
		}
		f, err := parser.ParseFile(fset, filepath.Join(dir, name), nil, parser.ParseComments)
		if err != nil {
			return nil, nil, err
		}
		var markers []groupMarker
		for _, cg := range f.Comments {
			for _, c := range cg.List {
				if rest, ok := strings.CutPrefix(c.Text, "//spec:sequence "); ok {
					for name := range strings.SplitSeq(rest, ",") {
						seq = append(seq, strings.TrimSpace(name))
					}
					continue
				}
				rest, ok := strings.CutPrefix(c.Text, "//spec:group ")
				if !ok {
					continue
				}
				m := groupMarker{pos: c.Pos()}
				for name := range strings.SplitSeq(rest, ",") {
					m.names = append(m.names, strings.TrimSpace(name))
				}
				markers = append(markers, m)
			}
		}
		for _, decl := range f.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Doc == nil || fn.Recv != nil {
				continue
			}
			r, err := parseRule(fset, fn, strings.TrimSuffix(name, ".go"))
			if err != nil {
				return nil, nil, err
			}
			if r != nil {
				r.index = len(rules)
				r.groups = []string{goName(r.file)}
				for _, m := range markers {
					if m.pos < fn.Pos() {
						r.groups = m.names
					}
				}
				rules = append(rules, r)
			}
		}
	}
	return rules, seq, nil
}

func parseRule(fset *token.FileSet, fn *ast.FuncDecl, file string) (*rule, error) {
	r := &rule{fn: fn.Name.Name, pos: fset.Position(fn.Pos()), file: file, args: map[string]string{}}
	for _, c := range fn.Doc.List {
		directive, ok := strings.CutPrefix(c.Text, "//spec:")
		if !ok {
			continue
		}
		kind, rest, _ := strings.Cut(directive, " ")
		rest = strings.TrimSpace(rest)
		if kind == "locations" {
			if rest != "exact" {
				return nil, r.errorf("//spec:locations takes exact")
			}
			r.exact = true
			continue
		}
		if kind == "arg" {
			name, p, ok := strings.Cut(rest, " ")
			if !ok {
				return nil, r.errorf("//spec:arg needs a parameter and a path")
			}
			if _, ok := r.args[name]; ok {
				return nil, r.errorf("two //spec:arg for %s", name)
			}
			r.args[name] = strings.TrimSpace(p)
			continue
		}
		if !slices.Contains([]string{kindDefault, kindRewrite, kindSet, kindCheck, kindLet, kindEffect, kindOutput}, kind) {
			return nil, r.errorf("unknown directive //spec:%s", kind)
		}
		if r.kind != "" {
			return nil, r.errorf("more than one kind directive")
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
			r.targets = targets
		case kindDefault, kindRewrite, kindSet:
			targets, err := expandAlternatives(rest)
			if err != nil {
				return nil, r.errorf("%v", err)
			}
			r.targets = targets
		case kindLet, kindEffect:
			if kind == kindEffect && rest == "sync" {
				r.sync = true
			} else if rest != "" {
				return nil, r.errorf("//spec:%s takes no path: it is named by its function", kind)
			}
		case kindOutput:
			r.output = rest
		}
	}
	if r.kind == "" {
		if len(r.args) > 0 {
			return nil, r.errorf("//spec:arg without a kind directive")
		}
		return nil, nil
	}
	for _, field := range fn.Type.Params.List {
		if len(field.Names) == 0 {
			return nil, r.errorf("unnamed parameter")
		}
		for _, name := range field.Names {
			r.params = append(r.params, param{name: name.Name, typ: types.ExprString(field.Type)})
		}
	}
	for name := range r.args {
		if !r.has(name) {
			return nil, r.errorf("//spec:arg names %q, which is not a parameter", name)
		}
	}
	return r, r.parseResults(fn.Type.Results)
}

func (r *rule) parseResults(results *ast.FieldList) error {
	n := results.NumFields()
	if r.kind == kindCheck {
		if n != 1 || types.ExprString(results.List[0].Type) != "diag.Diagnostics" {
			return r.errorf("a check returns diag.Diagnostics")
		}
		return nil
	}
	if n == 0 || n > 2 {
		return r.errorf("a rule returns a value, and optionally a bool or diag.Diagnostics")
	}
	if n == 2 {
		r.second = types.ExprString(results.List[len(results.List)-1].Type)
	}
	allowed := map[string][]string{
		kindDefault: {"", "bool", "diag.Diagnostics"},
		kindRewrite: {"", "bool", "diag.Diagnostics"},
		kindSet:     {"", "bool", "diag.Diagnostics"},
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
