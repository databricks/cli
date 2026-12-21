package main

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
)

// emitJSON writes gen_json.go: for every unit, the function that appends the members of its JSON
// object. The rules it follows are stated once, on the encoder (engine/json.go); the code here only
// picks, per field, the case that applies to its Go type and its JSON tag. The members come out in
// the order of their keys, which is fixed at generate time.
func (e *emitter) emitJSON(units []*Unit) string {
	var w strings.Builder
	j := &jsonEmitter{e: e, plainFuncs: map[string]string{}}
	for _, u := range units {
		j.unit(&w, u)
	}
	return w.String() + j.plain.String()
}

type jsonEmitter struct {
	e *emitter
	// plain holds the encoders of plain values (lists and maps without objects), one per Go type.
	plain      strings.Builder
	plainFuncs map[string]string
}

func (j *jsonEmitter) unit(w *strings.Builder, u *Unit) {
	id := j.e.id(u)
	fmt.Fprintf(w, "// json%s appends the members of the JSON object of a %s.\n", id, u.Name)
	fmt.Fprintf(w, "func (e *jsonEncoder) json%s(v *%s, m *%sMeta) {\n", id, u.GoType, id)
	if len(u.Fields) == 0 {
		w.WriteString("}\n\n")
		return
	}
	fmt.Fprintf(w, "\tif m == nil {\n\t\tvar none %sMeta\n\t\tm = &none\n\t}\n", id)
	fields := slices.Clone(u.Fields)
	slices.SortFunc(fields, func(a, b *Field) int { return strings.Compare(a.JSON, b.JSON) })
	for _, f := range fields {
		body := j.field(u, f)
		// A field promoted through an embedded pointer exists only when the pointer is set.
		if guard := embeddedPointers(u.typ, f.Access); guard != "" {
			body = "\tif " + guard + " {\n" + body + "\t}\n"
		}
		w.WriteString(body)
	}
	w.WriteString("}\n\n")
}

// embeddedPointers is the condition under which the selector access of a value of type t crosses
// no nil embedded pointer, or "" when it crosses no pointer at all.
func embeddedPointers(t reflect.Type, access string) string {
	parts := strings.Split(access, ".")
	var conds []string
	for i, p := range parts[:len(parts)-1] {
		sf, _ := t.FieldByName(p)
		t = sf.Type
		if t.Kind() == reflect.Pointer {
			conds = append(conds, "v."+strings.Join(parts[:i+1], ".")+" != nil")
			t = t.Elem()
		}
	}
	return strings.Join(conds, " && ")
}

// scalarCall is the call that appends the scalar x of the kind of f.
func scalarCall(f *Field, x string) string {
	switch f.Kind {
	case KString:
		return "e.str(string(" + x + "))"
	case KBool:
		return "e.boolean(bool(" + x + "))"
	case KInt:
		return "e.integer(int64(" + x + "))"
	case KFloat:
		return "e.float(float64(" + x + "))"
	case KText:
		return "e.native(" + x + ")"
	default:
		return "e.any(" + x + ")"
	}
}

// zeroLiteral is the JSON of the zero value of a scalar kind.
func zeroLiteral(k Kind) string {
	return map[Kind]string{KString: `""`, KBool: "false", KInt: "0", KFloat: "0"}[k]
}

