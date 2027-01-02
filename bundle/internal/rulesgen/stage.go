package main

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
)

// The stages of initialize, in the order it runs them. Each is one generated function, and the
// generator puts every rule in one: no rule names where it runs.
const (
	// runRawInput runs before variables are resolved: the defaults, the fields that a ${...}
	// reference can point to (bundle.* and workspace.*), and the rules that read @raw.
	runRawInput = iota
	// runResolvedInput runs after the variables outside resources are resolved: the other rewrites,
	// sets and checks of fields outside resources.
	runResolvedInput
	// runNormalize runs on resources each time a resource is added or changed, from YAML or
	// Python: the rules that read nothing outside the resource they write.
	runNormalize
	// runInitialize runs on a resource once, when it is added: the rules that apply settings of
	// the bundle (the presets) to it.
	runInitialize
	// runFinal runs after all resources are loaded, Python's included: the checks and outputs
	// that read resources, and the rules marked //spec:final.
	runFinal
)

var stages = []struct {
	name, doc string
}{
	{"RawInput", "runs before variables are resolved: the defaults, the rules that write bundle.* and workspace.*, which references can point to, and the rules that read a field as written (@raw)."},
	{"ResolvedInput", "runs after the variables outside resources are resolved: the other rules on fields outside resources."},
	{"NormalizeResources", "runs on the resources each time some are added or changed: the rules that read nothing outside the resource they write, other than defaults."},
	{"InitializeResources", "runs on resources once, when they are added: the rules that apply settings of the bundle, such as the presets, to them, and the defaults of resources."},
	{"Final", "runs after all resources are loaded, those of Python included: the checks and outputs that read resources, and the rules marked //spec:final."},
}

// input is a value a node reads: a field (at a stage) or a field of bundle.Bundle. reader is the
// rule that reads it: the node's own, or a let or an effect it uses.
type input struct {
	field       *configField
	stage       string
	bundleField string
	reader      *rule
}

// inputs lists what n reads, itself and through the lets and effects it uses.
func (g *generator) inputs(n *node) ([]input, error) {
	var out []input
	seen := map[string]bool{}
	var walk func(m *node) error
	walk = func(m *node) error {
		tmp := &node{rule: m.rule, target: m.target}
		for _, p := range m.rule.params {
			b, err := g.bindParam(tmp, p)
			if err != nil {
				return m.rule.errorf("%v", err)
			}
			tmp.args = append(tmp.args, b)
			switch {
			case b.field != nil:
				out = append(out, input{field: b.field, stage: b.stage, reader: m.rule})
			case b.updates:
				// Not an input: a rule that updates a field is not ordered after the other rules that do.
			case b.bundleField != "":
				out = append(out, input{bundleField: b.bundleField, reader: m.rule})
			case b.let != "" || b.effect != "":
				name := b.let + b.effect
				if seen[name] {
					continue
				}
				seen[name] = true
				nr := g.named[name]
				// An effect per entry reads the fields of the entry of the rule that uses it, and nothing
				// else: its fields are the rule's own inputs, not one from outside the resource.
				var target *configField
				if nr.kind == kindEffect && g.perEntry(nr) {
					target = n.target
				}
				if err := walk(&node{rule: nr, target: target}); err != nil {
					return err
				}
				if target == nil {
					out = append(out, input{reader: nr, stage: "named"})
				}
			}
		}
		return nil
	}
	return out, walk(n)
}

func underResources(path string) bool {
	return path == "resources" || strings.HasPrefix(path, "resources.")
}

// referenceable reports whether a ${...} reference resolved outside resources can point to path.
func referenceable(path string) bool {
	return atOrBelow(path, "bundle") || atOrBelow(path, "workspace")
}

// inResource reports whether f is a field of the resource that target is a field of.
func inResource(f, target *configField) bool {
	return len(f.segs) >= 3 && len(target.segs) >= 3 && f.segs[0] == "resources" &&
		isWildcard(f.segs[2]) && slices.Equal(f.segs[:3], target.segs[:3])
}

