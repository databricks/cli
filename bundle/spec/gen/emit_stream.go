package main

import (
	"fmt"
	"strings"
)

// The stream decoder (gen_sdecode.go) is the decoder of emit_struct.go over an event stream: the
// same cases, with an event index where the node decoder has a node. A change of one is a change of
// the other.

// loopMap opens the loop over the entries of the map at index m: k is the key and v the value.
func loopMap(k, v, m string) string {
	return fmt.Sprintf("for %s, end := %s+1, d.ev[%s].End; %s < end; %s = d.after(%s + 1) {\n%s := %s + 1\n", k, m, m, k, k, k, v, k)
}

// emitStreamDecode writes sdecode<Unit>.
func (e *emitter) emitStreamDecode(u *Unit) error {
	id := e.id(u)
	w := &e.sdecode
	fmt.Fprintf(w, "func (d *sdec) sdecode%s(n int32, dst *%s, m *%sMeta) {\n", id, u.GoType, id)
	w.WriteString("\tm.Self = FieldMeta{Pos: d.spos(n), Pres: Set}\n")
	w.WriteString(loopMap("k", "v", "n"))
	if len(u.Fields) == 0 {
		w.WriteString("\t_ = v\n\td.sunknown(k)\n}\n}\n\n")
		return nil
	}
	w.WriteString("\tswitch string(d.raw(k)) {\n")
	for _, f := range u.Fields {
		if err := e.emitStreamField(w, u, f); err != nil {
			return err
		}
	}
	w.WriteString("\tdefault:\n\t\td.sunknown(k)\n\t}\n\t}\n}\n\n")
	return nil
}

func (e *emitter) emitStreamField(w *strings.Builder, u *Unit, f *Field) error {
	acc := "dst." + f.Access
	mf := fmt.Sprintf("&m.F[%s]", e.constName(u, f))
	fmt.Fprintf(w, "\tcase %q:\n", f.JSON)
	fmt.Fprintf(w, "\t\td.pushKey(%q)\n\t\td.sduplicate(k, %s)\n", f.JSON, mf)
	switch f.Kind {
	case KString, KBool, KInt, KFloat, KAny:
		fmt.Fprintf(w, "\t\tif x, ok := d.s%s(v, %s); ok {\n", scalarDecoder[f.Kind], mf)
		if f.Ptr {
			fmt.Fprintf(w, "\t\t\ty := %s(x)\n\t\t\t%s = &y\n", valType(f), acc)
		} else if f.Kind == KAny {
			fmt.Fprintf(w, "\t\t\t%s = x\n", acc)
		} else {
			fmt.Fprintf(w, "\t\t\t%s = %s(x)\n", acc, valType(f))
			if sendsWrittenZero(f) {
				fmt.Fprintf(w, "\t\t\tif %s == %s {\n\t\t\t\trt.AddForceSend(&dst.%s, %q)\n\t\t\t}\n", acc, zeroOf(f), f.ForceSend, f.Name)
			}
		}
		w.WriteString("\t\t}\n")
	case KObj:
		fmt.Fprintf(w, "\t\tif mv, ok := d.sobject(v, %s); ok {\n", mf)
		if f.Ptr {
			fmt.Fprintf(w, "\t\t\tc := new(%s)\n\t\t\tcm := &%sMeta{}\n", valType(f), e.id(f.Unit))
			fmt.Fprintf(w, "\t\t\td.sdecode%s(mv, c, cm)\n\t\t\t%s = c\n\t\t\tm.%sMeta = cm\n", e.id(f.Unit), acc, f.Name)
		} else {
			fmt.Fprintf(w, "\t\t\tcm := &%sMeta{}\n", e.id(f.Unit))
			fmt.Fprintf(w, "\t\t\td.sdecode%s(mv, &%s, cm)\n\t\t\tm.%sMeta = cm\n", e.id(f.Unit), acc, f.Name)
		}
		w.WriteString("\t\t}\n")
	case KList:
		if f.Elem.Kind == KObj {
			e.emitStreamObjectList(w, f, acc, mf)
		} else if hasElemMetas(f) {
			fmt.Fprintf(w, "\t\tif x, em, ok := %s(d, v, %s); ok {\n\t\t\t%s = x\n\t\t\tm.%sMeta = em\n\t\t}\n", e.streamElemsHelper(f), mf, acc, f.Name)
		} else {
			fmt.Fprintf(w, "\t\tif x, ok := %s(d, v, %s); ok {\n\t\t\t%s = x\n\t\t}\n", e.streamPlainHelper(f), mf, acc)
		}
	case KMap:
		if isScalar(f.Elem) {
			e.emitStreamScalarMap(w, f, acc, mf)
		} else if f.Elem.Kind == KObj {
			e.emitStreamObjectMap(w, f, acc, mf)
		} else {
			fmt.Fprintf(w, "\t\tif x, ok := %s(d, v, %s); ok {\n\t\t\t%s = x\n\t\t}\n", e.streamPlainHelper(f), mf, acc)
		}
	}
	w.WriteString("\t\td.pop()\n")
	return nil
}

