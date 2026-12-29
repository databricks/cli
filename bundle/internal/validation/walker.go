package main

import (
	"bytes"
	"cmp"
	"fmt"
	"go/format"
	"os"
	"path"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/resourcedefaults"
	"github.com/databricks/cli/libs/structs/structinfo"
	"github.com/databricks/cli/libs/structs/structpath"
)

// The walker generated here replaces matching every configuration node against the
// patterns of the fields with a default: it descends only along the patterns' paths, with
// plain field access, and checks each node's fields during a single walk.

// tnode is a node of the tree of pattern paths, rooted at config.Root.
type tnode struct {
	typ      reflect.Type // the declared type of the value at this node
	defaults []defaultKey // fields of the struct at this node that have a default
	children map[string]*tnode
	sig      string
}

// defaultKey is a field (JSON name) with a default, the index of the default.
type defaultKey struct {
	key   string
	index int
}

func newTnode(typ reflect.Type) *tnode {
	return &tnode{typ: typ, children: map[string]*tnode{}}
}

// insert adds the path of pattern p to the tree and returns its node.
func (t *tnode) insert(p string) (*tnode, error) {
	pattern, err := structpath.ParsePattern(p)
	if err != nil {
		return nil, err
	}
	n := t
	for _, c := range pattern.AsSlice() {
		var key string
		var next reflect.Type
		elem := deref(n.typ)
		switch {
		case c.DotStar() || c.BracketStar():
			key = "*"
			if c.BracketStar() {
				key = "[*]"
			}
			if elem.Kind() != reflect.Map && elem.Kind() != reflect.Slice {
				return nil, fmt.Errorf("%s: wildcard on %s", p, elem)
			}
			next = elem.Elem()
		default:
			k, ok := c.StringKey()
			if !ok || elem.Kind() != reflect.Struct {
				return nil, fmt.Errorf("%s: unsupported component %s on %s", p, c, elem)
			}
			key = k
			index, ok := structinfo.StructOf(elem).Index(k)
			if !ok {
				return nil, fmt.Errorf("%s: no field %q in %s", p, k, elem)
			}
			next = elem.FieldByIndex(index).Type
		}
		child, ok := n.children[key]
		if !ok {
			child = newTnode(next)
			n.children[key] = child
		}
		n = child
	}
	return n, nil
}

func deref(t reflect.Type) reflect.Type {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	return t
}

