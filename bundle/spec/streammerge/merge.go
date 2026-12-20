// Package streammerge merges the files of a bundle (the root file, its includes, and the selected
// target) on event streams (bundle/spec/yamlevent) instead of trees. It is a prototype: it stops at
// one merged event stream, with a source position on every event, that a decoder would consume once.
// It does no decoding into structs, runs no rules and resolves no variables.
//
// The merge keeps one cursor per input. At a map it builds, per input, a small index of key to value
// span (the only buffering: spans, not copied subtrees), emits the keys in the order the tree merge
// produces (first seen, later files appending their new keys), and recurses with the cursors at the
// spans. A subtree that only one input writes is copied event by event. Anchors and merge keys are
// expanded from their spans when a map is indexed.
package streammerge

import (
	"bytes"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/databricks/cli/bundle/spec/yamlevent"

	"github.com/databricks/cli/libs/diag"
)

// ref is a value in an input: event i of stream s. wrap marks a target variable written in its short
// form, which is read as {default: <value>} (spec L8): the wrapper is never built, the merge reads the
// value through it.
type ref struct {
	s, i int32
	wrap bool
}

// OutEvent is one event of the merged stream. S and I name the input event it comes from, which gives
// its text, tag and position; S is -1 for an event the merge made (a "default" key of a short-form
// target variable, bundle.target, a map a target creates), whose text is Merged.Synth[I] (-1: none).
// End is the index of the closing event of a container. More is the first of the other definitions of
// the value or key (Merged.Defs), -1 for none: a merged map or key keeps the first definition and
// accumulates the later ones; a scalar keeps the one that won and accumulates the earlier ones.
type OutEvent struct {
	Kind yamlevent.Kind
	S, I int32
	End  int32
	More int32
}

// Def is a definition in a chain of OutEvent.More.
type Def struct {
	S, I, Next int32
}

// Merged is the merged event stream and what it refers to.
type Merged struct {
	Streams []*yamlevent.Stream
	Events  []OutEvent
	Defs    []Def
	Synth   []string
	Diags   []yamlevent.Diag
}

// Text is the text of a scalar or key event.
func (m *Merged) Text(i int) string {
	e := &m.Events[i]
	if e.S < 0 {
		return m.Synth[e.I]
	}
	return m.Streams[e.S].Text(e.I)
}

// yamlevent.Tag is the tag of a scalar event.
func (m *Merged) Tag(i int) yamlevent.Tag {
	e := &m.Events[i]
	if e.S < 0 {
		return yamlevent.TagStr
	}
	return m.Streams[e.S].Events[e.I].Tag
}

// Locs are all the places that define event i: the first is the one the event takes its position
// from (none for a value the merge made), then the others in the order the merge met them.
func (m *Merged) Locs(i int) []yamlevent.Loc {
	e := &m.Events[i]
	var out []yamlevent.Loc
	if e.S >= 0 {
		out = append(out, m.loc(e.S, e.I))
	}
	for d := e.More; d >= 0; d = m.Defs[d].Next {
		out = append(out, m.loc(m.Defs[d].S, m.Defs[d].I))
	}
	return out
}

func (m *Merged) loc(s, i int32) yamlevent.Loc {
	e := &m.Streams[s].Events[i]
	return yamlevent.Loc{File: m.Streams[s].File, Line: int(e.Line), Col: int(e.Col)}
}

// injection changes the merge of one key of a map: the target overlay (spec L8, L9) is written as
// injections at the top level, at bundle and at variables.<name>.
type injection struct {
	key  string
	mode injMode
	refs []ref
	// sub are the injections into the value of the key.
	sub []injection
	// synth is the text of the scalar of injSynth.
	synth string
}

type injMode uint8

const (
	// injSub only passes sub down; injAppend merges refs after the base values; injReplace makes refs
	// the values when there is one; injDrop removes the key; injSynth replaces the value by synth.
	injSub injMode = iota
	injAppend
	injReplace
	injDrop
	injSynth
)

// merger holds the state of one merge. Its buffers are per depth: the recursion is depth first, so a
// level's buffers are reused by the siblings of a value and never by its children.
type merger struct {
	out    *Merged
	schema *Schema
	fold   bool
	path   []seg
	levels []*level
}

