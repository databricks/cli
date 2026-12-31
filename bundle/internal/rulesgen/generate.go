package main

import (
	"bytes"
	"errors"
	"fmt"
	"go/format"
	"maps"
	"path"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/libs/structs/structtag"

	"github.com/databricks/cli/libs/auth"
)

// binding is where the value of a parameter comes from.
type binding struct {
	ctx, key, path, location bool
	// bundle is the *bundle.Bundle itself, for an effect; bundleField a field of it, which the rule
	// changes through a pointer to it when updates is set.
	bundle      bool
	bundleField string
	updates     bool
	let         string
	// effect is the effect the parameter waits for; lazy passes its getter instead. An effect that
	// reads fields below a map or a list is per entry: inline holds it, bound for this rule.
	effect  string
	lazy    bool
	inline  *node
	field   *configField
	stage   string
	present bool
	// refText: @raw of a field that is not a string, read as text: the reference written there.
	refText bool
	// live: @raw of a field below a map that no rule writes, read where the rule runs.
	live bool
	// addr: the address of the field, for a rewrite in place of a field that is not a pointer.
	addr bool
	// embed: the struct embedded in the field's type that a rewrite in place takes instead.
	embed string
	// keyName: key on a path without a map or a list, the name of the field.
	keyName string
	// envVar: the environment variable the parameter reads.
	envVar string
	// reference: the ${...} written in place of the rule's field, which a field that is not a
	// string keeps apart.
	reference bool
	// deref: a *T field read into a T, the zero value when it is nil.
	deref bool
	// written: whether a file or Python wrote this field (it has a location of its own). Rules
	// write no locations, so this reads none of their results.
	written *configField
	// literal: the expression passed as it is: the zero value for a default's _ parameter.
	literal string
}

type node struct {
	id     string
	rule   *rule
	target *configField
	order  int
	deps   map[string]bool
	args   []binding
}

// group is the rules of a stage or an entry, and the lets and effects they use; it is one
// generated function.
type group struct {
	name  string
	doc   string
	nodes map[string]*node
	raw   map[string]binding
	// usesEffects is set when a rule of the group creates an effect per entry.
	usesEffects bool
}

type generator struct {
	schema  *schema
	imports map[string]string
	// named holds the lets and effects by name; they are shared by the groups, and each computes
	// those its rules use.
	named map[string]*rule
	used  map[string]bool
	// all holds every rule on a field or an output, of every stage, and stageOf the stage of each.
	all     *group
	stageOf map[string]int
	// known holds the tests ("x != nil") that the loops and guards around the node being written
	// have made, so that its arguments need not repeat them.
	known map[string]bool
	// wrote is the expression of the field the node just written assigns, if any.
	wrote string
	// keyFuncs are the key functions of the merges, declared once for the file.
	keyFuncs map[string]string
}

func generate(dir string) ([]byte, error) {
	rules, entries, err := parseRules(dir)
	if err != nil {
		return nil, err
	}
	s := newSchema()
	g := &generator{schema: s, imports: map[string]string{}, named: map[string]*rule{}, used: map[string]bool{}, keyFuncs: map[string]string{}}
	for _, r := range rules {
		r.wholeMapArgument(s)
	}
	for _, r := range rules {
		if r.kind == kindLet || r.kind == kindEffect {
			// A parameter that names both a function and a field would read either.
			if paths := g.schema.byName[strings.ToUpper(r.fn[:1])+r.fn[1:]]; len(paths) > 0 {
				return nil, r.errorf("a parameter %s names both this function and %s: rename the function", r.fn, paths[0])
			}
			g.named[r.fn] = r
		}
	}
	all := newGroup("")
	g.all = all
	if err := g.addNodes(all, rules); err != nil {
		return nil, err
	}
	stageOf, err := g.assignStages(all)
	if err != nil {
		return nil, err
	}
	g.stageOf = stageOf
	var groups []*group
	for s, st := range stages {
		gr := newGroup(st.name)
		gr.doc = st.doc
		for id, n := range all.nodes {
			if stageOf[id] == s {
				gr.nodes[id] = &node{id: id, rule: n.rule, target: n.target, order: n.order, deps: map[string]bool{}}
			}
		}
		groups = append(groups, gr)
	}
	stageGroups := len(groups)
	for _, en := range entries {
		gr, err := g.entryGroup(all, en)
		if err != nil {
			return nil, err
		}
		groups = append(groups, gr)
	}
	for _, gr := range groups {
		// Binding a parameter to a let or an effect adds it to the group, to be bound in turn.
		pending := slices.Collect(maps.Values(gr.nodes))
		for len(pending) > 0 {
			n := pending[len(pending)-1]
			pending = pending[:len(pending)-1]
			added, err := g.bind(gr, n)
			if err != nil {
				return nil, err
			}
			pending = append(pending, added...)
		}
		for _, d := range gr.nodes {
			for _, n := range gr.nodes {
				if n != d && beforeResourceDefault(n, d) {
					delete(n.deps, d.id)
					d.deps[n.id] = true
				}
			}
		}
		gr.orderNested()
		gr.declareEffects()
	}
	for _, name := range slices.Sorted(maps.Keys(g.named)) {
		if !g.used[name] {
			return nil, g.named[name].errorf("no rule uses it")
		}
		// An effect is I/O: two stages that use it would do it twice.
		if r := g.named[name]; r.kind == kindEffect {
			var in []string
			for _, gr := range groups[:stageGroups] {
				if gr.nodes[namedID(r)] != nil {
					in = append(in, gr.name)
				}
			}
			if len(in) > 1 {
				return nil, r.errorf("used by the rules of %s: an effect runs in one stage", strings.Join(in, " and "))
			}
		}
	}
	var body bytes.Buffer
	for _, gr := range groups {
		order, err := gr.sort()
		if err != nil {
			return nil, err
		}
		if err := g.emitGroup(&body, gr, order); err != nil {
			return nil, err
		}
	}
	for _, imp := range []string{"context", "github.com/databricks/cli/bundle", "github.com/databricks/cli/libs/diag"} {
		g.imports[imp] = path.Base(imp)
	}
	var out bytes.Buffer
	line(&out, "// Code generated by bundle/internal/rulesgen. DO NOT EDIT.\n\npackage rules\n\nimport (")
	// The standard library first, then the rest, as goimports groups them.
	for _, std := range []bool{true, false} {
		for _, imp := range slices.Sorted(maps.Keys(g.imports)) {
			// A loop that keeps no order needs no slices or maps.
			if (imp == "slices" || imp == "maps") && !bytes.Contains(body.Bytes(), []byte(imp+".")) {
				continue
			}
			if !strings.Contains(imp, ".") == std {
				line(&out, "%q", imp)
			}
		}
		line(&out, "")
	}
	line(&out, ")")
	if len(g.keyFuncs) > 0 {
		line(&out, "\n// The keys of the merged lists.\nvar (")
		for _, name := range slices.Sorted(maps.Keys(g.keyFuncs)) {
			line(&out, "%s = %s", name, g.keyFuncs[name])
		}
		line(&out, ")")
	}
	out.Write(body.Bytes())
	return format.Source(out.Bytes())
}

// wholeMapArgument makes the first parameter of a check that names a whole map (resources.jobs, with
// no wildcard) an argument, as the others are: the check's field is then not the map, which would
// run it only when the map is set, and the check reads the map as it is, once per stage.
func (r *rule) wholeMapArgument(s *schema) {
	if r.kind != kindCheck || r.own == "" || r.ownStage != "" || len(r.targets) != 1 {
		return
	}
	f, ok := s.byPath[r.targetText]
	if !ok || hasWildcard(f) || f.typ.Kind() != reflect.Map {
		return
	}
	r.args[r.own] = r.targetText
	r.own, r.targets, r.targetText = "", nil, ""
}

// orderOf is the position of rule r: files in the order of their names, rules in their order in
// the file.
func (gr *group) orderOf(r *rule) int {
	return r.index * 1000
}

