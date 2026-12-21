package engine

import (
	"reflect"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/spec/rt"
)

// The files of a bundle are merged as event streams, before they are decoded (stream_merge.go). The
// merges that run on decoded values use the one merge of this file, which reads the tables of the
// decoder (refl_info.go): the selected target into the root, an artifact of the target into the
// root's, and the elements of a keyed list that have the same key once the references are resolved.

// mergeTyped merges src, a later definition, into dst (spec §4: maps per key, scalars later-wins,
// lists by their merge class). dst and src point to structs of one config type, dm and sm to their
// meta structs. Locations follow the value that is kept.
func mergeTyped(mm *Meta, dst, dm, src, sm any) {
	dv, dmv := reflect.ValueOf(dst).Elem(), reflect.ValueOf(dm).Elem()
	v, ok := reflStructs.Load(dv.Type())
	if !ok {
		v, _ = reflStructs.LoadOrStore(dv.Type(), buildReflStruct(dv.Type(), dmv.Type(), -1))
	}
	v.(*reflStruct).merge(mm, dv, dmv, reflect.ValueOf(src).Elem(), reflect.ValueOf(sm).Elem())
}

var targetType = reflect.TypeFor[config.Target]()

// merge merges the struct src into dst; dm and sm are their meta structs. All four are addressable.
func (st *reflStruct) merge(mm *Meta, dst, dm, src, sm reflect.Value) {
	dF, sF := dm.Field(1), sm.Field(1)
	for i := range st.fields {
		f := &st.fields[i]
		sfm := *reflMeta(sF.Index(i))
		dfm := reflMeta(dF.Index(i))
		t := f.t
		if t.kind == rObj {
			if scm := sm.Field(f.meta); !scm.IsNil() {
				dcm := dm.Field(f.meta)
				if dcm.IsNil() {
					dcm.Set(reflect.New(t.metaTyp))
				}
				dv, sv := reflAt(dst, f.index), reflAt(src, f.index)
				if t.ptr {
					if dv.IsNil() {
						dv.Set(reflect.New(t.typ))
						t.info().makeEmbedded(dv.Elem())
					}
					dv, sv = dv.Elem(), sv.Elem()
				}
				t.info().merge(mm, dv, dcm.Elem(), sv, scm.Elem())
				mm.kept(dfm, sfm)
			} else if sfm.Pres() == Null {
				// a field written as one reference has no child meta, and no value to merge
				mm.null(dfm, sfm)
			}
			continue
		}
		if sfm.Pres() == Null {
			mm.null(dfm, sfm)
			continue
		}
		if sfm.Pres() != Set {
			continue
		}
		switch t.kind {
		case rList:
			dv, sv := reflAt(dst, f.index), reflAt(src, f.index)
			if t.elem.kind == rObj {
				f.mergeObjectList(dv, dm.Field(f.meta), sv, sm.Field(f.meta))
			} else {
				f.mergePlainList(dv, dm, sv, sm)
			}
			if dv.IsNil() {
				// a list that was written empty stays a list
				dv.Set(sv)
			}
			mm.kept(dfm, sfm)
		case rMap:
			dv, sv := reflAt(dst, f.index), reflAt(src, f.index)
			if dv.IsNil() {
				dv.Set(reflect.MakeMapWithSize(dv.Type(), sv.Len()))
			}
			switch {
			case t.elem.kind == rObj:
				f.mergeObjectMap(mm, dv, dm.Field(f.meta), sv, sm.Field(f.meta))
			case t.elem.kind < rObj:
				f.mergeScalarMap(mm, dv, dm.Field(f.meta), sv, sm.Field(f.meta))
			default:
				// a map of lists or maps: its entries are replaced whole, and carry no meta of their own
				for it := sv.MapRange(); it.Next(); {
					dv.SetMapIndex(it.Key(), it.Value())
				}
			}
			mm.kept(dfm, sfm)
		default:
			dv, sv := reflAt(dst, f.index), reflAt(src, f.index)
			dv.Set(sv)
			mm.replaced(dfm, sfm)
			if f.forceSend != nil {
				// the later value decides whether the field is sent as a zero
				list := reflAt(dst, f.forceSend).Addr().Interface().(*[]string)
				if sv.IsZero() {
					rt.AddForceSend(list, f.goName)
				} else {
					rt.RemoveForceSend(list, f.goName)
				}
			}
		}
	}
}

// mergePlainList appends the elements of a list of scalars, or for a set the ones that are not there.
// A list of strings has the metas of its elements next to it.
func (f *reflField) mergePlainList(dv, dm, sv, sm reflect.Value) {
	var dmeta, smeta reflect.Value
	if f.meta >= 0 {
		dmeta, smeta = dm.Field(f.meta), sm.Field(f.meta)
	}
	if f.class != scSet {
		dv.Set(reflect.AppendSlice(dv, sv))
		if f.meta >= 0 {
			dmeta.Set(reflect.AppendSlice(dmeta, smeta))
		}
		return
	}
	for j := range sv.Len() {
		x := sv.Index(j)
		found := false
		for q := range dv.Len() {
			if dv.Index(q).Equal(x) {
				found = true
				break
			}
		}
		if !found {
			dv.Set(reflect.Append(dv, x))
			if f.meta >= 0 {
				// an element already present keeps the meta of the first one
				dmeta.Set(reflect.Append(dmeta, smeta.Index(j)))
			}
		}
	}
}

