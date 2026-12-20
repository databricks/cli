package main

import (
	"bytes"
	"fmt"
	"sort"
	"strings"

	"github.com/databricks/cli/internal/decodebench/schema"
)

// blob collects names into one string, reusing earlier occurrences.
type blob struct {
	b   strings.Builder
	off map[string]int
}

func (bl *blob) add(s string) int {
	if o, ok := bl.off[s]; ok {
		return o
	}
	if i := strings.Index(bl.b.String(), s); i >= 0 {
		bl.off[s] = i
		return i
	}
	o := bl.b.Len()
	bl.b.WriteString(s)
	bl.off[s] = o
	return o
}

func sortedFields(t *schema.Type) []schema.Field {
	fs := append([]schema.Field(nil), t.Fields...)
	sort.Slice(fs, func(i, j int) bool { return fs[i].Name < fs[j].Name })
	return fs
}

func offsetExpr(im *imports, f schema.Field) string {
	parts := make([]string, len(f.Hops))
	for i, h := range f.Hops {
		parts[i] = fmt.Sprintf("unsafe.Offsetof(%s{}.%s)", im.expr(h.Struct), h.GoName)
	}
	return strings.Join(parts, "+")
}

func fsfOffsetExpr(im *imports, f schema.Field) string {
	parts := make([]string, 0, len(f.Hops))
	for _, h := range f.Hops[:len(f.Hops)-1] {
		parts = append(parts, fmt.Sprintf("unsafe.Offsetof(%s{}.%s)", im.expr(h.Struct), h.GoName))
	}
	last := f.Hops[len(f.Hops)-1].Struct
	parts = append(parts, fmt.Sprintf("unsafe.Offsetof(%s{}.ForceSendFields)", im.expr(last)))
	return strings.Join(parts, "+")
}