func (g *generator) addNodes(gr *group, rules []*rule) error {
	for _, r := range rules {
		if r.kind == kindLet || r.kind == kindEffect {
			continue
		}
		switch r.kind {
		case kindCheck, kindDefault, kindRewrite, kindSet:
			if len(r.targets) == 0 {
				if err := gr.addNode(r, "check "+r.fn, nil, gr.orderOf(r)); err != nil {
					return err
				}
				continue
			}
			for j, t := range expandResourceTypes(r.targets) {
				f, ok := g.schema.byPath[t]
				if !ok {
					return r.errorf("no field %s in the configuration", t)
				}
				id := r.kind + " " + t
				if r.kind == kindCheck {
					id += " " + r.fn
				} else if mapValueAbove(f) {
					return r.errorf("cannot write %s: a map above it holds values, not pointers", t)
				}
				if err := gr.addNode(r, id, f, gr.orderOf(r)+j); err != nil {
					return err
				}
				if r.kind == kindSet && (gr.nodes["default "+t] != nil || gr.nodes["rewrite "+t] != nil) {
					return r.errorf("%s is set by the CLI: it has no default or rewrite", t)
				}
			}
		case kindOutput:
			if !hasBundleField(r.output) {
				return r.errorf("bundle.Bundle has no field %s", r.output)
			}
			if err := gr.addNode(r, "output "+r.output, nil, gr.orderOf(r)); err != nil {
				return err
			}
		}
	}
	return nil
}

// expandResourceTypes turns resources.*.<rest> into resources.<type>.<rest> for each resource type,
// in the order of their names: resources is a struct with a map per type, which a path has no
// wildcard for.
func expandResourceTypes(targets []string) []string {
	var out []string
	for _, t := range targets {
		rest, ok := strings.CutPrefix(t, "resources.*.")
		if !ok {
			out = append(out, t)
			continue
		}
		for _, typ := range resourceTypes() {
			out = append(out, "resources."+typ+"."+rest)
		}
	}
	return out
}

// resourceTypes are the keys of the resource types users configure; internal ones are rejected
// on their own.
func resourceTypes() []string {
	var out []string
	for f := range reflect.TypeFor[config.Resources]().Fields() {
		name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		if f.Type.Kind() != reflect.Map || name == "" || name == "-" || structtag.BundleTag(f.Tag.Get("bundle")).Internal() {
			continue
		}
		out = append(out, name)
	}
	slices.Sort(out)
	return out
}

// mapValueAbove reports whether a map above f holds struct values: an assignment through them
// would change a copy.
func mapValueAbove(f *configField) bool {
	for _, st := range f.steps[:len(f.steps)-1] {
		if st.field == "" && !st.list && !st.ptr {
			return true
		}
	}
	return false
}

func (gr *group) addNode(r *rule, id string, target *configField, order int) error {
	if prev, ok := gr.nodes[id]; ok {
		return r.errorf("%s is also given by %s", id, prev.rule.fn)
	}
	gr.nodes[id] = &node{id: id, rule: r, target: target, order: order, deps: map[string]bool{}}
	return nil
}

func namedID(r *rule) string {
	return r.kind + " " + r.fn
}

// bind finds the value of each parameter and records what the node waits for. It returns the
// lets and effects it added to the group.
func (g *generator) bind(gr *group, n *node) ([]*node, error) {
	r := n.rule
	if r.kind == kindRewrite {
		gr.wait(n, "default "+n.target.path)
	}
	var added []*node
	for _, p := range r.params {
		b, err := g.bindParam(n, p)
		if err != nil {
			return nil, r.errorf("%v", err)
		}
		n.args = append(n.args, b)
		if b.effect != "" && g.perEntry(g.named[b.effect]) {
			in, more, err := g.bindInline(gr, n, g.named[b.effect])
			if err != nil {
				return nil, err
			}
			n.args[len(n.args)-1].inline = in
			added = append(added, more...)
			continue
		}
		if name := b.let + b.effect; name != "" {
			nr := g.named[name]
			if r.kind == kindLet && nr.kind == kindEffect {
				return nil, r.errorf("a let cannot read the effect %s: make it an effect", name)
			}
			id := namedID(nr)
			if gr.nodes[id] == nil {
				if err := gr.addNode(nr, id, nil, gr.orderOf(nr)); err != nil {
					return nil, err
				}
				added = append(added, gr.nodes[id])
			}
			// A let is computed just before the first rule that reads it; declareEffects places the
			// effects.
			gr.nodes[id].order = min(gr.nodes[id].order, n.order-1)
			g.used[name] = true
			gr.wait(n, id)
		}
		if b.bundleField != "" {
			gr.waitBundleField(n, b.bundleField, b.updates)
		}
		if b.field == nil {
			continue
		}
		if hasWildcard(b.field) && !sameElement(b.field, n.target) {
			return nil, r.errorf("%s reads %s of another element: not supported yet", p.name, b.field.path)
		}
		if b.stage == stageRaw && hasWildcard(b.field) {
			// Below a map there is no snapshot: a field no rule writes is still as written where the
			// rule reads it, before the variables are resolved.
			// Before the variables are resolved, a field that only the rules of later stages write is
			// still as written.
			if b.refText || slices.ContainsFunc(slices.Collect(maps.Values(g.all.nodes)), func(w *node) bool {
				return writes(w) && overlaps(w.target.path, b.field.path) && g.stageOf[w.id] == runAsWritten
			}) {
				return nil, r.errorf("@raw of %s: not supported below a map or a list for a field a rule writes", b.field.path)
			}
			n.args[len(n.args)-1].live = true
		} else if b.stage == stageRaw && !b.refText && !slices.ContainsFunc(slices.Collect(maps.Values(g.all.nodes)), func(w *node) bool {
			return writes(w) && overlaps(w.target.path, b.field.path) && g.stageOf[w.id] == runAsWritten
		}) {
			// A field no rule of this stage writes is as written where the rule reads it: no snapshot.
			n.args[len(n.args)-1].live = true
		} else if b.stage == stageRaw {
			gr.raw[rawName(b)] = b
		}
		if err := gr.order(n, b.field, b.stage); err != nil {
			return nil, r.errorf("%v", err)
		}
	}
	return added, nil
}

// perEntry reports whether effect r reads a field below a map or a list: it is then created for
// each entry its rule runs on.
func (g *generator) perEntry(r *rule) bool {
	for _, p := range r.params {
		b, err := g.bindParam(&node{rule: r}, p)
		if err == nil && b.field != nil && hasWildcard(b.field) {
			return true
		}
	}
	return false
}

// bindInline binds a per-entry effect for rule n: its fields are read on n's entry, and n waits
// for them. It returns the group-level effects it added.
func (g *generator) bindInline(gr *group, n *node, er *rule) (*node, []*node, error) {
	if n.target == nil || !hasWildcard(n.target) {
		return nil, nil, n.rule.errorf("the effect %s reads fields below a map: only a rule below that map can use it", er.fn)
	}
	in := &node{id: "effect " + er.fn + " of " + n.id, rule: er, target: n.target, deps: map[string]bool{}}
	var added []*node
	for _, p := range er.params {
		b, err := g.bindParam(in, p)
		if err != nil {
			return nil, nil, er.errorf("%v", err)
		}
		switch {
		case b.let != "" || b.effect != "" && g.perEntry(g.named[b.effect]):
			return nil, nil, er.errorf("a per-entry effect takes fields and group-level effects only")
		case b.effect != "":
			nr := g.named[b.effect]
			id := namedID(nr)
			if gr.nodes[id] == nil {
				if err := gr.addNode(nr, id, nil, gr.orderOf(nr)); err != nil {
					return nil, nil, err
				}
				added = append(added, gr.nodes[id])
			}
			g.used[b.effect] = true
			gr.wait(n, id)
		case b.bundleField != "":
			gr.waitBundleField(n, b.bundleField, false)
		case b.field != nil:
			if hasWildcard(b.field) && !sameElement(b.field, n.target) {
				return nil, nil, er.errorf("%s reads %s of another element than %s's", p.name, b.field.path, n.rule.fn)
			}
			if err := gr.order(n, b.field, b.stage); err != nil {
				return nil, nil, er.errorf("%v", err)
			}
		}
		in.args = append(in.args, b)
	}
	g.used[er.fn] = true
	gr.usesEffects = true
	return in, added, nil
}

func (g *generator) bindParam(n *node, p param) (binding, error) {
	b, err := g.bindParamOnly(n, p)
	// A *T field read into a T is its value, the zero value when it is nil.
	if err == nil && b.field != nil && !b.present && !b.addr && !b.refText && b.field.typ.Kind() == reflect.Pointer && !strings.HasPrefix(p.typ, "*") && p.typ != "any" {
		b.deref = true
	}
	return b, err
}