type seg struct {
	key []byte
	idx int
}

// level is the "buffer at the current level": for one map, the entries of every input (key and value
// spans, not copies) grouped by key.
type level struct {
	kvs   []kv
	slots []slot
	index map[string]int32
	order []int32
	vals  []ref
	keys  []ref
	prep  []ref
}

type kv struct {
	key, val ref
	slot     int32
}

// slot is one key of the merged map: its text, the entries that write it (n of them, from order[start]
// on) and the last input that wrote it, whose entry a duplicate of the same input replaces.
type slot struct {
	text      []byte
	n, start  int32
	lastInput int32
	lastKV    int32
}

const synthNone = -1

var defaultKey = []byte("default")

func newMerger(streams []*yamlevent.Stream, schema *Schema, fold bool) *merger {
	n := 0
	for _, s := range streams {
		n += len(s.Events)
	}
	return &merger{
		out:    &Merged{Streams: streams, Events: make([]OutEvent, 0, n+16)},
		schema: schema,
		fold:   fold,
	}
}

func (g *merger) level() *level {
	d := len(g.path)
	for len(g.levels) <= d {
		g.levels = append(g.levels, &level{})
	}
	return g.levels[d]
}

func (g *merger) ev(r ref) *yamlevent.Event { return &g.out.Streams[r.s].Events[r.i] }

func (g *merger) deref(r ref) ref {
	for g.ev(r).Kind == yamlevent.KindAlias {
		r.i = g.ev(r).End
	}
	return r
}

// next is the index after the value at index i of stream s: an alias is one event.
func (g *merger) next(s, i int32) int32 {
	e := &g.out.Streams[s].Events[i]
	if e.Kind == yamlevent.KindAlias {
		return i + 1
	}
	return e.End + 1
}

// kindOf is yamlevent.KindMapStart, yamlevent.KindSeqStart, yamlevent.KindScalar, or yamlevent.KindInvalid for a null.
func (g *merger) kindOf(r ref) yamlevent.Kind {
	if r.wrap {
		return yamlevent.KindMapStart
	}
	e := g.ev(r)
	if e.Kind == yamlevent.KindScalar && e.Tag == yamlevent.TagNull {
		return yamlevent.KindInvalid
	}
	return e.Kind
}

func (g *merger) emit(k yamlevent.Kind, s, i int32) int32 {
	g.out.Events = append(g.out.Events, OutEvent{Kind: k, S: s, I: i, End: int32(len(g.out.Events)), More: -1})
	return int32(len(g.out.Events) - 1)
}

func (g *merger) closeAt(open int32, k yamlevent.Kind) {
	g.out.Events[open].End = g.emit(k, synthNone, synthNone)
}

// more chains the definitions refs onto event i.
func (g *merger) more(i int32, refs []ref) {
	last := int32(-1)
	for _, r := range refs {
		g.out.Defs = append(g.out.Defs, Def{S: r.s, I: r.i, Next: -1})
		d := int32(len(g.out.Defs) - 1)
		if last < 0 {
			g.out.Events[i].More = d
		} else {
			g.out.Defs[last].Next = d
		}
		last = d
	}
}

func (g *merger) synth(text string) int32 {
	g.out.Synth = append(g.out.Synth, text)
	return int32(len(g.out.Synth) - 1)
}

func (g *merger) errorf(r ref, format string, args ...any) {
	loc := yamlevent.Loc{}
	if r.s >= 0 {
		loc = g.out.loc(r.s, r.i)
	}
	g.out.Diags = append(g.out.Diags, yamlevent.Diag{Severity: diag.Error, Summary: fmt.Sprintf(format, args...), Loc: loc, Path: g.pathString()})
}

func (g *merger) pathString() string {
	var sb strings.Builder
	for _, s := range g.path {
		if s.key == nil {
			sb.WriteString("[" + strconv.Itoa(s.idx) + "]")
			continue
		}
		if sb.Len() > 0 {
			sb.WriteByte('.')
		}
		sb.Write(s.key)
	}
	return sb.String()
}

// expandHere reports whether a value at the current path must be expanded even when one input writes
// it: the root, and the targets down to their variables, where a short-form variable is rewritten.
func (g *merger) expandHere() bool {
	if g.fold || len(g.path) == 0 {
		return true
	}
	if len(g.path) > 3 {
		return false
	}
	k := string(g.path[0].key)
	return k == "targets" || k == "environments"
}