func (e *emitter) emitStreamObjectList(w *strings.Builder, f *Field, acc, mf string) {
	fmt.Fprintf(w, "\t\tif sv, ok := d.ssequence(v, %s); ok {\n", mf)
	el := e.id(f.Elem.Unit)
	fmt.Fprintf(w, "\t\t\tsize := d.count(sv)\n\t\t\tout := make(%s, 0, size)\n", valType(f))
	fmt.Fprintf(w, "\t\t\toutm := make([]%sMeta, 0, size)\n", el)
	w.WriteString("\t\t\tvar scratch FieldMeta\n")
	w.WriteString("\t\t\tfor it, end := sv+1, d.ev[sv].End; it < end; it = d.after(it) {\n")
	w.WriteString("\t\t\t\td.pushIndex(len(out))\n")
	w.WriteString("\t\t\t\tif mv, ok := d.sobject(it, &scratch); ok {\n")
	fmt.Fprintf(w, "\t\t\t\t\tem := %sMeta{}\n", el)
	if f.Elem.Ptr {
		fmt.Fprintf(w, "\t\t\t\t\tep := new(%s)\n\t\t\t\t\td.sdecode%s(mv, ep, &em)\n\t\t\t\t\tout = append(out, ep)\n", strings.TrimPrefix(f.Elem.GoType, "*"), el)
	} else {
		fmt.Fprintf(w, "\t\t\t\t\tvar ev %s\n\t\t\t\t\td.sdecode%s(mv, &ev, &em)\n\t\t\t\t\tout = append(out, ev)\n", strings.TrimPrefix(f.Elem.GoType, "*"), el)
	}
	w.WriteString("\t\t\t\t\toutm = append(outm, em)\n\t\t\t\t}\n\t\t\t\td.pop()\n\t\t\t}\n")
	fmt.Fprintf(w, "\t\t\t%s = out\n\t\t\tm.%sMeta = outm\n", acc, f.Name)
	w.WriteString("\t\t}\n")
}

func (e *emitter) emitStreamScalarMap(w *strings.Builder, f *Field, acc, mf string) {
	fmt.Fprintf(w, "\t\tif mv, ok := d.sobject(v, %s); ok {\n", mf)
	fmt.Fprintf(w, "\t\t\tsize := d.entries(mv)\n\t\t\tout := make(%s, size)\n", valType(f))
	fmt.Fprintf(w, "\t\t\toutm := make(map[%s]FieldMeta, size)\n", f.KeyType)
	w.WriteString("\t\t\t" + loopMap("kk", "vv", "mv"))
	w.WriteString("\t\t\t\tkey := string(d.raw(kk))\n")
	fmt.Fprintf(w, "\t\t\t\tif prev, dup := outm[%s]; dup {\n\t\t\t\t\td.sduplicate(kk, &prev)\n\t\t\t\t}\n", keyExpr(f, "key"))
	w.WriteString("\t\t\t\td.pushKey(key)\n\t\t\t\tvar em FieldMeta\n")
	fmt.Fprintf(w, "\t\t\t\tif x, ok := d.s%s(vv, &em); ok {\n\t\t\t\t\tout[%s] = %s\n\t\t\t\t}\n", scalarDecoder[f.Elem.Kind], keyExpr(f, "key"), scalarConv(f.Elem, "x"))
	fmt.Fprintf(w, "\t\t\t\td.pop()\n\t\t\t\toutm[%s] = em\n\t\t\t}\n", keyExpr(f, "key"))
	fmt.Fprintf(w, "\t\t\t%s = out\n\t\t\tm.%sMeta = outm\n", acc, f.Name)
	w.WriteString("\t\t}\n")
}

