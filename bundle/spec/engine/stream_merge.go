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
// The merged stream holds what the files define together: an event of it is a copy of the event of
// its file, with the indices of the merged stream; the text of a scalar stays in the buffer of its
// file, which the stream names for each event. A map or a list that one file defines, the common
// case, is not copied: one event names it (kindExtern), and the decoder reads it in the events of
// its file. An alias is written out as the value it names and a YAML merge key as the keys it stands
// for, so the merged stream has neither. The places of a value that several files define go into Meta.more as the merge of typed
// values records them: a map or a list is reported where it was first written with a value, a
// scalar where the winner is, and the other places follow.
//
// The warnings of a file (an unknown field, a value of the wrong kind, a duplicate key) are the old
// loader's, which normalizes each file before it merges it. The decoder of the merged stream reports
// them for every value that reaches it as its file wrote it, which is nearly all of them. The merge
// reports the rest with the check of a file (stream_check.go): a key or a definition it leaves out,
// and a list it does not copy whole, whose elements have other indices in the merged stream than in
// their files.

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
	// path is the path of the value being merged, for the warnings the merge reports.
	path []pathPart
	// checked counts the lists being written that the check of a file reported whole: nothing below
	// them is reported again.
	checked int
}

// loud is the check of file c at the path of the merge, with its warnings on until hush.
func (m *merger) loud(c *sdec) *sdec {
	c.path = append(c.path[:0], m.path...)
	c.mute = false
	return c
}

func hush(c *sdec) { c.mute = true }

// checkValue reports the warnings of a definition that the decoder does not see.
func (m *merger) checkValue(t *schemaType, d mdef, field bool) {
	if m.checked > 0 || t == nil {
		return
	}
	var scratch FieldMeta
	m.loud(d.c).checkValue(t, d.v, &scratch, field)
	hush(d.c)
}