func (g *generator) bindParamOnly(n *node, p param) (binding, error) {
	r := n.rule
	switch {
	case p.name != r.own && p.name != r.ownPresence && r.args[p.name] == "" && (p.name == "value" || p.name == "valuePresent" || p.name == "written" || strings.HasSuffix(p.name, "Present")):
		return binding{}, fmt.Errorf("parameter %s: name what it reads in a comment after it", p.name)
	case (p.name == r.own || p.name == r.ownPresence) && r.ownStage != "":
		// A check of its field as written, or as defaulted: as a comment of value@<stage>.
		own, presence := r.own, r.ownPresence
		source := "value@" + r.ownStage
		if p.name == presence {
			source = "presence(" + source + ")"
		}
		p.name, r.own, r.ownPresence, r.args[ownArg] = ownArg, "", "", source
		b, err := g.bindParamOnly(n, p)
		r.own, r.ownPresence = own, presence
		delete(r.args, ownArg)
		return b, err
	case p.name == r.own || p.name == r.ownPresence:
		present := p.name == r.ownPresence
		if r.kind != kindRewrite && r.kind != kindSet && r.kind != kindCheck && !present {
			return binding{}, fmt.Errorf("%s is only defined for a rewrite, a set and a check", p.name)
		}
		b := binding{field: n.target, present: present}
		if r.kind != kindCheck {
			b.stage = stageDefaulted
		}
		return g.ownBinding(n, p, b)
	case p.name == "ctx":
		return binding{ctx: true}, nil
	case p.name == "b":
		if r.kind != kindEffect {
			return binding{}, errors.New("the bundle is only passed to an effect")
		}
		return binding{bundle: true}, nil
	case p.name == "key":
		if n.target == nil {
			return binding{}, errors.New("key is only defined for a rule on a field")
		}
		// On a path without a map or a list, key is the field's own name.
		if !hasWildcard(n.target) {
			return binding{keyName: n.target.segs[len(n.target.segs)-1]}, nil
		}
		return binding{key: true}, nil
	case p.name == "reference":
		if n.target == nil {
			return binding{}, errors.New("reference is only defined for a rule on a field")
		}
		return binding{reference: true}, nil
	case p.name == "path" || p.name == "location":
		if n.target == nil {
			return binding{}, fmt.Errorf("%s is only defined for a rule on a field", p.name)
		}
		g.imports["github.com/databricks/cli/libs/structs/structpath"] = "structpath"
		return binding{path: p.name == "path", location: p.name == "location"}, nil

	case r.args[p.name] == "written" || strings.HasPrefix(r.args[p.name], "written("):
		if p.typ != "bool" {
			return binding{}, fmt.Errorf("%s is whether a field is written: it is a bool", p.name)
		}
		// A bare written is the rule's own field.
		f := n.target
		if target, ok := strings.CutPrefix(r.args[p.name], "written("); ok {
			target = strings.TrimSuffix(target, ")")
			if f, ok = g.schema.byPath[target]; !ok {
				return binding{}, fmt.Errorf("no field %s in the configuration", target)
			}
		} else if f == nil {
			return binding{}, fmt.Errorf("%s: written without a path is only defined for a rule on a field", p.name)
		}
		if hasWildcard(f) && !sameElement(f, n.target) {
			return binding{}, fmt.Errorf("%s reads %s of another element: not supported yet", p.name, f.path)
		}
		return binding{written: f}, nil
	case strings.HasPrefix(r.args[p.name], "updates "):
		return g.bindUpdated(n, p)
	case r.args[p.name] != "":
		source := r.args[p.name]
		inner, present := strings.CutPrefix(source, "presence(")
		if present {
			if p.typ != "bool" {
				return binding{}, fmt.Errorf("%s is a presence: it is a bool", p.name)
			}
			source = strings.TrimSuffix(inner, ")")
		}
		target, stage, _ := strings.Cut(source, "@")
		if field, ok := strings.CutPrefix(target, "b."); ok {
			return binding{bundleField: field}, nil
		}
		if name, ok := strings.CutPrefix(target, "env."); ok {
			if p.typ != "string" {
				return binding{}, fmt.Errorf("%s reads the environment variable %s: it is a string", p.name, name)
			}
			g.imports["github.com/databricks/cli/libs/env"] = "env"
			return binding{envVar: name}, nil
		}
		if rest, ok := strings.CutPrefix(target, "value"); ok && (rest == "" || rest[0] == '.' || rest[0] == '[') {
			if n.target == nil {
				return binding{}, errors.New("value is only defined for a rule on a field")
			}
			target = n.target.path + rest
		}
		f, ok := g.schema.byPath[target]
		if !ok {
			return binding{}, fmt.Errorf("no field %s in the configuration", target)
		}
		if stage != stageFinal && stage != stageDefaulted && stage != stageRaw {
			return binding{}, fmt.Errorf("unknown stage @%s", stage)
		}
		b := binding{field: f, stage: stage, present: present}
		b.refText = !present && stage == stageRaw && p.typ == "string" && f.typ.Kind() != reflect.String
		return b, nil
	case g.named[p.name] != nil && g.named[p.name].kind == kindLet:
		return binding{let: p.name}, nil
	case g.named[p.name] != nil:
		return binding{effect: p.name, lazy: strings.HasPrefix(p.typ, "func(")}, nil
	default:
		return binding{}, fmt.Errorf("parameter %s names nothing: add a comment after it with what it reads", p.name)
	}
}

// bindUpdated binds a parameter the rule updates: a pointer to a field of bundle.Bundle, which the
// rule changes. The rule reads the field as it is, and the rules that read the field wait for it.
func (g *generator) bindUpdated(n *node, p param) (binding, error) {
	r := n.rule
	if r.kind == kindLet || r.kind == kindEffect {
		return binding{}, fmt.Errorf("parameter %s updates a bundle field: only a rule does", p.name)
	}
	field, ok := strings.CutPrefix(r.args[p.name], "updates b.")
	if !ok || !hasBundleField(field) {
		return binding{}, fmt.Errorf("parameter %s: updates takes b.<Field>, a field of bundle.Bundle", p.name)
	}
	if !strings.HasPrefix(p.typ, "*") {
		return binding{}, fmt.Errorf("parameter %s updates b.%s: it takes a pointer to the field", p.name, field)
	}
	return binding{bundleField: field, updates: true}, nil
}

// ownArg is the name a check's own field is bound under when it reads a stage of it.
const ownArg = "\x00own"

// ownBinding finishes the binding of a rule's own field: a rewrite in place takes its address.
func (g *generator) ownBinding(n *node, p param, b binding) (binding, error) {
	r := n.rule
	if r.inPlace && n.target.typ.Kind() != reflect.Pointer {
		if !strings.HasPrefix(p.typ, "*") {
			return binding{}, errors.New("a rewrite in place takes a pointer to its field")
		}
		if steps := n.target.steps; steps[len(steps)-1].field == "" && !steps[len(steps)-1].list {
			return binding{}, errors.New("a rewrite in place of a map entry needs pointers in the map")
		}
		b.addr = true
	}
	// A rewrite in place may take a struct the field's type embeds: the cluster spec of a cluster.
	if r.inPlace {
		t := n.target.typ
		if t.Kind() == reflect.Pointer {
			t = t.Elem()
		}
		if t.Kind() == reflect.Struct && "*"+typeName(t) != p.typ {
			for f := range t.Fields() {
				if f.Anonymous && "*"+typeName(f.Type) == p.typ {
					b.embed, b.addr = f.Name, true
				}
			}
		}
	}
	return b, nil
}

func hasWildcard(f *configField) bool {
	return slices.ContainsFunc(f.segs, isWildcard)
}

// sameElement reports whether every map key and list index of f is one of target's: the rule
// reads f of the element it runs on.
func sameElement(f, target *configField) bool {
	n := len(f.segs) - slices.IndexFunc(reverse(f.segs), isWildcard)
	return target != nil && len(target.segs) >= n && slices.Equal(f.segs[:n], target.segs[:n])
}

func reverse(s []string) []string {
	r := slices.Clone(s)
	slices.Reverse(r)
	return r
}

func rawName(b binding) string {
	name := "raw" + goName(b.field.path)
	if b.refText {
		name += "Ref"
	}
	return name
}

// orderNested makes a writer of a field run after the writers of the fields above it: a list or a
// block is written whole (merged, defaulted) before the rules on its elements and fields.
func (gr *group) orderNested() {
	for _, outer := range gr.nodes {
		if !writes(outer) {
			continue
		}
		for _, inner := range gr.nodes {
			if inner != outer && writes(inner) && (strings.HasPrefix(inner.target.path, outer.target.path+".") || strings.HasPrefix(inner.target.path, outer.target.path+"[")) {
				inner.deps[outer.id] = true
			}
		}
	}
}

