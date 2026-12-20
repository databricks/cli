package streammerge

import (
	"slices"
	"strings"

	"github.com/databricks/cli/bundle/spec/yamlevent"
)

// Options of a merge.
type Options struct {
	// SelectTarget overlays the target Target on the top level and drops the targets (stage target);
	// otherwise the files are only merged (stage load). An empty Target is the target the bundle
	// implies: its only one, or the one marked default.
	SelectTarget bool
	Target       string
	// FoldKeyed merges the elements of a keyed list that have the same key (spec N3). The old pipeline
	// does that in Initialize, after the load and target stages, so it is off for those stages.
	FoldKeyed bool
}

// targetMerged are the top-level sections a target is merged into (Go MergeTargetOverrides, spec L9).
var targetMerged = []string{"bundle", "workspace", "artifacts", "resources", "sync", "permissions", "presets"}

// Merge merges the streams in order (the root file first) into one stream.
func Merge(streams []*yamlevent.Stream, schema *Schema, opts Options) *Merged {
	g := newMerger(streams, schema, opts.FoldKeyed)
	var roots []ref
	for i, s := range streams {
		if len(s.Events) > 0 {
			roots = append(roots, ref{s: int32(i), i: 0})
		}
	}
	lv := g.level()
	vals, ok := g.prepare(lv, roots)
	if !ok {
		return g.out
	}
	vals = slices.Clone(vals)
	if len(vals) > 0 && g.kindOf(vals[0]) != yamlevent.KindMapStart {
		g.errorf(vals[0], "the root of the bundle is not a map")
		return g.out
	}
	var inj []injection
	if opts.SelectTarget {
		inj, ok = g.targetInjections(vals, opts.Target)
		if !ok {
			return g.out
		}
	}
	g.mergeMap(vals, inj)
	return g.out
}

// children are the values of key in each of the maps maps, in order, without the nulls (an absent
// key and a null are the same, K2).
func (g *merger) children(maps []ref, key string) []ref {
	var out []ref
	for _, m := range maps {
		if g.kindOf(m) != yamlevent.KindMapStart {
			continue
		}
		if v, ok := g.lookup(m, key); ok && g.kindOf(v) != yamlevent.KindInvalid {
			out = append(out, v)
		}
	}
	return out
}

// keysOf are the keys of the maps, in first-seen order.
func (g *merger) keysOf(maps []ref) []string {
	var out []string
	for _, m := range maps {
		if g.kindOf(m) != yamlevent.KindMapStart {
			continue
		}
		lv := &level{}
		g.collect(lv, m, 0)
		for _, s := range lv.slots {
			if !slices.Contains(out, string(s.text)) {
				out = append(out, string(s.text))
			}
		}
	}
	return out
}

