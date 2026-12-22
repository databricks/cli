package engine

import (
	"reflect"
	"slices"
)

// markWritten marks as written by a rule every field of the struct v points to that holds a value,
// in the meta struct m points to, and the same below it. It is for a step that takes a value from
// outside the bundle's files, for which there are no events to decode: the fields the old pipeline
// has in its tree after such a step are the ones its conversion of a typed value writes, a value
// that is not zero and a zero named by ForceSendFields (libs/dyn/convert/from_typed.go).
func markWritten(mm *Meta, v, m any) {
	dv, mv := reflect.ValueOf(v).Elem(), reflect.ValueOf(m).Elem()
	t, ok := reflStructs.Load(dv.Type())
	if !ok {
		t, _ = reflStructs.LoadOrStore(dv.Type(), buildReflStruct(dv.Type(), mv.Type(), -1))
	}
	t.(*reflStruct).markWritten(mm, dv, mv)
}

func (st *reflStruct) markWritten(mm *Meta, v, m reflect.Value) {
	reflMeta(m.Field(0)).wrote(mm)
	metas := m.Field(1)
	for i := range st.fields {
		f := &st.fields[i]
		fv := v
		// a field promoted from an embedded pointer that is nil has no value
		reachable := true
		for _, ix := range f.index {
			if fv.Kind() == reflect.Pointer {
				if fv.IsNil() {
					reachable = false
					break
				}
				fv = fv.Elem()
			}
			fv = fv.Field(ix)
		}
		if !reachable {
			continue
		}
		forced := false
		if f.forceSend != nil {
			forced = slices.Contains(reflAt(v, f.forceSend).Interface().([]string), f.goName)
		}
		if fv.IsZero() && !forced {
			continue
		}
		reflMeta(metas.Index(i)).wrote(mm)
		t := f.t
		switch {
		case t.kind == rObj && f.meta >= 0:
			cm := m.Field(f.meta)
			if cm.IsNil() {
				cm.Set(reflect.New(t.metaTyp))
			}
			if t.ptr {
				fv = fv.Elem()
			}
			t.info().markWritten(mm, fv, cm.Elem())
		case t.kind == rList && t.elem.kind == rObj && f.meta >= 0:
			cm := m.Field(f.meta)
			cm.Set(reflect.MakeSlice(cm.Type(), fv.Len(), fv.Len()))
			for j := range fv.Len() {
				ev := fv.Index(j)
				if t.elem.ptr {
					if ev.IsNil() {
						continue
					}
					ev = ev.Elem()
				}
				t.elem.info().markWritten(mm, ev, cm.Index(j))
			}
		case t.kind == rList && t.strs && f.meta >= 0:
			elems := make([]FieldMeta, fv.Len())
			for j := range elems {
				elems[j].wrote(mm)
			}
			m.Field(f.meta).Set(reflect.ValueOf(elems))
		case t.kind == rMap && f.strMetas:
			entries := make(map[string]FieldMeta, fv.Len())
			for it := fv.MapRange(); it.Next(); {
				var em FieldMeta
				em.wrote(mm)
				entries[it.Key().String()] = em
			}
			m.Field(f.meta).Set(reflect.ValueOf(entries))
		case t.kind == rMap && t.elem.kind == rObj && f.meta >= 0:
			cm := m.Field(f.meta)
			cm.Set(reflect.MakeMapWithSize(cm.Type(), fv.Len()))
			for it := fv.MapRange(); it.Next(); {
				ev := it.Value()
				if t.elem.ptr {
					if ev.IsNil() {
						continue
					}
					ev = ev.Elem()
				} else {
					// a struct held by value is not addressable in the map
					c := reflect.New(t.elem.typ).Elem()
					c.Set(ev)
					ev = c
				}
				em := reflect.New(t.elem.metaTyp)
				t.elem.info().markWritten(mm, ev, em.Elem())
				cm.SetMapIndex(it.Key(), em)
			}
		}
	}
}

// keepPlaces gives the fields of the struct v points to the meta they have in old, for every scalar
// field that holds the same value in both, in v's own fields and in the objects below it: a value
// that an override does not change keeps its location. m and oldMeta point to the meta structs.
func keepPlaces(v, m, old, oldMeta any) {
	dv, mv := reflect.ValueOf(v).Elem(), reflect.ValueOf(m).Elem()
	t, ok := reflStructs.Load(dv.Type())
	if !ok {
		t, _ = reflStructs.LoadOrStore(dv.Type(), buildReflStruct(dv.Type(), mv.Type(), -1))
	}
	t.(*reflStruct).keepPlaces(dv, mv, reflect.ValueOf(old).Elem(), reflect.ValueOf(oldMeta).Elem())
}

func (st *reflStruct) keepPlaces(v, m, old, oldMeta reflect.Value) {
	if om := *reflMeta(oldMeta.Field(0)); om.Pres() == Set {
		*reflMeta(m.Field(0)) = om
	}
	metas, oldMetas := m.Field(1), oldMeta.Field(1)
	for i := range st.fields {
		f := &st.fields[i]
		fm, ofm := reflMeta(metas.Index(i)), *reflMeta(oldMetas.Index(i))
		if fm.Pres() != Set || ofm.Pres() != Set {
			continue
		}
		t := f.t
		switch {
		case t.kind < rAny || t.kind == rText:
			if reflAt(v, f.index).Equal(reflAt(old, f.index)) {
				*fm = ofm
			}
		case t.kind == rObj && f.meta >= 0:
			cm, ocm := m.Field(f.meta), oldMeta.Field(f.meta)
			if cm.IsNil() || ocm.IsNil() {
				continue
			}
			*fm = ofm
			a, b := reflAt(v, f.index), reflAt(old, f.index)
			if t.ptr {
				a, b = a.Elem(), b.Elem()
			}
			t.info().keepPlaces(a, cm.Elem(), b, ocm.Elem())
		}
	}
}
