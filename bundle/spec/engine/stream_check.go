package engine

import (
	"github.com/databricks/cli/bundle/spec/yamlevent"
)

// The check of a value walks its events with the flat schema (gen_schema.go) and reports what the
// old loader reports when it normalizes a file before it merges it: an unknown field, a value of the
// wrong kind, a scalar written as null, a number that does not parse, a duplicate key. It decodes
// nothing: it calls the helpers the decoder calls (stream_decode.go, decode.go), in the decoder's
// order, on a meta of its own, so the texts and the places are the decoder's. The decoder reports
// the same for every value it decodes; the check is for the values it does not: the ones the merge
// of the files leaves out (stream_merge.go), and the ones whose decode waits (deferField).

// seenField is a field of an open struct that the check has placed: a second key of the field is a
// duplicate, reported with the place of the first.
type seenField struct {
	f  *schemaField
	fm FieldMeta
}

// newCheck is the decoder that checks the stream of the file at index file of files. It is quiet
// until the merge asks it to report (merger.loud).
func newCheck(files []string, file int32, s *yamlevent.Stream) *sdec {
	d := &sdec{ev: s.Events, buf: s.Buf, mute: true}
	d.meta = &Meta{Files: files, Refs: []string{""}}
	d.file = file
	markExpand(d.ev)
	return d
}

// check reports the warnings of the file. A file that is not a mapping has none: it adds nothing.
func (d *sdec) check() {
	d.mute = false
	if len(d.ev) == 0 || d.ev[0].Kind != yamlevent.KindMapStart {
		return
	}
	d.checkStruct(&schemaTypes[schemaRoot], 0)
}