// bounds are the earliest stage a node may run in, for its kind, and the latest, for what it
// writes and how it reads.
func (g *generator) bounds(n *node, in []input) (floor, ceil int, err error) {
	r := n.rule
	raw := slices.ContainsFunc(in, func(i input) bool { return i.stage == stageRaw })
	readsResources := n.target != nil && underResources(n.target.path) ||
		slices.ContainsFunc(in, func(i input) bool { return i.field != nil && underResources(i.field.path) })
	if r.final && (r.kind == kindCheck || r.kind == kindOutput || n.target == nil || !underResources(n.target.path)) {
		return 0, 0, r.errorf("//spec:final is for a default, a rewrite or a set on resources")
	}
	switch r.kind {
	case kindDefault, kindRewrite, kindSet:
		if underResources(n.target.path) {
			if raw {
				return 0, 0, r.errorf("a rule on resources reads @raw: resources are written after the variables are resolved")
			}
			if r.final {
				return runFinal, runFinal, nil
			}
			// A bundle field that no output sets, such as the bundle root, is the same for every
			// resource, so it does not keep the rule from running on each normalization.
			own := !slices.ContainsFunc(in, func(i input) bool {
				return i.bundleField == "" && (i.field == nil || !inResource(i.field, n.target))
			})
			// A default waits for the presets of the resource it sets, which run in InitializeResources,
			// and runs once the resource is added: it never starts in NormalizeResources.
			if own && r.kind != kindDefault {
				return runNormalize, runInitialize, nil
			}
			return runInitialize, runInitialize, nil
		}
		if r.kind == kindDefault || raw || referenceable(n.target.path) {
			return runRawInput, runRawInput, nil
		}
		return runResolvedInput, runResolvedInput, nil
	case kindCheck:
		if raw {
			return runRawInput, runRawInput, nil
		}
		if readsResources {
			return runFinal, runFinal, nil
		}
		// A check of a resolved value runs last: nothing reads a check, and its error then ends the
		// run where the checks of the mutators did, after everything it does not depend on. One of
		// effects and lets only runs as soon as they are there.
		if slices.ContainsFunc(in, func(i input) bool { return i.field != nil && i.stage == stageFinal }) {
			return runFinal, runFinal, nil
		}
		return runRawInput, runFinal, nil
	case kindOutput:
		if raw {
			return runRawInput, runRawInput, nil
		}
		if readsResources {
			return runFinal, runFinal, nil
		}
		return runRawInput, runFinal, nil
	}
	return 0, 0, r.errorf("no stage for a %s", r.kind)
}

// beforeResourceDefault reports whether n, a rewrite or a set of a field of a resource, runs before
// w, the default of that field: the default applies once the resource is added, after what
// normalizes the field each time resources are added or changed.
func beforeResourceDefault(n, w *node) bool {
	return w.rule.kind == kindDefault && !w.rule.final && underResources(w.target.path) &&
		writes(n) && n.rule.kind != kindDefault && n.target.path == w.target.path
}

// writersOf are the nodes whose writes a read of in waits for, as order does within a stage.
func writersOf(all *group, n *node, in input) []*node {
	var out []*node
	for _, id := range slices.Sorted(maps.Keys(all.nodes)) {
		w := all.nodes[id]
		if w == n {
			continue
		}
		if beforeResourceDefault(n, w) {
			continue
		}
		switch {
		case in.bundleField != "":
			if w.rule.kind == kindOutput && w.rule.output == in.bundleField || updatesField(w.rule, in.bundleField) {
				out = append(out, w)
			}
		case in.field == nil || in.stage == stageRaw:
		case in.stage == stageDefaulted:
			if w.rule.kind == kindDefault && overlaps(w.target.path, in.field.path) {
				out = append(out, w)
			}
		case writes(w) && overlaps(w.target.path, in.field.path):
			out = append(out, w)
		}
	}
	return out
}