// signature identifies the code generated for the subtree, so equal subtrees share it.
func (t *tnode) signature() string {
	if t.sig != "" {
		return t.sig
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s|d=%v|", t.typ, t.defaults)
	for _, k := range sortedKeys(t.children) {
		fmt.Fprintf(&b, "%s{%s}", k, t.children[k].signature())
	}
	t.sig = b.String()
	return t.sig
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

// gen generates the walker for one tree.
type gen struct {
	prefix  string // function name prefix, e.g. "defaults"
	imports map[string]string
	aliases map[string]bool
	funcs   map[string]string // signature -> function name
	names   map[string]int
	out     bytes.Buffer
	pending []*tnode

	// walkerType is the name of the type of the walker state (first parameter).
	walkerType string
}

func newGen(prefix string) *gen {
	return &gen{
		prefix:  prefix,
		imports: map[string]string{},
		aliases: map[string]bool{"slices": true, "structvar": true, "config": false},
		funcs:   map[string]string{},
		names:   map[string]int{},
	}
}

// typeName returns the Go name of t, importing its package.
func (g *gen) typeName(t reflect.Type) string {
	switch t.Kind() {
	case reflect.Pointer:
		return "*" + g.typeName(t.Elem())
	case reflect.Slice:
		return "[]" + g.typeName(t.Elem())
	case reflect.Map:
		return "map[" + g.typeName(t.Key()) + "]" + g.typeName(t.Elem())
	default:
	}
	if t.PkgPath() == "" {
		return t.String()
	}
	alias, ok := g.imports[t.PkgPath()]
	if !ok {
		alias = path.Base(t.PkgPath())
		for i := 2; g.aliases[alias]; i++ {
			alias = path.Base(t.PkgPath()) + strconv.Itoa(i)
		}
		g.aliases[alias] = true
		g.imports[t.PkgPath()] = alias
	}
	return alias + "." + t.Name()
}

// funcFor returns the name of the function walking struct node t.
func (g *gen) funcFor(t *tnode) string {
	sig := t.signature()
	if name, ok := g.funcs[sig]; ok {
		return name
	}
	st := deref(t.typ)
	base := g.prefix + capitalize(path.Base(st.PkgPath())) + st.Name()
	g.names[base]++
	name := base
	if g.names[base] > 1 {
		name = base + strconv.Itoa(g.names[base])
	}
	g.funcs[sig] = name
	g.pending = append(g.pending, t)
	return name
}

func capitalize(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// selector returns the Go expression selecting the field with the given index path
// from v, and the nil checks of the embedded pointers on the way.
func selector(v string, t reflect.Type, index []int) (string, []string) {
	var guards []string
	var expr strings.Builder
	expr.WriteString(v)
	for i, x := range index {
		f := deref(t).Field(x)
		expr.WriteString("." + f.Name)
		if i < len(index)-1 && f.Type.Kind() == reflect.Pointer {
			guards = append(guards, expr.String()+" != nil")
		}
		t = f.Type
	}
	return expr.String(), guards
}

// field describes the field k of the struct type st as seen from variable v.
type field struct {
	key, goName string
	typ         reflect.Type
	expr        string
	guards      []string
	fsf         string // selector of the governing ForceSendFields, if any
	forceEmpty  bool   // the field has no omitempty
}

func structField(v string, st reflect.Type, k string) field {
	info := structinfo.StructOf(st)
	sf := info.Field(k)
	expr, guards := selector(v, st, sf.Index)
	f := field{key: k, goName: sf.GolangName, typ: st.FieldByIndex(sf.Index).Type, expr: expr, guards: guards, forceEmpty: sf.ForceEmpty}
	if index, ok := info.ForceSendIndex(k); ok {
		f.fsf, _ = selector(v, st, index)
	}
	return f
}

func guarded(guards []string, cond string) string {
	if len(guards) == 0 {
		return cond
	}
	return "(" + strings.Join(guards, " && ") + " && (" + cond + "))"
}

// forcedCond returns the condition that the field is listed in its ForceSendFields.
func (f field) forcedCond() string {
	if f.fsf == "" {
		return ""
	}
	return fmt.Sprintf(" || walk.Forced(%s, %q)", f.fsf, f.goName)
}

// isSet returns the condition under which the field is set as [structvar.View.Get]
// finds it valid. Presence comes from the value and ForceSendFields only, never from
// locations: a scalar or a struct is set if it is not zero or is in ForceSendFields
// (decoding records a written zero value there); a pointer, slice, map or interface if it
// is not nil or is in ForceSendFields. A value that cannot hold a string can also be
// replaced by a pure reference.
func (f field) isSet() string {
	ref := fmt.Sprintf(" || n.IsRef(%q)", f.key)
	switch f.typ.Kind() {
	case reflect.String:
		return guarded(f.guards, f.expr+` != ""`+f.forcedCond())
	case reflect.Pointer, reflect.Slice, reflect.Map, reflect.Interface:
		return guarded(f.guards, f.expr+" != nil"+f.forcedCond()) + ref
	case reflect.Bool:
		return guarded(f.guards, f.expr+f.forcedCond()) + ref
	case reflect.Struct:
		// A struct whose fields are only references is zero, but set.
		// A written empty struct (e.g. `clients: {}`) is set too.
		return guarded(f.guards, fmt.Sprintf("!walk.IsZeroStruct(&%s)", f.expr)+f.forcedCond()) + fmt.Sprintf(" || n.HasRefs(%q) || n.Written(%q)", f.key, f.key)
	default:
		return guarded(f.guards, f.expr+" != 0"+f.forcedCond()) + ref
	}
}

// emitStruct writes the function walking struct node t.
func (g *gen) emitStruct(t *tnode) {
	st := deref(t.typ)
	fmt.Fprintf(&g.out, "\nfunc %s(w *%s, n *walk.Node, v *%s) {\n", g.funcFor(t), g.walkerType, g.typeName(st))
	fmt.Fprintf(&g.out, "\tif v == nil {\n\t\treturn\n\t}\n")
	for _, d := range t.defaults {
		f := structField("v", st, d.key)
		fmt.Fprintf(&g.out, "\tif !(%s) {\n\t\tc := n.Child(%q)\n\t\tw.unset(&c, %d)\n\t}\n", f.isSet(), d.key, d.index)
	}
	for _, k := range sortedKeys(t.children) {
		g.emitField(structField("v", st, k), t.children[k])
	}
	fmt.Fprintf(&g.out, "}\n")
}

// emitField writes the code visiting the field f of the struct v.
func (g *gen) emitField(f field, child *tnode) {
	if len(f.guards) > 0 {
		fmt.Fprintf(&g.out, "\tif %s {\n", strings.Join(f.guards, " && "))
	}
	switch {
	case f.typ.Kind() == reflect.Pointer:
		fmt.Fprintf(&g.out, "\tif x := %s; x != nil {\n\t\tc := n.Child(%q)\n\t\t%s(w, &c, x)\n\t}\n", f.expr, f.key, g.funcFor(child))
	case f.typ.Kind() == reflect.Struct:
		// A written empty struct (e.g. `clients: {}`) gets its defaults too.
		fmt.Fprintf(&g.out, "\tif x := &%s; !walk.IsZeroStruct(x)%s || n.HasRefs(%q) || n.Written(%q) {\n\t\tc := n.Child(%q)\n\t\t%s(w, &c, x)\n\t}\n", f.expr, f.forcedCond(), f.key, f.key, f.key, g.funcFor(child))
	case f.typ.Kind() == reflect.Slice || f.typ.Kind() == reflect.Map:
		fmt.Fprintf(&g.out, "\tif len(%s) > 0 {\n\t\tc := n.Child(%q)\n", f.expr, f.key)
		g.emitContainer("\t\t", f.expr, f.typ, child)
		fmt.Fprintf(&g.out, "\t}\n")
	default:
		panic(fmt.Sprintf("unsupported field %s of type %s", f.key, f.typ))
	}
	if len(f.guards) > 0 {
		fmt.Fprintf(&g.out, "\t}\n")
	}
}

// emitContainer writes the loop over the slice or map expr (node c) and its elements.
func (g *gen) emitContainer(indent, expr string, typ reflect.Type, t *tnode) {
	var elem *tnode
	for _, c := range t.children {
		elem = c
	}
	if elem == nil || len(t.children) != 1 {
		panic(fmt.Sprintf("container %s needs exactly one wildcard child", typ))
	}
	if typ.Kind() == reflect.Slice {
		fmt.Fprintf(&g.out, "%sfor i := range %s {\n%s\te := c.Elem(i)\n", indent, expr, indent)
		g.emitElem(indent+"\t", expr+"[i]", typ.Elem(), elem)
	} else {
		// The dynamic walk this replaces never matched an empty key against the wildcard.
		fmt.Fprintf(&g.out, "%sfor k, x := range %s {\n%s\tif k == \"\" {\n%s\t\tcontinue\n%s\t}\n%s\te := c.Child(k)\n", indent, expr, indent, indent, indent, indent)
		g.emitElem(indent+"\t", "x", typ.Elem(), elem)
	}
	fmt.Fprintf(&g.out, "%s}\n", indent)
}

// emitElem writes the code visiting the element expr (node e) of type typ.
func (g *gen) emitElem(indent, expr string, typ reflect.Type, t *tnode) {
	switch {
	case typ.Kind() == reflect.Pointer:
		fmt.Fprintf(&g.out, "%s%s(w, &e, %s)\n", indent, g.funcFor(t), expr)
	case typ.Kind() == reflect.Struct:
		fmt.Fprintf(&g.out, "%s%s(w, &e, &%s)\n", indent, g.funcFor(t), expr)
	case typ.Kind() == reflect.Slice || typ.Kind() == reflect.Map:
		fmt.Fprintf(&g.out, "%s{\n%s\tc := e\n", indent, indent)
		g.emitContainer(indent+"\t", expr, typ, t)
		fmt.Fprintf(&g.out, "%s}\n", indent)
	default:
		panic(fmt.Sprintf("unsupported element type %s", typ))
	}
}

// walkerSpec describes a generated walker.
type walkerSpec struct {
	file, pkg, prefix, doc string
	walkerType             string
	defaults               []string // patterns of fields with a default, in order
}

// generateWalker writes the walker described by spec to its file.
func generateWalker(spec walkerSpec) error {
	file, prefix, doc := spec.file, spec.prefix, spec.doc
	root := newTnode(reflect.TypeFor[config.Root]())
	for i, p := range spec.defaults {
		pattern, err := structpath.ParsePattern(p)
		if err != nil {
			return err
		}
		key, ok := pattern.StringKey()
		if !ok {
			return fmt.Errorf("default %s: the last component must be a key", p)
		}
		n, err := root.insert(pattern.Parent().String())
		if err != nil {
			return err
		}
		n.defaults = append(n.defaults, defaultKey{key, i})
	}

	g := newGen(prefix)
	g.walkerType = spec.walkerType
	g.funcFor(root)
	for len(g.pending) > 0 {
		t := g.pending[0]
		g.pending = g.pending[1:]
		g.emitStruct(t)
	}

	var src bytes.Buffer
	fmt.Fprintf(&src, "// Code generated by bundle/internal/validation. DO NOT EDIT.\n\n// %s\n\npackage %s\n\nimport (\n\t\"github.com/databricks/cli/bundle/config/walk\"\n", doc, spec.pkg)
	paths := make([]string, 0, len(g.imports))
	for p := range g.imports {
		paths = append(paths, p)
	}
	slices.SortFunc(paths, cmp.Compare)
	for _, p := range paths {
		if path.Base(p) == g.imports[p] {
			fmt.Fprintf(&src, "\t%q\n", p)
		} else {
			fmt.Fprintf(&src, "\t%s %q\n", g.imports[p], p)
		}
	}
	fmt.Fprintf(&src, ")\n")
	src.Write(g.out.Bytes())

	formatted, err := format.Source(src.Bytes())
	if err != nil {
		_ = os.WriteFile(file+".broken", src.Bytes(), 0o644)
		return fmt.Errorf("failed to format %s: %w", file, err)
	}
	return os.WriteFile(file, formatted, 0o644)
}

func generateWalkers() error {
	err := generateWalker(walkerSpec{
		file: "bundle/config/mutator/resourcemutator/defaults_walk.go", pkg: "resourcemutator", prefix: "defaults", walkerType: "defaultsWalker",
		doc: "defaultsWalk calls unset for the fields with a default (resourcedefaults.Defaults) that are not set.", defaults: resourcedefaults.Patterns(),
	})
	if err != nil {
		return err
	}
	return generateResourcesIterate("bundle/config/resources_iterate.go")
}