// genTable emits the compact schema: one array of fixed-size type records,
// one array of fixed-size field records (sorted by name per struct), all
// names in one string, Go index paths for the reflect variant, and the typed
// allocation helpers for the unsafe variant.
func genTable(g *schema.Graph) []byte {
	im := newImports()
	bl := &blob{off: map[string]int{}}
	var body bytes.Buffer
	w := func(format string, args ...any) { fmt.Fprintf(&body, format, args...) }

	type frow struct {
		f     schema.Field
		owner *schema.Type
	}
	var rows []frow
	first := map[int]int{}
	var idxPaths []int
	idxOff := map[string]int{}
	for _, t := range g.Types {
		if t.Kind != schema.Struct {
			continue
		}
		first[t.ID] = len(rows)
		for _, f := range sortedFields(t) {
			rows = append(rows, frow{f, t})
		}
	}

	w("// SchemaFingerprint is schema.Graph.Fingerprint at generation time.\nconst SchemaFingerprint = %q\n\n", g.Fingerprint())
	w("const rootType = %d\n\n", g.Root.ID)
	w("var types = [%d]tdesc{\n", len(g.Types))
	for _, t := range g.Types {
		var flags []string
		if t.Kind == schema.Map && t.Key.RT.PkgPath() != "" {
			flags = append(flags, "flagNamedKey")
		}
		if len(flags) == 0 {
			flags = append(flags, "0")
		}
		elem := 0
		if t.Elem != nil {
			elem = t.Elem.ID
		}
		size := fmt.Sprintf("uint32(unsafe.Sizeof(*new(%s)))", im.expr(t.RT))
		w("{kind: %d, flags: %s, elem: %d, first: %d, n: %d, size: %s}, // %d %s\n",
			t.Kind, strings.Join(flags, "|"), elem, first[t.ID], len(t.Fields), size, t.ID, t.RT)
	}
	w("}\n\n")

	w("var fields = [%d]fdesc{\n", len(rows))
	for _, r := range rows {
		f := r.f
		key := fmt.Sprint(f.Index)
		io, ok := idxOff[key]
		if !ok {
			io = len(idxPaths)
			idxOff[key] = io
			idxPaths = append(idxPaths, f.Index...)
		}
		fsfOff := "0"
		fsf := "false"
		fsfLast := 0
		if f.HasFSF {
			fsfLast = f.FSFIndex[len(f.FSFIndex)-1]
			fsf = "true"
			fsfOff = "uint32(" + fsfOffsetExpr(im, f) + ")"
		}
		w("{name: %d, nameLen: %d, goName: %d, goNameLen: %d, typ: %d, fsf: %s, off: uint32(%s), fsfOff: %s, idx: %d, idxLen: %d, fsfLast: %d},\n",
			bl.add(f.Name), len(f.Name), bl.add(f.GoName), len(f.GoName), f.Type.ID, fsf, offsetExpr(im, f), fsfOff, io, len(f.Index), fsfLast)
	}
	w("}\n\n")

	w("var idxPaths = [%d]uint16{", len(idxPaths))
	for i, x := range idxPaths {
		if i%32 == 0 {
			w("\n")
		}
		w("%d,", x)
	}
	w("\n}\n\n")
	w("const names = %q\n\n", bl.b.String())

	// Typed helpers for the unsafe variant.
	w("func allocNew(t uint16) unsafe.Pointer {\nswitch t {\n")
	for _, t := range g.Types {
		w("case %d:\nreturn unsafe.Pointer(new(%s))\n", t.ID, im.expr(t.RT))
	}
	w("}\npanic(t)\n}\n\n")
	w("func nativeAt(t uint16, p unsafe.Pointer) json.Unmarshaler {\nswitch t {\n")
	for _, t := range g.Types {
		if t.Kind == schema.Native {
			w("case %d:\nreturn (*%s)(p)\n", t.ID, im.expr(t.RT))
		}
	}
	w("}\npanic(t)\n}\n\n")
	w("func makeSlice(t uint16, p unsafe.Pointer, n int) unsafe.Pointer {\nswitch t {\n")
	for _, t := range g.Types {
		if t.Kind == schema.Slice {
			te := im.expr(t.RT)
			w("case %d:\ns := make(%s, n)\n*(*%s)(p) = s\nreturn unsafe.Pointer(unsafe.SliceData(s))\n", t.ID, te, te)
		}
	}
	w("}\npanic(t)\n}\n\n")
	w("func makeMap(t uint16, p unsafe.Pointer, n int) {\nswitch t {\n")
	for _, t := range g.Types {
		if t.Kind == schema.Map {
			te := im.expr(t.RT)
			w("case %d:\nif m := (*%s)(p); *m == nil { *m = make(%s, n) }\nreturn\n", t.ID, te, te)
		}
	}
	w("}\npanic(t)\n}\n\n")
	w("func mapStore(t uint16, p unsafe.Pointer, k string, v unsafe.Pointer) {\nswitch t {\n")
	for _, t := range g.Types {
		if t.Kind == schema.Map {
			w("case %d:\n(*(*%s)(p))[%s] = *(*%s)(v)\nreturn\n", t.ID, im.expr(t.RT), keyConv(im, t.Key, "k"), im.expr(t.Elem.RT))
		}
	}
	w("}\npanic(t)\n}\n\n")

	// reflect.Type per type id for the reflect variant, built on its first
	// use so the other variants neither link nor initialize it.
	w("func buildRTypes() []reflect.Type {\nreturn []reflect.Type{\n")
	for _, t := range g.Types {
		w("reflect.TypeFor[%s](),\n", im.expr(t.RT))
	}
	w("}\n}\n")

	head := im.header("table", `"encoding/json"`, `"reflect"`, `"unsafe"`)
	return append([]byte(head), body.Bytes()...)
}