func (e *emitter) emitStreamObjectMap(w *strings.Builder, f *Field, acc, mf string) {
	fmt.Fprintf(w, "\t\tif mv, ok := d.sobject(v, %s); ok {\n", mf)
	el := e.id(f.Elem.Unit)
	fmt.Fprintf(w, "\t\t\tsize := d.entries(mv)\n\t\t\tout := make(%s, size)\n", valType(f))
	fmt.Fprintf(w, "\t\t\toutm := make(map[%s]*%sMeta, size)\n", f.KeyType, el)
	w.WriteString("\t\t\tvar scratch FieldMeta\n")
	w.WriteString("\t\t\t" + loopMap("kk", "vv", "mv"))
	w.WriteString("\t\t\t\tkey := string(d.raw(kk))\n")
	typ := strings.TrimPrefix(f.Elem.GoType, "*")
	if f.Elem.GoType == shorthandTypeName {
		// The input rule of these elements rewrites the node, so the entry is read as a node tree by
		// the node decoder.
		w.WriteString("\t\t\t\tvn := shorthandTargetVariable(d.tree(vv))\n")
		fmt.Fprintf(w, "\t\t\t\tif isNull(vn) {\n\t\t\t\t\tout[%s] = nil\n\t\t\t\t\tcontinue\n\t\t\t\t}\n", keyExpr(f, "key"))
		w.WriteString("\t\t\t\td.pushKey(key)\n")
		w.WriteString("\t\t\t\tif ev, ok := d.object(vn, &scratch); ok {\n")
		fmt.Fprintf(w, "\t\t\t\t\tem := &%sMeta{}\n\t\t\t\t\tep := new(%s)\n\t\t\t\t\td.decode%s(ev, ep, em)\n\t\t\t\t\tout[%s] = ep\n", el, typ, el, keyExpr(f, "key"))
		fmt.Fprintf(w, "\t\t\t\t\toutm[%s] = em\n\t\t\t\t}\n\t\t\t\td.pop()\n\t\t\t}\n", keyExpr(f, "key"))
		fmt.Fprintf(w, "\t\t\t%s = out\n\t\t\tm.%sMeta = outm\n\t\t}\n", acc, f.Name)
		return
	}
	if f.Elem.Ptr {
		fmt.Fprintf(w, "\t\t\t\tif d.sisNull(vv) {\n\t\t\t\t\tout[%s] = nil\n\t\t\t\t\tcontinue\n\t\t\t\t}\n", keyExpr(f, "key"))
	}
	w.WriteString("\t\t\t\td.pushKey(key)\n")
	w.WriteString("\t\t\t\tif ev, ok := d.sobject(vv, &scratch); ok {\n")
	fmt.Fprintf(w, "\t\t\t\t\tem := &%sMeta{}\n", el)
	if f.Elem.Ptr {
		fmt.Fprintf(w, "\t\t\t\t\tep := new(%s)\n\t\t\t\t\td.sdecode%s(ev, ep, em)\n\t\t\t\t\tout[%s] = ep\n", typ, el, keyExpr(f, "key"))
	} else {
		fmt.Fprintf(w, "\t\t\t\t\tvar ov %s\n\t\t\t\t\td.sdecode%s(ev, &ov, em)\n\t\t\t\t\tout[%s] = ov\n", typ, el, keyExpr(f, "key"))
	}
	fmt.Fprintf(w, "\t\t\t\t\toutm[%s] = em\n\t\t\t\t}\n\t\t\t\td.pop()\n\t\t\t}\n", keyExpr(f, "key"))
	fmt.Fprintf(w, "\t\t\t%s = out\n\t\t\tm.%sMeta = outm\n", acc, f.Name)
	w.WriteString("\t\t}\n")
}

