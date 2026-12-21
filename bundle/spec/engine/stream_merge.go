package engine

import (
	"fmt"

	"github.com/databricks/cli/bundle/spec/yamlevent"
)

// The files of a bundle are merged as events, before anything is decoded: the root file and the
// files it includes become one stream, which is decoded once. The merge is the old loader's merge of
// dynamic values (libs/dyn/merge, spec §4): a map is merged per key, the first file's keys first; a
// list is the lists one after the other; of scalars the last one wins; a null changes nothing. A
// definition the decoder would drop (a value of the wrong kind for its field, a field that is not
// known) does not take part, as the old loader normalizes a file before it merges it. What is left
// to the decoder: the elements of a set list that are equal (refl_sdecode.go). The elements of a
// keyed list that have the same key are merged after the references are resolved (keyed.go).
//
// An event of the merged stream is a copy of the event of its file, with the indices of the merged
// stream; the text of a scalar stays in the buffer of its file, which the stream names for each
// event. A value that one file defines, the common case, is copied as a block. An alias is written
// out as the value it names and a YAML merge key as the keys it stands for, so the merged stream has
// neither. The places of a value that several files define go into Meta.more as the merge of typed
// values records them: a map or a list is reported where it was first written with a value, a
// scalar where the winner is, and the other places follow.

// mdef is one definition of a value: the event v of the file c. An alias is followed before.
type mdef struct {
	c *sdec
	v int32
}

type merger struct {
	meta *Meta
	out  []yamlevent.Event
	src  []int32
	// err is the first kind mismatch: it ends the merge, and the load.
	err error
}

// mergeStreams merges the checked files, in order, into one stream of events and the file of each.
func mergeStreams(meta *Meta, files []*sdec) ([]yamlevent.Event, []int32, error) {
	m := &merger{meta: meta}
	var defs []mdef
	n := 0
	for _, c := range files {
		// a file that is not a mapping adds nothing
		if len(c.ev) > 0 && c.ev[0].Kind == yamlevent.KindMapStart {
			defs = append(defs, mdef{c, 0})
			n += len(c.ev)
		}
	}
	m.out = make([]yamlevent.Event, 0, n)
	m.src = make([]int32, 0, n)
	switch {
	case len(defs) == 0:
	case len(defs) == 1 && defs[0].c.ev[0].Flags&flagExpand == 0:
		m.block(defs[0].c, 0, defs[0].c.ev[0].End+1)
	default:
		m.maps(&schemaTypes[schemaRoot], defs, true)
	}
	return m.out, m.src, m.err
}

// emit adds a copy of the event e of file c and returns its index.
func (m *merger) emit(c *sdec, e yamlevent.Event) int32 {
	i := int32(len(m.out))
	e.End = i
	e.Flags &^= flagExpand | flagInPlace
	if e.Kind == yamlevent.KindKey && e.Tag == yamlevent.TagMerge {
		// a merge key the map could not apply is a key like any other: it is not applied again
		e.Tag = yamlevent.TagStr
	}
	m.out = append(m.out, e)
	m.src = append(m.src, c.file)
	return i
}

// block copies the events from to end (exclusive) of file c: whole values without an alias or a
// merge key, whose indices all move by the same distance.
func (m *merger) block(c *sdec, from, end int32) {
	start := len(m.out)
	delta := int32(start) - from
	m.out = append(m.out, c.ev[from:end]...)
	for i := start; i < len(m.out); i++ {
		m.out[i].End += delta
	}
	for range end - from {
		m.src = append(m.src, c.file)
	}
}

// value writes the merge of the definitions of a value of type t (nil: any value) and reports
// whether there is one.
func (m *merger) value(t *schemaType, defs []mdef) bool {
	if len(defs) == 1 {
		m.single(t, defs[0])
		return true
	}
	var buf [8]mdef
	kept := buf[:0]
	var dm FieldMeta
	kind, null := "", -1
	for i, d := range defs {
		if !m.accepts(t, d) {
			continue
		}
		pos := d.c.spos(d.v)
		k := kindOf(t, d)
		switch {
		case k == "":
			m.meta.null(&dm, placed(m.meta, pos, Null))
			if null < 0 {
				null = i
			}
			continue
		case kind == "":
			kind = k
		case kind != k:
			m.err = fmt.Errorf("cannot merge %s with %s", kind, k)
			return false
		}
		if k == "map" || k == "sequence" {
			m.meta.kept(&dm, placed(m.meta, pos, Set))
		} else {
			m.meta.replaced(&dm, placed(m.meta, pos, Set))
		}
		kept = append(kept, d)
	}
	switch {
	case len(kept) == 0:
		if null < 0 {
			return false
		}
		m.single(t, defs[null])
	case len(kept) == 1:
		m.single(t, kept[0])
	case kind == "map":
		m.maps(t, kept, false)
	case kind == "sequence":
		m.lists(t, kept)
	default:
		m.single(t, kept[len(kept)-1])
	}
	return true
}

// accepts reports whether the decoder keeps the definition for a value of type t: one it drops does
// not take part in the merge. A null and a value written as one reference are kept by every type.
func (m *merger) accepts(t *schemaType, d mdef) bool {
	if t == nil || t.kind == skAny {
		return true
	}
	c, v := d.c, d.v
	e := c.ev[v]
	if e.Kind == yamlevent.KindScalar && e.Tag == yamlevent.TagNull {
		return true
	}
	switch t.kind {
	case skObj, skMap:
		return e.Kind == yamlevent.KindMapStart || e.Kind == yamlevent.KindScalar && e.Tag == yamlevent.TagStr && isPureRef(string(c.raw(v)))
	case skList:
		return e.Kind == yamlevent.KindSeqStart || e.Kind == yamlevent.KindScalar && e.Tag == yamlevent.TagStr && isPureRef(string(c.raw(v)))
	default:
		var scratch FieldMeta
		return c.checkValue(t, v, &scratch, false)
	}
}

