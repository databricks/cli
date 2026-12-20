package main

import (
	"fmt"
	"regexp"
	"strings"
	"unicode"
)

// classRules is the merge class of a list by its path, from the spec's merge_class let. The path
// is relative to resources, with every map key written as "x".
var classRules = []struct{ re, class string }{
	{`^jobs[.][^.]+[.]tasks$`, "keyed(task_key)"},
	{`^jobs[.][^.]+[.]job_clusters$`, "keyed(job_cluster_key)"},
	{`^jobs[.][^.]+[.]parameters$`, "keyed(name)"},
	{`^(.*[.])?permissions$`, "set"},
	{`^sync[.](paths|include|exclude)$`, "set"},
}

// mergeClass is the class of a list field at path, relative to the root of the config tree.
func mergeClass(p string) string {
	p = strings.ReplaceAll(p, "*", "x")
	p = strings.TrimPrefix(p, "targets.x.")
	p = strings.TrimPrefix(p, "resources.")
	for _, r := range classRules {
		if regexp.MustCompile(r.re).MatchString(p) {
			return r.class
		}
	}
	return ""
}

// idents gives each unit a Go identifier, unique across packages.
func idents(units []*Unit) map[string]string {
	out := map[string]string{}
	seen := map[string]bool{}
	for _, u := range units {
		id := u.Ident
		if seen[id] {
			id = strings.ReplaceAll(u.Name, ".", "_")
		}
		seen[id] = true
		out[u.Name] = id
	}
	return out
}

func camel(s string) string {
	var sb strings.Builder
	up := true
	for _, r := range s {
		switch {
		case !unicode.IsLetter(r) && !unicode.IsDigit(r):
			up = true
		case up:
			sb.WriteString(strings.ToUpper(string(r)))
			up = false
		default:
			sb.WriteRune(r)
		}
	}
	return sb.String()
}

// emitter writes the generated files of the decoder, the meta types and the merge functions.
type emitter struct {
	s      *Schema
	ident  map[string]string
	types  strings.Builder
	decode strings.Builder
	merge  strings.Builder
	equal  strings.Builder
	// eqDone tracks units whose equality is generated (for the set class).
	eqDone map[string]bool
	// plain holds the generated decoders of plain values, and plainFuncs their names by Go type.
	plain      strings.Builder
	plainFuncs map[string]string
}

func (e *emitter) id(u *Unit) string { return e.ident[u.Name] }

// constName names the F index of a field: fRootBundle style, unique within the package.
func (e *emitter) constName(u *Unit, f *Field) string {
	return "f" + e.id(u) + "_" + camel(f.JSON)
}

// valType is the Go type of a scalar field without the pointer.
func valType(f *Field) string { return strings.TrimPrefix(f.GoType, "*") }

// fieldMetaType is the type of the child meta a field stores, or "" for none.
func (e *emitter) childMetaType(f *Field) string {
	switch f.Kind {
	case KObj:
		return "*" + e.id(f.Unit) + "Meta"
	case KList:
		if f.Elem.Kind == KObj {
			return "[]" + e.id(f.Elem.Unit) + "Meta"
		}
		if hasElemMetas(f) {
			return "[]FieldMeta"
		}
	case KMap:
		if f.Elem.Kind == KObj {
			return "map[" + f.KeyType + "]*" + e.id(f.Elem.Unit) + "Meta"
		}
		if isScalar(f.Elem) {
			return "map[" + f.KeyType + "]FieldMeta"
		}
	default:
		// other kinds need no action here
	}
	return ""
}