// field is the code of one member: v is the unit value and m its meta, never nil.
func (j *jsonEmitter) field(u *Unit, f *Field) string {
	key := fmt.Sprintf("%q", fmt.Sprintf("%q:", f.JSON))
	acc := "v." + f.Access
	fm := fmt.Sprintf("m.F[%s]", j.e.constName(u, f))
	forceEmpty := !f.OmitEmpty
	// sent: the struct has a ForceSendFields list, so a key written with a null is kept
	sent := f.ForceSend != ""
	var w strings.Builder
	switch {
	case f.Kind == KText && !f.Ptr:
		// a zero is not written, as the old conversion leaves it out; a pending reference is
		fmt.Fprintf(&w, "\tif !e.nativeField(%s, %s) {\n\t\te.absent(%s, %s, %t, %t)\n\t}\n", key, acc, key, fm, forceEmpty, sent)
	case isScalar(f) && f.Kind != KAny && !f.Ptr:
		// a zero is written when the struct lists the field as sent, or a file wrote a field that has
		// no omitempty; a reference that is pending in a field that is not a string is written as text
		fmt.Fprintf(&w, "\tif %s != %s {\n\t\te.key(%s)\n\t\t%s\n\t}", acc, zeroOf(f), key, scalarCall(f, acc))
		forced := ""
		if forceSendable(f) {
			forced = fmt.Sprintf("slices.Contains(v.%s, %q)", f.ForceSend, f.Name)
		}
		helper := fmt.Sprintf("e.zero(%s, %s, %q, ", key, fm, zeroLiteral(f.Kind))
		if f.Kind == KString {
			helper = fmt.Sprintf("e.zeroString(%s, %s.Pres(), `\"\"`, ", key, fm)
		}
		switch {
		case forced != "":
			fmt.Fprintf(&w, " else if forced := %s; forced || %s.Pres() != Absent {\n\t\t%sforced, %t, %t)\n\t}", forced, fm, helper, forceEmpty, sent)
		case forceEmpty || sent:
			fmt.Fprintf(&w, " else if %s.Pres() != Absent {\n\t\t%sfalse, %t, %t)\n\t}", fm, helper, forceEmpty, sent)
		case f.Kind != KString:
			fmt.Fprintf(&w, " else if %s.Ref(e.meta) != 0 {\n\t\t%sfalse, false, false)\n\t}", fm, helper)
		default:
			// an empty string with omitempty, in a struct that cannot list it as sent, is never written
		}
		w.WriteString("\n")
	case isScalar(f):
		// a pointer to a scalar, or a value of any type
		x := acc
		if f.Kind != KAny {
			x = "*" + acc
		}
		fmt.Fprintf(&w, "\tif %s != nil {\n\t\te.key(%s)\n\t\t%s\n\t}", acc, key, scalarCall(f, x))
		w.WriteString(nilCase(fm, key, forceEmpty, sent))
	case f.Kind == KObj && !f.Ptr:
		fmt.Fprintf(&w, "\t{\n\t\tat := e.begin(%s)\n\t\te.json%s(&%s, m.%sMeta)\n\t\te.end(at, %s, %t)\n\t}\n", key, j.e.id(f.Unit), acc, f.Name, fm, sent)
	case f.Kind == KObj:
		fmt.Fprintf(&w, "\tif %s != nil {\n\t\te.key(%s)\n\t\te.open('{')\n\t\te.json%s(%s, m.%sMeta)\n\t\te.shut('}')\n\t}", acc, key, j.e.id(f.Unit), acc, f.Name)
		w.WriteString(nilCase(fm, key, forceEmpty, sent))
	default:
		fmt.Fprintf(&w, "\tif %s != nil {\n\t\te.key(%s)\n", acc, key)
		w.WriteString(j.container(f, acc, "m."+f.Name+"Meta"))
		w.WriteString("\t}")
		w.WriteString(nilCase(fm, key, forceEmpty, sent))
	}
	return w.String()
}

// nilCase is the else branch of a field that is nil (a pointer, an object, a list, a map or an any):
// a pending reference is written as its text, and a key that a file wrote as null where the field
// has no omitempty or the struct lists what it sends.
func nilCase(fm, key string, forceEmpty, sent bool) string {
	if forceEmpty || sent {
		return fmt.Sprintf(" else if %s.Pres() != Absent {\n\t\te.absent(%s, %s, %t, %t)\n\t}\n", fm, key, fm, forceEmpty, sent)
	}
	return fmt.Sprintf(" else if %s.Ref(e.meta) != 0 {\n\t\te.absent(%s, %s, false, false)\n\t}\n", fm, key, fm)
}