// order makes n run where field f has the stage n reads.
func (gr *group) order(n *node, f *configField, stage string) error {
	switch stage {
	case stageDefaulted:
		gr.wait(n, "default "+f.path)
		// The rewrites of the field wait for the read; for a read of another rule than a writer of
		// the field itself, so do those of a block above it or a field below it.
		own := writes(n) && n.target == f
		for _, w := range gr.nodes {
			if w != n && w.rule.kind == kindRewrite && (w.target == f || !own && overlaps(w.target.path, f.path)) {
				w.deps[n.id] = true
			}
		}
	case stageFinal:
		for _, id := range []string{"rewrite " + f.path, "default " + f.path, "set " + f.path} {
			if gr.nodes[id] == n {
				return fmt.Errorf("reads its own field %s; use value", f.path)
			}
		}
		// The final value waits for every rule that writes the field, a field above it (a block
		// written whole) or a field below it.
		for id, w := range gr.nodes {
			if w != n && writes(w) && overlaps(w.target.path, f.path) {
				gr.wait(n, id)
			}
		}
	}
	return nil
}

func writes(n *node) bool {
	return n.target != nil && (n.rule.kind == kindDefault || n.rule.kind == kindRewrite || n.rule.kind == kindSet)
}

// overlaps reports whether one path is the other or below it.
func overlaps(a, b string) bool {
	return atOrBelow(a, b) || atOrBelow(b, a)
}

func atOrBelow(x, y string) bool {
	return strings.HasPrefix(x, y) && (len(x) == len(y) || x[len(y)] == '.' || x[len(y)] == '[')
}

func (gr *group) wait(n *node, id string) {
	if gr.nodes[id] != nil && gr.nodes[id] != n {
		n.deps[id] = true
	}
}

// waitBundleField makes n wait for the rule that sets field of bundle.Bundle, and for the rules
// that update it. A rule that updates the field does not wait for the others that do: each changes
// the entries it runs on, so their order does not matter.
func (gr *group) waitBundleField(n *node, field string, updates bool) {
	for id, w := range gr.nodes {
		if w.rule.kind == kindOutput && w.rule.output == field || !updates && updatesField(w.rule, field) {
			gr.wait(n, id)
		}
	}
}

// updatesField reports whether rule r updates field of bundle.Bundle.
func updatesField(r *rule, field string) bool {
	return slices.ContainsFunc(r.params, func(p param) bool { return r.args[p.name] == "updates b."+field })
}

// declareEffects places the effects of the group just before the first rule that waits for any
// of them, so that they start together and overlap, after the rules that need none (a failed
// check then runs no I/O).
func (gr *group) declareEffects() {
	first := 0
	found := false
	for _, n := range gr.nodes {
		if n.rule.kind == kindEffect {
			continue
		}
		for dep := range n.deps {
			if gr.nodes[dep].rule.kind == kindEffect && (!found || n.order < first) {
				first, found = n.order, true
			}
		}
	}
	for _, n := range gr.nodes {
		if n.rule.kind == kindEffect {
			n.order = first - 1
		}
	}
}

// sort orders the nodes so that each runs after what it waits for. Of the nodes that may run next
// it takes one that loops over the same maps and lists as the node before it, so that the two share
// their loops; ties keep source order.
func (gr *group) sort() ([]*node, error) {
	placed := map[string]int{}
	for id, n := range gr.nodes {
		placed[id] = n.order
	}
	for changed := true; changed; {
		changed = false
		for id, n := range gr.nodes {
			for dep := range n.deps {
				if placed[id] < placed[dep] {
					placed[dep], changed = placed[id], true
				}
			}
		}
	}
	done := map[string]bool{}
	var out []*node
	var prev *node
	for len(out) < len(gr.nodes) {
		var next *node
		nextShared := 0
		for _, n := range gr.nodes {
			if done[n.id] {
				continue
			}
			ready := true
			for dep := range n.deps {
				ready = ready && done[dep]
			}
			// A check that may fail ends the stage before the rules after it: none of those moves
			// ahead of it, so that the same rules run before an error as in source order. A rule
			// counts as placed where the first rule that waits for it is.
			for _, c := range gr.nodes {
				if !done[c.id] && c.rule != n.rule && placed[c.id] < placed[n.id] && mayFail(c) {
					ready = false
					break
				}
			}
			if !ready {
				continue
			}
			// A let that may run runs first: it reads nothing a loop writes, and between two rules on
			// one map it would split their loop.
			shared := sharedLoops(prev, n)
			if n.rule.kind == kindLet {
				shared = 1 << 20
			}
			if next == nil || shared > nextShared || shared == nextShared && (n.order < next.order || n.order == next.order && n.id < next.id) {
				next, nextShared = n, shared
			}
		}
		if next == nil {
			var left []string
			for id := range gr.nodes {
				if !done[id] {
					left = append(left, id)
				}
			}
			slices.Sort(left)
			return nil, fmt.Errorf("the rules form a cycle among: %s", strings.Join(left, ", "))
		}
		done[next.id] = true
		out = append(out, next)
		if next.rule.kind != kindLet {
			prev = next
		}
	}
	return out, nil
}

// sharedLoops is the number of loops over maps and lists that rule nodes a and b, written one after
// the other, can share: the wildcards their fields have on the same path.
func sharedLoops(a, b *node) int {
	if a == nil || a.target == nil || b.target == nil || !looped(a) || !looped(b) {
		return 0
	}
	shared := 0
	for i := 0; i < len(a.target.segs) && i < len(b.target.segs) && a.target.segs[i] == b.target.segs[i]; i++ {
		if isWildcard(a.target.segs[i]) {
			shared += 2
		}
	}
	// A rule that also runs on nil entries skips the entry's nil test: next to one like it, it shares
	// one more header.
	if shared > 0 && onNilEntry(a) == onNilEntry(b) {
		shared++
	}
	return shared
}

// mayFail reports whether rule node n may report an error that ends its stage: a check, other than
// a table of warnings.
func mayFail(n *node) bool {
	return n.rule.kind == kindCheck && n.rule.table != tableDeprecated && n.rule.table != tableNoref && n.rule.table != tableUnresolved
}

// onNilEntry reports whether rule node n runs on a map entry that may be nil: its field is the
// entry, and it asks whether the entry is set.
func onNilEntry(n *node) bool {
	return isWildcard(n.target.segs[len(n.target.segs)-1]) && slices.ContainsFunc(n.args, func(b binding) bool { return b.present && b.field == n.target })
}

// looped reports whether node n is a rule whose loops a neighbor may share: not a let or an effect.
func looped(n *node) bool {
	return n.rule.kind != kindLet && n.rule.kind != kindEffect
}

// loop is a loop over the entries of a map or a list on the way to a rule's field.
type loop struct {
	segs int // segments of the path up to and including the wildcard of this loop
	key  string
	elem string
	// container is the map or the list; container[key] is the entry itself, which a rule on the
	// entry reads and writes.
	container string
	// bound: elem holds the entry (a pointer, or the address of a list element), which reads can use.
	bound bool
}

