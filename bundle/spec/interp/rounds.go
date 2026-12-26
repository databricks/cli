package interp

import (
	"slices"
	"strconv"
	"strings"

	"github.com/databricks/cli/bundle/spec/rt"
	"github.com/databricks/cli/libs/diag"
)

// A cycle of references (spec X4). Go resolves in rounds: a round substitutes every reference with the
// value its target had when the round began. Without a cycle the result is the order-free value. With
// one, the rounds show: a cycle through strings only is an error of the round, and a cycle through a
// map or a list nests the value once more per round until the last round, with a warning.

// tooDeep is the warning of the last round (Go resolve_variable_references.go).
const tooDeep = "Variables references are too deep, stopping resolution after 11 rounds. Unresolved variables may remain."

// noteCycle marks the fields on a cycle of references, from the target p to the field being computed,
// and reports the cycle once: the error of a cycle through strings, else the warning of the last round.
func (in *Interp) noteCycle(p path) {
	key := p.String()
	i := slices.Index(in.stack, key)
	if i < 0 || in.cyclic[key] {
		return
	}
	strs := true
	for _, q := range in.stack[i:] {
		in.cyclic[q] = true
		if l, ok := in.layers[q]; ok && (l.v.K == mapv || l.v.K == list) {
			strs = false
		}
	}
	if strs {
		in.stringCycle = true
		in.Diags = append(in.Diags, Diag{Severity: diag.Error, Summary: in.stringCycleText(in.stack[i:]), ofRefs: true})
	} else if !in.warnedDeep {
		in.warnedDeep = true
		in.Diags = append(in.Diags, Diag{Severity: diag.Warning, Summary: tooDeep})
	}
}

// rounds is the value v after n rounds: in round k every reference of its strings is replaced by the
// value its target has after k rounds (the value at the start of the round).
func (in *Interp) rounds(v *Value, n int) *Value {
	for k := range n {
		v = in.round(v, k)
	}
	return v
}

// afterRounds is the value of the field p after k rounds, from its input.
func (in *Interp) afterRounds(p path, k int) *Value {
	key := p.String() + "#" + strconv.Itoa(k)
	if v, ok := in.roundMemo[key]; ok {
		return v
	}
	v := in.layerOf(p).v
	if k > 0 {
		v = in.round(in.afterRounds(p, k-1), k-1)
	}
	in.roundMemo[key] = v
	return v
}

// round is one round on v: the references are replaced by the values of their targets after k rounds.
func (in *Interp) round(v *Value, k int) *Value {
	switch v.K {
	case mapv:
		out := &Value{K: mapv, Fields: map[string]*Value{}, Loc: v.Loc, KeyLoc: v.KeyLoc}
		for _, f := range v.Keys {
			out.Set(f, in.round(v.Fields[f], k))
		}
		return out
	case list:
		out := &Value{K: list, Loc: v.Loc}
		for _, e := range v.Elems {
			out.Elems = append(out.Elems, in.round(e, k))
		}
		return out
	case scalar:
		text := v.Raw
		if s, ok := v.V.(string); ok && (text == "" || s != text) {
			text = s
		}
		if !rt.HasRefText(text) {
			return v
		}
		if rt.IsPure(text) {
			name := rt.Refs(text)[0]
			if in.refMode(name) != "resolve" {
				return v
			}
			t := in.targetAfter(refPath(name), k)
			if !t.IsSet() {
				return v
			}
			out := *t
			out.Loc = v.Loc
			return &out
		}
		out := Str(resolveText(text, func(name string) (rt.Opt[string], bool) {
			if in.refMode(name) != "resolve" {
				return rt.Opt[string]{}, false
			}
			s, ok := in.targetAfter(refPath(name), k).Text()
			return rt.Opt[string]{V: s, Ok: ok}, ok
		}))
		out.Loc = v.Loc
		return out
	default:
	}
	return v
}

// targetAfter is the value of a reference target after k rounds: its final value, unless it is on a
// cycle.
func (in *Interp) targetAfter(p path, k int) *Value {
	key := p.String()
	if in.busy[key] || in.cyclic[key] {
		return in.afterRounds(p, k)
	}
	v := in.final(p)
	if in.cyclic[key] {
		return in.afterRounds(p, k)
	}
	return v
}

// stringCycleText is Go's error for a cycle of references through strings (libs/dyn/dynvar/resolve.go:
// 112-141): the first field, in the order of the paths, whose references lead into the cycle, then the
// references as written. Go follows a reference whose target is itself a string with references.
func (in *Interp) stringCycleText(segment []string) string {
	var sites []string
	texts := map[string]string{}
	var walk func(p path, v *Value)
	walk = func(p path, v *Value) {
		switch v.K {
		case mapv:
			for _, k := range v.Keys {
				walk(p.with(seg{Key: k}), v.Fields[k])
			}
		case list:
			for i, e := range v.Elems {
				walk(p.with(seg{Idx: i, IsIdx: true}), e)
			}
		case scalar:
			if s, ok := v.V.(string); ok && len(rt.Refs(s)) > 0 {
				sites = append(sites, p.String())
				texts[p.String()] = s
			}
		default:
		}
	}
	walk(nil, in.tree)
	slices.Sort(sites)
	var chase func(text string, seen []string) string
	chase = func(text string, seen []string) string {
		for _, dep := range rt.Refs(text) {
			if in.refMode(dep) != "resolve" {
				continue
			}
			if slices.Contains(seen, dep) {
				return strings.Join(append(seen, dep), " -> ")
			}
			t := in.layerOf(refPath(dep)).v
			if s, ok := t.V.(string); ok && t.K == scalar && len(rt.Refs(s)) > 0 {
				if c := chase(s, append(slices.Clone(seen), dep)); c != "" {
					return c
				}
			}
		}
		return ""
	}
	for _, site := range sites {
		if c := chase(texts[site], []string{site}); c != "" {
			return "cycle detected in field resolution: " + c
		}
	}
	return "cycle detected in field resolution: " + strings.Join(segment, " -> ")
}