// assignStages puts each node in the earliest stage its kind allows that runs after the rules
// that write what it reads. A node that would have to run after the latest stage it may run in
// is an error: it reads a value that is not there yet.
func (g *generator) assignStages(all *group) (map[string]int, error) {
	type info struct {
		in          []input
		floor, ceil int
	}
	infos := map[string]*info{}
	stage := map[string]int{}
	ids := slices.Sorted(maps.Keys(all.nodes))
	for _, id := range ids {
		n := all.nodes[id]
		in, err := g.inputs(n)
		if err != nil {
			return nil, err
		}
		floor, ceil, err := g.bounds(n, in)
		if err != nil {
			return nil, err
		}
		infos[id] = &info{in: in, floor: floor, ceil: ceil}
		stage[id] = floor
	}
	for changed := true; changed; {
		changed = false
		for _, id := range ids {
			n, inf := all.nodes[id], infos[id]
			s, ceil := stage[id], inf.ceil
			for _, in := range inf.in {
				for _, w := range writersOf(all, n, in) {
					if stage[w.id] > s {
						if stage[w.id] > ceil {
							what := in.bundleField
							if in.field != nil {
								what = in.field.path
							}
							return nil, n.rule.errorf("runs %s, but %s reads %s, which %s writes later, %s", stages[ceil].name, in.reader.fn, what, w.rule.fn, stages[stage[w.id]].name)
						}
						s = stage[w.id]
					}
				}
			}
			if s != stage[id] {
				stage[id] = s
				changed = true
			}
		}
	}
	// A value read before a rewrite is read in the rewrite's stage or before it: a check of what
	// the rewrite changes runs with it.
	for _, id := range ids {
		n := all.nodes[id]
		for _, in := range infos[id].in {
			// A writer reads its own field before it writes; its order among the other writers of
			// the field is that of the stages.
			if in.field == nil || in.stage != stageDefaulted || writes(n) && in.field == n.target {
				continue
			}
			for _, w := range all.nodes {
				if w != n && w.rule.kind == kindRewrite && overlaps(w.target.path, in.field.path) && stage[w.id] < stage[id] {
					stage[id] = stage[w.id]
				}
			}
		}
	}
	for _, id := range ids {
		n := all.nodes[id]
		for _, in := range infos[id].in {
			for _, w := range writersOf(all, n, in) {
				if stage[w.id] > stage[id] {
					return nil, n.rule.errorf("runs %s, but %s writes what it reads later, %s", stages[stage[id]].name, w.rule.fn, stages[stage[w.id]].name)
				}
			}
		}
	}
	return stage, nil
}

// entryGroup is the group of an entry: the nodes that compute its targets, and those that write
// what they read.
func (g *generator) entryGroup(all *group, en entry) (*group, error) {
	gr := newGroup(en.name)
	var pending []*node
	add := func(n *node) {
		if gr.nodes[n.id] == nil {
			gr.nodes[n.id] = &node{id: n.id, rule: n.rule, target: n.target, order: n.order, deps: map[string]bool{}}
			pending = append(pending, n)
		}
	}
	for _, t := range en.targets {
		found := false
		for _, id := range slices.Sorted(maps.Keys(all.nodes)) {
			n := all.nodes[id]
			if n.rule.kind == kindOutput && n.rule.output == t || writes(n) && n.target.path == t || n.rule.kind == kindCheck && n.rule.fn == t {
				add(n)
				found = true
			}
		}
		if !found {
			return nil, fmt.Errorf("%s: //spec:entry %s: no rule computes %s", en.pos, en.name, t)
		}
	}
	for len(pending) > 0 {
		n := pending[0]
		pending = pending[1:]
		in, err := g.inputs(n)
		if err != nil {
			return nil, err
		}
		for _, i := range in {
			for _, w := range writersOf(all, n, i) {
				add(w)
			}
		}
	}
	return gr, nil
}

func newGroup(name string) *group {
	return &group{name: name, nodes: map[string]*node{}, raw: map[string]binding{}}
}

// oneCheckPerField fails when two checks of the same field run in the same stage: what is valid
// for a field is read in one function. The field is the path the rule names, so a check of every
// resource (resources.*.*) and a check of one resource type are of different fields.
func oneCheckPerField(all *group, stageOf map[string]int) error {
	first := map[string]*node{}
	reported := map[[2]*rule]bool{}
	var errs []error
	for _, id := range slices.Sorted(maps.Keys(all.nodes)) {
		n := all.nodes[id]
		if n.rule.kind != kindCheck || n.rule.table != "" || n.target == nil {
			continue
		}
		key := fmt.Sprintf("%d %s", stageOf[id], declaredTarget(n.rule, n.target.path))
		o, ok := first[key]
		if !ok {
			first[key] = n
			continue
		}
		if o.rule != n.rule {
			a, b := o.rule, n.rule
			if b.index < a.index {
				a, b = b, a
			}
			if !reported[[2]*rule{a, b}] {
				reported[[2]*rule{a, b}] = true
				errs = append(errs, b.errorf("checks %s, as %s does, in %s: merge them into one check", declaredTarget(n.rule, n.target.path), a.fn, stages[stageOf[id]].name))
			}
		}
	}
	return errors.Join(errs...)
}

// declaredTarget is the path of the rule's targets that path is expanded from.
func declaredTarget(r *rule, path string) string {
	for _, t := range r.targets {
		if slices.Contains(expandResourceTypes([]string{t}), path) {
			return t
		}
	}
	return path
}