func (g *generator) emitGroup(w *bytes.Buffer, gr *group, order []*node) error {
	fn := gr.name
	var body bytes.Buffer
	usesRoot, usesEffects := len(gr.raw) > 0, gr.usesEffects
	for _, name := range slices.Sorted(maps.Keys(gr.raw)) {
		g.emitRaw(&body, gr.raw[name])
	}
	// The headers and the code of each rule first: whether a rule after a check shares the check's
	// loop decides what the loop declares.
	type emitted struct {
		units []unit
		text  string
		// check: an error of this check ends the run once its loops close.
		check bool
		// wrote is the field the rule assigns: a header that tests it is not shared after the rule.
		wrote   string
		ordered bool
	}
	out := make([]emitted, len(order))
	// commandTests names, once per stage, whether b.Command is one a rule runs for.
	commandTests := map[string]string{}
	for i, n := range order {
		if n.rule.kind == kindLet || n.rule.kind == kindEffect {
			continue
		}
		units, text, err := g.emitNode(n)
		if err != nil {
			return err
		}
		if len(n.rule.disable) > 0 {
			// Inside the loops, so that rules of every command can share them.
			g.imports["slices"] = "slices"
			quoted := make([]string, len(n.rule.disable))
			for j, c := range n.rule.disable {
				quoted[j] = strconv.Quote(c)
			}
			cond := fmt.Sprintf("!slices.Contains([]string{%s}, b.Command)", strings.Join(quoted, ", "))
			name, ok := commandTests[cond]
			if !ok {
				name = fmt.Sprintf("forCommand%d", len(commandTests)+1)
				commandTests[cond] = name
			}
			units = append(units, unit{head: "if " + name + " {", shared: true})
		}
		// An error of a check ends the run after the last of its fields, as an error of a mutator
		// ends the run after all it reports. A table of warnings has no error.
		lastOfRule := i < len(order)-1 && !slices.ContainsFunc(order[i+1:], func(o *node) bool { return o.rule == n.rule })
		check := n.rule.kind == kindCheck && lastOfRule && n.rule.table != tableDeprecated && n.rule.table != tableNoref && n.rule.table != tableUnresolved
		// ordered: the rule may end the stage in the middle of a loop, so which entries ran before
		// depends on their order: it returns an error, merges or waits for an effect. A check does
		// not: an entry it fails skips the rest of its rules, and the stage ends after the loop; the
		// diagnostics are sorted at the end of the stage.
		ordered := n.rule.second == "diag.Diagnostics" || n.rule.third != "" || n.rule.table == tableMerge ||
			slices.ContainsFunc(n.args, func(b binding) bool { return b.effect != "" || b.inline != nil })
		out[i] = emitted{units: units, text: text, check: check, wrote: g.wrote, ordered: ordered}
	}
	shared := func(a, b []unit, n int) int {
		c := 0
		for c < n && c < len(a) && c < len(b) && a[c].shared && b[c].shared && a[c].head == b[c].head {
			c++
		}
		return c
	}
	// entryLoop is the index of the first loop among units: an error of a check below it skips the
	// later rules for that entry only.
	entryLoop := func(units []unit) int {
		return slices.IndexFunc(units, func(u unit) bool { return u.loop })
	}

	// open holds the loop and guard headers around the rules written last: the next rule shares
	// those its own headers start with, so that consecutive rules on the same map or list run in one
	// loop over it.
	var open []unit
	// checked is whether a check ran in the open loops; flagged, that the entry loop declares failed.
	checked, flagged, flaggedAt := false, false, 0
	// cur is the index in order of the rule being written; started holds the rules written so far.
	cur := 0
	started := map[*rule]bool{}
	closeTo := func(n int) {
		for len(open) > n {
			open = open[:len(open)-1]
			line(&body, "}")
		}
		if flagged && n <= flaggedAt {
			flagged = false
		}
		// The run ends once no rule that ran on some fields still has fields left, as in source
		// order, where a rule runs on all its fields before the next.
		if n == 0 && checked && !slices.ContainsFunc(order[cur+1:], func(o *node) bool { return started[o.rule] }) {
			line(&body, "if diags.HasError() {\nreturn diags\n}")
			checked = false
		}
	}

	for i, n := range order {
		cur = i
		started[n.rule] = true
		usesRoot = usesRoot || n.target != nil || n.rule.second == "diag.Diagnostics" || slices.ContainsFunc(n.args, func(b binding) bool { return b.field != nil })
		switch n.rule.kind {
		case kindLet, kindEffect:
			closeTo(0)
			line(&body, "")
			line(&body, "// %s", n.id)
			if n.rule.kind == kindLet {
				g.emitLet(&body, n)
				continue
			}
			usesEffects = true
			if err := g.emitEffect(&body, gr, n); err != nil {
				return err
			}
			continue
		}
		e := out[i]
		common := shared(open, e.units, len(open))
		closeTo(common)
		if len(open) == 0 {
			line(&body, "")
		}
		if n.target != nil {
			line(&body, "// %s %s: %s", n.rule.kind, n.target.path, n.rule.fn)
		} else {
			line(&body, "// %s", n.id)
		}
		declared := false
		for j, u := range e.units[common:] {
			head := u.head
			if u.loop && strings.Contains(u.head, "slices.Sorted(maps.Keys(") {
				// The keys are sorted only for the rules in this loop that need an order.
				depth := j + common + 1
				ordered := false
				for k := i; k < len(order) && out[k].units != nil && shared(e.units, out[k].units, depth) == depth; k++ {
					ordered = ordered || out[k].ordered
				}
				if !ordered {
					head = unsortedLoop(u.head)
				}
			}
			line(&body, "%s", head)
			open = append(open, u)
			// A check here and a rule after it in this entry: the entry records the check's error.
			if j+common == entryLoop(e.units) && e.check && !flagged {
				el := j + common
				// Only the next rule can be in the same loop: the loop ends before the first that is not.
				if k := i + 1; k < len(order) && out[k].units != nil && shared(e.units, out[k].units, el+1) == el+1 {
					line(&body, "failed := false")
					flagged, flaggedAt, declared = true, el, true
				}
			}
		}
		text := e.text
		inEntry := flagged && len(open) > flaggedAt
		switch {
		case inEntry && e.check && declared:
			// The first check of the entry: nothing failed yet.
			text = "before := len(diags)\n" + text + "failed = diags[before:].HasError()\n"
		case inEntry && e.check:
			text = "if !failed {\nbefore := len(diags)\n" + text + "failed = diags[before:].HasError()\n}\n"
		case inEntry:
			text = "if !failed {\n" + text + "}\n"
		}
		if declares(text) {
			// Each rule keeps its temporaries apart from those of the rules around it.
			text = "{\n" + text + "}\n"
		}
		body.WriteString(text)
		if e.wrote != "" {
			for k := range open {
				for _, t := range open[k].tests {
					if t == e.wrote || strings.HasPrefix(t, e.wrote+".") || strings.HasPrefix(t, e.wrote+"[") {
						open[k].shared = false
					}
				}
			}
		}
		if e.check {
			checked = true
			if len(open) == 0 {
				closeTo(0)
			}
		}
	}
	// The stage returns diags next anyway.
	checked = false
	closeTo(0)
	doc := gr.doc
	if doc == "" {
		doc = "runs only the rules that compute what //spec:entry " + fn + " names, and those they need."
	}
	line(w, "\n%s\nfunc %s(ctx context.Context, b *bundle.Bundle) (diags diag.Diagnostics) {\ndefer func() { sortDiagnostics(diags) }()", wrapComment(fn+" "+doc+" Each rule runs after the values it reads; its diagnostics come in the order of their paths."), fn)
	if usesRoot {
		line(w, "r := &b.Config")
	}
	if usesEffects {
		line(w, "var effs effects\ndefer effs.wait()")
	}
	for _, cond := range slices.Sorted(maps.Keys(commandTests)) {
		line(w, "%s := %s", commandTests[cond], cond)
	}
	w.Write(body.Bytes())
	line(w, "return diags\n}")
	return nil
}

// emitRaw snapshots a field before any rule of the group writes it.
func (g *generator) emitRaw(w *bytes.Buffer, b binding) {
	name := rawName(b)
	if b.refText {
		line(w, "%s := r.ReferenceAt(%s)", name, g.pathExpr(b.field, nil))
		return
	}
	expr, nils := g.access(b.field, nil)
	if len(nils) == 0 {
		line(w, "%s := %s", name, expr)
		return
	}
	line(w, "var %s %s\nif %s {\n%s = %s\n}", name, g.typeSrc(b.field.typ), strings.Join(nils, " && "), name, expr)
}

func (g *generator) emitLet(w *bytes.Buffer, n *node) {
	a := g.args(n, nil)
	w.WriteString(a.prelude)
	name := namedVar(n.rule)
	call := fmt.Sprintf("%s(%s)", n.rule.fn, strings.Join(a.exprs, ", "))
	if n.rule.second == "diag.Diagnostics" {
		line(w, "%s, d := %s\ndiags = diags.Extend(located(r, d))\nif d.HasError() {\nreturn diags\n}", name, call)
	} else {
		line(w, "%s := %s", name, call)
	}
}

func namedVar(r *rule) string {
	prefix := "let"
	if r.kind == kindEffect {
		prefix = "eff"
	}
	return prefix + strings.ToUpper(r.fn[:1]) + r.fn[1:]
}

// emitEffect declares an effect where its arguments are final. Nothing runs yet: a rule that
// needs it starts it. It starts here already when a rule that is sure to run needs it, so that
// the I/O overlaps with the rules in between.
func (g *generator) emitEffect(w *bytes.Buffer, gr *group, n *node) error {
	r := n.rule
	if len(n.args) == 0 || len(n.args) > 3 {
		return r.errorf("an effect takes one to three arguments")
	}
	a := g.args(n, nil)
	w.WriteString(a.prelude)
	sources := make([]string, len(n.args))
	for i, b := range n.args {
		if b.effect != "" {
			sources[i] = namedVar(g.named[b.effect])
		} else {
			sources[i] = "val(" + a.exprs[i] + ")"
		}
	}
	name := namedVar(r)
	line(w, "%s := effect%d(&effs, %t, %s, %s)", name, len(n.args), r.sync, r.fn, strings.Join(sources, ", "))
	var conds []string
	for _, c := range slices.Sorted(maps.Keys(gr.nodes)) {
		if cond, ok := g.sureToRun(gr.nodes[c], r.fn); ok {
			conds = append(conds, cond)
		}
	}
	switch {
	case slices.Contains(conds, "true"):
		line(w, "%s.start()", name)
	case len(conds) > 0:
		line(w, "if %s {\n%s.start()\n}", strings.Join(conds, " || "), name)
	}
	return nil
}

