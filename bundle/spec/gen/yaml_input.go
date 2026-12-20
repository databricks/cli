package main

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/databricks/cli/bundle/spec/dspec"
)

// shorthandTypeName is the Go type of the map elements a YAML-level input rule applies to: the
// target variables of targets.*.variables.* (spec §8). Its input rule runs on the events of the value,
// before the value is decoded, because a scalar or a list is not a variable definition and cannot be
// decoded.
const shorthandTypeName = "*variable.TargetVariable"

// yamlInput compiles an input rule of an any-valued field into a Go function over a value of the event
// stream (evNode, stream_decode.go). The rule's expression is written as Go expressions on evNode: a
// ternary is evIf, a predicate is its ev* helper, and a function of the spec's FUNCTIONS section is
// expanded with its parameters bound to the argument values. Only the forms the rule uses are
// compiled; any other is an error.
type yamlInput struct {
	spec  *dspec.File
	known map[string]bool
	funcs map[string]dspec.Def
	lets  map[string]dspec.Def
}

// yamlInputFunc returns the Go function that applies the input rule of targets.*.variables.* (its
// text is the rule's expression, without annotations), and the shapes list it uses.
func yamlInputFunc(spec *dspec.File, rule dspec.Result) (string, error) {
	y := &yamlInput{spec: spec, known: map[string]bool{}, funcs: map[string]dspec.Def{}, lets: map[string]dspec.Def{}}
	for _, d := range spec.Funcs {
		y.funcs[d.Name] = d
		y.known[d.Name] = true
	}
	for _, d := range spec.Lets {
		y.lets[d.Name] = d
	}
	// the rule is applied by the decoder, on the node of the file: it is compiled
	compiledPatterns[rule.Rule.Line] = append(compiledPatterns[rule.Rule.Line], "targets.*.variables.*")
	body, _, _, _, err := splitRule(rule.Rule.Kind, rule.Rule.Text)
	if err != nil {
		return "", err
	}
	e, err := dspec.ParseExpr(body, y.known)
	if err != nil {
		return "", fmt.Errorf("spec line %d: %w", rule.Rule.Line, err)
	}
	code, err := y.node(e, map[string]string{})
	if err != nil {
		return "", fmt.Errorf("spec line %d: %w", rule.Rule.Line, err)
	}
	shapes, err := y.shapes()
	if err != nil {
		return "", err
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "// shorthandTargetVariable is the input of targets.*.variables.* (spec line %d): a scalar or a list is\n", rule.Rule.Line)
	sb.WriteString("// the default of the variable, a map that is not a full variable definition is too (Go root.go).\n")
	fmt.Fprintf(&sb, "func shorthandTargetVariable(n evNode) evNode {\n\treturn %s\n}\n\n", code)
	sb.WriteString(shapes)
	return sb.String(), nil
}

// node compiles an expression that yields a YAML node. env binds the parameters of an expanded
// function to Go expressions.
func (y *yamlInput) node(e dspec.Expr, env map[string]string) (string, error) {
	switch x := e.(type) {
	case dspec.This:
		return "n", nil
	case *dspec.Name:
		if v, ok := env[x.Name]; ok {
			return v, nil
		}
		if x.Name == "absent" {
			return "evNode{v: -1}", nil
		}
	case *dspec.Lit:
		if x.Kind == dspec.LitAbsent {
			return "evNode{v: -1}", nil
		}
	case *dspec.Ternary:
		c, err := y.boolean(x.C, env)
		if err != nil {
			return "", err
		}
		t, err := y.node(x.T, env)
		if err != nil {
			return "", err
		}
		f, err := y.node(x.F, env)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("evIf(%s, %s, %s)", c, t, f), nil
	case *dspec.MapLit:
		if len(x.Keys) != 1 {
			return "", errors.New("a map literal of a YAML input takes one key")
		}
		v, err := y.node(x.Vals[0], env)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("evMapOf(%q, %s)", x.Keys[0], v), nil
	}
	return "", fmt.Errorf("expression %T is not a YAML input node", e)
}