// atTargetVariables reports whether the current map is targets.<name>.variables.
func (g *merger) atTargetVariables() bool {
	if len(g.path) != 3 || string(g.path[2].key) != "variables" {
		return false
	}
	k := string(g.path[0].key)
	return k == "targets" || k == "environments"
}

// value emits the merge of vals: non-null values of one kind (prepare), or a single null.
func (g *merger) value(vals []ref, sub []injection) {
	kind := yamlevent.KindInvalid
	if len(vals) > 0 {
		kind = g.kindOf(vals[0])
	}
	switch {
	case kind == yamlevent.KindMapStart || len(sub) > 0:
		g.mergeMap(vals, sub)
	case kind == yamlevent.KindSeqStart:
		g.mergeSeq(vals)
	default:
		last := vals[len(vals)-1]
		g.more(g.emit(yamlevent.KindScalar, last.s, last.i), vals[:len(vals)-1])
	}
}

// copyValue emits the events of a value that only one input writes, as they are.
func (g *merger) copyValue(r ref) {
	st := g.out.Streams[r.s]
	base := int32(len(g.out.Events)) - r.i
	for j := r.i; j <= st.Events[r.i].End; j++ {
		e := &st.Events[j]
		g.out.Events = append(g.out.Events, OutEvent{Kind: e.Kind, S: r.s, I: j, End: base + e.End, More: -1})
	}
}

// prepare drops the nulls of vals (null ⊕ x = x ⊕ null = x), keeping the last one when all are null,
// and resolves aliases. ok is false when two values are of different kinds: the key is then dropped
// and the merge reports the conflict, as the reference interpreter fails the value.
func (g *merger) prepare(lv *level, vals []ref) ([]ref, bool) {
	lv.prep = lv.prep[:0]
	var lastNull ref
	hasNull := false
	for _, v := range vals {
		if !v.wrap {
			v = g.deref(v)
		}
		k := g.kindOf(v)
		if k == yamlevent.KindInvalid {
			lastNull, hasNull = v, true
			continue
		}
		if len(lv.prep) > 0 {
			if pk := g.kindOf(lv.prep[0]); pk != k {
				g.errorf(v, "cannot merge %s with %s", g.kindName(lv.prep[len(lv.prep)-1]), g.kindName(v))
				return nil, false
			}
		}
		lv.prep = append(lv.prep, v)
	}
	if len(lv.prep) == 0 && hasNull {
		lv.prep = append(lv.prep, lastNull)
	}
	return lv.prep, true
}

func (g *merger) kindName(r ref) string {
	switch g.kindOf(r) {
	case yamlevent.KindMapStart:
		return "map"
	case yamlevent.KindSeqStart:
		return "sequence"
	case yamlevent.KindInvalid:
		return "nil"
	default:
	}
	switch t := g.ev(r).Tag; t {
	case yamlevent.TagStr, yamlevent.TagMerge:
		return "string"
	case yamlevent.TagTimestamp:
		return "time"
	default:
		return t.String()
	}
}

// collect adds the entries of the map r of input in to the level: the maps a merge key names first, in
// order, then the map's own keys. A key an input writes twice keeps its first place and its last value.
func (g *merger) collect(lv *level, r ref, in int32) {
	if r.wrap {
		g.add(lv, in, ref{s: -1, i: -1}, defaultKey, ref{s: r.s, i: r.i})
		return
	}
	r = g.deref(r)
	st := g.out.Streams[r.s]
	end := st.Events[r.i].End
	if st.Events[r.i].Flags&yamlevent.FlagSpecial != 0 {
		for j := r.i + 1; j < end; j = g.next(r.s, j+1) {
			if st.Events[j].Tag == yamlevent.TagMerge {
				g.collectMerge(lv, ref{s: r.s, i: j + 1}, in)
			}
		}
	}
	wrapHere := g.atTargetVariables()
	for j := r.i + 1; j < end; j = g.next(r.s, j+1) {
		if st.Events[j].Tag == yamlevent.TagMerge {
			continue
		}
		val := ref{s: r.s, i: j + 1}
		if wrapHere {
			val.wrap = g.shortForm(val)
		}
		g.add(lv, in, ref{s: r.s, i: j}, st.Bytes(j), val)
	}
}