// container is the code that appends a list or a map that is not nil. acc is the value and meta
// the expression of its child meta, which a list or a map of objects has.
func (j *jsonEmitter) container(f *Field, acc, meta string) string {
	var w strings.Builder
	el := f.Elem
	switch {
	case f.Kind == KList && el.Kind == KObj:
		id := j.e.id(el.Unit)
		fmt.Fprintf(&w, "\t\te.open('[')\n\t\tfor i := range %s {\n\t\t\te.sep()\n", acc)
		fmt.Fprintf(&w, "\t\t\tvar em *%sMeta\n\t\t\tif i < len(%s) {\n\t\t\t\tem = &%s[i]\n\t\t\t}\n", id, meta, meta)
		if el.Ptr {
			fmt.Fprintf(&w, "\t\t\tif %s[i] == nil {\n\t\t\t\te.raw(\"null\")\n\t\t\t\tcontinue\n\t\t\t}\n", acc)
			fmt.Fprintf(&w, "\t\t\te.open('{')\n\t\t\te.json%s(%s[i], em)\n", id, acc)
		} else {
			fmt.Fprintf(&w, "\t\t\te.open('{')\n\t\t\te.json%s(&%s[i], em)\n", id, acc)
		}
		w.WriteString("\t\t\tif em != nil {\n\t\t\t\te.shutEntry(em.Self)\n\t\t\t} else {\n\t\t\t\te.shut('}')\n\t\t\t}\n")
		w.WriteString("\t\t}\n\t\te.shut(']')\n")
	case f.Kind == KMap && el.Kind == KObj:
		id := j.e.id(el.Unit)
		fmt.Fprintf(&w, "\t\tbase := len(e.keys)\n\t\te.open('{')\n\t\tfor _, k := range sortedKeys(e, %s) {\n\t\t\te.mapKey(k)\n", acc)
		fmt.Fprintf(&w, "\t\t\tev := %s[%s]\n", acc, keyExpr(f, "k"))
		if el.Ptr {
			fmt.Fprintf(&w, "\t\t\tif ev == nil {\n\t\t\t\te.raw(\"null\")\n\t\t\t\tcontinue\n\t\t\t}\n")
			fmt.Fprintf(&w, "\t\t\tem := %s[%s]\n\t\t\te.open('{')\n\t\t\te.json%s(ev, em)\n", meta, keyExpr(f, "k"), id)
		} else {
			fmt.Fprintf(&w, "\t\t\tem := %s[%s]\n\t\t\te.open('{')\n\t\t\te.json%s(&ev, em)\n", meta, keyExpr(f, "k"), id)
		}
		w.WriteString("\t\t\tif em != nil {\n\t\t\t\te.shutEntry(em.Self)\n\t\t\t} else {\n\t\t\t\te.shut('}')\n\t\t\t}\n")
		w.WriteString("\t\t}\n\t\te.shut('}')\n\t\te.keys = e.keys[:base]\n")
	default:
		fmt.Fprintf(&w, "\t\te.%s(%s)\n", j.plainFunc(f), acc)
	}
	return w.String()
}

// elem is the code that appends x, an element of a plain list or map: a scalar, or a plain value.
func (j *jsonEmitter) elem(el *Field, x string) string {
	switch {
	case isScalar(el) && el.Ptr:
		return fmt.Sprintf("if %s == nil {\n\te.raw(\"null\")\n} else {\n\t%s\n}", x, scalarCall(el, "*"+x))
	case isScalar(el):
		return scalarCall(el, x)
	}
	return fmt.Sprintf("if %s == nil {\n\te.raw(\"null\")\n} else {\n\te.%s(%s)\n}", x, j.plainFunc(el), x)
}

// plainFunc names the encoder of a plain list or map of the Go type of f, and writes it the first
// time.
func (j *jsonEmitter) plainFunc(f *Field) string {
	if name, ok := j.plainFuncs[f.GoType]; ok {
		return name
	}
	name := "jsonValue" + plainIdent(strings.NewReplacer("[]", "[]", "map[string]", "map[string]", "map[", "MapOf_", "]", "_").Replace(f.GoType))
	j.plainFuncs[f.GoType] = name
	body := j.elem(f.Elem, "x")
	w := &j.plain
	fmt.Fprintf(w, "// %s appends a %s that is not nil.\n", name, f.GoType)
	fmt.Fprintf(w, "func (e *jsonEncoder) %s(v %s) {\n", name, f.GoType)
	if f.Kind == KList {
		fmt.Fprintf(w, "\te.open('[')\n\tfor _, x := range v {\n\t\te.sep()\n\t\t%s\n\t}\n\te.shut(']')\n}\n\n", body)
		return name
	}
	fmt.Fprintf(w, "\tbase := len(e.keys)\n\te.open('{')\n\tfor _, k := range sortedKeys(e, v) {\n\t\te.mapKey(k)\n\t\tx := v[%s]\n\t\t%s\n\t}\n\te.shut('}')\n\te.keys = e.keys[:base]\n}\n\n", keyExpr(f, "k"), body)
	return name
}