// emitTypes writes the meta struct and the field index constants of every unit.
func (e *emitter) emitTypes(units []*Unit) error {
	consts := map[string]string{}
	for _, u := range units {
		id := e.id(u)
		fmt.Fprintf(&e.types, "// %sMeta is the meta of a %s (see meta.go).\n", id, u.Name)
		fmt.Fprintf(&e.types, "type %sMeta struct {\n\tSelf FieldMeta\n\tF [%d]FieldMeta\n", id, len(u.Fields))
		for _, f := range u.Fields {
			if t := e.childMetaType(f); t != "" {
				fmt.Fprintf(&e.types, "\t%sMeta %s // %s\n", f.Name, t, f.JSON)
			}
		}
		e.types.WriteString("}\n\n")
		if len(u.Fields) > 0 {
			fmt.Fprintf(&e.types, "const (\n")
			for i, f := range u.Fields {
				c := e.constName(u, f)
				if other, dup := consts[c]; dup {
					return fmt.Errorf("field constant %s names both %s and %s.%s", c, other, u.Name, f.JSON)
				}
				consts[c] = u.Name + "." + f.JSON
				if i == 0 {
					fmt.Fprintf(&e.types, "\t%s = iota\n", c)
				} else {
					fmt.Fprintf(&e.types, "\t%s\n", c)
				}
			}
			e.types.WriteString(")\n\n")
		}
	}
	return nil
}

// emitDecode writes decode<Unit>: one case per decoded key, unknown keys warn, ignored keys pass.
func (e *emitter) emitDecode(u *Unit) error {
	id := e.id(u)
	fmt.Fprintf(&e.decode, "// decode%s decodes a %s mapping into dst. The caller has checked that n is a mapping.\n", id, u.Name)
	fmt.Fprintf(&e.decode, "func (d *decoder) decode%s(n *yaml.Node, dst *%s, m *%sMeta) {\n", id, u.GoType, id)
	e.decode.WriteString("\tm.Self = FieldMeta{Pos: d.pos(n), Pres: Set}\n")
	if len(u.Fields) == 0 {
		// no field to decode: every key is unknown
		e.decode.WriteString("\tfor i := 0; i+1 < len(n.Content); i += 2 {\n\t\td.unknown(n.Content[i])\n\t}\n}\n\n")
		return nil
	}
	e.decode.WriteString("\tfor i := 0; i+1 < len(n.Content); i += 2 {\n\t\tk, v := n.Content[i], n.Content[i+1]\n\t\tswitch k.Value {\n")
	for _, f := range u.Fields {
		if err := e.emitField(&e.decode, u, f); err != nil {
			return err
		}
	}
	e.decode.WriteString("\tdefault:\n\t\td.unknown(k)\n\t}\n\t}\n}\n\n")
	return nil
}

// emitField writes the case of one field. dst is the unit value, m its meta.
func (e *emitter) emitField(w *strings.Builder, u *Unit, f *Field) error {
	acc := "dst." + f.Access
	mf := fmt.Sprintf("&m.F[%s]", e.constName(u, f))
	fmt.Fprintf(w, "\tcase %q:\n", f.JSON)
	fmt.Fprintf(w, "\t\td.pushKey(k.Value)\n\t\td.duplicate(k, %s)\n", mf)
	switch f.Kind {
	case KString, KBool, KInt, KFloat, KAny:
		if err := e.emitScalar(w, f, acc, mf); err != nil {
			return err
		}
	case KObj:
		fmt.Fprintf(w, "\t\tif mv, ok := d.object(v, %s); ok {\n", mf)
		if f.Ptr {
			fmt.Fprintf(w, "\t\t\tc := new(%s)\n\t\t\tcm := &%sMeta{}\n", valType(f), e.id(f.Unit))
			fmt.Fprintf(w, "\t\t\td.decode%s(mv, c, cm)\n\t\t\t%s = c\n\t\t\tm.%sMeta = cm\n", e.id(f.Unit), acc, f.Name)
		} else {
			fmt.Fprintf(w, "\t\t\tcm := &%sMeta{}\n", e.id(f.Unit))
			fmt.Fprintf(w, "\t\t\td.decode%s(mv, &%s, cm)\n\t\t\tm.%sMeta = cm\n", e.id(f.Unit), acc, f.Name)
		}
		w.WriteString("\t\t}\n")
	case KList:
		if f.Elem.Kind == KObj {
			e.emitObjectList(w, f, acc, mf)
		} else if hasElemMetas(f) {
			fmt.Fprintf(w, "\t\tif x, em, ok := %s(d, v, %s); ok {\n\t\t\t%s = x\n\t\t\tm.%sMeta = em\n\t\t}\n", e.elemsHelper(f), mf, acc, f.Name)
		} else {
			fmt.Fprintf(w, "\t\tif x, ok := %s(d, v, %s); ok {\n\t\t\t%s = x\n\t\t}\n", e.plainHelper(f), mf, acc)
		}
	case KMap:
		if isScalar(f.Elem) {
			e.emitScalarMap(w, f, acc, mf)
		} else if f.Elem.Kind == KObj {
			e.emitObjectMap(w, f, acc, mf)
		} else {
			fmt.Fprintf(w, "\t\tif x, ok := %s(d, v, %s); ok {\n\t\t\t%s = x\n\t\t}\n", e.plainHelper(f), mf, acc)
		}
	}
	w.WriteString("\t\td.pop()\n")
	return nil
}

