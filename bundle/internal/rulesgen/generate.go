package main

import (
	"bytes"
	"fmt"
	"go/format"
	"maps"
	"path"
	"reflect"
	"slices"
	"strings"
)

// binding is where the value of a parameter comes from.
type binding struct {
	ctx     bool
	let     string
	field   *configField
	stage   string
	present bool
}

type node struct {
	id     string
	rule   *rule
	target *configField
	order  int
	deps   map[string]bool
	args   []binding
}

type generator struct {
	schema  *schema
	nodes   map[string]*node
	lets    map[string]bool
	raw     map[string]*configField
	getters map[string]*configField
	imports map[string]string
}

func generate(dir string) ([]byte, error) {
	rules, err := parseRules(dir)
	if err != nil {
		return nil, err
	}
	g := &generator{
		schema:  newSchema(),
		nodes:   map[string]*node{},
		lets:    map[string]bool{},
		raw:     map[string]*configField{},
		getters: map[string]*configField{},
		imports: map[string]string{},
	}
	if err := g.addNodes(rules); err != nil {
		return nil, err
	}
	for _, n := range g.nodes {
		if err := g.bind(n); err != nil {
			return nil, err
		}
	}
	order, err := g.sort()
	if err != nil {
		return nil, err
	}
	return g.emit(order)
}

func (g *generator) addNodes(rules []*rule) error {
	for _, r := range rules {
		if r.kind == kindLet {
			g.lets[r.fn] = true
		}
	}
	for i, r := range rules {
		switch r.kind {
		case kindDefault, kindRewrite:
			for j, t := range r.targets {
				f, ok := g.schema.byPath[t]
				if !ok {
					return r.errorf("no field %s in the configuration", t)
				}
				if slices.Contains(f.ptr[:len(f.ptr)-1], true) {
					return r.errorf("cannot write %s: a field above it is a pointer", t)
				}
				if err := g.addNode(r, r.kind+" "+t, f, i*100+j); err != nil {
					return err
				}
			}
		case kindLet:
			if err := g.addNode(r, "let "+r.fn, nil, i*100); err != nil {
				return err
			}
		case kindOutput:
			if !hasBundleField(r.output) {
				return r.errorf("bundle.Bundle has no field %s", r.output)
			}
			if err := g.addNode(r, "output "+r.output, nil, i*100); err != nil {
				return err
			}
		}
	}
	return nil
}

func (g *generator) addNode(r *rule, id string, target *configField, order int) error {
	if prev, ok := g.nodes[id]; ok {
		return r.errorf("%s is also given by %s", id, prev.rule.fn)
	}
	g.nodes[id] = &node{id: id, rule: r, target: target, order: order, deps: map[string]bool{}}
	return nil
}

// bind finds the value of each parameter and records what the node waits for.
func (g *generator) bind(n *node) error {
	r := n.rule
	if r.kind == kindRewrite {
		g.wait(n, "default "+n.target.path)
	}
	used := map[string]bool{}
	for _, param := range r.params {
		var b binding
		switch {
		case param == "ctx":
			b = binding{ctx: true}
		case param == "value" || param == "valuePresent":
			if r.kind != kindRewrite {
				return r.errorf("%s is only defined for a rewrite", param)
			}
			b = binding{field: n.target, stage: stageDefaulted, present: param == "valuePresent"}
		case g.lets[param]:
			b = binding{let: param}
			used[param] = true
		case r.args[param] != "":
			p, stage, _ := strings.Cut(r.args[param], "@")
			f, ok := g.schema.byPath[p]
			if !ok {
				return r.errorf("no field %s in the configuration", p)
			}
			if stage != stageFinal && stage != stageDefaulted && stage != stageRaw {
				return r.errorf("unknown stage @%s", stage)
			}
			b = binding{field: f, stage: stage}
		case strings.HasSuffix(param, "Present") && slices.Contains(r.params, strings.TrimSuffix(param, "Present")):
			base, err := g.bindingOf(r, n, strings.TrimSuffix(param, "Present"))
			if err != nil {
				return r.errorf("%v", err)
			}
			b = base
			b.present = true
		default:
			paths := g.schema.byName[strings.ToUpper(param[:1])+param[1:]]
			if len(paths) != 1 {
				return r.errorf("parameter %s names no single configuration field (%d match); use //spec:arg", param, len(paths))
			}
			b = binding{field: g.schema.byPath[paths[0]]}
		}
		if b.present && b.field != nil && !canTestPresence(b.field.typ) {
			return r.errorf("presence of %s is not supported: its type has no zero value to test", b.field.path)
		}
		n.args = append(n.args, b)
		if b.let != "" {
			g.wait(n, "let "+b.let)
		}
		if b.field != nil {
			if err := g.order(n, b.field, b.stage); err != nil {
				return r.errorf("%v", err)
			}
		}
	}
	return nil
}