// collectMerge adds the maps a merge key names: a map, or a sequence of maps.
func (g *merger) collectMerge(lv *level, v ref, in int32) {
	v = g.deref(v)
	switch g.kindOf(v) {
	case yamlevent.KindMapStart:
		g.collect(lv, v, in)
		return
	case yamlevent.KindSeqStart:
		e := g.ev(v)
		for j := v.i + 1; j < e.End; j = g.next(v.s, j) {
			el := g.deref(ref{s: v.s, i: j})
			if g.kindOf(el) != yamlevent.KindMapStart {
				g.errorf(v, "map merge requires map or sequence of maps as the value")
				return
			}
			g.collect(lv, el, in)
		}
		return
	default:
	}
	g.errorf(v, "map merge requires map or sequence of maps as the value")
}

// shortForm reports whether a target variable is written in its short form (spec L8): a scalar or a
// list, or a map that is not a full variable definition.
func (g *merger) shortForm(r ref) bool {
	r = g.deref(r)
	switch g.kindOf(r) {
	case yamlevent.KindScalar, yamlevent.KindSeqStart:
		return true
	case yamlevent.KindMapStart:
		lv := &level{}
		g.collect(lv, r, 0)
		keys := make([]string, len(lv.slots))
		for i, s := range lv.slots {
			keys[i] = string(s.text)
		}
		slices.Sort(keys)
		return !g.schema.fullVarDef(keys)
	default:
	}
	return false
}

func (g *merger) add(lv *level, in int32, key ref, text []byte, val ref) {
	si := g.slotOf(lv, text)
	sl := &lv.slots[si]
	if sl.lastInput == in {
		lv.kvs[sl.lastKV].val = val
		return
	}
	sl.lastInput, sl.lastKV = in, int32(len(lv.kvs))
	sl.n++
	lv.kvs = append(lv.kvs, kv{key: key, val: val, slot: si})
}

// slotOf finds or adds the slot of a key: by comparing the keys while the map is small, with a hash
// once it is not.
func (g *merger) slotOf(lv *level, text []byte) int32 {
	const small = 8
	if len(lv.slots) <= small {
		for i := range lv.slots {
			if bytes.Equal(lv.slots[i].text, text) {
				return int32(i)
			}
		}
		if len(lv.slots) == small {
			if lv.index == nil {
				lv.index = map[string]int32{}
			}
			clear(lv.index)
			for i := range lv.slots {
				lv.index[string(lv.slots[i].text)] = int32(i)
			}
		}
	} else if i, ok := lv.index[string(text)]; ok {
		return i
	}
	lv.slots = append(lv.slots, slot{text: text, lastInput: -1})
	i := int32(len(lv.slots) - 1)
	if len(lv.slots) > small+1 || len(lv.slots) == small+1 && lv.index != nil {
		lv.index[string(text)] = i
	}
	return i
}