func (e *emitter) emitScalar(w *strings.Builder, f *Field, acc, mf string) error {
	helper := map[Kind]string{KString: "str", KBool: "boolean", KInt: "integer", KFloat: "float", KAny: "anyField"}[f.Kind]
	fmt.Fprintf(w, "\t\tif x, ok := d.%s(v, %s); ok {\n", helper, mf)
	if f.Ptr {
		fmt.Fprintf(w, "\t\t\ty := %s(x)\n\t\t\t%s = &y\n", valType(f), acc)
	} else if f.Kind == KAny {
		fmt.Fprintf(w, "\t\t\t%s = x\n", acc)
	} else {
		fmt.Fprintf(w, "\t\t\t%s = %s(x)\n", acc, valType(f))
		// A zero that a file wrote is sent: the struct lists the field in ForceSendFields, as Go's
		// conversion of the file does (libs/dyn/convert to_typed.go).
		if sendsWrittenZero(f) {
			fmt.Fprintf(w, "\t\t\tif %s == %s {\n\t\t\t\trt.AddForceSend(&dst.%s, %q)\n\t\t\t}\n", acc, zeroOf(f), f.ForceSend, f.Name)
		}
	}
	w.WriteString("\t\t}\n")
	return nil
}

// sendsWrittenZero is whether a written zero of a field is listed in ForceSendFields: an optional
// bool, number or string of a struct that has the list. The empty strings of the resources are
// taken out again by the rule that drops them (drop_empty.go).
func sendsWrittenZero(f *Field) bool {
	return forceSendable(f)
}

// scalarDecoder is the decoder helper of a scalar kind (see decode.go).
var scalarDecoder = map[Kind]string{KString: "str", KBool: "boolean", KInt: "integer", KFloat: "float", KAny: "anyField"}

// keyExpr is the Go expression of a map key of f from a key text s: a named key type converts it.
func keyExpr(f *Field, s string) string {
	if f.KeyType == "string" {
		return s
	}
	return f.KeyType + "(" + s + ")"
}

// scalarConv converts a value of a scalar decoder to the element type of f. A value of type any
// needs no conversion.
func scalarConv(f *Field, x string) string {
	if f.Kind == KAny {
		return x
	}
	return fmt.Sprintf("%s(%s)", strings.TrimPrefix(f.GoType, "*"), x)
}