var scalarKindNames = [...]string{skString: "string", skBool: "bool", skInt: "int", skFloat: "float"}

var tagKindNames = [...]string{
	yamlevent.TagStr:       "string",
	yamlevent.TagBool:      "bool",
	yamlevent.TagInt:       "int",
	yamlevent.TagFloat:     "float",
	yamlevent.TagTimestamp: "time",
	yamlevent.TagMerge:     "string",
}

// kindOf is the kind of a definition as the old loader's merge names it, after the file was
// normalized: a scalar of a typed field has the kind of the field, except a reference, which stays a
// string. A null is "".
func kindOf(t *schemaType, d mdef) string {
	e := d.c.ev[d.v]
	switch e.Kind {
	case yamlevent.KindMapStart:
		return "map"
	case yamlevent.KindSeqStart:
		return "sequence"
	default:
		// a scalar
	}
	if e.Tag == yamlevent.TagNull {
		return ""
	}
	if t != nil && t.kind < skAny && (t.kind == skString || e.Tag != yamlevent.TagStr || !isPureRef(string(d.c.raw(d.v)))) {
		return scalarKindNames[t.kind]
	}
	return tagKindNames[e.Tag]
}

// single writes the one definition of a value.
func (m *merger) single(t *schemaType, d mdef) {
	c, v := d.c, d.v
	e := c.ev[v]
	switch e.Kind {
	case yamlevent.KindMapStart:
		if e.Flags&flagExpand == 0 {
			m.block(c, v, e.End+1)
			return
		}
		m.maps(t, []mdef{d}, false)
	case yamlevent.KindSeqStart:
		if e.Flags&flagExpand == 0 {
			m.block(c, v, e.End+1)
			return
		}
		m.lists(t, []mdef{d})
	default:
		m.emit(c, e)
	}
}

// lists writes the lists one after the other.
func (m *merger) lists(t *schemaType, defs []mdef) {
	var elem *schemaType
	if t != nil && t.kind == skList {
		elem = &schemaTypes[t.ref]
	}
	first := defs[0]
	start := m.emit(first.c, first.c.ev[first.v])
	for _, d := range defs {
		c := d.c
		e := c.ev[d.v]
		if e.Flags&flagExpand == 0 {
			m.block(c, d.v+1, e.End)
			continue
		}
		for it := d.v + 1; it < e.End; it = c.after(it) {
			m.single(elem, mdef{c, c.at(it)})
		}
	}
	m.out[start].End = m.emit(first.c, first.c.ev[first.c.ev[first.v].End])
}

// slot is a key of the maps under merge: its first key event, and its values in the order of the
// files.
type slot struct {
	key  mdef
	defs []mdef
}

// maps writes the merge of the maps: the keys in the order they are first seen, each with the merge
// of its values. A key written twice in one map has its last value. top is set for the root of a
// file, where a YAML merge key is not applied.
func (m *merger) maps(t *schemaType, defs []mdef, top bool) {
	first := defs[0]
	start := m.emit(first.c, first.c.ev[first.v])
	closing := first.c.ev[first.c.ev[first.v].End]
	shorthand := t != nil && t.kind == skMap && t.flags&stShorthand != 0
	var slots []slot
	// the first value of every key is in one array: most keys have one
	var firsts []mdef
	var index map[string]int
	for _, d := range defs {
		c, mv := d.c, d.v
		if !top {
			mv = c.smerged(mv)
		}
		for k, end := mv+1, c.ev[mv].End; k < end; k = c.after(k + 1) {
			vv := k + 1
			if shorthand {
				// the input rule of these entries is applied to each file before the files are merged
				vv = c.shorthand(vv)
			}
			vv = c.at(vv)
			name := c.raw(k)
			at := -1
			if index != nil {
				if i, ok := index[string(name)]; ok {
					at = i
				}
			} else {
				for i := range slots {
					if s := &slots[i]; string(s.key.c.raw(s.key.v)) == string(name) {
						at = i
						break
					}
				}
			}
			if at < 0 {
				at = len(slots)
				slots = append(slots, slot{key: mdef{c, k}})
				if index != nil {
					index[string(name)] = at
				} else if len(slots) > 16 {
					index = make(map[string]int, 2*len(slots))
					for i := range slots {
						s := &slots[i]
						index[string(s.key.c.raw(s.key.v))] = i
					}
				}
			}
			s := &slots[at]
			switch n := len(s.defs); {
			case n > 0 && s.defs[n-1].c == c:
				s.defs[n-1].v = vv
			case n == 0:
				firsts = append(firsts, mdef{c, vv})
				s.defs = firsts[len(firsts)-1 : len(firsts) : len(firsts)]
			default:
				s.defs = append(s.defs, mdef{c, vv})
			}
		}
	}
	for i := range slots {
		s := &slots[i]
		var ft *schemaType
		if t != nil {
			switch t.kind {
			case skObj:
				f := t.fieldOf(s.key.c.raw(s.key.v))
				if f == nil {
					// not a field: the decoder does not read it
					continue
				}
				ft = &schemaTypes[f.typ]
			case skMap:
				ft = &schemaTypes[t.ref]
			default:
				// a map where the field has another kind, or any value: merged as it is
			}
		}
		mark := len(m.out)
		m.emit(s.key.c, s.key.c.ev[s.key.v])
		if !m.value(ft, s.defs) {
			m.out, m.src = m.out[:mark], m.src[:mark]
		}
		if m.err != nil {
			return
		}
	}
	m.out[start].End = m.emit(first.c, closing)
}