// boolean compiles a condition over YAML nodes.
func (y *yamlInput) boolean(e dspec.Expr, env map[string]string) (string, error) {
	switch x := e.(type) {
	case *dspec.Binary:
		l, err := y.boolean(x.L, env)
		if err != nil {
			return "", err
		}
		r, err := y.boolean(x.R, env)
		if err != nil {
			return "", err
		}
		switch x.Op {
		case "&&":
			return fmt.Sprintf("(%s && %s)", l, r), nil
		case "||":
			return fmt.Sprintf("(%s || %s)", l, r), nil
		}
	case *dspec.Unary:
		if x.Op == "!" {
			b, err := y.boolean(x.X, env)
			return "!(" + b + ")", err
		}
	case *dspec.Call:
		arg := func() (string, error) {
			if len(x.Args) != 1 {
				return "", fmt.Errorf("%s takes one argument", x.Name)
			}
			return y.node(x.Args[0], env)
		}
		switch x.Name {
		case "is_set", "is_scalar", "is_list", "is_map":
			a, err := arg()
			if err != nil {
				return "", err
			}
			return fmt.Sprintf("evIs%s(%s)", strings.ToUpper(x.Name[3:4])+x.Name[4:], a), nil
		case "full_var_def":
			a, err := arg()
			if err != nil {
				return "", err
			}
			return y.fullVarDef(a)
		}
		if d, ok := y.funcs[x.Name]; ok {
			body, err := dspec.ParseExpr(d.Expr, y.known)
			if err != nil {
				return "", err
			}
			inner := map[string]string{}
			for i, p := range d.Params {
				v, err := y.node(x.Args[i], env)
				if err != nil {
					return "", err
				}
				inner[p] = v
			}
			return y.boolean(body, inner)
		}
	}
	return "", fmt.Errorf("condition %T is not a YAML input condition", e)
}

// fullVarDef compiles the spec's full_var_def(v): a map whose sorted keys are one of the shapes of
// var_def_shapes. Only that exact definition is compiled; another body is an error.
func (y *yamlInput) fullVarDef(v string) (string, error) {
	def, ok := y.lets["var_def_shapes"]
	if !ok {
		return "", errors.New("full_var_def needs the let var_def_shapes")
	}
	if _, err := dspec.ParseExpr(def.Expr, y.known); err != nil {
		return "", err
	}
	return fmt.Sprintf("(evIsMap(%s) && evKeysAmong(%s, varDefShapes))", v, v), nil
}

// shapes writes var_def_shapes, the let of the spec, as a Go list of sorted key lists.
func (y *yamlInput) shapes() (string, error) {
	def, ok := y.lets["var_def_shapes"]
	if !ok {
		return "", errors.New("the let var_def_shapes is missing")
	}
	e, err := dspec.ParseExpr(def.Expr, y.known)
	if err != nil {
		return "", err
	}
	list, ok := e.(*dspec.ListLit)
	if !ok {
		return "", errors.New("var_def_shapes is a list literal")
	}
	var parts []string
	for _, el := range list.Elems {
		inner, ok := el.(*dspec.ListLit)
		if !ok {
			return "", errors.New("a var_def_shapes element is a list")
		}
		var keys []string
		for _, k := range inner.Elems {
			lit, ok := k.(*dspec.Lit)
			if !ok || lit.Kind != dspec.LitStr {
				return "", errors.New("a var_def_shapes key is a string")
			}
			keys = append(keys, lit.Text[1:len(lit.Text)-1])
		}
		// sort(keys(v)) is sorted, so the shapes are compared sorted
		slices.Sort(keys)
		quoted := make([]string, len(keys))
		for i, k := range keys {
			quoted[i] = strconv.Quote(k)
		}
		parts = append(parts, "{"+strings.Join(quoted, ", ")+"}")
	}
	return "var varDefShapes = [][]string{" + strings.Join(parts, ", ") + "}\n", nil
}

// shorthandFunc is the generated input of targets.*.variables.* (see shorthandTypeName), from the
// spec's input rule of that field; its absence is an error, since the decoder calls it.
func shorthandFunc(spec *dspec.File) (string, error) {
	for _, r := range dspec.Classify(spec) {
		if r.Rule.Kind == "input" && slices.Contains(expandHeader(r.Rule.Field), "targets.*.variables.*") {
			return yamlInputFunc(spec, r)
		}
	}
	return "", errors.New("the spec has no input rule of targets.*.variables.*")
}

// variableTypeName is the Go type of the elements of the root's variables map.
const variableTypeName = "*variable.Variable"

// emptyVariable is set when the spec has the rule that a variable written with no value is an empty
// definition (variables.* default {}): the decoder then keeps such an entry as an empty variable
// instead of dropping it with the null.
var emptyVariable bool

// emptyVariableRule finds that rule and counts it as compiled: the decoder applies it.
func emptyVariableRule(results []dspec.Result) bool {
	for _, r := range results {
		if r.Rule.Kind != "default" || headerPath(r.Rule.Field) != "variables.*" {
			continue
		}
		if body, guard, _, _, err := splitRule(r.Rule.Kind, r.Rule.Text); err == nil && guard == "" && strings.ReplaceAll(body, " ", "") == "{}" {
			compiledPatterns[r.Rule.Line] = append(compiledPatterns[r.Rule.Line], "variables.*")
			return true
		}
	}
	return false
}
