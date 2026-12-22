package engine

import (
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"sync"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/spec/rt"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/structs/structinfo"
	"github.com/databricks/cli/libs/structs/structpath"
)

// The schema-wide checks of Go's validate.Required and validate.Enum (required.go, enum.go): they
// walk the config the command gets, which is the JSON the encoder writes, in its order, and look
// each path up in the information Go reads of the config types (libs/structs/structinfo): the
// fields without omitempty are required, a string type with a Values method is an enum.

// schemaNode is the type of the values at a path of the walk; t is nil below a path Go does not
// check.
type schemaNode struct {
	t *structinfo.Type
	// mapEntry is set for an entry of a map.
	mapEntry bool
}

var (
	rootSchemaType = sync.OnceValue(func() *structinfo.Type { return structinfo.For(reflect.TypeFor[config.Root]()) })
	// schemaFieldIndex holds, by struct type, the index of each field in Fields by its key.
	schemaFieldIndex sync.Map
)

func rootSchema() schemaNode { return schemaNode{t: rootSchemaType()} }

// deref is the type a pointer points to, the type itself for any other.
func (n schemaNode) deref() *structinfo.Type {
	t := n.t
	for t != nil && t.Kind == structinfo.KindPtr {
		t = t.Elem
	}
	return t
}

// child is the node of the next step: a field of a struct, an entry of a map, an element of a list.
func (n schemaNode) child(p pathPart) schemaNode {
	t := n.deref()
	if t == nil {
		return schemaNode{}
	}
	switch t.Kind {
	case structinfo.KindStruct:
		// Targets and environments are merged into the root.
		if p.isIndex || t == rootSchemaType() && (p.key == "targets" || p.key == "environments") {
			return schemaNode{}
		}
		i, ok := fieldIndex(t)[p.key]
		// Go skips the internal and read-only fields and what is below them.
		if !ok || t.Fields[i].Hidden {
			return schemaNode{}
		}
		return schemaNode{t: t.Fields[i].Type}
	case structinfo.KindMap:
		if p.isIndex {
			return schemaNode{}
		}
		return schemaNode{t: t.Elem, mapEntry: true}
	case structinfo.KindSlice:
		if !p.isIndex {
			return schemaNode{}
		}
		return schemaNode{t: t.Elem}
	default:
		return schemaNode{}
	}
}

func fieldIndex(t *structinfo.Type) map[string]int {
	if m, ok := schemaFieldIndex.Load(t); ok {
		return m.(map[string]int)
	}
	m := make(map[string]int, len(t.Fields))
	for i := range t.Fields {
		if _, ok := m[t.Fields[i].Key]; !ok {
			m[t.Fields[i].Key] = i
		}
	}
	schemaFieldIndex.Store(t, m)
	return m
}

// required is the keys of the required fields of a struct at the node.
func (n schemaNode) required() []string {
	t := n.deref()
	if t == nil || t.Kind != structinfo.KindStruct {
		return nil
	}
	var out []string
	for _, i := range t.Required {
		out = append(out, t.Fields[i].Key)
	}
	return out
}

// enum is the values of an enum at the node, nil for a node that is not one.
func (n schemaNode) enum() []string {
	if t := n.deref(); t != nil {
		return t.Enum
	}
	return nil
}

// SchemaAt returns the required fields of the struct at path and the values of the enum at path,
// as the schema checks read them. The interpreter's schema() reads them here too.
func SchemaAt(path *structpath.PathNode) (required, enum []string) {
	n := rootSchema()
	for _, node := range path.AsSlice() {
		if i, ok := node.Index(); ok {
			n = n.child(pathPart{index: i, isIndex: true})
		} else if k, ok := node.StringKey(); ok {
			n = n.child(pathPart{key: k})
		} else {
			return nil, nil
		}
	}
	return n.required(), n.enum()
}

// stepSchemaChecks warns about a required field that is not set (Go required.go: a map of a type
// with required fields, unless it is one reference or a null that is not a map entry or a list
// element) and about a string of an enum field that is not one of its values and holds no
// reference (Go enum.go). Go runs them on the config of the command, after every other step.
//
//spec:phase final
//spec:claims **#check#1
//spec:claims **#check#2
func (s *state) stepSchemaChecks() {
	encoded, err := AppendJSON(nil, s.cfg, s.meta, false)
	if err != nil {
		return
	}
	dec := json.NewDecoder(bytes.NewReader(encoded))
	dec.UseNumber()
	var v any
	if dec.Decode(&v) != nil {
		return
	}
	// The order of the keys of an object is the order the encoder wrote them: decode it again to
	// keep it, as Go's walk follows the order of its tree.
	w := schemaWalk{s: s, order: keyOrder(encoded)}
	w.value(nil, v, rootSchema())
	// Go sorts each list, since its walk of a map has no order (required.go sortDiagnostics, enum.go)
	sortSchemaDiags(w.required, true)
	sortSchemaDiags(w.enums, false)
	s.diags = append(s.diags, w.required...)
	s.diags = append(s.diags, w.enums...)
}