// fieldOf is field for the bytes of a key: the comparisons do not copy them.
func (t *schemaType) fieldOf(key []byte) *schemaField {
	lo, hi := int(t.ref), int(t.ref)+int(t.n)
	for lo < hi {
		mid := int(uint(lo+hi) >> 1)
		if schemaName(schemaFields[mid].name) < string(key) {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	if lo < int(t.ref)+int(t.n) && schemaName(schemaFields[lo].name) == string(key) {
		return &schemaFields[lo]
	}
	return nil
}

func (d *sdec) checkStruct(t *schemaType, n int32) {
	base := len(d.seen)
	for k, end := n+1, d.ev[n].End; k < end; k = d.after(k + 1) {
		f := t.fieldOf(d.raw(k))
		if f == nil {
			d.sunknown(k)
			continue
		}
		at := -1
		for i := base; i < len(d.seen); i++ {
			if d.seen[i].f == f {
				at = i
				break
			}
		}
		if at < 0 {
			at = len(d.seen)
			d.seen = append(d.seen, seenField{f: f})
		}
		fm := d.seen[at].fm
		d.pushRaw(d.raw(k))
		d.sduplicate(k, &fm)
		v, ext := d.enter(k + 1)
		d.checkValue(&schemaTypes[f.typ], v, &fm, true)
		if ext {
			d.leave()
		}
		d.pop()
		d.seen[at].fm = fm
	}
	d.seen = d.seen[:base]
}

// checkValue checks the value at v of type t and reports whether the decoder keeps it. field is set
// for the value of a struct field: a map there keeps the metas of its entries, which decides what a
// duplicate key of it is compared with.
func (d *sdec) checkValue(t *schemaType, v int32, fm *FieldMeta, field bool) bool {
	switch t.kind {
	case skObj:
		mv, ok := d.sobject(v, fm)
		if ok {
			d.checkStruct(t, mv)
		}
		return ok
	case skList:
		sv, ok := d.ssequence(v, fm)
		if !ok {
			return false
		}
		elem := &schemaTypes[t.ref]
		kept := 0
		for it, end := sv+1, d.ev[sv].End; it < end; it = d.after(it) {
			d.pushIndex(kept)
			// the meta of an element is not read: one for all of them, which stays off the heap
			d.elem = FieldMeta{}
			if d.checkValue(elem, it, &d.elem, false) {
				kept++
			}
			d.pop()
		}
		return true
	case skMap:
		mv, ok := d.sobject(v, fm)
		if ok {
			d.checkMap(t, mv, field)
		}
		return ok
	case skAny:
		v = d.at(v)
		if d.sisNull(v) {
			fm.place(d.meta, d.spos(v), Null)
			return false
		}
		fm.place(d.meta, d.spos(v), Set)
		return true
	case skString:
		if e := &d.ev[d.at(v)]; e.Kind == yamlevent.KindScalar && (e.Tag == yamlevent.TagStr || e.Tag == yamlevent.TagTimestamp) {
			// the common case, without the text: any string is a string
			fm.place(d.meta, d.spos(d.at(v)), Set)
			return true
		}
		_, ok := d.sstr(v, fm)
		return ok
	case skBool:
		if e := &d.ev[d.at(v)]; e.Kind == yamlevent.KindScalar && e.Tag == yamlevent.TagBool {
			fm.place(d.meta, d.spos(d.at(v)), Set)
			return true
		}
		_, ok := d.sboolean(v, fm)
		return ok
	case skInt:
		if e := &d.ev[d.at(v)]; e.Kind == yamlevent.KindScalar && e.Tag == yamlevent.TagInt {
			// the text of a number is not kept: the conversion does not leave this function
			if _, ok := intValue(string(d.raw(d.at(v)))); ok {
				fm.place(d.meta, d.spos(d.at(v)), Set)
				return true
			}
		}
		_, ok := d.sinteger(v, fm)
		return ok
	default:
		_, ok := d.sfloat(v, fm)
		return ok
	}
}

// checkMap checks the entries of the map at mv, as the decoder reads them: a map of structs has no
// duplicate keys to report, a map of scalars that is a field compares a key with the place of the
// value of the first one, any other map with the place of the first key.
func (d *sdec) checkMap(t *schemaType, mv int32, field bool) {
	elem := &schemaTypes[t.ref]
	if field && elem.kind == skObj {
		var scratch FieldMeta
		for kk, end := mv+1, d.ev[mv].End; kk < end; kk = d.after(kk + 1) {
			name := d.raw(kk)
			vv, ext := d.enter(kk + 1)
			if t.flags&stShorthand != 0 {
				vv = d.shorthand(vv)
			}
			d.noteRefKey(name, vv)
			if !d.sisNull(vv) {
				d.pushRaw(name)
				if ev, ok := d.sobject(vv, &scratch); ok {
					d.checkStruct(elem, ev)
				}
				d.pop()
			}
			if ext {
				d.leave()
			}
		}
		return
	}
	// the entries before the one at hand, by key: looked through one by one while they are few
	var keysBuf [16]int32
	var metasBuf [16]FieldMeta
	keys, metas := keysBuf[:0], metasBuf[:0]
	var index map[string]int
	for kk, end := mv+1, d.ev[mv].End; kk < end; kk = d.after(kk + 1) {
		name := d.raw(kk)
		at := -1
		if index != nil {
			if i, ok := index[string(name)]; ok {
				at = i
			}
		} else {
			for i, k := range keys {
				if string(d.raw(k)) == string(name) {
					at = i
					break
				}
			}
		}
		if at >= 0 {
			d.sduplicate(kk, &metas[at])
		} else {
			at = len(keys)
			keys = append(keys, kk)
			metas = append(metas, FieldMeta{})
			if index != nil {
				index[string(name)] = at
			} else if len(keys) > 16 {
				index = make(map[string]int, 2*len(keys))
				for i, k := range keys {
					index[string(d.raw(k))] = i
				}
			}
		}
		d.pushRaw(name)
		var em FieldMeta
		vv, ext := d.enter(kk + 1)
		d.checkValue(elem, vv, &em, false)
		if ext {
			d.leave()
		}
		d.pop()
		if field && elem.kind < skObj {
			metas[at] = em
		} else {
			metas[at] = placed(d.meta, d.spos(kk), Set)
		}
	}
}

// flagExpand marks a container whose events are not copied as they are when the files are merged:
// below it there is an alias or a YAML merge key, which the merge writes out. It is a bit of
// Event.Flags that yamlevent does not use.
const flagExpand uint8 = 1 << 6

// markExpand sets flagExpand on every container of the events that holds an alias or a merge key.
func markExpand(ev []yamlevent.Event) {
	var open []int32
	for i := range ev {
		switch e := &ev[i]; e.Kind {
		case yamlevent.KindMapStart, yamlevent.KindSeqStart:
			open = append(open, int32(i))
		case yamlevent.KindMapEnd, yamlevent.KindSeqEnd:
			open = open[:len(open)-1]
		case yamlevent.KindAlias:
			markOpen(ev, open)
		case yamlevent.KindKey:
			if e.Tag == yamlevent.TagMerge {
				markOpen(ev, open)
			}
		default:
			// a scalar
		}
	}
}

func markOpen(ev []yamlevent.Event, open []int32) {
	for j := len(open) - 1; j >= 0 && ev[open[j]].Flags&flagExpand == 0; j-- {
		ev[open[j]].Flags |= flagExpand
	}
}