// sureToRun returns the condition under which rule node c, which waits for the effect, will run,
// when the condition can be known where the effect is declared: c is not below a map or a list,
// and nothing before it changes what its guard reads.
func (g *generator) sureToRun(c *node, effect string) (string, bool) {
	eager := slices.ContainsFunc(c.args, func(b binding) bool { return b.effect == effect && !b.lazy })
	if !eager || (c.target != nil && hasWildcard(c.target)) {
		return "", false
	}
	var conds []string
	if c.target != nil {
		expr, nils := g.access(c.target, nil)
		conds = append(conds, nils...)
		switch {
		case c.rule.kind == kindDefault:
			if c.target.typ.Kind() == reflect.Bool {
				conds = append(conds, "!"+expr)
			} else {
				conds = append(conds, expr+" == "+g.zero(c.target.typ))
			}
		case c.rule.kind == kindRewrite && c.rule.inPlace:
			return "", false
		case c.rule.kind == kindRewrite, c.rule.kind == kindCheck && c.rule.ownPresence == "":
			if gate := g.presentExpr(c.target, expr, nil); gate != "true" {
				conds = append(conds, gate)
			}
		case c.rule.kind == kindCheck, c.rule.kind == kindSet, c.rule.kind == kindRewrite:
		}
	}
	if c.rule.kind == kindEffect {
		return "", false
	}
	if len(conds) == 0 {
		return "true", true
	}
	return "(" + strings.Join(conds, " && ") + ")", true
}

// unit is the header of a loop or a guard around a rule; it opens one block.
type unit struct {
	head string
	// shared is whether a following rule with the same header may run in the same block.
	shared bool
	// loop: the header of a loop over the entries of a map or a list.
	loop bool
	// tests are the fields the header tests: a rule that writes one of them ends the sharing.
	tests []string
}

// unsortedLoop is the header of a loop over a map's keys in any order, from one in sorted order.
func unsortedLoop(head string) string {
	first, rest, _ := strings.Cut(head, "\n")
	key := strings.Fields(first)[2] // for _, <key> := range ...
	m := first[strings.Index(first, "maps.Keys(")+len("maps.Keys(") : strings.LastIndex(first, "))")]
	out := "for " + key + " := range " + m + " {"
	if rest != "" {
		out += "\n" + rest
	}
	return out
}

// nilUnit is the header that tests the pointers nils (each "x != nil") on the way to a field.
func nilUnit(nils []string) unit {
	u := unit{head: "if " + strings.Join(nils, " && ") + " {", shared: true}
	for _, c := range nils {
		u.tests = append(u.tests, strings.TrimSuffix(c, " != nil"))
	}
	return u
}

// declares reports whether text declares a variable in its outermost block.
func declares(text string) bool {
	depth := 0
	for l := range strings.SplitSeq(text, "\n") {
		t := strings.TrimSpace(l)
		if depth == 0 && strings.HasPrefix(t, "var ") {
			return true
		}
		if depth == 0 && strings.Contains(t, ":=") && !strings.HasPrefix(t, "if ") && !strings.HasPrefix(t, "for ") && !strings.HasPrefix(t, "} else if ") {
			return true
		}
		depth += strings.Count(t, "{") - strings.Count(t, "}")
	}
	return false
}

// emitNode writes a rule on a field: the headers of a loop over every entry of a map or a list on
// the way and of the tests of the field's parents, and the call inside them.
func (g *generator) emitNode(n *node) ([]unit, string, error) {
	r := n.rule
	var units []unit
	var loops []loop
	g.known = map[string]bool{}
	if n.target != nil {
		cur, nils := "r", []string(nil)
		steps := n.target.steps
		for j, st := range steps {
			if st.field != "" {
				cur += "." + st.field
				if j < len(steps)-1 && st.ptr {
					nils = append(nils, cur+" != nil")
				}
				continue
			}
			if len(nils) > 0 {
				units = append(units, nilUnit(nils))
				for _, c := range nils {
					g.known[c] = true
				}
				nils = nil
			}
			k := len(loops)
			key, elem := "k"+strconv.Itoa(k), "e"+strconv.Itoa(k)
			// A rule that asks whether its entry is set also runs on a nil entry.
			wantsNil := j == len(steps)-1 && slices.ContainsFunc(n.args, func(b binding) bool { return b.present && b.field == n.target })
			// A rule on the entry itself reads it in the container; only a pointer needs its nil test.
			// The test is a block of its own, so that a rule that also runs on nil entries can share
			// the loop.
			bind, guard, bound := "", "", false
			switch {
			case j == len(steps)-1 && (!st.ptr || wantsNil):
			case st.ptr:
				guard = fmt.Sprintf("if %s := %s[%s]; %s != nil {", elem, cur, key, elem)
				bound = true
			case st.list:
				bind = fmt.Sprintf("\n%s := &%s[%s]", elem, cur, key)
			default:
				bind = fmt.Sprintf("\n%s := %s[%s]", elem, cur, key)
			}
			bound = bound || bind != "" && st.list
			var head string
			if st.list {
				head = fmt.Sprintf("for %s := range %s {%s", key, cur, bind)
			} else {
				g.imports["slices"] = "slices"
				g.imports["maps"] = "maps"
				head = fmt.Sprintf("for _, %s := range slices.Sorted(maps.Keys(%s)) {%s", key, cur, bind)
			}
			units = append(units, unit{head: head, shared: true, loop: true})
			if guard != "" {
				units = append(units, unit{head: guard, shared: true, tests: []string{cur + "[" + key + "]"}})
				g.known[cur+"["+key+"] != nil"] = true
				g.known[elem+" != nil"] = true
			}
			loops = append(loops, loop{segs: st.segs, key: key, elem: elem, container: cur, bound: bound})
			cur = elem
		}
		if len(nils) > 0 {
			units = append(units, nilUnit(nils))
			for _, c := range nils {
				g.known[c] = true
			}
		}
	}
	var target string
	if n.target != nil {
		target, _ = g.access(n.target, loops)
	}
	// The test that the rule's own field is present is a header too, so that the next rule on the
	// field shares it.
	gate := ""
	switch {
	case r.kind == kindRewrite && r.inPlace && n.target.typ.Kind() != reflect.Struct && !g.known[target+" != "+g.zero(n.target.typ)],
		r.kind == kindRewrite && !r.inPlace,
		r.kind == kindCheck && r.table == "" && n.target != nil && r.ownPresence == "":
		gate = g.presentExpr(n.target, target, loops)
	}
	if gate != "" && gate != "true" {
		units = append(units, unit{head: "if " + gate + " {", shared: true, tests: []string{target}})
		g.known[gate] = true
	}
	g.wrote = ""
	if r.kind == kindDefault || r.kind == kindSet || r.kind == kindRewrite && !r.inPlace {
		g.wrote = target
	}
	var out bytes.Buffer
	w := &out
	a := g.args(n, loops)
	w.WriteString(a.prelude)
	call := fmt.Sprintf("%s(%s)", r.fn, strings.Join(a.exprs, ", "))
	switch r.kind {
	case kindDefault:
		cond := target + " == " + g.zero(n.target.typ)
		if n.target.typ.Kind() == reflect.Bool {
			cond = "!" + target
		}
		line(w, "if %s {", cond)
		w.WriteString(a.effects)
		second := r.second
		if fs := g.forceSendOf(n.target, target); second == "bool" && fs[0] == "" {
			// The field is zero already: a default that does not apply leaves it.
			line(w, "if v, ok := %s; ok {\n%s = %s\n}", call, target, map[bool]string{true: "new(v)", false: "v"}[g.wraps(r, n.target)])
			second = "-"
		}
		if second != "-" {
			g.assign(w, target, call, second, n.target.typ, g.wraps(r, n.target), func() string { return g.pathExpr(n.target, loops) }, g.forceSendOf(n.target, target))
		}
		line(w, "}")
	case kindSet:
		if r.table == tableMerge {
			g.emitMerge(w, n, target, loops)
			break
		}
		w.WriteString(a.effects)
		g.assign(w, target, call, r.second, n.target.typ, g.wraps(r, n.target), func() string { return g.pathExpr(n.target, loops) }, g.forceSendOf(n.target, target))
	case kindRewrite:
		if r.inPlace {
			// A struct held by value is always there (and need not be comparable): the rule runs on it
			// as it is.
			w.WriteString(a.effects)
			if r.second == "diag.Diagnostics" {
				line(w, "d := %s\ndiags = diags.Extend(located(r, d))\nif d.HasError() {\nreturn diags\n}", call)
			} else {
				line(w, "%s", call)
			}
		} else {
			// A rewrite runs on a present field only (the gate above).
			w.WriteString(a.effects)
			if r.third != "" {
				// The rule rebuilt a list and reports diagnostics: nil sources mean it kept the list.
				g.imports["github.com/databricks/cli/libs/structs/structpath"] = "structpath"
				line(w, "{\nv, sources, d := %s\ndiags = diags.Extend(located(r, d))\nif d.HasError() {\nreturn diags\n}\nif sources != nil {\n%s = v\nr.UpdateSequence(%s, sources)\n}\n}", call, target, g.pathExpr(n.target, loops))
			} else {
				g.assign(w, target, call, r.second, n.target.typ, g.wraps(r, n.target), func() string { return g.pathExpr(n.target, loops) }, g.forceSendOf(n.target, target))
			}
		}
	case kindCheck:
		w.WriteString(a.effects)
		if r.table != "" {
			g.emitTable(w, n, target, loops, a.exprs)
		} else if n.target == nil {
			line(w, "diags = diags.Extend(located(r, %s))", call)
		} else {
			g.imports["github.com/databricks/cli/libs/structs/structpath"] = "structpath"
			place := "placeAt"
			switch r.locations {
			case "exact":
				place = "placeAtExact"
			case "effective":
				place = "placeAtEffective"
			}
			// A check runs on a present field (the gate above), unless it asks for presence(<its field>).
			path := g.pathExpr(n.target, loops)
			if strings.Contains(call, path) {
				// The rule takes its path too: build it once.
				line(w, "p := %s\nif d := %s; len(d) > 0 {\ndiags = diags.Extend(%s(r, p, d))\n}", path, strings.ReplaceAll(call, path, "p"), place)
			} else {
				line(w, "if d := %s; len(d) > 0 {\ndiags = diags.Extend(%s(r, %s, d))\n}", call, place, path)
			}
		}
	case kindOutput:
		w.WriteString(a.effects)
		if r.second == "bool" {
			line(w, "if v, ok := %s; ok {\nb.%s = v\n}", call, r.output)
		} else {
			line(w, "b.%s = %s", r.output, call)
		}
	}
	g.known = nil
	return units, out.String(), nil
}

