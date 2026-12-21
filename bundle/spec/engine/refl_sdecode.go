package engine

import (
	"encoding/json"
	"reflect"
	"slices"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/spec/rt"
)

// The decoder walks the event stream of a file (bundle/spec/yamlevent) by index and writes the
// config structs and their metas through the tables of refl_info.go. A value is an event index, and
// the helpers of stream_decode.go read it.

// sreflRoot decodes the map at n into the root.
func (d *sdec) sreflRoot(n int32, cfg *config.Root, m *RootMeta) {
	d.sreflStruct(n, reflTypes().root.info(), reflect.ValueOf(cfg).Elem(), reflect.ValueOf(m).Elem())
}

// sreflInto decodes the map at n into the struct dst points to, whose meta struct m points to.
func (d *sdec) sreflInto(n int32, dst, m any) {
	dv, mv := reflect.ValueOf(dst).Elem(), reflect.ValueOf(m).Elem()
	v, ok := reflStructs.Load(dv.Type())
	if !ok {
		v, _ = reflStructs.LoadOrStore(dv.Type(), buildReflStruct(dv.Type(), mv.Type(), -1))
	}
	d.sreflStruct(n, v.(*reflStruct), dv, mv)
}

func (d *sdec) sreflStruct(n int32, st *reflStruct, dst, m reflect.Value) {
	*reflMeta(m.Field(0)) = placed(d.meta, d.spos(n), Set)
	st.makeEmbedded(dst)
	metas := m.Field(1)
	for k, end := n+1, d.ev[n].End; k < end; k = d.after(k + 1) {
		num, ok := st.byName[string(d.raw(k))]
		if !ok {
			d.sunknown(k)
			continue
		}
		f := &st.fields[num]
		if f.internal {
			d.internalField(k, f.name)
		}
		fm := reflMeta(metas.Index(int(num)))
		d.pushKey(f.name)
		d.sduplicate(k, fm)
		v, ext := d.enter(k + 1)
		if f.later && d.pending != nil {
			d.deferField(v, f, dst, m, fm)
		} else {
			d.sreflField(v, f, dst, m, fm)
		}
		if ext {
			d.leave()
		}
		d.pop()
	}
}

// pendingField is a field of the load that is not decoded yet: the arguments of sreflField and the
// path of the field.
type pendingField struct {
	v      int32
	f      *reflField
	dst, m reflect.Value
	fm     *FieldMeta
	path   []pathPart
	// in is the file the value is in, nil for a value of the merged stream.
	in *sdec
}

// deferField leaves the resources of a target for the selection: a bundle is loaded for one target,
// and the resources of the others are never read. The check of a file reports what the decode would
// and places the field, so the warnings of the load are those of every target, as the old loader's
// are.
func (d *sdec) deferField(v int32, f *reflField, dst, m reflect.Value, fm *FieldMeta) {
	d.deferred = true
	d.checkValue(&schemaTypes[f.sch], v, fm, true)
	d.deferred = false
	d.pending[dst.Addr().Interface().(*config.Target)] = pendingField{v: v, f: f, dst: dst, m: m, fm: fm, path: slices.Clone(d.path), in: d.in}
}

// decodePending decodes the resources of target t, if the load left them.
func (d *sdec) decodePending(t *config.Target) {
	p, ok := d.pending[t]
	if !ok {
		return
	}
	delete(d.pending, t)
	path, mute := d.path, d.mute
	d.path, d.mute = p.path, true
	if p.in != nil {
		d.enterFile(p.in)
	}
	d.sreflField(p.v, p.f, p.dst, p.m, p.fm)
	if p.in != nil {
		d.leave()
	}
	d.path, d.mute = path, mute
}