// mergeStreams merges the checked files, in order, into one stream of events and the file of each.
func mergeStreams(meta *Meta, files []*sdec) ([]yamlevent.Event, []int32, error) {
	m := &merger{meta: meta}
	var defs []mdef
	for _, c := range files {
		// a file that is not a mapping adds nothing
		if len(c.ev) > 0 && c.ev[0].Kind == yamlevent.KindMapStart {
			defs = append(defs, mdef{c, 0})
		}
	}
	switch {
	case len(defs) == 0:
	case len(defs) == 1 && defs[0].c.ev[0].Flags&flagExpand == 0:
		m.block(defs[0].c, 0, defs[0].c.ev[0].End+1)
	default:
		m.maps(&schemaTypes[schemaRoot], defs, true, false)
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
// whether there is one. field is set for the value of a struct field (see checkValue of a file).
func (m *merger) value(t *schemaType, defs []mdef, field bool) bool {
	if len(defs) == 1 {
		m.single(t, defs[0], field)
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
	// written is the definition that reaches the decoder as it is, if one does.
	written := mdef{}
	switch {
	case len(kept) == 0:
		if null >= 0 {
			written = defs[null]
		}
	case len(kept) == 1:
		written = kept[0]
	case kind == "map":
		m.maps(t, kept, false, field)
	case kind == "sequence":
		m.lists(t, kept)
	default:
		written = kept[len(kept)-1]
	}
	if written.c != nil {
		m.single(t, written, field)
	}
	// A definition that is left out, and a scalar that another one replaces, are not in the merged
	// stream: their warnings are reported here. A map or a list that is merged is reported where it
	// is written.
	for _, d := range defs {
		if d == written {
			continue
		}
		if k := d.c.ev[d.v].Kind; k == yamlevent.KindScalar || !m.accepts(t, d) {
			m.checkValue(t, d, field)
		}
	}
	return written.c != nil || len(kept) > 0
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

// single writes the one definition of a value. A map or a list without an alias or a merge key is
// not copied: the merged stream names it, and the decoder reads it in its file. In a list that the
// merge reports itself it is copied, since the decoder is told event by event to report nothing.
func (m *merger) single(t *schemaType, d mdef, field bool) {
	c, v := d.c, d.v
	e := c.ev[v]
	switch e.Kind {
	case yamlevent.KindMapStart, yamlevent.KindSeqStart:
		switch {
		case e.Flags&flagExpand == 0 && m.checked == 0:
			m.out = append(m.out, yamlevent.Event{Kind: kindExtern, Line: e.Line, Col: e.Col, End: v})
			m.src = append(m.src, c.file)
		case e.Flags&flagExpand == 0:
			m.block(c, v, e.End+1)
		case e.Kind == yamlevent.KindMapStart:
			m.maps(t, []mdef{d}, false, field)
		default:
			m.lists(t, []mdef{d})
		}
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
	// An element has the index of its file in a warning, so the check of each file reports the
	// lists, and the decoder nothing.
	report := elem != nil && m.checked == 0
	if report {
		for _, d := range defs {
			m.checkValue(t, d, false)
		}
	}
	m.checked++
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
			m.single(elem, mdef{c, c.at(it)}, false)
		}
	}
	m.out[start].End = m.emit(first.c, first.c.ev[first.c.ev[first.v].End])
	m.checked--
	if report {
		for i := int(start); i < len(m.out); i++ {
			m.out[i].Flags |= flagChecked
		}
	}
}

// slot is a key of the maps under merge: its first key event, and its values in the order of the
// files.
type slot struct {
	key  mdef
	defs []mdef
	// typ is the type of the values, nil for any value.
	typ *schemaType
	// last is the last key event of the file read last, and fm what the check of that file knows of
	// the field when it comes to a second key of it.
	last int32
	fm   FieldMeta
	fmOf *sdec
}

// maps writes the merge of the maps: the keys in the order they are first seen, each with the merge
// of its values. A key written twice in one map has its last value. top is set for the root of a
// file, where a YAML merge key is not applied, and field for the value of a struct field.
func (m *merger) maps(t *schemaType, defs []mdef, top, field bool) {
	// A struct and a typed map are checked key by key as they are read: the decoder sees neither the
	// keys that are not fields nor the first value of a key written twice.
	var elem *schemaType
	isStruct := t != nil && t.kind == skObj
	if t != nil && t.kind == skMap {
		elem = &schemaTypes[t.ref]
	}
	report := m.checked == 0 && (isStruct || elem != nil)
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
			ft := elem
			if isStruct {
				f := t.fieldOf(name)
				if f == nil {
					// not a field: the decoder does not read it
					if report {
						m.loud(c).sunknown(k)
						hush(c)
					}
					continue
				}
				ft = &schemaTypes[f.typ]
			}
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
				slots = append(slots, slot{key: mdef{c, k}, typ: ft})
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
				if report {
					m.duplicate(s, c, k, isStruct, field)
				}
				s.defs[n-1].v = vv
			case n == 0:
				firsts = append(firsts, mdef{c, vv})
				s.defs = firsts[len(firsts)-1 : len(firsts) : len(firsts)]
			default:
				s.defs = append(s.defs, mdef{c, vv})
			}
			s.last = k
		}
	}
	for i := range slots {
		s := &slots[i]
		mark := len(m.out)
		m.emit(s.key.c, s.key.c.ev[s.key.v])
		m.path = append(m.path, pathPart{raw: s.key.c.raw(s.key.v)})
		ok := m.value(s.typ, s.defs, isStruct)
		m.path = m.path[:len(m.path)-1]
		if !ok {
			m.out, m.src = m.out[:mark], m.src[:mark]
		}
		if m.err != nil {
			return
		}
	}
	m.out[start].End = m.emit(first.c, closing)
}

// duplicate reports the key k of file c, which the file wrote before in the same map, as the check
// of the file does (checkStruct, checkMap), and the warnings of the value it replaces, which is not
// in the merged stream.
func (m *merger) duplicate(s *slot, c *sdec, k int32, isStruct, field bool) {
	prev := s.defs[len(s.defs)-1].v
	c = m.loud(c)
	c.pushRaw(c.raw(k))
	switch {
	case isStruct:
		if s.fmOf != c {
			s.fm, s.fmOf = FieldMeta{}, c
		}
		c.checkValue(s.typ, prev, &s.fm, true)
		c.sduplicate(k, &s.fm)
	case field && s.typ.kind == skObj:
		// a map of structs has no duplicate keys to report
		var scratch FieldMeta
		c.checkValue(s.typ, prev, &scratch, false)
	default:
		var em FieldMeta
		c.checkValue(s.typ, prev, &em, false)
		if !field || s.typ.kind >= skObj {
			em = placed(c.meta, c.spos(s.last), Set)
		}
		// the key of a map is reported at the map
		c.pop()
		c.sduplicate(k, &em)
		c.pushRaw(nil)
	}
	c.pop()
	hush(c)
}
