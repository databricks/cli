package engine

import (
	"reflect"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/spec/rt"
)

// The reflection decoder over an event stream: refl_decode.go with an event index where it has a
// node, as gen_sdecode.go is to gen_decode.go. A change of one is a change of the other.

// sreflRoot is sdecodeRoot by reflection.
func (d *sdec) sreflRoot(n int32, cfg *config.Root, m *RootMeta) {
	d.sreflStruct(n, rootReflType.info(), reflect.ValueOf(cfg).Elem(), reflect.ValueOf(m).Elem())
}

func (d *sdec) sreflStruct(n int32, st *reflStruct, dst, m reflect.Value) {
	*reflMeta(m.Field(0)) = FieldMeta{Pos: d.spos(n), Pres: Set}
	metas := m.Field(1)
	for k, end := n+1, d.ev[n].End; k < end; k = d.after(k + 1) {
		v := k + 1
		num, ok := st.byName[string(d.raw(k))]
		if !ok {
			d.sunknown(k)
			continue
		}
		f := &st.fields[num]
		fm := reflMeta(metas.Index(int(num)))
		d.pushKey(f.name)
		d.sduplicate(k, fm)
		d.sreflField(v, f, dst, m, fm)
		d.pop()
	}
}

func (d *sdec) sreflField(v int32, f *reflField, dst, m reflect.Value, fm *FieldMeta) {
	t := f.t
	switch t.kind {
	case rObj:
		mv, ok := d.sobject(v, fm)
		if !ok {
			return
		}
		cm := reflect.New(t.metaTyp)
		fv := reflAt(dst, f.index)
		if t.ptr {
			c := reflect.New(t.typ)
			d.sreflStruct(mv, t.info(), c.Elem(), cm.Elem())
			fv.Set(c)
		} else {
			d.sreflStruct(mv, t.info(), fv, cm.Elem())
		}
		m.Field(f.meta).Set(cm)
	case rList:
		switch {
		case t.elem.kind == rObj:
			d.sreflObjectList(v, f, reflAt(dst, f.index), m.Field(f.meta), fm)
		case f.meta >= 0:
			if x, em, ok := d.sreflElems(v, fm); ok {
				*reflAt(dst, f.index).Addr().Interface().(*[]string) = x
				*m.Field(f.meta).Addr().Interface().(*[]FieldMeta) = em
			}
		default:
			d.sreflPlain(v, t, reflAt(dst, f.index), fm)
		}
	case rMap:
		switch {
		case t.elem.kind == rObj:
			d.sreflObjectMap(v, f, reflAt(dst, f.index), m.Field(f.meta), fm)
		case t.elem.kind < rObj:
			d.sreflScalarMap(v, f, reflAt(dst, f.index), m.Field(f.meta), fm)
		default:
			d.sreflPlain(v, t, reflAt(dst, f.index), fm)
		}
	default:
		if ok, zero := d.sreflScalar(v, t, reflAt(dst, f.index), fm); ok && zero && f.forceSend != nil {
			rt.AddForceSend(reflAt(dst, f.forceSend).Addr().Interface().(*[]string), f.goName)
		}
	}
}

// sreflScalar is reflScalar: the scalar event goes to the node decoder's rules as a node on the stack.
func (d *sdec) sreflScalar(v int32, t *reflType, dst reflect.Value, fm *FieldMeta) (bool, bool) {
	if t.kind == rAny {
		x, ok := d.sanyField(v, fm)
		if ok {
			dst.Set(reflect.ValueOf(x))
		}
		return ok, false
	}
	to := dst
	if t.ptr {
		to = reflect.New(t.typ).Elem()
	}
	var ok, zero bool
	switch t.kind {
	case rString:
		var x string
		if x, ok = d.sstr(v, fm); ok {
			to.SetString(x)
			zero = x == ""
		}
	case rBool:
		var x bool
		if x, ok = d.sboolean(v, fm); ok {
			to.SetBool(x)
			zero = !x
		}
	case rInt:
		var x int64
		if x, ok = d.sinteger(v, fm); ok {
			to.SetInt(x)
			zero = to.Int() == 0
		}
	default:
		var x float64
		if x, ok = d.sfloat(v, fm); ok {
			to.SetFloat(x)
			zero = to.Float() == 0
		}
	}
	if ok && t.ptr {
		dst.Set(to.Addr())
		return true, false
	}
	return ok, zero
}

