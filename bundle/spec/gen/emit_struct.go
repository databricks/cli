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
	s     *Schema
	ident map[string]string
	types strings.Builder
	merge strings.Builder
	equal strings.Builder
	// eqDone tracks units whose equality is generated (for the set class).
	eqDone map[string]bool
	// sdecode holds the generated decoders (emit_stream.go), splain those of plain values, and
	// splainFuncs their names by Go type.
	sdecode     strings.Builder
	splain      strings.Builder
	splainFuncs map[string]string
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

// plainHelper names the generated decoder of a plain value of type f.GoType, and writes it the first
// time. The decoder is a function of the field's type, so a list of lists gets one helper per level.
// hasElemMetas is whether a list of strings keeps the meta of each element: the spec's file_of reads
// where an element was written (sync paths, include and exclude are relative to that file).
func hasElemMetas(f *Field) bool {
	return f.Kind == KList && f.Elem.Kind == KString && f.Elem.GoType == "string"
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
