package engine

import (
	"reflect"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/spec/rt"
	"go.yaml.in/yaml/v4"
)

// ReflDecode makes every load design decode with the reflection decoder in place of the generated
// one. It is an experiment switch, like NodeLoad and StreamLoad, and combines with them.
var ReflDecode bool

// reflRoot is decodeRoot by reflection.
func (d *decoder) reflRoot(n *yaml.Node, cfg *config.Root, m *RootMeta) {
	d.reflStruct(n, rootReflType.info(), reflect.ValueOf(cfg).Elem(), reflect.ValueOf(m).Elem())
}

// reflStruct decodes a mapping into the struct dst and its meta m. Both are addressable.
func (d *decoder) reflStruct(n *yaml.Node, st *reflStruct, dst, m reflect.Value) {
	*reflMeta(m.Field(0)) = FieldMeta{Pos: d.pos(n), Pres: Set}
	metas := m.Field(1)
	for i := 0; i+1 < len(n.Content); i += 2 {
		k, v := n.Content[i], n.Content[i+1]
		num, ok := st.byName[k.Value]
		if !ok {
			d.unknown(k)
			continue
		}
		f := &st.fields[num]
		fm := reflMeta(metas.Index(int(num)))
		d.pushKey(k.Value)
		d.duplicate(k, fm)
		d.reflField(v, f, dst, m, fm)
		d.pop()
	}
}

func (d *decoder) reflField(v *yaml.Node, f *reflField, dst, m reflect.Value, fm *FieldMeta) {
	t := f.t
	switch t.kind {
	case rObj:
		mv, ok := d.object(v, fm)
		if !ok {
			return
		}
		cm := reflect.New(t.metaTyp)
		fv := reflAt(dst, f.index)
		if t.ptr {
			c := reflect.New(t.typ)
			d.reflStruct(mv, t.info(), c.Elem(), cm.Elem())
			fv.Set(c)
		} else {
			d.reflStruct(mv, t.info(), fv, cm.Elem())
		}
		m.Field(f.meta).Set(cm)
	case rList:
		switch {
		case t.elem.kind == rObj:
			d.reflObjectList(v, f, reflAt(dst, f.index), m.Field(f.meta), fm)
		case f.meta >= 0:
			if x, em, ok := d.reflElems(v, fm); ok {
				*reflAt(dst, f.index).Addr().Interface().(*[]string) = x
				*m.Field(f.meta).Addr().Interface().(*[]FieldMeta) = em
			}
		default:
			d.reflPlain(v, t, reflAt(dst, f.index), fm)
		}
	case rMap:
		switch {
		case t.elem.kind == rObj:
			d.reflObjectMap(v, f, reflAt(dst, f.index), m.Field(f.meta), fm)
		case t.elem.kind < rObj:
			d.reflScalarMap(v, f, reflAt(dst, f.index), m.Field(f.meta), fm)
		default:
			d.reflPlain(v, t, reflAt(dst, f.index), fm)
		}
	default:
		// A zero that a file wrote is sent: the struct lists the field in ForceSendFields.
		if ok, zero := d.reflScalar(v, t, reflAt(dst, f.index), fm); ok && zero && f.forceSend != nil {
			rt.AddForceSend(reflAt(dst, f.forceSend).Addr().Interface().(*[]string), f.goName)
		}
	}
}