func (d *sdec) sreflElems(n int32, m *FieldMeta) ([]string, []FieldMeta, bool) {
	sv, ok := d.ssequence(n, m)
	if !ok {
		return nil, nil, false
	}
	size := d.count(sv)
	out := make([]string, 0, size)
	metas := make([]FieldMeta, 0, size)
	for it, end := sv+1, d.ev[sv].End; it < end; it = d.after(it) {
		d.pushIndex(len(out))
		var em FieldMeta
		if x, ok := d.sstr(it, &em); ok {
			out = append(out, x)
			metas = append(metas, em)
		}
		d.pop()
	}
	return out, metas, true
}

func (d *sdec) sreflPlain(v int32, t *reflType, dst reflect.Value, fm *FieldMeta) bool {
	switch t.kind {
	case rList:
		sv, ok := d.ssequence(v, fm)
		if !ok {
			return false
		}
		size := d.count(sv)
		if t.strs {
			out := make([]string, 0, size)
			for it, end := sv+1, d.ev[sv].End; it < end; it = d.after(it) {
				d.pushIndex(len(out))
				var em FieldMeta
				if x, ok := d.sstr(it, &em); ok {
					out = append(out, x)
				}
				d.pop()
			}
			*dst.Addr().Interface().(*[]string) = out
			return true
		}
		reflResize(dst, t.empty, size)
		kept := 0
		for it, end := sv+1, d.ev[sv].End; it < end; it = d.after(it) {
			d.pushIndex(kept)
			var em FieldMeta
			if d.sreflPlain(it, t.elem, dst.Index(kept), &em) {
				kept++
			}
			d.pop()
		}
		dst.SetLen(kept)
		return true
	case rMap:
		mv, ok := d.sobject(v, fm)
		if !ok {
			return false
		}
		size := d.entries(mv)
		seen := map[string]FieldMeta{}
		var out, key, val reflect.Value
		var strs map[string]string
		if t.strs {
			strs = make(map[string]string, size)
		} else {
			out = reflect.MakeMapWithSize(t.typ, size)
			key, val = reflect.New(t.typ.Key()).Elem(), reflect.New(t.typ.Elem()).Elem()
		}
		for kk, end := mv+1, d.ev[mv].End; kk < end; kk = d.after(kk + 1) {
			vv := kk + 1
			name := string(d.raw(kk))
			if prev, dup := seen[name]; dup {
				d.sduplicate(kk, &prev)
			}
			seen[name] = FieldMeta{Pos: d.spos(kk), Pres: Set}
			d.pushKey(name)
			var em FieldMeta
			if t.strs {
				if x, ok := d.sstr(vv, &em); ok {
					strs[name] = x
				}
			} else {
				val.SetZero()
				if d.sreflPlain(vv, t.elem, val, &em) {
					key.SetString(name)
					out.SetMapIndex(key, val)
				}
			}
			d.pop()
		}
		if t.strs {
			*dst.Addr().Interface().(*map[string]string) = strs
		} else {
			dst.Set(out)
		}
		return true
	default:
		ok, _ := d.sreflScalar(v, t, dst, fm)
		return ok
	}
}

func (d *sdec) sreflObjectList(v int32, f *reflField, dst, dstMeta reflect.Value, fm *FieldMeta) {
	sv, ok := d.ssequence(v, fm)
	if !ok {
		return
	}
	el := f.t.elem
	st := el.info()
	size := d.count(sv)
	reflResize(dst, f.t.empty, size)
	reflResize(dstMeta, f.metaEmpty, size)
	var scratch FieldMeta
	kept := 0
	for it, end := sv+1, d.ev[sv].End; it < end; it = d.after(it) {
		d.pushIndex(kept)
		if mv, ok := d.sobject(it, &scratch); ok {
			if el.ptr {
				ep := reflect.New(el.typ)
				d.sreflStruct(mv, st, ep.Elem(), dstMeta.Index(kept))
				dst.Index(kept).Set(ep)
			} else {
				d.sreflStruct(mv, st, dst.Index(kept), dstMeta.Index(kept))
			}
			kept++
		}
		d.pop()
	}
	dst.SetLen(kept)
	dstMeta.SetLen(kept)
}