// emitObjectList writes the case of a list of objects: one element meta per element, kept aligned
// with the elements.
func (e *emitter) emitObjectList(w *strings.Builder, f *Field, acc, mf string) {
	fmt.Fprintf(w, "\t\tif items, ok := d.sequence(v, %s); ok {\n", mf)
	el := e.id(f.Elem.Unit)
	fmt.Fprintf(w, "\t\t\tout := make(%s, 0, len(items))\n", valType(f))
	fmt.Fprintf(w, "\t\t\toutm := make([]%sMeta, 0, len(items))\n", el)
	w.WriteString("\t\t\tvar scratch FieldMeta\n")
	w.WriteString("\t\t\tfor _, it := range items {\n")
	w.WriteString("\t\t\t\td.pushIndex(len(out))\n")
	fmt.Fprintf(w, "\t\t\t\tif mv, ok := d.object(it, &scratch); ok {\n")
	fmt.Fprintf(w, "\t\t\t\t\tem := %sMeta{}\n", el)
	if f.Elem.Ptr {
		fmt.Fprintf(w, "\t\t\t\t\tep := new(%s)\n\t\t\t\t\td.decode%s(mv, ep, &em)\n\t\t\t\t\tout = append(out, ep)\n", strings.TrimPrefix(f.Elem.GoType, "*"), el)
	} else {
		fmt.Fprintf(w, "\t\t\t\t\tvar ev %s\n\t\t\t\t\td.decode%s(mv, &ev, &em)\n\t\t\t\t\tout = append(out, ev)\n", strings.TrimPrefix(f.Elem.GoType, "*"), el)
	}
	w.WriteString("\t\t\t\t\toutm = append(outm, em)\n\t\t\t\t}\n\t\t\t\td.pop()\n\t\t\t}\n")
	fmt.Fprintf(w, "\t\t\t%s = out\n\t\t\tm.%sMeta = outm\n", acc, f.Name)
	w.WriteString("\t\t}\n")
}

// emitScalarMap writes the case of a map of scalars: one meta per entry, and a warning for a key
// written twice.
func (e *emitter) emitScalarMap(w *strings.Builder, f *Field, acc, mf string) {
	fmt.Fprintf(w, "\t\tif mv, ok := d.object(v, %s); ok {\n", mf)
	fmt.Fprintf(w, "\t\t\tout := make(%s, len(mv.Content)/2)\n", valType(f))
	fmt.Fprintf(w, "\t\t\toutm := make(map[%s]FieldMeta, len(mv.Content)/2)\n", f.KeyType)
	w.WriteString("\t\t\tfor j := 0; j+1 < len(mv.Content); j += 2 {\n\t\t\t\tkk, vv := mv.Content[j], mv.Content[j+1]\n")
	fmt.Fprintf(w, "\t\t\t\tif prev, dup := outm[%s]; dup {\n\t\t\t\t\td.duplicate(kk, &prev)\n\t\t\t\t}\n", keyExpr(f, "kk.Value"))
	w.WriteString("\t\t\t\td.pushKey(kk.Value)\n\t\t\t\tvar em FieldMeta\n")
	fmt.Fprintf(w, "\t\t\t\tif x, ok := d.%s(vv, &em); ok {\n\t\t\t\t\tout[%s] = %s\n\t\t\t\t}\n", scalarDecoder[f.Elem.Kind], keyExpr(f, "kk.Value"), scalarConv(f.Elem, "x"))
	fmt.Fprintf(w, "\t\t\t\td.pop()\n\t\t\t\toutm[%s] = em\n\t\t\t}\n", keyExpr(f, "kk.Value"))
	fmt.Fprintf(w, "\t\t\t%s = out\n\t\t\tm.%sMeta = outm\n", acc, f.Name)
	w.WriteString("\t\t}\n")
}