// mergeMap emits the merge of the maps vals (any number, also none when a target creates the map)
// with the injections inj. vals may be the prep buffer of this level (element), which the entries
// reuse: it is read only before them.
func (g *merger) mergeMap(vals []ref, inj []injection) {
	if len(vals) == 1 && len(inj) == 0 && !vals[0].wrap && g.ev(vals[0]).Flags&yamlevent.FlagSpecial == 0 && !g.expandHere() {
		g.copyValue(vals[0])
		return
	}
	lv := g.level()
	lv.kvs, lv.slots, lv.order = lv.kvs[:0], lv.slots[:0], lv.order[:0]
	for in, v := range vals {
		g.collect(lv, v, int32(in))
	}
	// group the entries by slot, in input order (a counting sort)
	start := int32(0)
	for i := range lv.slots {
		lv.slots[i].start = start
		start += lv.slots[i].n
		lv.slots[i].n = 0
	}
	lv.order = slices.Grow(lv.order, len(lv.kvs))[:len(lv.kvs)]
	for i, e := range lv.kvs {
		sl := &lv.slots[e.slot]
		lv.order[sl.start+sl.n] = int32(i)
		sl.n++
	}

	var m int32
	if len(vals) > 0 {
		m = g.emit(yamlevent.KindMapStart, vals[0].s, vals[0].i)
		g.more(m, vals[1:])
	} else {
		m = g.emit(yamlevent.KindMapStart, synthNone, synthNone)
	}
	used := make([]bool, len(inj))
	for si := range lv.slots {
		sl := lv.slots[si]
		lv.vals, lv.keys = lv.vals[:0], lv.keys[:0]
		for _, k := range lv.order[sl.start : sl.start+sl.n] {
			lv.vals = append(lv.vals, lv.kvs[k].val)
			lv.keys = append(lv.keys, lv.kvs[k].key)
		}
		var sub []injection
		if j := findInjection(inj, sl.text); j >= 0 {
			used[j] = true
			var drop bool
			if lv.vals, sub, drop = g.inject(lv.vals, inj[j]); drop {
				continue
			}
		}
		g.entry(lv, lv.keys, sl.text, lv.vals, sub)
	}
	// keys that only the injections write
	for j, in := range inj {
		if used[j] || in.mode == injDrop || in.mode == injReplace && len(in.refs) == 0 {
			continue
		}
		vals, sub, _ := g.inject(nil, in)
		g.entry(lv, nil, []byte(in.key), vals, sub)
	}
	g.closeAt(m, yamlevent.KindMapEnd)
}

func findInjection(inj []injection, text []byte) int {
	for j := range inj {
		if inj[j].key == string(text) {
			return j
		}
	}
	return -1
}

// inject applies an injection to the values of its key.
func (g *merger) inject(vals []ref, in injection) (_ []ref, sub []injection, drop bool) {
	switch in.mode {
	case injDrop:
		return nil, nil, true
	case injAppend:
		vals = append(vals, in.refs...)
	case injReplace:
		if len(in.refs) > 0 {
			vals = in.refs
		}
	case injSynth:
		return []ref{{s: -1, i: g.synth(in.synth)}}, nil, false
	case injSub:
	}
	return vals, in.sub, false
}

// entry emits one key of a map and the merge of its values.
func (g *merger) entry(lv *level, keys []ref, text []byte, vals []ref, sub []injection) {
	if len(vals) == 1 && vals[0].s < 0 {
		// a scalar the merge made (bundle.target)
		g.key(keys, text)
		g.emit(yamlevent.KindScalar, -1, vals[0].i)
		return
	}
	g.path = append(g.path, seg{key: text})
	defer func() { g.path = g.path[:len(g.path)-1] }()
	vals, ok := g.prepare(lv, vals)
	if !ok || len(vals) == 0 && len(sub) == 0 {
		return
	}
	g.key(keys, text)
	g.value(vals, sub)
}

func (g *merger) key(keys []ref, text []byte) {
	if len(keys) == 0 || keys[0].s < 0 {
		k := g.emit(yamlevent.KindKey, -1, g.synth(string(text)))
		if len(keys) > 0 {
			g.more(k, keys[1:])
		}
		return
	}
	g.more(g.emit(yamlevent.KindKey, keys[0].s, keys[0].i), keys[1:])
}

// mergeSeq emits the merge of the sequences vals by the merge class of their path (spec N2): append
// concatenates them; set appends the elements not equal to one already there. A keyed list is
// appended at this stage, as the old pipeline does at load and target merge; with fold, the elements
// of one key are merged into the first (N3, N5), as Go does later, in Initialize.
func (g *merger) mergeSeq(vals []ref) {
	if len(vals) == 1 && g.ev(vals[0]).Flags&yamlevent.FlagSpecial == 0 && !g.expandHere() {
		g.copyValue(vals[0])
		return
	}
	class, key := "append", ""
	if len(vals) > 1 || g.fold {
		class, key = g.schema.classOf(g.pathString())
	}
	s := g.emit(yamlevent.KindSeqStart, vals[0].s, vals[0].i)
	g.more(s, vals[1:])
	switch {
	case class == "keyed" && g.fold:
		g.foldKeyed(vals, key)
	case class == "set" && len(vals) > 1:
		var seen []ref
		for li, v := range vals {
			for j := v.i + 1; j < g.ev(v).End; j = g.next(v.s, j) {
				el := g.deref(ref{s: v.s, i: j})
				if li > 0 && slices.ContainsFunc(seen, func(x ref) bool { return g.equal(x, el) }) {
					continue
				}
				seen = append(seen, el)
				g.element(len(seen)-1, []ref{el})
			}
		}
	default:
		n := 0
		for _, v := range vals {
			for j := v.i + 1; j < g.ev(v).End; j = g.next(v.s, j) {
				g.element(n, []ref{{s: v.s, i: j}})
				n++
			}
		}
	}
	g.closeAt(s, yamlevent.KindSeqEnd)
}