func (e *emitter) streamElemsHelper(f *Field) string {
	name := "sdecodeElems" + plainIdent(f.GoType)
	if e.splainFuncs[name] != "" {
		return name
	}
	e.splainFuncs[name] = name
	w := &e.splain
	fmt.Fprintf(w, "func %s(d *sdec, n int32, m *FieldMeta) (%s, []FieldMeta, bool) {\n", name, f.GoType)
	// The two nils are in two literals: the linter's fix for a repeated word edits a string too.
	w.WriteString("\tsv, ok := d.ssequence(n, m)\n\tif !ok {\n\t\treturn nil, " + "nil, false\n\t}\n")
	fmt.Fprintf(w, "\tsize := d.count(sv)\n\tout := make(%s, 0, size)\n\tmetas := make([]FieldMeta, 0, size)\n", f.GoType)
	w.WriteString("\tfor it, end := sv+1, d.ev[sv].End; it < end; it = d.after(it) {\n\t\td.pushIndex(len(out))\n\t\tvar em FieldMeta\n")
	w.WriteString("\t\tif x, ok := d.sstr(it, &em); ok {\n\t\t\tout = append(out, string(x))\n\t\t\tmetas = append(metas, em)\n\t\t}\n\t\td.pop()\n\t}\n")
	w.WriteString("\treturn out, metas, true\n}\n\n")
	return name
}

func (e *emitter) streamPlainHelper(f *Field) string {
	if name, ok := e.splainFuncs[f.GoType]; ok {
		return name
	}
	name := "sdecodeValue" + plainIdent(f.GoType)
	e.splainFuncs[f.GoType] = name
	var elem, conv string
	if isScalar(f.Elem) {
		elem = fmt.Sprintf("d.s%s(%%s, &em)", scalarDecoder[f.Elem.Kind])
		conv = scalarConv(f.Elem, "x")
	} else {
		elem = e.streamPlainHelper(f.Elem) + "(d, %s, &em)"
		conv = "x"
	}
	w := &e.splain
	fmt.Fprintf(w, "func %s(d *sdec, n int32, m *FieldMeta) (%s, bool) {\n", name, f.GoType)
	switch f.Kind {
	case KList:
		w.WriteString("\tsv, ok := d.ssequence(n, m)\n\tif !ok {\n\t\treturn nil, false\n\t}\n")
		fmt.Fprintf(w, "\tout := make(%s, 0, d.count(sv))\n", f.GoType)
		w.WriteString("\tfor it, end := sv+1, d.ev[sv].End; it < end; it = d.after(it) {\n\t\td.pushIndex(len(out))\n\t\tvar em FieldMeta\n")
		fmt.Fprintf(w, "\t\tif x, ok := %s; ok {\n\t\t\tout = append(out, %s)\n\t\t}\n\t\td.pop()\n\t}\n", fmt.Sprintf(elem, "it"), conv)
		w.WriteString("\treturn out, true\n}\n\n")
	case KMap:
		w.WriteString("\tmv, ok := d.sobject(n, m)\n\tif !ok {\n\t\treturn nil, false\n\t}\n")
		fmt.Fprintf(w, "\tout := make(%s, d.entries(mv))\n", f.GoType)
		w.WriteString("\tseen := map[string]FieldMeta{}\n")
		w.WriteString("\t" + loopMap("kk", "vv", "mv"))
		w.WriteString("\t\tkey := string(d.raw(kk))\n")
		w.WriteString("\t\tif prev, dup := seen[key]; dup {\n\t\t\td.sduplicate(kk, &prev)\n\t\t}\n")
		w.WriteString("\t\tseen[key] = FieldMeta{Pos: d.spos(kk), Pres: Set}\n")
		w.WriteString("\t\td.pushKey(key)\n\t\tvar em FieldMeta\n")
		fmt.Fprintf(w, "\t\tif x, ok := %s; ok {\n\t\t\tout[%s] = %s\n\t\t}\n\t\td.pop()\n\t}\n", fmt.Sprintf(elem, "vv"), keyExpr(f, "key"), conv)
		w.WriteString("\treturn out, true\n}\n\n")
	default:
		// other kinds need no action here
	}
	return name
}