// emitObjectMap writes the case of a map of objects: one meta per entry.
func (e *emitter) emitObjectMap(w *strings.Builder, f *Field, acc, mf string) {
	fmt.Fprintf(w, "\t\tif mv, ok := d.object(v, %s); ok {\n", mf)
	fmt.Fprintf(w, "\t\t\tout := make(%s, len(mv.Content)/2)\n", valType(f))
	el := e.id(f.Elem.Unit)
	fmt.Fprintf(w, "\t\t\toutm := make(map[%s]*%sMeta, len(mv.Content)/2)\n", f.KeyType, el)
	w.WriteString("\t\t\tvar scratch FieldMeta\n")
	w.WriteString("\t\t\tfor j := 0; j+1 < len(mv.Content); j += 2 {\n\t\t\t\tkk, vv := mv.Content[j], mv.Content[j+1]\n")
	if f.Elem.GoType == shorthandTypeName {
		// the input rule of this map's elements runs on the node before it is decoded
		w.WriteString("\t\t\t\tvv = shorthandTargetVariable(vv)\n")
	}
	// a null entry is kept as a nil object, as the loader keeps it; a variable written with no
	// value is an empty definition (emptyVariable)
	if f.Elem.Ptr && f.Elem.GoType == variableTypeName && emptyVariable {
		fmt.Fprintf(w, "\t\t\t\tif isNull(vv) {\n\t\t\t\t\tout[%[1]s] = new(%[2]s)\n\t\t\t\t\toutm[%[1]s] = &%[3]sMeta{}\n\t\t\t\t\tcontinue\n\t\t\t\t}\n", keyExpr(f, "kk.Value"), strings.TrimPrefix(f.Elem.GoType, "*"), el)
	} else if f.Elem.Ptr {
		fmt.Fprintf(w, "\t\t\t\tif isNull(vv) {\n\t\t\t\t\tout[%s] = nil\n\t\t\t\t\tcontinue\n\t\t\t\t}\n", keyExpr(f, "kk.Value"))
	}
	w.WriteString("\t\t\t\td.pushKey(kk.Value)\n")
	fmt.Fprintf(w, "\t\t\t\tif ev, ok := d.object(vv, &scratch); ok {\n")
	fmt.Fprintf(w, "\t\t\t\t\tem := &%sMeta{}\n", el)
	if f.Elem.Ptr {
		fmt.Fprintf(w, "\t\t\t\t\tep := new(%s)\n\t\t\t\t\td.decode%s(ev, ep, em)\n\t\t\t\t\tout[%s] = ep\n", strings.TrimPrefix(f.Elem.GoType, "*"), el, keyExpr(f, "kk.Value"))
	} else {
		fmt.Fprintf(w, "\t\t\t\t\tvar ov %s\n\t\t\t\t\td.decode%s(ev, &ov, em)\n\t\t\t\t\tout[%s] = ov\n", strings.TrimPrefix(f.Elem.GoType, "*"), el, keyExpr(f, "kk.Value"))
	}
	fmt.Fprintf(w, "\t\t\t\t\toutm[%s] = em\n\t\t\t\t}\n\t\t\t\td.pop()\n\t\t\t}\n", keyExpr(f, "kk.Value"))
	fmt.Fprintf(w, "\t\t\t%s = out\n\t\t\tm.%sMeta = outm\n", acc, f.Name)
	w.WriteString("\t\t}\n")
}

// plainHelper names the generated decoder of a plain value of type f.GoType, and writes it the first
// time. The decoder is a function of the field's type, so a list of lists gets one helper per level.
// hasElemMetas is whether a list of strings keeps the meta of each element: the spec's file_of reads
// where an element was written (sync paths, include and exclude are relative to that file).
func hasElemMetas(f *Field) bool {
	return f.Kind == KList && f.Elem.Kind == KString && f.Elem.GoType == "string"
}

// elemsHelper is the decoder of a list of strings that also returns the meta of each element. It
// reads the elements as the plain decoder does, so the two agree on what is kept and what is dropped.
func (e *emitter) elemsHelper(f *Field) string {
	name := "decodeElems" + plainIdent(f.GoType)
	if e.plainFuncs[name] != "" {
		return name
	}
	e.plainFuncs[name] = name
	fmt.Fprintf(&e.plain, "// %s decodes a %s and the meta of each kept element, aligned with it.\n", name, f.GoType)
	fmt.Fprintf(&e.plain, "func %s(d *decoder, n *yaml.Node, m *FieldMeta) (%s, []FieldMeta, bool) {\n", name, f.GoType)
	fmt.Fprintf(&e.plain, "\titems, ok := d.sequence(n, m)\n\tif !ok {\n\t\treturn nil, %s, false\n\t}\n", "nil")
	fmt.Fprintf(&e.plain, "\tout := make(%s, 0, len(items))\n\tmetas := make([]FieldMeta, 0, len(items))\n", f.GoType)
	fmt.Fprintf(&e.plain, "\tfor _, it := range items {\n\t\td.pushIndex(len(out))\n\t\tvar em FieldMeta\n")
	fmt.Fprintf(&e.plain, "\t\tif x, ok := d.str(it, &em); ok {\n\t\t\tout = append(out, string(x))\n\t\t\tmetas = append(metas, em)\n\t\t}\n\t\td.pop()\n\t}\n")
	fmt.Fprintf(&e.plain, "\treturn out, metas, true\n}\n\n")
	return name
}