func (g *generator) bindingOf(r *rule, n *node, param string) (binding, error) {
	idx := slices.Index(r.params, param)
	// Parameters are bound in order, so an earlier one is already in n.args.
	if idx < 0 || idx >= len(n.args) || n.args[idx].field == nil {
		return binding{}, fmt.Errorf("%sPresent must follow %s, a parameter bound to a field", param, param)
	}
	return n.args[idx], nil
}

// order makes n run where field f has the stage n reads.
func (g *generator) order(n *node, f *configField, stage string) error {
	switch stage {
	case stageRaw:
		g.raw[f.path] = f
	case stageDefaulted:
		g.wait(n, "default "+f.path)
		if rw := g.nodes["rewrite "+f.path]; rw != nil && rw != n {
			rw.deps[n.id] = true
		}
	case stageFinal:
		for _, id := range []string{"rewrite " + f.path, "default " + f.path} {
			if g.nodes[id] == n {
				return fmt.Errorf("reads its own field %s; use value", f.path)
			}
			if g.nodes[id] != nil {
				g.wait(n, id)
				break
			}
		}
	}
	return nil
}

func (g *generator) wait(n *node, id string) {
	if g.nodes[id] != nil && g.nodes[id] != n {
		n.deps[id] = true
	}
}

// sort orders the nodes so that each runs after what it waits for; ties keep source order.
func (g *generator) sort() ([]*node, error) {
	for name := range g.lets {
		used := false
		for _, n := range g.nodes {
			used = used || n.deps["let "+name]
		}
		if !used {
			return nil, fmt.Errorf("let %s is not used by any rule", name)
		}
	}
	done := map[string]bool{}
	var out []*node
	for len(out) < len(g.nodes) {
		var next *node
		for _, n := range g.nodes {
			if done[n.id] || (next != nil && n.order > next.order) {
				continue
			}
			ready := true
			for dep := range n.deps {
				ready = ready && done[dep]
			}
			if ready {
				next = n
			}
		}
		if next == nil {
			var left []string
			for id := range g.nodes {
				if !done[id] {
					left = append(left, id)
				}
			}
			slices.Sort(left)
			return nil, fmt.Errorf("the rules form a cycle among: %s", strings.Join(left, ", "))
		}
		done[next.id] = true
		out = append(out, next)
	}
	return out, nil
}

func (g *generator) emit(order []*node) ([]byte, error) {
	var body bytes.Buffer
	w := &body

	for _, p := range slices.Sorted(maps.Keys(g.raw)) {
		line(w, "raw%s := %s", goName(p), g.read(g.raw[p]))
	}
	for _, n := range order {
		args := make([]string, len(n.args))
		for i, b := range n.args {
			args[i] = g.arg(b)
		}
		call := fmt.Sprintf("%s(%s)", n.rule.fn, strings.Join(args, ", "))
		line(w, "")
		if n.target != nil {
			line(w, "// %s: %s", n.id, n.rule.fn)
		} else {
			line(w, "// %s", n.id)
		}
		switch n.rule.kind {
		case kindDefault:
			target := g.write(n.target)
			line(w, "if %s == %s {", target, g.zero(n.target.typ))
			g.assign(w, target, call, n.rule.second, n.target.typ)
			line(w, "}")
		case kindRewrite:
			// A block of its own, so that the variables of each rewrite are its own.
			target := g.write(n.target)
			if slices.Contains(n.rule.params, "valuePresent") {
				line(w, "{")
			} else {
				line(w, "if %s != %s {", target, g.zero(n.target.typ))
			}
			g.assign(w, target, call, n.rule.second, n.target.typ)
			line(w, "}")
		case kindLet:
			name := "let" + strings.ToUpper(n.rule.fn[:1]) + n.rule.fn[1:]
			if n.rule.second == "diag.Diagnostics" {
				line(w, "%s, d := %s", name, call)
				line(w, "diags = diags.Extend(d)")
				line(w, "if d.HasError() {\nreturn diags\n}")
			} else {
				line(w, "%s := %s", name, call)
			}
		case kindOutput:
			line(w, "b.%s = %s", n.rule.output, call)
		}
	}

	var getters bytes.Buffer
	for _, p := range slices.Sorted(maps.Keys(g.getters)) {
		f := g.getters[p]
		var nils []string
		for i := range len(f.names) - 1 {
			if f.ptr[i] {
				nils = append(nils, "r."+strings.Join(f.names[:i+1], ".")+" == nil")
			}
		}
		fmt.Fprintf(&getters, "\nfunc get%s(r *config.Root) %s {\nif %s {\nreturn %s\n}\nreturn r.%s\n}\n",
			goName(p), g.typeSrc(f.typ), strings.Join(nils, " || "), g.zero(f.typ), strings.Join(f.names, "."))
		g.imports["github.com/databricks/cli/bundle/config"] = "config"
	}

	g.imports["context"] = "context"
	g.imports["github.com/databricks/cli/bundle"] = "bundle"
	g.imports["github.com/databricks/cli/libs/diag"] = "diag"

	var out bytes.Buffer
	fmt.Fprintf(&out, "// Code generated by bundle/internal/rulesgen. DO NOT EDIT.\n\npackage rules\n\nimport (\n")
	// The standard library first, then the rest, as goimports groups them.
	for _, std := range []bool{true, false} {
		for _, imp := range slices.Sorted(maps.Keys(g.imports)) {
			if !strings.Contains(imp, ".") == std {
				fmt.Fprintf(&out, "%q\n", imp)
			}
		}
		fmt.Fprintf(&out, "\n")
	}
	fmt.Fprintf(&out, ")\n\n// apply runs the rules of the package, each after the values it reads.\n")
	fmt.Fprintf(&out, "func apply(ctx context.Context, b *bundle.Bundle) diag.Diagnostics {\nvar diags diag.Diagnostics\nr := &b.Config\n")
	out.Write(body.Bytes())
	fmt.Fprintf(&out, "return diags\n}\n")
	out.Write(getters.Bytes())
	return format.Source(out.Bytes())
}

