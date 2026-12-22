package main

import (
	"fmt"
	"strings"
)

// emitLocate writes gen_locate.go: for every unit, the method of its meta that finds the meta of the
// value at a path below it. It is the lookup behind Meta.Locate (engine/locate.go): one switch on
// the key per level, on the same meta the rules and the encoder read.
func (e *emitter) emitLocate(units []*Unit) string {
	var w strings.Builder
	for _, u := range units {
		id := e.id(u)
		fmt.Fprintf(&w, "// locate finds the meta of the value at p below a %s; an empty p is the value itself.\n", u.Name)
		fmt.Fprintf(&w, "func (m *%sMeta) locate(p []pathPart) (FieldMeta, bool) {\n", id)
		w.WriteString("\tif m == nil {\n\t\treturn FieldMeta{}, false\n\t}\n\tif len(p) == 0 {\n\t\treturn m.Self, true\n\t}\n")
		if len(u.Fields) == 0 {
			w.WriteString("\treturn FieldMeta{}, false\n}\n\n")
			continue
		}
		w.WriteString("\tif p[0].isIndex {\n\t\treturn FieldMeta{}, false\n\t}\n\tswitch p[0].key {\n")
		for _, f := range u.Fields {
			fm := fmt.Sprintf("m.F[%s]", e.constName(u, f))
			child := "m." + f.Name + "Meta"
			fmt.Fprintf(&w, "\tcase %q:\n", f.JSON)
			switch {
			case f.Kind == KObj:
				fmt.Fprintf(&w, "\t\tif len(p) == 1 {\n\t\t\treturn %s, true\n\t\t}\n\t\treturn %s.locate(p[1:])\n", fm, child)
			case f.Kind == KList && f.Elem.Kind == KObj:
				fmt.Fprintf(&w, "\t\treturn locateElem(%s, %s, p)\n", fm, child)
			case f.Kind == KMap && f.Elem.Kind == KObj:
				fmt.Fprintf(&w, "\t\treturn locateEntry(%s, %s, p)\n", fm, child)
			case f.Kind == KList && hasElemMetas(f):
				fmt.Fprintf(&w, "\t\treturn locateScalarElem(%s, %s, p)\n", fm, child)
			case f.Kind == KMap && isScalar(f.Elem):
				fmt.Fprintf(&w, "\t\treturn locateScalarEntry(%s, %s, p)\n", fm, child)
			default:
				fmt.Fprintf(&w, "\t\treturn %s, true\n", fm)
			}
		}
		w.WriteString("\t}\n\treturn FieldMeta{}, false\n}\n\n")
	}
	return w.String()
}