// reflScalar decodes a scalar into dst. It returns whether a value is stored and whether that
// value is the zero of a field that is not a pointer.
func (d *decoder) reflScalar(v *yaml.Node, t *reflType, dst reflect.Value, fm *FieldMeta) (bool, bool) {
	if t.kind == rAny {
		x, ok := d.anyField(v, fm)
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
		if x, ok = d.str(v, fm); ok {
			to.SetString(x)
			zero = x == ""
		}
	case rBool:
		var x bool
		if x, ok = d.boolean(v, fm); ok {
			to.SetBool(x)
			zero = !x
		}
	case rInt:
		var x int64
		if x, ok = d.integer(v, fm); ok {
			to.SetInt(x)
			zero = to.Int() == 0
		}
	default:
		var x float64
		if x, ok = d.float(v, fm); ok {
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

// reflElems decodes a list of strings and the meta of each kept element, aligned with it.
func (d *decoder) reflElems(n *yaml.Node, m *FieldMeta) ([]string, []FieldMeta, bool) {
	items, ok := d.sequence(n, m)
	if !ok {
		return nil, nil, false
	}
	out := make([]string, 0, len(items))
	metas := make([]FieldMeta, 0, len(items))
	for _, it := range items {
		d.pushIndex(len(out))
		var em FieldMeta
		if x, ok := d.str(it, &em); ok {
			out = append(out, x)
			metas = append(metas, em)
		}
		d.pop()
	}
	return out, metas, true
}

// reflPlain decodes a value that holds no object: a scalar, or a list or map of plain values. It
// records the meta of its field only.
func (d *decoder) reflPlain(v *yaml.Node, t *reflType, dst reflect.Value, fm *FieldMeta) bool {
	switch t.kind {
	case rList:
		items, ok := d.sequence(v, fm)
		if !ok {
			return false
		}
		if t.strs {
			out := make([]string, 0, len(items))
			for _, it := range items {
				d.pushIndex(len(out))
				var em FieldMeta
				if x, ok := d.str(it, &em); ok {
					out = append(out, x)
				}
				d.pop()
			}
			*dst.Addr().Interface().(*[]string) = out
			return true
		}
		reflResize(dst, t.empty, len(items))
		kept := 0
		for _, it := range items {
			d.pushIndex(kept)
			var em FieldMeta
			if d.reflPlain(it, t.elem, dst.Index(kept), &em) {
				kept++
			}
			d.pop()
		}
		dst.SetLen(kept)
		return true
	case rMap:
		mv, ok := d.object(v, fm)
		if !ok {
			return false
		}
		size := len(mv.Content) / 2
		seen := map[string]FieldMeta{}
		var out, key, val reflect.Value
		var strs map[string]string
		if t.strs {
			strs = make(map[string]string, size)
		} else {
			out = reflect.MakeMapWithSize(t.typ, size)
			key, val = reflect.New(t.typ.Key()).Elem(), reflect.New(t.typ.Elem()).Elem()
		}
		for j := 0; j+1 < len(mv.Content); j += 2 {
			kk, vv := mv.Content[j], mv.Content[j+1]
			if prev, dup := seen[kk.Value]; dup {
				d.duplicate(kk, &prev)
			}
			seen[kk.Value] = FieldMeta{Pos: d.pos(kk), Pres: Set}
			d.pushKey(kk.Value)
			var em FieldMeta
			if t.strs {
				if x, ok := d.str(vv, &em); ok {
					strs[kk.Value] = x
				}
			} else {
				val.SetZero()
				if d.reflPlain(vv, t.elem, val, &em) {
					key.SetString(kk.Value)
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
		ok, _ := d.reflScalar(v, t, dst, fm)
		return ok
	}
}

// reflObjectList decodes a list of objects: one element meta per element, aligned with the elements.
func (d *decoder) reflObjectList(v *yaml.Node, f *reflField, dst, dstMeta reflect.Value, fm *FieldMeta) {
	items, ok := d.sequence(v, fm)
	if !ok {
		return
	}
	el := f.t.elem
	st := el.info()
	reflResize(dst, f.t.empty, len(items))
	reflResize(dstMeta, f.metaEmpty, len(items))
	var scratch FieldMeta
	kept := 0
	for _, it := range items {
		d.pushIndex(kept)
		if mv, ok := d.object(it, &scratch); ok {
			if el.ptr {
				ep := reflect.New(el.typ)
				d.reflStruct(mv, st, ep.Elem(), dstMeta.Index(kept))
				dst.Index(kept).Set(ep)
			} else {
				d.reflStruct(mv, st, dst.Index(kept), dstMeta.Index(kept))
			}
			kept++
		}
		d.pop()
	}
	dst.SetLen(kept)
	dstMeta.SetLen(kept)
}

// reflScalarMap decodes a map of scalars: one meta per entry, and a warning for a key written twice.
func (d *decoder) reflScalarMap(v *yaml.Node, f *reflField, dst, dstMeta reflect.Value, fm *FieldMeta) {
	mv, ok := d.object(v, fm)
	if !ok {
		return
	}
	t := f.t
	size := len(mv.Content) / 2
	if t.strs && f.strMetas {
		out := make(map[string]string, size)
		outm := make(map[string]FieldMeta, size)
		for j := 0; j+1 < len(mv.Content); j += 2 {
			kk, vv := mv.Content[j], mv.Content[j+1]
			if prev, dup := outm[kk.Value]; dup {
				d.duplicate(kk, &prev)
			}
			d.pushKey(kk.Value)
			var em FieldMeta
			if x, ok := d.str(vv, &em); ok {
				out[kk.Value] = x
			}
			d.pop()
			outm[kk.Value] = em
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
	for j := 0; j+1 < len(mv.Content); j += 2 {
		kk, vv := mv.Content[j], mv.Content[j+1]
		key.SetString(kk.Value)
		if prev := outm.MapIndex(key); prev.IsValid() {
			p := prev.Interface().(FieldMeta)
			d.duplicate(kk, &p)
		}
		d.pushKey(kk.Value)
		*em = FieldMeta{}
		val.SetZero()
		if ok, _ := d.reflScalar(vv, t.elem, val, em); ok {
			out.SetMapIndex(key, val)
		}
		d.pop()
		outm.SetMapIndex(key, emv)
	}
	dst.Set(out)
	dstMeta.Set(outm)
}

// reflObjectMap decodes a map of objects: one meta per entry.
func (d *decoder) reflObjectMap(v *yaml.Node, f *reflField, dst, dstMeta reflect.Value, fm *FieldMeta) {
	mv, ok := d.object(v, fm)
	if !ok {
		return
	}
	t, el := f.t, f.t.elem
	st := el.info()
	size := len(mv.Content) / 2
	out := reflect.MakeMapWithSize(t.typ, size)
	outm := reflect.MakeMapWithSize(f.metaTyp, size)
	key := reflect.New(t.typ.Key()).Elem()
	var val reflect.Value
	if !el.ptr {
		val = reflect.New(el.typ).Elem()
	}
	var scratch FieldMeta
	for j := 0; j+1 < len(mv.Content); j += 2 {
		kk, vv := mv.Content[j], mv.Content[j+1]
		if el.shorthand {
			// the input rule of this map's elements runs on the node before it is decoded
			vv = shorthandTargetVariable(vv)
		}
		key.SetString(kk.Value)
		// a null entry is kept as a nil object, as the loader keeps it
		if el.ptr && isNull(vv) {
			out.SetMapIndex(key, el.zero)
			continue
		}
		d.pushKey(kk.Value)
		if ev, ok := d.object(vv, &scratch); ok {
			em := reflect.New(el.metaTyp)
			if el.ptr {
				ep := reflect.New(el.typ)
				d.reflStruct(ev, st, ep.Elem(), em.Elem())
				out.SetMapIndex(key, ep)
			} else {
				val.SetZero()
				d.reflStruct(ev, st, val, em.Elem())
				out.SetMapIndex(key, val)
			}
			outm.SetMapIndex(key, em)
		}
		d.pop()
	}
	dst.Set(out)
	dstMeta.Set(outm)
}