// targetInjections are the changes the selected target makes to the top level (Go
// MergeTargetOverrides; spec L8, L9, L10): the merged sections, the replaced ones, the target's
// variables, and the targets dropped. The target is itself merged from every file that writes it: its
// values are the spans in those files, so the overlay is one merge with more inputs per key.
func (g *merger) targetInjections(roots []ref, name string) ([]injection, bool) {
	section := "targets"
	sections := g.children(roots, section)
	if len(sections) == 0 && len(g.children(roots, "environments")) > 0 {
		// environments is the old name of targets
		section = "environments"
		sections = g.children(roots, section)
	}
	names := g.keysOf(sections)
	if name == "" {
		name = g.impliedTarget(sections, names)
		if name == "" {
			g.errorf(ref{s: -1}, "please specify target")
			return nil, false
		}
	}
	if !slices.Contains(names, name) {
		if len(names) > 0 || name != "default" {
			g.errorf(ref{s: -1}, "%s: no such target. Available targets: %s", name, strings.Join(slices.Sorted(slices.Values(names)), ", "))
			return nil, false
		}
		// a bundle without targets has the default target, an empty one (Go DefineDefaultTarget)
	}
	tgt := g.children(sections, name)

	var inj []injection
	for _, k := range targetMerged {
		if refs := g.children(tgt, k); len(refs) > 0 && k != "bundle" {
			inj = append(inj, injection{key: k, mode: injAppend, refs: refs})
		}
	}
	// bundle: the target's bundle section, its mode and cluster_id (replacing), its git (merged into
	// bundle.git), and the name of the target. The bundle section is made when there is none.
	// SelectTarget writes the name as bundle.target and, for compatibility, bundle.environment.
	bundle := []injection{{key: "target", mode: injSynth, synth: name}, {key: "environment", mode: injSynth, synth: name}}
	if refs := g.children(tgt, "mode"); len(refs) > 0 {
		bundle = append(bundle, injection{key: "mode", mode: injReplace, refs: refs})
	}
	if refs := g.children(tgt, "cluster_id"); len(refs) > 0 {
		bundle = append(bundle, injection{key: "cluster_id", mode: injReplace, refs: refs})
	}
	if refs := g.children(tgt, "git"); len(refs) > 0 {
		bundle = append(bundle, injection{key: "git", mode: injAppend, refs: refs})
	}
	inj = append(inj, injection{key: "bundle", mode: injAppend, refs: g.children(tgt, "bundle"), sub: bundle})
	if refs := g.children(tgt, "run_as"); len(refs) > 0 {
		inj = append(inj, injection{key: "run_as", mode: injReplace, refs: refs})
	}
	vars, ok := g.targetVariables(roots, name, g.children(tgt, "variables"))
	if !ok {
		return nil, false
	}
	if len(vars) > 0 {
		inj = append(inj, injection{key: "variables", mode: injSub, sub: vars})
	}
	return append(inj, injection{key: "targets", mode: injDrop}, injection{key: "environments", mode: injDrop}), true
}

// impliedTarget is the only target, or the only one marked default (spec let implied_target).
func (g *merger) impliedTarget(sections []ref, names []string) string {
	if len(names) == 1 {
		return names[0]
	}
	var defaults []string
	for _, n := range names {
		refs := g.children(g.children(sections, n), "default")
		if len(refs) > 0 {
			last := refs[len(refs)-1]
			if e := g.ev(last); e.Kind == yamlevent.KindScalar && yamlevent.Value(e.Tag, g.out.Streams[last.s].Text(last.i)) == true {
				defaults = append(defaults, n)
			}
		}
	}
	if len(defaults) == 1 {
		return defaults[0]
	}
	return ""
}

// targetVariables are the injections of the target's variables (Go MergeTargetOverrides, spec L8):
// a variable written in its short form is its default; a target default replaces the base default
// and drops the base lookup; a target lookup replaces the lookup and drops the default. A variable
// the base does not define is an error.
func (g *merger) targetVariables(roots []ref, target string, tvars []ref) ([]injection, bool) {
	if len(tvars) == 0 {
		return nil, true
	}
	defined := g.keysOf(g.children(roots, "variables"))
	var out []injection
	for _, name := range g.keysOf(tvars) {
		var defs []ref
		for _, v := range g.children(tvars, name) {
			v.wrap = g.shortForm(v)
			defs = append(defs, v)
		}
		if !slices.Contains(defined, name) {
			g.errorf(ref{s: -1}, "failed to perform target override for target=%s: variable %s is not defined but is assigned a value", target, name)
			return nil, false
		}
		lookup, dflt := g.children(defs, "lookup"), g.children(defs, "default")
		switch {
		case len(lookup) > 0:
			out = append(out, injection{key: name, sub: []injection{{key: "lookup", mode: injReplace, refs: lookup}, {key: "default", mode: injDrop}}})
		case len(dflt) > 0:
			out = append(out, injection{key: name, sub: []injection{{key: "default", mode: injReplace, refs: dflt}, {key: "lookup", mode: injDrop}}})
		}
	}
	return out, true
}