func (d *sdec) sreflScalarMap(v int32, f *reflField, dst, dstMeta reflect.Value, fm *FieldMeta) {
	mv, ok := d.sobject(v, fm)
	if !ok {
		return
	}
	t := f.t
	size := d.entries(mv)
	if t.strs && f.strMetas {
		out := make(map[string]string, size)
		outm := make(map[string]FieldMeta, size)
		for kk, end := mv+1, d.ev[mv].End; kk < end; kk = d.after(kk + 1) {
			vv := kk + 1
			name := string(d.raw(kk))
			if prev, dup := outm[name]; dup {
				d.sduplicate(kk, &prev)
			}
			d.pushKey(name)
			var em FieldMeta
			if x, ok := d.sstr(vv, &em); ok {
				out[name] = x
			}
			d.pop()
			outm[name] = em
		}
		*dst.Addr().Interface().(*map[string]string) = out
		*dstMeta.Addr().Interface().(*map[string]FieldMeta) = outm
		return
	}
	out := reflect.MakeMapWithSize(t.typ, size)
	outm := reflect.MakeMapWithSize(f.metaTyp, size)
	key, val := reflect.New(t.typ.Key()).Elem(), reflect.New(t.typ.Elem()).Elem()
	emv := reflect.New(fieldMetaType).Elem()
	em := reflMeta(emv)
	for kk, end := mv+1, d.ev[mv].End; kk < end; kk = d.after(kk + 1) {
		vv := kk + 1
		name := string(d.raw(kk))
		key.SetString(name)
		if prev := outm.MapIndex(key); prev.IsValid() {
			p := prev.Interface().(FieldMeta)
			d.sduplicate(kk, &p)
		}
		d.pushKey(name)
		*em = FieldMeta{}
		val.SetZero()
		if ok, _ := d.sreflScalar(vv, t.elem, val, em); ok {
			out.SetMapIndex(key, val)
		}
		d.pop()
		outm.SetMapIndex(key, emv)
	}
	dst.Set(out)
	dstMeta.Set(outm)
}

func (d *sdec) sreflObjectMap(v int32, f *reflField, dst, dstMeta reflect.Value, fm *FieldMeta) {
	mv, ok := d.sobject(v, fm)
	if !ok {
		return
	}
	t, el := f.t, f.t.elem
	st := el.info()
	size := d.entries(mv)
	out := reflect.MakeMapWithSize(t.typ, size)
	outm := reflect.MakeMapWithSize(f.metaTyp, size)
	key := reflect.New(t.typ.Key()).Elem()
	var val reflect.Value
	if !el.ptr {
		val = reflect.New(el.typ).Elem()
	}
	var scratch FieldMeta
	for kk, end := mv+1, d.ev[mv].End; kk < end; kk = d.after(kk + 1) {
		vv := kk + 1
		name := string(d.raw(kk))
		key.SetString(name)
		if el.shorthand {
			// The input rule of these elements rewrites the node, so the entry is read as a node tree
			// by the node decoder.
			vn := shorthandTargetVariable(d.tree(vv))
			if isNull(vn) {
				out.SetMapIndex(key, el.zero)
				continue
			}
			d.pushKey(name)
			if ev, ok := d.object(vn, &scratch); ok {
				em := reflect.New(el.metaTyp)
				ep := reflect.New(el.typ)
				d.reflStruct(ev, st, ep.Elem(), em.Elem())
				out.SetMapIndex(key, ep)
				outm.SetMapIndex(key, em)
			}
			d.pop()
			continue
		}
		if el.ptr && d.sisNull(vv) {
			out.SetMapIndex(key, el.zero)
			continue
		}
		d.pushKey(name)
		if ev, ok := d.sobject(vv, &scratch); ok {
			em := reflect.New(el.metaTyp)
			if el.ptr {
				ep := reflect.New(el.typ)
				d.sreflStruct(ev, st, ep.Elem(), em.Elem())
				out.SetMapIndex(key, ep)
			} else {
				val.SetZero()
				d.sreflStruct(ev, st, val, em.Elem())
				out.SetMapIndex(key, val)
			}
			outm.SetMapIndex(key, em)
		}
		d.pop()
	}
	dst.Set(out)
	dstMeta.Set(outm)
}