func (e *emitter) plainHelper(f *Field) string {
	if name, ok := e.plainFuncs[f.GoType]; ok {
		return name
	}
	name := "decodeValue" + plainIdent(f.GoType)
	e.plainFuncs[f.GoType] = name
	// elem decodes one element node into x (with its meta in em), and conv is x as the element type.
	var elem, conv string
	if isScalar(f.Elem) {
		elem = fmt.Sprintf("d.%s(%%s, &em)", scalarDecoder[f.Elem.Kind])
		conv = scalarConv(f.Elem, "x")
	} else {
		elem = e.plainHelper(f.Elem) + "(d, %s, &em)"
		conv = "x"
	}
	fmt.Fprintf(&e.plain, "// %s decodes a %s. A plain value records the meta of its field only.\n", name, f.GoType)
	fmt.Fprintf(&e.plain, "func %s(d *decoder, n *yaml.Node, m *FieldMeta) (%s, bool) {\n", name, f.GoType)
	switch f.Kind {
	case KList:
		fmt.Fprintf(&e.plain, "\titems, ok := d.sequence(n, m)\n\tif !ok {\n\t\treturn nil, false\n\t}\n")
		fmt.Fprintf(&e.plain, "\tout := make(%s, 0, len(items))\n", f.GoType)
		fmt.Fprintf(&e.plain, "\tfor _, it := range items {\n\t\td.pushIndex(len(out))\n\t\tvar em FieldMeta\n")
		fmt.Fprintf(&e.plain, "\t\tif x, ok := %s; ok {\n\t\t\tout = append(out, %s)\n\t\t}\n\t\td.pop()\n\t}\n", fmt.Sprintf(elem, "it"), conv)
		fmt.Fprintf(&e.plain, "\treturn out, true\n}\n\n")
	case KMap:
		fmt.Fprintf(&e.plain, "\tmv, ok := d.object(n, m)\n\tif !ok {\n\t\treturn nil, false\n\t}\n")
		fmt.Fprintf(&e.plain, "\tout := make(%s, len(mv.Content)/2)\n", f.GoType)
		fmt.Fprintf(&e.plain, "\tseen := map[string]FieldMeta{}\n")
		fmt.Fprintf(&e.plain, "\tfor j := 0; j+1 < len(mv.Content); j += 2 {\n\t\tkk, vv := mv.Content[j], mv.Content[j+1]\n")
		fmt.Fprintf(&e.plain, "\t\tif prev, dup := seen[kk.Value]; dup {\n\t\t\td.duplicate(kk, &prev)\n\t\t}\n")
		fmt.Fprintf(&e.plain, "\t\tseen[kk.Value] = FieldMeta{Pos: d.pos(kk), Pres: Set}\n")
		fmt.Fprintf(&e.plain, "\t\td.pushKey(kk.Value)\n\t\tvar em FieldMeta\n")
		fmt.Fprintf(&e.plain, "\t\tif x, ok := %s; ok {\n\t\t\tout[%s] = %s\n\t\t}\n\t\td.pop()\n\t}\n", fmt.Sprintf(elem, "vv"), keyExpr(f, "kk.Value"), conv)
		fmt.Fprintf(&e.plain, "\treturn out, true\n}\n\n")
	default:
		// other kinds need no action here
	}
	return name
}

// plainIdent turns a Go type expression into an identifier part: "[][]int" gives "SliceSliceInt".
func plainIdent(t string) string {
	r := strings.NewReplacer("[]", "Slice", "map[string]", "Map", "*", "Ptr", ".", "_")
	var sb strings.Builder
	up := true
	for _, c := range r.Replace(t) {
		if c == '_' {
			up = true
			continue
		}
		if up {
			sb.WriteString(strings.ToUpper(string(c)))
			up = false
		} else {
			sb.WriteRune(c)
		}
	}
	return sb.String()
}