// emitMerge writes the merge of a //spec:merge line on one list.
func (g *generator) emitMerge(w *bytes.Buffer, n *node, target string, loops []loop) {
	words := strings.Fields(n.rule.detail)
	keyField, mode := words[0], ""
	if len(words) > 1 {
		mode = words[1]
	}
	elem := n.target.typ.Elem()
	goKey := ""
	for f := range elem.Fields() {
		if name, _, _ := strings.Cut(f.Tag.Get("json"), ","); name == keyField {
			goKey = f.Name
		}
	}
	key, keyFn := "e."+goKey, "key"+goKey
	g.keyFuncs[keyFn] = fmt.Sprintf("stringKey(%q)", keyField)
	if mode == "lowercase" {
		key, keyFn = "lowercaseOnly(e."+goKey+")", "lowercaseKey"
	}
	g.imports["github.com/databricks/cli/libs/diag"] = "diag"
	line(w, "if err := mergeByKey(r, %s, %s, func(e %s) string { return %s }, %q, %s, %t); err != nil {\nreturn diags.Extend(diag.FromErr(err))\n}",
		g.pathExpr(n.target, loops), target, g.typeSrc(elem), key, keyField, keyFn, mode == "sorted")
}

// emitTable writes the check of a table line on its field.
func (g *generator) emitTable(w *bytes.Buffer, n *node, target string, loops []loop, exprs []string) {
	r := n.rule
	key := n.target.segs[len(n.target.segs)-1]
	cond := target + " != " + g.zero(n.target.typ)
	severity, summary, detail := "diag.Error", key+" must not be set in bundle configuration: the CLI sets it", ""
	switch r.table {
	case tableDeprecated:
		// Deprecated is what the user wrote: a value a rule sets, or a zero the user wrote, is not.
		cond = "isWritten(r, " + g.pathExpr(n.target, loops) + ")"
		severity, summary, detail = "diag.Warning", key+" is deprecated", r.detail
	case tableNoref:
		g.imports["github.com/databricks/cli/libs/structs/structvar"] = "structvar"
		cond = "structvar.ContainsVariableReference(" + exprs[0] + ")"
		severity, summary = "diag.Warning", r.detail
	case tableUnresolved:
		g.imports["github.com/databricks/cli/libs/structs/structvar"] = "structvar"
		cond = "structvar.ContainsVariableReference(" + exprs[0] + ")"
		severity, summary = "diag.Warning", "${...} is not resolved in "+key+": it is read before the variables are"
		if env, ok := auth.GetEnvFor(key); ok {
			detail = "Set the " + env + " environment variable to configure it at run time."
		}
	}
	d := fmt.Sprintf("Severity: %s, Summary: %q", severity, summary)
	if detail != "" {
		d += fmt.Sprintf(", Detail: %q", detail)
	}
	path := g.pathExpr(n.target, loops)
	if strings.Contains(cond, path) {
		// The condition reads the locations at the path too: build it once.
		line(w, "if p := %s; %s {\ndiags = diags.Extend(placeAt(r, p, diag.Diagnostics{{%s}}))\n}", path, strings.ReplaceAll(cond, path, "p"), d)
		return
	}
	line(w, "if %s {\ndiags = diags.Extend(placeAt(r, %s, diag.Diagnostics{{%s}}))\n}", cond, path, d)
}

// callArgs are the argument expressions of a call, the statements that compute those below a
// pointer, and the statements that start and wait for its effects: those go inside the rule's
// guard, so that an effect runs only for a rule that runs.
type callArgs struct {
	exprs   []string
	prelude string
	effects string
}

func (g *generator) args(n *node, loops []loop) callArgs {
	// A let's and an effect's temporaries are named after it: they share one scope.
	prefix := "arg"
	if n.rule.kind == kindLet || n.rule.kind == kindEffect {
		prefix = n.rule.fn
	}
	var prelude, starts, gets bytes.Buffer
	out := make([]string, len(n.args))
	for i, b := range n.args {
		name := n.rule.params[i].name
		temp := prefix + strings.ToUpper(name[:1]) + name[1:]
		switch {
		case b.ctx:
			out[i] = "ctx"
		case b.bundle:
			out[i] = "b"
		case b.bundleField != "" && b.updates:
			out[i] = "&b." + b.bundleField
		case b.bundleField != "":
			out[i] = "b." + b.bundleField
		case b.keyName != "":
			out[i] = strconv.Quote(b.keyName)
		case b.reference:
			out[i] = "r.ReferenceAt(" + g.pathExpr(n.target, loops) + ")"
		case b.envVar != "":
			out[i] = "env.Get(ctx, " + strconv.Quote(b.envVar) + ")"
		case b.key:
			out[i] = loops[len(loops)-1].key
		case b.path:
			out[i] = g.pathExpr(n.target, loops)
		case b.location:
			out[i] = "r.GetLocationOf(" + g.pathExpr(n.target, loops) + ")"
		case b.literal != "":
			out[i] = b.literal
		case b.written != nil:
			out[i] = "isWritten(r, " + g.pathExpr(b.written, loops) + ")"
		case b.let != "":
			out[i] = namedVar(g.named[b.let])
		case b.inline != nil:
			// The effect of this entry is created here, inside the rule's guard.
			eff := namedVar(b.inline.rule)
			ia := g.args(b.inline, loops)
			sources := make([]string, len(b.inline.args))
			for j, ib := range b.inline.args {
				if ib.effect != "" {
					sources[j] = namedVar(g.named[ib.effect])
				} else {
					sources[j] = "val(" + ia.exprs[j] + ")"
				}
			}
			starts.WriteString(ia.prelude)
			line(&starts, "%s := effect%d(&effs, %t, %s, %s)", eff, len(b.inline.args), b.inline.rule.sync, b.inline.rule.fn, strings.Join(sources, ", "))
			if b.lazy {
				out[i] = eff + ".get"
				continue
			}
			line(&starts, "%s.start()", eff)
			line(&gets, "%s, err := %s.get()\nif err != nil {\ndiags = diags.Extend(diag.FromErr(err))\nreturn diags\n}", temp, eff)
			out[i] = temp
		case b.effect != "" && (b.lazy || n.rule.kind == kindEffect):
			out[i] = namedVar(g.named[b.effect]) + ".get"
		case b.effect != "":
			eff := namedVar(g.named[b.effect])
			line(&starts, "%s.start()", eff)
			line(&gets, "%s, err := %s.get()\nif err != nil {\ndiags = diags.Extend(diag.FromErr(err))\nreturn diags\n}", temp, eff)
			out[i] = temp
		case b.stage == stageRaw && !b.live:
			out[i] = rawName(b)
		default:
			expr, nils := g.accessRead(b.field, loops)
			// The guard of a rule on its field already tests the pointers on the way to it.
			if b.addr {
				nils = nil
			}
			nils = slices.DeleteFunc(nils, func(c string) bool { return g.known[c] })
			if len(nils) > 0 {
				line(&prelude, "var %s %s\nif %s {\n%s = %s\n}", temp, g.typeSrc(b.field.typ), strings.Join(nils, " && "), temp, expr)
				expr = temp
			}
			if b.embed != "" {
				expr += "." + b.embed
			}
			if b.addr {
				expr = "&" + expr
			}
			out[i] = expr
		}
		if b.present {
			out[i] = g.presentExpr(b.field, out[i], loops)
		}
		if b.deref {
			out[i] = "deref(" + out[i] + ")"
		}
	}
	// All effects of the call start before the first wait, so that they run at the same time; a
	// single one starts when it is waited for.
	if strings.Count(gets.String(), ".get()") < 2 {
		var kept []string
		for l := range strings.SplitSeq(strings.TrimSuffix(starts.String(), "\n"), "\n") {
			if !strings.HasSuffix(l, ".start()") {
				kept = append(kept, l)
			}
		}
		starts.Reset()
		if len(kept) > 0 && kept[0] != "" {
			starts.WriteString(strings.Join(kept, "\n") + "\n")
		}
	}
	return callArgs{exprs: out, prelude: prelude.String(), effects: starts.String() + gets.String()}
}