func (g *merger) element(idx int, vals []ref) {
	g.path = append(g.path, seg{idx: idx})
	lv := g.level()
	if vals, ok := g.prepare(lv, vals); ok {
		g.value(vals, nil)
	}
	g.path = g.path[:len(g.path)-1]
}

// foldKeyed merges the elements of a keyed list that have the same key, at the place of the first.
// The key is compared as written: the fold of Go runs after the references are resolved, which this
// merge does not do.
func (g *merger) foldKeyed(vals []ref, key string) {
	var order []string
	groups := map[string][]ref{}
	for _, v := range vals {
		for j := v.i + 1; j < g.ev(v).End; j = g.next(v.s, j) {
			el := g.deref(ref{s: v.s, i: j})
			k := g.elemKey(el, key)
			if _, ok := groups[k]; !ok {
				order = append(order, k)
			}
			groups[k] = append(groups[k], el)
		}
	}
	for i, k := range order {
		g.element(i, groups[k])
	}
}

// elemKey is the key of a list element (spec N4): the text of its key field, "" when it has none; a
// cluster label is compared in lower case and a cluster without one is "default".
func (g *merger) elemKey(el ref, key string) string {
	var text string
	if g.kindOf(el) == yamlevent.KindMapStart {
		if v, ok := g.lookup(el, key); ok && g.kindOf(v) == yamlevent.KindScalar {
			text = g.out.Streams[v.s].Text(v.i)
		}
	}
	if key == "label" {
		if text == "" {
			return "default"
		}
		return strings.ToLower(text)
	}
	return text
}

// lookup is the value of key in the map r, with the maps its merge keys name.
func (g *merger) lookup(r ref, key string) (ref, bool) {
	if r.wrap {
		if key == "default" {
			return ref{s: r.s, i: r.i}, true
		}
		return ref{}, false
	}
	lv := &level{}
	g.collect(lv, r, 0)
	for _, e := range lv.kvs {
		if string(lv.slots[e.slot].text) == key {
			return g.deref(e.val), true
		}
	}
	return ref{}, false
}

// equal is deep equality of two values (the interpreter's Equal): scalars by value, lists by element,
// maps by key in any order.
func (g *merger) equal(a, b ref) bool {
	a, b = g.deref(a), g.deref(b)
	ka, kb := g.kindOf(a), g.kindOf(b)
	if ka != kb {
		return false
	}
	switch ka {
	case yamlevent.KindScalar:
		ea, eb := g.ev(a), g.ev(b)
		return yamlevent.Value(ea.Tag, g.out.Streams[a.s].Text(a.i)) == yamlevent.Value(eb.Tag, g.out.Streams[b.s].Text(b.i))
	case yamlevent.KindSeqStart:
		ja, jb := a.i+1, b.i+1
		for ja < g.ev(a).End && jb < g.ev(b).End {
			if !g.equal(ref{s: a.s, i: ja}, ref{s: b.s, i: jb}) {
				return false
			}
			ja, jb = g.next(a.s, ja), g.next(b.s, jb)
		}
		return ja == g.ev(a).End && jb == g.ev(b).End
	case yamlevent.KindMapStart:
		la, lb := &level{}, &level{}
		g.collect(la, a, 0)
		g.collect(lb, b, 0)
		if len(la.slots) != len(lb.slots) {
			return false
		}
		for _, ea := range la.kvs {
			found := false
			for _, eb := range lb.kvs {
				if bytes.Equal(la.slots[ea.slot].text, lb.slots[eb.slot].text) {
					found = g.equal(ea.val, eb.val)
					break
				}
			}
			if !found {
				return false
			}
		}
		return true
	default:
	}
	return true
}