// genSetters emits typed accessors for the setters variant: no unsafe, no
// reflect; pointers travel as `any` and are type-asserted back.
func genSetters(g *schema.Graph) []byte {
	im := newImports()
	var body bytes.Buffer
	w := func(format string, args ...any) { fmt.Fprintf(&body, format, args...) }

	// fieldPtr returns a pointer to field f (index in the sorted table) of
	// struct type t; fsfPtr the ForceSendFields that governs it.
	w("func fieldPtr(t uint16, p any, f int) any {\nswitch t {\n")
	for _, t := range g.Types {
		if t.Kind != schema.Struct || len(t.Fields) == 0 {
			continue
		}
		w("case %d:\ns := p.(*%s)\nswitch f {\n", t.ID, im.expr(t.RT))
		for i, f := range sortedFields(t) {
			w("case %d:\nreturn &s.%s\n", i, selector(f))
		}
		w("}\n")
	}
	w("}\npanic(t)\n}\n\n")
	w("func fsfPtr(t uint16, p any, f int) *[]string {\nswitch t {\n")
	for _, t := range g.Types {
		if t.Kind != schema.Struct {
			continue
		}
		var cases []string
		for i, f := range sortedFields(t) {
			if f.HasFSF {
				cases = append(cases, fmt.Sprintf("case %d:\nreturn &s.%s\n", i, fsfSelector(f)))
			}
		}
		if len(cases) == 0 {
			continue
		}
		w("case %d:\ns := p.(*%s)\nswitch f {\n%s}\n", t.ID, im.expr(t.RT), strings.Join(cases, ""))
	}
	w("}\npanic(t)\n}\n\n")

	scalarSetter := func(fn, arg, argType string, kinds ...schema.Kind) {
		w("func %s(t uint16, p any, %s %s) {\nswitch t {\n", fn, arg, argType)
		for _, t := range g.Types {
			for _, k := range kinds {
				if t.Kind == k {
					te := im.expr(t.RT)
					w("case %d:\n*p.(*%s) = %s(%s)\nreturn\n", t.ID, te, te, arg)
				}
			}
		}
		w("}\npanic(t)\n}\n\n")
	}
	scalarSetter("setString", "v", "string", schema.String)
	scalarSetter("setBool", "v", "bool", schema.Bool)
	scalarSetter("setInt", "v", "int64", schema.Int, schema.Int64)
	scalarSetter("setFloat", "v", "float64", schema.Float64)

	w("func newValue(t uint16) any {\nswitch t {\n")
	for _, t := range g.Types {
		w("case %d:\nreturn new(%s)\n", t.ID, im.expr(t.RT))
	}
	w("}\npanic(t)\n}\n\n")
	// ptrStruct allocates the struct behind a pointer field if nil.
	w("func ptrStruct(t uint16, p any) any {\nswitch t {\n")
	for _, t := range g.Types {
		if t.Kind == schema.Ptr && t.Elem.Kind == schema.Struct {
			w("case %d:\npp := p.(*%s)\nif *pp == nil { *pp = new(%s) }\nreturn *pp\n", t.ID, im.expr(t.RT), im.expr(t.Elem.RT))
		}
	}
	w("}\npanic(t)\n}\n\n")
	w("func ptrStore(t uint16, p any, v any) {\nswitch t {\n")
	for _, t := range g.Types {
		if t.Kind == schema.Ptr && t.Elem.Kind != schema.Struct {
			w("case %d:\n*p.(*%s) = v.(*%s)\nreturn\n", t.ID, im.expr(t.RT), im.expr(t.Elem.RT))
		}
	}
	w("}\npanic(t)\n}\n\n")
	w("func sliceMake(t uint16, p any, n int) {\nswitch t {\n")
	for _, t := range g.Types {
		if t.Kind == schema.Slice {
			te := im.expr(t.RT)
			w("case %d:\n*p.(*%s) = make(%s, n)\nreturn\n", t.ID, te, te)
		}
	}
	w("}\npanic(t)\n}\n\n")
	w("func sliceElem(t uint16, p any, i int) any {\nswitch t {\n")
	for _, t := range g.Types {
		if t.Kind == schema.Slice {
			w("case %d:\nreturn &(*p.(*%s))[i]\n", t.ID, im.expr(t.RT))
		}
	}
	w("}\npanic(t)\n}\n\n")
	w("func mapMake(t uint16, p any, n int) {\nswitch t {\n")
	for _, t := range g.Types {
		if t.Kind == schema.Map {
			te := im.expr(t.RT)
			w("case %d:\nif m := p.(*%s); *m == nil { *m = make(%s, n) }\nreturn\n", t.ID, te, te)
		}
	}
	w("}\npanic(t)\n}\n\n")
	w("func mapPut(t uint16, p any, k string, v any) {\nswitch t {\n")
	for _, t := range g.Types {
		if t.Kind == schema.Map {
			w("case %d:\n(*p.(*%s))[%s] = *v.(*%s)\nreturn\n", t.ID, im.expr(t.RT), keyConv(im, t.Key, "k"), im.expr(t.Elem.RT))
		}
	}
	w("}\npanic(t)\n}\n\n")

	head := im.header("table")
	return append([]byte(head), body.Bytes()...)
}