// presentExpr is whether field f, read as expr, is present: not the zero value of its type (a
// pointer to false is present). A struct held by value is always there.
func (g *generator) presentExpr(f *configField, expr string, _ []loop) string {
	if f.typ.Kind() == reflect.Struct {
		return "true"
	}
	if f.typ.Kind() == reflect.Bool {
		return expr
	}
	return expr + " != " + g.zero(f.typ)
}

// access is the expression of f from the innermost loop that holds it, and the pointers on the
// way that must not be nil.
func (g *generator) access(f *configField, loops []loop) (string, []string) {
	cur, start := "r", 0
	for _, l := range loops {
		for j, st := range f.steps {
			if st.field == "" && st.segs == l.segs {
				if j == len(f.steps)-1 {
					return l.container + "[" + l.key + "]", nil
				}
				cur, start = l.elem, j+1
			}
		}
	}
	var nils []string
	for j := start; j < len(f.steps); j++ {
		cur += "." + f.steps[j].field
		if j < len(f.steps)-1 && f.steps[j].ptr {
			nils = append(nils, cur+" != nil")
		}
	}
	return cur, nils
}

// accessRead is access for a read: an entry that its loop holds in a variable is read from it.
func (g *generator) accessRead(f *configField, loops []loop) (string, []string) {
	expr, nils := g.access(f, loops)
	for _, l := range loops {
		if l.bound {
			expr = strings.Replace(expr, l.container+"["+l.key+"]", l.elem, 1)
		}
	}
	return expr, nils
}

// pathExpr builds the path of f at the current map keys and list indexes.
func (g *generator) pathExpr(f *configField, loops []loop) string {
	g.imports["github.com/databricks/cli/libs/structs/structpath"] = "structpath"
	var parts []string
	k := 0
	for _, s := range f.segs {
		if isWildcard(s) {
			parts = append(parts, loops[k].key)
			k++
		} else {
			parts = append(parts, strconv.Quote(s))
		}
	}
	return "structpath.NewPath(nil, " + strings.Join(parts, ", ") + ")"
}

func (g *generator) assign(w *bytes.Buffer, target, call, second string, typ reflect.Type, wrap bool, path func() string, forceSend [2]string) {
	v := "v"
	if wrap {
		v = "new(v)"
	}
	switch {
	case second == "" && wrap:
		line(w, "%s = new(%s)", target, call)
	case second == "":
		line(w, "%s = %s", target, call)
	case second == "bool" && forceSend[0] != "":
		// A zero that is set is sent: the SDK records it in ForceSendFields.
		line(w, "if v, ok := %s; ok {\n%s = %s\nif v == %s {\nforceSend(&%s, %q, true)\n}\n} else {\n%s = %s\nforceSend(&%s, %q, false)\n}",
			call, target, v, g.zero(typ), forceSend[0], forceSend[1], target, g.zero(typ), forceSend[0], forceSend[1])
	case second == "bool" && wrap && typ.Elem().Comparable():
		// An equal value stays where it is.
		line(w, "if v, ok := %s; ok {\nif %s == nil || *%s != v {\n%s = new(v)\n}\n} else {\n%s = nil\n}", call, target, target, target, target)
	case second == "bool":
		line(w, "if v, ok := %s; ok {\n%s = %s\n} else {\n%s = %s\n}", call, target, v, target, g.zero(typ))
	case second == "diag.Diagnostics":
		line(w, "v, d := %s\ndiags = diags.Extend(located(r, d))\nif d.HasError() {\nreturn diags\n}\n%s = %s", call, target, v)
	case second == "[][]int":
		// The rule rebuilt a list: sources says which old element each new one came from, so that
		// the elements keep their locations.
		g.imports["github.com/databricks/cli/libs/structs/structpath"] = "structpath"
		line(w, "if v, sources := %s; sources != nil {\n%s = %s\nr.UpdateSequence(%s, sources)\n}", call, target, v, path())
	}
}

// forceSendOf is, for a field of a basic type in a struct with ForceSendFields, that list and the
// field's Go name: where a zero that is set is recorded. Empty otherwise.
func (g *generator) forceSendOf(f *configField, expr string) [2]string {
	switch f.typ.Kind() {
	case reflect.Bool, reflect.String, reflect.Int, reflect.Int64, reflect.Int32, reflect.Float64, reflect.Float32:
	default:
		return [2]string{}
	}
	last := f.steps[len(f.steps)-1]
	i := strings.LastIndex(expr, ".")
	if last.field == "" || i < 0 || expr[i+1:] != last.field {
		return [2]string{}
	}
	t := reflect.TypeFor[config.Root]()
	for _, st := range f.steps[:len(f.steps)-1] {
		for t.Kind() == reflect.Pointer {
			t = t.Elem()
		}
		if st.field == "" || st.list {
			if st.field != "" {
				sf, _ := t.FieldByName(st.field)
				t = sf.Type
			}
			for t.Kind() == reflect.Pointer || t.Kind() == reflect.Map || t.Kind() == reflect.Slice {
				t = t.Elem()
			}
			continue
		}
		sf, ok := t.FieldByName(st.field)
		if !ok {
			return [2]string{}
		}
		t = sf.Type
	}
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t.Kind() != reflect.Struct {
		return [2]string{}
	}
	if _, ok := t.FieldByName("ForceSendFields"); !ok {
		return [2]string{}
	}
	return [2]string{expr[:i] + ".ForceSendFields", last.field}
}

// wraps reports whether a rule returns a T for a *T field: the field gets a pointer to it.
func (g *generator) wraps(r *rule, f *configField) bool {
	return f.typ.Kind() == reflect.Pointer && !strings.HasPrefix(r.result, "*") && r.result != "any"
}

// wrapComment makes text a // comment of lines up to 100 characters.
func wrapComment(text string) string {
	var lines []string
	cur := "//"
	for word := range strings.FieldsSeq(text) {
		if len(cur)+1+len(word) > 100 {
			lines = append(lines, cur)
			cur = "//"
		}
		cur += " " + word
	}
	return strings.Join(append(lines, cur), "\n")
}

func line(w *bytes.Buffer, format string, a ...any) {
	fmt.Fprintf(w, format+"\n", a...)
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

// typeName is how the source names a named type, without importing its package.
func typeName(t reflect.Type) string {
	return path.Base(t.PkgPath()) + "." + t.Name()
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