func (g *generator) assign(w *bytes.Buffer, target, call, second string, typ reflect.Type) {
	switch second {
	case "":
		line(w, "%s = %s", target, call)
	case "bool":
		line(w, "if v, ok := %s; ok {\n%s = v\n} else {\n%s = %s\n}", call, target, target, g.zero(typ))
	case "diag.Diagnostics":
		line(w, "v, d := %s", call)
		line(w, "diags = diags.Extend(d)")
		line(w, "if d.HasError() {\nreturn diags\n}")
		line(w, "%s = v", target)
	}
}

func (g *generator) arg(b binding) string {
	switch {
	case b.ctx:
		return "ctx"
	case b.let != "":
		return "let" + strings.ToUpper(b.let[:1]) + b.let[1:]
	}
	v := g.read(b.field)
	if b.stage == stageRaw {
		v = "raw" + goName(b.field.path)
	}
	if b.present {
		return v + " != " + g.zero(b.field.typ)
	}
	return v
}

// read is the expression that reads a field, through a getter when a field above it may be nil.
func (g *generator) read(f *configField) string {
	if slices.Contains(f.ptr[:len(f.ptr)-1], true) {
		g.getters[f.path] = f
		return "get" + goName(f.path) + "(r)"
	}
	return g.write(f)
}

func (g *generator) write(f *configField) string {
	return "r." + strings.Join(f.names, ".")
}

func line(w *bytes.Buffer, format string, a ...any) {
	fmt.Fprintf(w, format+"\n", a...)
}

func canTestPresence(t reflect.Type) bool {
	return t.Kind() != reflect.Struct && t.Kind() != reflect.Array
}

func (g *generator) zero(t reflect.Type) string {
	switch t.Kind() {
	case reflect.String:
		return `""`
	case reflect.Bool:
		return "false"
	case reflect.Pointer, reflect.Map, reflect.Slice, reflect.Interface, reflect.Func, reflect.Chan:
		return "nil"
	case reflect.Struct, reflect.Array:
		return g.typeSrc(t) + "{}"
	default:
		return "0"
	}
}

func (g *generator) typeSrc(t reflect.Type) string {
	if t.Name() != "" {
		if t.PkgPath() == "" {
			return t.Name()
		}
		alias := path.Base(t.PkgPath())
		g.imports[t.PkgPath()] = alias
		return alias + "." + t.Name()
	}
	switch t.Kind() {
	case reflect.Pointer:
		return "*" + g.typeSrc(t.Elem())
	case reflect.Slice:
		return "[]" + g.typeSrc(t.Elem())
	case reflect.Map:
		return "map[" + g.typeSrc(t.Key()) + "]" + g.typeSrc(t.Elem())
	default:
		return t.String()
	}
}