func (d *sdec) sreflField(v int32, f *reflField, dst, m reflect.Value, fm *FieldMeta) {
	t := f.t
	switch t.kind {
	case rObj:
		mv, ok := d.sobject(v, fm)
		if !ok {
			if fm.Pres() == Null && !t.ptr && f.records && d.load {
				// A struct that is not a pointer, in a struct that records what is written, is an
				// empty block when a file writes it as null (spec §4, N7).
				fm.setPres(Set)
				cm := reflect.New(t.metaTyp)
				*reflMeta(cm.Elem().Field(0)) = *fm
				m.Field(f.meta).Set(cm)
			}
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
		if f.class == scSet && d.load {
			// The merge of the files left every element of the lists it joined: a set keeps the
			// first of the elements that are equal (spec §4).
			var metas reflect.Value
			if f.meta >= 0 {
				metas = m.Field(f.meta)
			}
			f.dedupe(reflAt(dst, f.index), metas)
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
		ok, zero := d.sreflScalar(v, t, reflAt(dst, f.index), fm)
		switch {
		case !ok || !zero:
		case f.forceSend != nil:
			rt.AddForceSend(reflAt(dst, f.forceSend).Addr().Interface().(*[]string), f.goName)
		case !f.records && !t.ptr && t.kind < rAny && d.load:
			// The old pipeline's tree does not keep a zero written to a field that does not record
			// it: once the files are merged the field is absent (spec §4, N7). A target's zero is
			// absent before the target is merged, so there it changes nothing.
			*fm = FieldMeta{}
		default:
			// a written zero that stays
		}
	}
}

// sreflScalar decodes a scalar into dst and reports whether it was read and whether it is a zero.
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
	case rText:
		// The text is parsed by the type's own JSON, as the old conversion does (libs/dyn/convert
		// toTypedSDKNative). A reference stays pending in the meta, as in a number.
		var x string
		if x, ok = d.sstr(v, fm); ok {
			if ok = !fm.hasRef(); ok {
				quoted, _ := json.Marshal(x)
				if err := json.Unmarshal(quoted, to.Addr().Interface()); err != nil {
					n := d.node(d.at(v))
					d.warn(&n, err.Error())
					*fm, ok = FieldMeta{}, false
				}
			}
		}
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
		reflResize(dst, size)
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
			seen[name] = placed(d.meta, d.spos(kk), Set)
			d.pushKey(name)
			vv, ext := d.enter(vv)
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
			if ext {
				d.leave()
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
	reflResize(dst, size)
	reflResize(dstMeta, size)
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
		} else if scratch.hasRef() {
			// an element written as one reference, as an entry of a map of objects (sreflObjectMap)
			if el.ptr {
				dst.Index(kept).Set(reflect.New(el.typ))
			} else {
				dst.Index(kept).SetZero()
			}
			*reflMeta(dstMeta.Index(kept).Field(0)) = scratch
			kept++
		}
		scratch = FieldMeta{}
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
			vv, ext := d.enter(vv)
			var em FieldMeta
			if x, ok := d.sstr(vv, &em); ok {
				out[name] = x
			}
			if ext {
				d.leave()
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
	emv := reflect.New(f.metaTyp.Elem()).Elem()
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
		vv, ext := d.enter(vv)
		*em = FieldMeta{}
		val.SetZero()
		if ok, _ := d.sreflScalar(vv, t.elem, val, em); ok {
			out.SetMapIndex(key, val)
		}
		if ext {
			d.leave()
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
		name := string(d.raw(kk))
		key.SetString(name)
		// a value that is in its file is a map or a list: none of the cases that go on to the next
		// entry before the end
		vv, ext := d.enter(kk + 1)
		if el.shorthand {
			// the input rule of these elements runs before the entry is decoded
			vv = d.shorthand(vv)
		}
		if el.emptyIfNull && d.sisNull(vv) {
			// a variable written with no value is an empty definition
			out.SetMapIndex(key, reflect.New(el.typ))
			outm.SetMapIndex(key, reflect.New(el.metaTyp))
			continue
		}
		if el.ptr && d.sisNull(vv) {
			out.SetMapIndex(key, el.zero)
			// The entry has no meta, since the rules read a key with a null as absent: its place
			// is kept apart, for the location of a diagnostic about it.
			d.pushKey(name)
			d.meta.nullAt(structPaths(d.path)[0].String(), d.spos(d.at(vv)))
			d.pop()
			if el.typ == targetType {
				// A target written with no value is a target that can be selected and changes
				// nothing: it gets an empty meta, so the rules list its key.
				outm.SetMapIndex(key, reflect.New(el.metaTyp))
			}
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
		} else if scratch.hasRef() {
			// An entry written as one reference is an empty value whose own meta holds the reference:
			// the rounds decode what it resolves to into it (refEntry).
			em := reflect.New(el.metaTyp)
			*reflMeta(em.Elem().Field(0)) = scratch
			if el.ptr {
				out.SetMapIndex(key, reflect.New(el.typ))
			} else {
				val.SetZero()
				out.SetMapIndex(key, val)
			}
			outm.SetMapIndex(key, em)
		}
		scratch = FieldMeta{}
		if ext {
			d.leave()
		}
		d.pop()
	}
	dst.Set(out)
	dstMeta.Set(outm)
}