// sortSchemaDiags orders the diagnostics as Go does: by summary, then by the text of the
// locations, and for the required fields then by the text of the paths.
func sortSchemaDiags(ds Diagnostics, byPath bool) {
	slices.SortStableFunc(ds, func(a, b Diagnostic) int {
		if n := cmp.Compare(a.Summary, b.Summary); n != 0 {
			return n
		}
		if n := cmp.Compare(fmt.Sprintf("%v", a.Locations), fmt.Sprintf("%v", b.Locations)); n != 0 || !byPath {
			return n
		}
		return cmp.Compare(fmt.Sprintf("%v", a.Paths), fmt.Sprintf("%v", b.Paths))
	})
}

// schemaWalk is one walk of the config for both checks. Go runs Required over the whole tree, then
// Enum.
type schemaWalk struct {
	s               *state
	order           map[string][]string
	required, enums Diagnostics
}

func (w *schemaWalk) value(path []pathPart, v any, node schemaNode) {
	key := structPaths(path)
	text := ""
	if len(path) > 0 {
		text = key[0].String()
	}
	if fields := node.required(); len(fields) > 0 {
		w.checkRequired(path, text, v, fields, node.mapEntry)
	}
	if values := node.enum(); values != nil {
		w.checkEnum(path, v, values)
	}
	switch x := v.(type) {
	case map[string]any:
		for _, k := range w.order[text] {
			p := append(slices.Clone(path), pathPart{key: k})
			w.value(p, x[k], node.child(pathPart{key: k}))
		}
	case []any:
		for i, e := range x {
			p := append(slices.Clone(path), pathPart{index: i, isIndex: true})
			w.value(p, e, node.child(pathPart{isIndex: true}))
		}
	}
}

func (w *schemaWalk) checkRequired(path []pathPart, text string, v any, fields []string, mapEntry bool) {
	if str, ok := v.(string); ok && rt.IsPure(str) {
		return
	}
	if v == nil && len(path) > 0 && !path[len(path)-1].isIndex && !mapEntry {
		return
	}
	m, _ := v.(map[string]any)
	for _, field := range fields {
		if f, ok := m[field]; ok && f != nil {
			continue
		}
		w.required = append(w.required, Diagnostic{
			Severity:  diag.Warning,
			Summary:   fmt.Sprintf("required field %q is not set", field),
			Locations: w.s.meta.LocateString(text),
			Paths:     structPaths(path),
			Rule:      stepRule("**#check#1"),
		})
	}
}

func (w *schemaWalk) checkEnum(path []pathPart, v any, values []string) {
	str, ok := v.(string)
	if !ok || rt.HasRefText(str) {
		return
	}
	if slices.Contains(values, str) {
		return
	}
	text := structPaths(path)[0].String()
	w.enums = append(w.enums, Diagnostic{
		Severity:  diag.Warning,
		Summary:   fmt.Sprintf("invalid value %q for enum field. Valid values are %v", str, values),
		Locations: w.s.meta.LocateString(text),
		Paths:     structPaths(path),
		Rule:      stepRule("**#check#2"),
	})
}

// keyOrder lists the keys of each object of the JSON text in their order, by the path of the
// object as structpath writes it ("" for the root).
func keyOrder(encoded []byte) map[string][]string {
	out := map[string][]string{}
	dec := json.NewDecoder(bytes.NewReader(encoded))
	dec.UseNumber()
	var walk func(path []pathPart)
	walk = func(path []pathPart) {
		tok, err := dec.Token()
		if err != nil {
			return
		}
		d, ok := tok.(json.Delim)
		if !ok {
			return
		}
		text := ""
		if len(path) > 0 {
			text = structPaths(path)[0].String()
		}
		switch d {
		case '{':
			for dec.More() {
				kt, err := dec.Token()
				if err != nil {
					return
				}
				k, _ := kt.(string)
				out[text] = append(out[text], k)
				walk(append(slices.Clone(path), pathPart{key: k}))
			}
			_, _ = dec.Token()
		case '[':
			for i := 0; dec.More(); i++ {
				walk(append(slices.Clone(path), pathPart{index: i, isIndex: true}))
			}
			_, _ = dec.Token()
		}
	}
	walk(nil)
	return out
}