// mergeObjectList merges a list of structs by its class: for a set the elements that are not there
// yet are appended, for any other list all of them. The elements of a keyed list that have the same
// key are merged later, once the references in the keys are resolved (keyed.go), as the old pipeline
// does: a merge of the target that merged them here would put the target's element before the
// elements of the files that it has not met yet.
func (f *reflField) mergeObjectList(dv, dmeta, sv, smeta reflect.Value) {
	if f.class != scSet {
		dv.Set(reflJoin(dv, sv))
		dmeta.Set(reflJoin(dmeta, smeta))
		return
	}
	el := f.t.elem
	st := el.info()
	for j := range sv.Len() {
		if !st.has(el, dv, sv.Index(j)) {
			dv.Set(reflect.Append(dv, sv.Index(j)))
			dmeta.Set(reflect.Append(dmeta, smeta.Index(j)))
		}
	}
}

// reflJoin is the list a followed by the list b, in a list of exactly their size: an append that
// grows a list of large structs allocates up to twice what it holds.
func reflJoin(a, b reflect.Value) reflect.Value {
	if b.Len() == 0 {
		return a
	}
	n := a.Len()
	out := reflect.MakeSlice(a.Type(), n+b.Len(), n+b.Len())
	reflect.Copy(out, a)
	reflect.Copy(out.Slice(n, out.Len()), b)
	return out
}

// has reports whether the list holds an element equal to x.
func (st *reflStruct) has(el *reflType, list, x reflect.Value) bool {
	if el.ptr {
		x = x.Elem()
	}
	for q := range list.Len() {
		y := list.Index(q)
		if el.ptr {
			y = y.Elem()
		}
		if st.equal(y, x) {
			return true
		}
	}
	return false
}

// equal reports whether two elements of a set list are the same: their decoded fields are equal.
func (st *reflStruct) equal(a, b reflect.Value) bool {
	for i := range st.fields {
		f := &st.fields[i]
		if !reflAt(a, f.index).Equal(reflAt(b, f.index)) {
			return false
		}
	}
	return true
}

// mergeScalarMap sets the entries of src in dst; an entry that both have takes the later place.
func (f *reflField) mergeScalarMap(mm *Meta, dv, dmeta, sv, smeta reflect.Value) {
	if dmeta.IsNil() {
		dmeta.Set(reflect.MakeMapWithSize(dmeta.Type(), sv.Len()))
	}
	for it := sv.MapRange(); it.Next(); {
		k := it.Key()
		dv.SetMapIndex(k, it.Value())
		var em FieldMeta
		if x := smeta.MapIndex(k); x.IsValid() {
			em = x.Interface().(FieldMeta)
		}
		if was := dmeta.MapIndex(k); was.IsValid() {
			mm.also(em.Pos(mm), was.Interface().(FieldMeta).Pos(mm))
		}
		dmeta.SetMapIndex(k, reflect.ValueOf(em))
	}
}

// mergeObjectMap merges the entries of a map of structs per key.
func (f *reflField) mergeObjectMap(mm *Meta, dv, dmeta, sv, smeta reflect.Value) {
	el := f.t.elem
	st := el.info()
	if dmeta.IsNil() {
		dmeta.Set(reflect.MakeMapWithSize(dmeta.Type(), sv.Len()))
	}
	for it := sv.MapRange(); it.Next(); {
		k, sx := it.Key(), it.Value()
		dx := dv.MapIndex(k)
		sem := smeta.MapIndex(k)
		if el.ptr && sx.IsNil() {
			// An entry written as null stays, without a value. A target written with no value is a
			// target that can be selected and changes nothing: it gets an empty meta, so the rules
			// list its key.
			if !dx.IsValid() {
				dv.SetMapIndex(k, sx)
				if el.typ == targetType {
					dmeta.SetMapIndex(k, reflect.New(el.metaTyp))
				}
			}
			continue
		}
		if !sem.IsValid() {
			sem = reflect.Zero(dmeta.Type().Elem())
		}
		if !dx.IsValid() || el.ptr && dx.IsNil() || sem.IsNil() {
			dv.SetMapIndex(k, sx)
			dmeta.SetMapIndex(k, sem)
			continue
		}
		dem := dmeta.MapIndex(k)
		if !dem.IsValid() || dem.IsNil() {
			dem = reflect.New(el.metaTyp)
			dmeta.SetMapIndex(k, dem)
		}
		if el.ptr {
			st.merge(mm, dx.Elem(), dem.Elem(), sx.Elem(), sem.Elem())
		} else {
			// a struct value is copied out of the map, merged, and stored back
			d, s := reflect.New(el.typ).Elem(), reflect.New(el.typ).Elem()
			d.Set(dx)
			s.Set(sx)
			st.merge(mm, d, dem.Elem(), s, sem.Elem())
			dv.SetMapIndex(k, d)
		}
		mm.also(reflMeta(dem.Elem().Field(0)).Pos(mm), reflMeta(sem.Elem().Field(0)).Pos(mm))
	}
}

// dedupe removes from a set list the elements that are equal to an earlier one, and their metas.
func (f *reflField) dedupe(list, metas reflect.Value) {
	if list.Len() < 2 {
		return
	}
	el := f.t.elem
	var st *reflStruct
	if el.kind == rObj {
		st = el.info()
	}
	n := 0
	for i := range list.Len() {
		x := list.Index(i)
		dup := false
		for q := 0; q < n && !dup; q++ {
			y := list.Index(q)
			switch {
			case st == nil:
				dup = y.Equal(x)
			case el.ptr:
				dup = st.equal(y.Elem(), x.Elem())
			default:
				dup = st.equal(y, x)
			}
		}
		if dup {
			continue
		}
		if n != i {
			list.Index(n).Set(x)
			if metas.IsValid() {
				metas.Index(n).Set(metas.Index(i))
			}
		}
		n++
	}
	if n == list.Len() {
		return
	}
	for i := n; i < list.Len(); i++ {
		list.Index(i).SetZero()
	}
	list.SetLen(n)
	if metas.IsValid() {
		metas.SetLen(n)
	}
}
