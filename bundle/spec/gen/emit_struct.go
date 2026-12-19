package main

import (
	"fmt"
	"regexp"
	"strings"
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
		case r == '_' || r == '-':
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
}

func (e *emitter) id(u *Unit) string { return e.ident[u.Name] }

// constName names the F index of a field: fRootBundle style, unique within the package.
func (e *emitter) constName(u *Unit, f *Field) string {
	return "f" + e.id(u) + camel(f.JSON)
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
	case KMap:
		if f.Elem.Kind == KString {
			return "map[string]FieldMeta"
		}
		return "map[string]*" + e.id(f.Elem.Unit) + "Meta"
	}
	return ""
}

// emitTypes writes the meta struct and the field index constants of every unit.
func (e *emitter) emitTypes(units []*Unit) {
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
				if i == 0 {
					fmt.Fprintf(&e.types, "\t%s = iota\n", e.constName(u, f))
				} else {
					fmt.Fprintf(&e.types, "\t%s\n", e.constName(u, f))
				}
			}
			e.types.WriteString(")\n\n")
		}
	}
}

// emitDecode writes decode<Unit>: one case per decoded key, unknown keys warn, ignored keys pass.
func (e *emitter) emitDecode(u *Unit) error {
	id := e.id(u)
	fmt.Fprintf(&e.decode, "// decode%s decodes a %s mapping into dst. The caller has checked that n is a mapping.\n", id, u.Name)
	fmt.Fprintf(&e.decode, "func (d *decoder) decode%s(n *yaml.Node, dst *%s, m *%sMeta) {\n", id, u.GoType, id)
	e.decode.WriteString("\tm.Self = FieldMeta{Pos: d.pos(n), Pres: Set}\n")
	e.decode.WriteString("\tfor i := 0; i+1 < len(n.Content); i += 2 {\n\t\tk, v := n.Content[i], n.Content[i+1]\n\t\tswitch k.Value {\n")
	for _, f := range u.Fields {
		if err := e.emitField(&e.decode, u, f); err != nil {
			return err
		}
	}
	if len(u.Ignored) > 0 {
		var quoted []string
		for _, k := range u.Ignored {
			quoted = append(quoted, fmt.Sprintf("%q", k))
		}
		fmt.Fprintf(&e.decode, "\tcase %s:\n\t\t// Known to the schema, outside the slice: accepted, not decoded.\n", strings.Join(quoted, ", "))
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
		if err := e.emitList(w, u, f, acc, mf); err != nil {
			return err
		}
	case KMap:
		if err := e.emitMap(w, f, acc, mf); err != nil {
			return err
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
	}
	w.WriteString("\t\t}\n")
	return nil
}

func (e *emitter) emitList(w *strings.Builder, u *Unit, f *Field, acc, mf string) error {
	fmt.Fprintf(w, "\t\tif items, ok := d.sequence(v, %s); ok {\n", mf)
	if f.Elem.Kind == KString {
		fmt.Fprintf(w, "\t\t\tout := make(%s, 0, len(items))\n", valType(f))
		w.WriteString("\t\t\tfor _, it := range items {\n\t\t\t\tvar em FieldMeta\n")
		w.WriteString("\t\t\t\td.pushIndex(len(out))\n")
		fmt.Fprintf(w, "\t\t\t\tif x, ok := d.str(it, &em); ok {\n\t\t\t\t\tout = append(out, %s(x))\n\t\t\t\t}\n", strings.TrimPrefix(f.Elem.GoType, "*"))
		w.WriteString("\t\t\t\td.pop()\n\t\t\t}\n")
		fmt.Fprintf(w, "\t\t\t%s = out\n", acc)
		w.WriteString("\t\t}\n")
		return nil
	}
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
	return nil
}

func (e *emitter) emitMap(w *strings.Builder, f *Field, acc, mf string) error {
	fmt.Fprintf(w, "\t\tif mv, ok := d.object(v, %s); ok {\n", mf)
	fmt.Fprintf(w, "\t\t\tout := make(%s, len(mv.Content)/2)\n", valType(f))
	if f.Elem.Kind == KString {
		fmt.Fprintf(w, "\t\t\toutm := make(map[string]FieldMeta, len(mv.Content)/2)\n")
		w.WriteString("\t\t\tfor j := 0; j+1 < len(mv.Content); j += 2 {\n\t\t\t\tkk, vv := mv.Content[j], mv.Content[j+1]\n")
		w.WriteString("\t\t\t\tif prev, dup := outm[kk.Value]; dup {\n\t\t\t\t\td.duplicate(kk, &prev)\n\t\t\t\t}\n")
		w.WriteString("\t\t\t\td.pushKey(kk.Value)\n\t\t\t\tvar em FieldMeta\n")
		fmt.Fprintf(w, "\t\t\t\tif x, ok := d.str(vv, &em); ok {\n\t\t\t\t\tout[kk.Value] = %s(x)\n\t\t\t\t}\n", strings.TrimPrefix(f.Elem.GoType, "*"))
		w.WriteString("\t\t\t\td.pop()\n\t\t\t\toutm[kk.Value] = em\n\t\t\t}\n")
		fmt.Fprintf(w, "\t\t\t%s = out\n\t\t\tm.%sMeta = outm\n", acc, f.Name)
		w.WriteString("\t\t}\n")
		return nil
	}
	el := e.id(f.Elem.Unit)
	fmt.Fprintf(w, "\t\t\toutm := make(map[string]*%sMeta, len(mv.Content)/2)\n", el)
	w.WriteString("\t\t\tvar scratch FieldMeta\n")
	w.WriteString("\t\t\tfor j := 0; j+1 < len(mv.Content); j += 2 {\n\t\t\t\tkk, vv := mv.Content[j], mv.Content[j+1]\n")
	w.WriteString("\t\t\t\td.pushKey(kk.Value)\n")
	fmt.Fprintf(w, "\t\t\t\tif ev, ok := d.object(vv, &scratch); ok {\n")
	fmt.Fprintf(w, "\t\t\t\t\tem := &%sMeta{}\n", el)
	if f.Elem.Ptr {
		fmt.Fprintf(w, "\t\t\t\t\tep := new(%s)\n\t\t\t\t\td.decode%s(ev, ep, em)\n\t\t\t\t\tout[kk.Value] = ep\n", strings.TrimPrefix(f.Elem.GoType, "*"), el)
	} else {
		fmt.Fprintf(w, "\t\t\t\t\tvar ov %s\n\t\t\t\t\td.decode%s(ev, &ov, em)\n\t\t\t\t\tout[kk.Value] = ov\n", strings.TrimPrefix(f.Elem.GoType, "*"), el)
	}
	w.WriteString("\t\t\t\t\toutm[kk.Value] = em\n\t\t\t\t}\n\t\t\t\td.pop()\n\t\t\t}\n")
	fmt.Fprintf(w, "\t\t\t%s = out\n\t\t\tm.%sMeta = outm\n", acc, f.Name)
	w.WriteString("\t\t}\n")
	return nil
}
