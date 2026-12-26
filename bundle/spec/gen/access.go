package main

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
)

// accessor generation: each distinct shape of a path gets one method per use (get, has, ref, set,
// keys). A method walks the config tree and its meta with nil checks, so a missing value is absent.

// anchor is a slot of the node being compiled whose entry the node function receives resolved: the
// struct of the map entry or list element and its meta. An accessor of a path under the slot starts
// its walk there, so a node looks its entry up once however many fields of it the rules read.
type anchor struct {
	segs         []pseg // the node's path up to and including the slot
	cType, mType string // the Go types of the entry and of its meta, both pointers
	c, m         string // the Go variables that hold them in the node function and its helpers
}

// curAnchors are the anchors of the node being compiled, outermost first. The generator compiles one
// node at a time.
var curAnchors []anchor

// anchorsOf are the anchors of a node path: one per key slot and per element slot of a list of
// objects. An element of a list of strings has no struct to hold.
func (c *compiler) anchorsOf(path *ppath) []anchor {
	var out []anchor
	for i, s := range path.segs {
		if !s.isKey && !s.isIdx {
			continue
		}
		u := path.segs[i-1].field.Elem.Unit
		if u == nil {
			break
		}
		out = append(out, anchor{segs: path.segs[:i+1], cType: "*" + u.GoType, mType: "*" + c.ident(u) + "Meta", c: "c" + s.key, m: "m" + s.key})
	}
	return out
}

// anchorOf is the innermost anchor that p is under, or nil: p names the same fields and the same
// slots of the node as the anchor does.
func anchorOf(p *ppath) *anchor {
	for i := len(curAnchors) - 1; i >= 0; i-- {
		a := &curAnchors[i]
		if len(p.segs) < len(a.segs) {
			continue
		}
		same := true
		for j, s := range a.segs {
			o := p.segs[j]
			if o.field != s.field || o.isKey != s.isKey || o.isIdx != s.isIdx || o.key != s.key {
				same = false
				break
			}
		}
		if same {
			return a
		}
	}
	return nil
}

// anchorParams and anchorArgs are the parameters and the arguments that pass the anchors of the node
// to its function and to the helpers of its rules.
func anchorParams() []string {
	var out []string
	for _, a := range curAnchors {
		out = append(out, a.c+" "+a.cType, a.m+" "+a.mType)
	}
	return out
}

func anchorArgs() []string {
	var out []string
	for _, a := range curAnchors {
		out = append(out, a.c, a.m)
	}
	return out
}

// shapeKey names a path shape. Two paths with the same fields and key slots share the methods; a
// path under an anchor has methods of its own, which take the entry.
func shapeKey(p *ppath) string {
	key := p.shape()
	if a := anchorOf(p); a != nil {
		key += fmt.Sprintf("@%d", len(a.segs))
	}
	if p.user {
		return key + "@userconfig"
	}
	return key
}

// endsAtStructField is whether a path ends at a field that holds a struct through a pointer: the
// field's meta has the place a file wrote it at, so the field has an input like a leaf.
func endsAtStructField(p *ppath) bool {
	if p.leaf != nil || len(p.segs) < 2 {
		return false
	}
	last := p.segs[len(p.segs)-1]
	return last.field != nil && !last.isKey && !last.isIdx && last.field.Kind == KObj && last.field.Ptr
}

// presentCond is the Go condition that a leaf is set: present, and with a location when the path is
// read with @userconfig.
func presentCond(p *ppath, m, idx string) string {
	if p.user {
		return fmt.Sprintf("!%s.F[%s].hasInput(s.meta)", m, idx)
	}
	return fmt.Sprintf("%s.F[%s].Pres() != Set", m, idx)
}

// methodName is the Go name of a shape's method with a prefix, unique per shape.
func (c *compiler) methodName(prefix string, p *ppath) string {
	key := prefix + ":" + shapeKey(p)
	if n, ok := c.getters[key]; ok {
		return n
	}
	var parts []string
	for _, s := range p.segs {
		switch {
		case s.isKey:
		case s.isIdx:
			parts = append(parts, "Each")
		default:
			parts = append(parts, camel(s.field.JSON))
		}
	}
	if a := anchorOf(p); a != nil {
		parts = append(parts, fmt.Sprintf("In%d", len(a.segs)))
	}
	name := prefix + strings.Join(parts, "")
	if p.user {
		name = prefix + "User" + strings.Join(parts, "")
	}
	if c.used(name) {
		name = fmt.Sprintf("%s%d", name, len(c.getters))
	}
	c.getters[key] = name
	c.usedNames[name] = true
	return name
}

func (c *compiler) used(name string) bool { return c.usedNames[name] }

// getterCall reads a leaf path. Every path the node reads is recorded, for the order of the nodes.
// noteRead records the shape of a path the node reads, for ordering (see orderNodes).
func (c *compiler) noteRead(p *ppath) {
	if c.inputRead(p) {
		return
	}
	if p.pre {
		c.preReads[p.shape()] = true
		return
	}
	c.reads[p.shape()] = true
}

// inputRead reports whether a read of p is a read of the input of a field after the load: the
// input does not change once the target is merged, so the reader does not wait for the rules of the
// field. The input rules run in the load and select phases, and a reader there is ordered as before.
func (c *compiler) inputRead(p *ppath) bool {
	return p.user && c.phase == phasePost
}

// listWithMetas is a path to a list of strings that keeps the meta of each element (hasElemMetas).
func listWithMetas(p *ppath) bool {
	if len(p.segs) == 0 {
		return false
	}
	f := p.segs[len(p.segs)-1].field
	return f != nil && hasElemMetas(f)
}

// listGetterCalls are the calls that read a list of strings and the metas of its elements, aligned
// with it. Both are generated methods of the path (genListGet).
func (c *compiler) listGetterCalls(p *ppath) (string, string) {
	get, metas := c.genListGet(p)
	c.noteRead(p)
	keys := strings.Join(p.keyArgs(), ", ")
	return fmt.Sprintf("s.%s(%s)", get, keys), fmt.Sprintf("s.%s(%s)", metas, keys)
}

// genListGet emits the value and the element metas of a list of strings at path p. Both nil-check
// the path like a scalar getter: a missing list is absent, and no metas are returned for it.
func (c *compiler) genListGet(p *ppath) (string, string) {
	if c.isPreList(p) {
		return c.genPreList(p)
	}
	get, metas := c.methodName("list", p), c.methodName("metas", p)
	if c.emitted[get] {
		return get, metas
	}
	c.emitted[get] = true
	ir := c.lower(p, false)
	w := &walker{c: c, fail: "return rt.Opt[[]string]{}"}
	leaf := w.walkTo(ir)
	if leaf == nil {
		panic("list getter of an object path " + p.shape())
	}
	cn := c.emitterConst(lastOwner(ir), leaf)
	if p.user {
		w.line("if fm := &%s.F[%s]; fm.In() == inList {\n\t\treturn rt.Some(s.meta.KeptLists[fm.Ref(s.meta)].v)\n\t}", w.mi, cn)
	}
	w.line("if %s.F[%s].Pres() != Set {\n\t\treturn rt.Opt[[]string]{}\n\t}", w.mi, cn)
	c.methods = append(c.methods, fmt.Sprintf("func (s *state) %s(%s) rt.Opt[[]string] {\n%s\treturn rt.Some(%s.%s)\n}\n\n", get, keyParams(p), w.sb.String(), w.ci, leaf.Access))

	mw := &walker{c: c, fail: "return nil"}
	mleaf := mw.walkTo(ir)
	if p.user {
		mw.line("if fm := &%s.F[%s]; fm.In() == inList {\n\t\treturn s.meta.KeptLists[fm.Ref(s.meta)].m\n\t}", mw.mi, cn)
	}
	c.methods = append(c.methods, fmt.Sprintf("func (s *state) %s(%s) []FieldMeta {\n%s\t_ = %s\n\treturn %s.%sMeta\n}\n\n", metas, keyParams(p), mw.sb.String(), mw.ci, mw.mi, mleaf.Name))
	return get, metas
}

// A list of strings at a fixed path that is read with @resolved, the value before the rewrite of its
// field. A reader may run after that rewrite: a node that a reference can name runs before the rounds
// of resolution and its readers after them (strata.go). So the node of the list keeps the value
// it had before its rewrite (state.pre), and the readers get that one once it is kept.

// isPreList reports whether p is such a read.
func (c *compiler) isPreList(p *ppath) bool {
	return p.pre && len(p.keyArgs()) == 0 && listWithMetas(p)
}

// preField is the field of state.pre that keeps the list at p.
func preField(p *ppath) string {
	var sb strings.Builder
	for _, s := range p.segs {
		sb.WriteString(camel(s.field.JSON))
	}
	return sb.String()
}

// genPreList emits the accessors of the list at p before its rewrite: the list and the metas of its
// elements, and its presence (hasPre).
func (c *compiler) genPreList(p *ppath) (string, string) {
	get, metas, has := c.methodName("listPre", p), c.methodName("metasPre", p), c.methodName("hasPre", p)
	if c.emitted[get] {
		return get, metas
	}
	c.emitted[get] = true
	live := *p
	live.pre = false
	liveGet, liveMetas := c.genListGet(&live)
	f := preField(p)
	c.preLists[p.shape()] = f
	c.methods = append(c.methods,
		fmt.Sprintf("func (s *state) %s() rt.Opt[[]string] {\n\tif s.pre.%s.saved {\n\t\treturn s.pre.%s.v\n\t}\n\treturn s.%s()\n}\n\n", get, f, f, liveGet),
		fmt.Sprintf("func (s *state) %s() []FieldMeta {\n\tif s.pre.%s.saved {\n\t\treturn s.pre.%s.m\n\t}\n\treturn s.%s()\n}\n\n", metas, f, f, liveMetas),
		fmt.Sprintf("func (s *state) %s() bool {\n\treturn s.%s().Ok\n}\n\n", has, get),
		fmt.Sprintf("// savePre%s keeps the list as it is before the rewrite of its field.\nfunc (s *state) savePre%s() {\n\tif s.pre.%s.saved {\n\t\treturn\n\t}\n\tv := s.%s()\n\tv.V = slices.Clone(v.V)\n\ts.pre.%s = preList{saved: true, v: v, m: slices.Clone(s.%s())}\n}\n\n", f, f, f, liveGet, f, liveMetas))
	return get, metas
}

// preTypes is the generated type of state.pre: one field per list that is kept.
func (c *compiler) preTypes() string {
	var sb strings.Builder
	sb.WriteString("// preValues are the lists kept as they were before the rewrite of their field (@resolved).\ntype preValues struct {\n")
	for _, shape := range slices.Sorted(maps.Keys(c.preLists)) {
		fmt.Fprintf(&sb, "\t%s preList\n", c.preLists[shape])
	}
	sb.WriteString("}\n\n")
	return sb.String()
}

// savePreMark is the line a rewrite of a fixed path leaves before its code; emitRules puts the save
// of the list there when a rule reads the list with @resolved, and removes the line when none does.
func savePreMark(shape string) string { return "\t//savepre " + shape + "\n" }

func (c *compiler) getterCall(p *ppath) string {
	c.noteRead(p)
	if c.strReads != nil && p.leaf != nil && p.leaf.Kind == KString && !p.pre && !p.user {
		c.strReads[p.shape()] = p
	}
	return fmt.Sprintf("s.%s(%s)", c.genGet(p), strings.Join(p.keyArgs(), ", "))
}

func (c *compiler) hasFunc(p *ppath) string {
	c.noteRead(p)
	return "s." + c.genHas(p)
}

func (c *compiler) keysFunc(p *ppath) string {
	c.reads[p.shape()] = true
	return "s." + c.genKeys(p)
}

func (c *compiler) setFunc(p *ppath) string { return "s." + c.genSet(p) }

// refFunc is the accessor of a struct by reference: a merge's destination is written, not read, so
// it is not recorded as a read; its source is recorded by the caller through getterCall-style reads.
func (c *compiler) refFunc(p *ppath) string { return "s." + c.genRef(p) }

// keyParams is the key parameter list of a shape's method: one parameter per key slot, named by
// position, so the body never refers to a key expression of a caller. A path under an anchor takes
// the anchor's entry in place of the slots that lead to it.
func keyParams(p *ppath) string {
	var out []string
	k, i := 0, 0
	segs := p.segs
	if a := anchorOf(p); a != nil {
		out = append(out, "ac "+a.cType, "am "+a.mType)
		segs = segs[len(a.segs):]
	}
	for _, s := range segs {
		switch {
		case s.isKey:
			out = append(out, fmt.Sprintf("k%d rt.Opt[string]", k))
			k++
		case s.isIdx:
			out = append(out, fmt.Sprintf("i%d int", i))
			i++
		default:
			// a field has no slot
		}
	}
	return strings.Join(out, ", ")
}

// walker writes the statements that walk from the root to a lowered path. Each step emits the
// statements of its obligations, so the accessors share one walk.
type walker struct {
	c      *compiler
	sb     strings.Builder
	fail   string
	n      int
	ci, mi string // current cfg and meta variables; ci is a pointer to the owner struct
	// pending map of the last map field, consumed by its key step
	mapC, mapM string
	mapField   *Field
	create     bool // writes: create the meta of value structs, skip missing objects
	// listC and listM are the owner's cfg and meta variables of the list field walked last; its element
	// step reads them.
	listC, listM string
	// elem is set when the path ends at an element of a list of strings (see walkTo).
	elem *elemLeaf
}

// elemLeaf is the scalar element of a list of strings that a path ends at: slice[ix] is the value,
// metaSlice[ix] its FieldMeta (the list's aligned metas).
type elemLeaf struct {
	list             *Field
	slice, metaSlice string
	ix               string
}

// val is the element's value, read.
func (e *elemLeaf) val() string { return e.slice + "[" + e.ix + "]" }

// meta is the element's FieldMeta, read: a missing meta is the zero one, as in metaAt.
func (e *elemLeaf) meta() string { return fmt.Sprintf("metaAt(%s, %s)", e.metaSlice, e.ix) }

func (w *walker) next(prefix string) string {
	w.n++
	return fmt.Sprintf("%s%d", prefix, w.n)
}

func (w *walker) line(format string, args ...any) {
	fmt.Fprintf(&w.sb, "\t"+format+"\n", args...)
}

// walkTo writes the steps from the root to the path's last step and returns the scalar leaf the
// path ends at, or nil when it ends at an object or a map.
func (w *walker) walkTo(ir *irPath) *Field {
	w.ci, w.mi = "c0", "m0"
	steps := ir.steps
	if ir.anchored > 0 {
		w.line("c0, m0 := ac, am")
		w.line("if c0 == nil || m0 == nil {\n\t\t%s\n\t}", w.fail)
		steps = steps[ir.anchored:]
	} else {
		if readsCurrentUser(steps) {
			// the current user is an effect: the tree has it once the call has returned
			w.line("s.ensureUser()")
		}
		w.line("c0, m0 := s.cfg, s.root")
	}
	var leaf *Field
	keyIndex, idxIndex := 0, 0
	for _, st := range steps {
		switch st.kind {
		case stepMapKey:
			cv, mv := w.next("c"), w.next("m")
			k := fmt.Sprintf("k%d", keyIndex)
			keyIndex++
			w.line("if !%s.Ok {\n\t\t%s\n\t}", k, w.fail)
			kv := keyExpr(w.mapField, k+".V")
			w.line("%s, %s := %s[%s], %s[%s]", cv, mv, w.mapC, kv, w.mapM, kv)
			w.line("if %s == nil || %s == nil {\n\t\t%s\n\t}", cv, mv, w.fail)
			w.ci, w.mi = cv, mv
			w.mapField = nil
		case stepWildcard:
			// the map is pending: the keys accessor reads its entries
		case stepField:
			f := st.field
			switch f.Kind {
			case KMap:
				mc, mm := w.next("mc"), w.next("mm")
				w.line("%s, %s := %s.%s, %s.%sMeta", mc, mm, w.ci, f.Access, w.mi, f.Name)
				if st.hasObligation(w.create, obNilMeta) {
					w.line("if %s == nil || %s == nil {\n\t\t%s\n\t}", mc, mm, w.fail)
				}
				w.mapC, w.mapM, w.mapField = mc, mm, f
			case KList:
				// a list is walked by its element step; a list at the end of the path is the leaf
				w.listC, w.listM = w.ci, w.mi
				leaf = f
			case KObj:
				cv, mv := w.next("c"), w.next("m")
				if st.hasObligation(w.create, obNilCfg) {
					w.line("if %s.%s == nil {\n\t\t%s\n\t}", w.ci, f.Access, w.fail)
					w.line("%s := %s.%s", cv, w.ci, f.Access)
				} else {
					w.line("%s := &%s.%s", cv, w.ci, f.Access)
				}
				if st.hasObligation(w.create, obAllocMeta) {
					w.line("if %s.%sMeta == nil {\n\t\t%s.%sMeta = &%sMeta{}\n\t}", w.mi, f.Name, w.mi, f.Name, w.c.ident(f.Unit))
					w.line("%s := %s.%sMeta", mv, w.mi, f.Name)
				} else {
					w.line("%s := %s.%sMeta", mv, w.mi, f.Name)
					w.line("if %s == nil {\n\t\t%s\n\t}", mv, w.fail)
				}
				w.ci, w.mi = cv, mv
			default:
				leaf = f
			}
		case stepListIndex:
			ix := fmt.Sprintf("i%d", idxIndex)
			idxIndex++
			f := st.field
			lc, lm := w.listC, w.listM
			w.line("if %s >= len(%s.%s) {\n\t\t%s\n\t}", ix, lc, f.Access, w.fail)
			if f.Elem.Kind == KString {
				w.elem = &elemLeaf{list: f, slice: lc + "." + f.Access, metaSlice: lm + "." + f.Name + "Meta", ix: ix}
				leaf = f.Elem
				continue
			}
			cv, mv := w.next("c"), w.next("m")
			if f.Elem.Ptr {
				w.line("if %s.%s[%s] == nil {\n\t\t%s\n\t}", lc, f.Access, ix, w.fail)
				w.line("%s := %s.%s[%s]", cv, lc, f.Access, ix)
			} else {
				w.line("%s := &%s.%s[%s]", cv, lc, f.Access, ix)
			}
			w.line("if %s >= len(%s.%sMeta) {\n\t\t%s\n\t}", ix, lm, f.Name, w.fail)
			w.line("%s := &%s.%sMeta[%s]", mv, lm, f.Name, ix)
			w.ci, w.mi = cv, mv
			leaf = nil
		default:
			panic("unknown path step")
		}
	}
	return leaf
}

// conv is the Go expression of a stored scalar as its base type.
func (c *compiler) convOut(f *Field, expr string) string {
	if f.Kind == KAny {
		return expr
	}
	return fieldTy(f) + "(" + expr + ")"
}

func (c *compiler) genGet(p *ppath) string {
	name := c.methodName("get", p)
	if c.emitted[name] {
		return name
	}
	c.emitted[name] = true
	ir := c.lower(p, false)
	fail := fmt.Sprintf("return rt.Opt[%s]{}", goBase(p))
	w := &walker{c: c, fail: fail}
	leaf := w.walkTo(ir)
	if w.elem != nil {
		if p.user {
			w.line("if fm := %s; fm.In() == inText {\n\t\treturn rt.Some(s.meta.inputText(&fm))\n\t}", w.elem.meta())
			w.line("if %s.Pos(s.meta).Line == 0 {\n\t\t%s\n\t}", w.elem.meta(), fail)
			w.line("%s", asWritten(leaf, w.elem.meta()))
		}
		w.line("_ = %s", w.mi)
		c.methods = append(c.methods, fmt.Sprintf("func (s *state) %s(%s) rt.Opt[%s] {\n%s\treturn rt.Some(%s)\n}\n\n", name, keyParams(p), goBase(p), w.sb.String(), c.convOut(leaf, w.elem.val())))
		return name
	}
	if leaf == nil {
		panic("get of an object path " + p.shape())
	}
	var val string
	if p.user && keepsInput(leaf) {
		w.line("if fm := &%s.F[%s]; fm.In() != inWorking {\n\t\treturn rt.Some(%s)\n\t}", w.mi, c.emitterConst(lastOwner(ir), leaf), keptInput(leaf))
	}
	if leaf.Ptr {
		w.line("if %s.%s == nil {\n\t\t%s\n\t}", w.ci, leaf.Access, fail)
		val = fmt.Sprintf("rt.Some(%s)", c.convOut(leaf, "*"+w.ci+"."+leaf.Access))
	} else {
		val = fmt.Sprintf("rt.Some(%s)", c.convOut(leaf, w.ci+"."+leaf.Access))
	}
	w.line("if %s {\n\t\t%s\n\t}", presentCond(p, w.mi, c.emitterConst(lastOwner(ir), leaf)), fail)
	if p.user && (leaf.Kind == KString || leaf.Kind == KAny) {
		w.line("%s", asWritten(leaf, fmt.Sprintf("%s.F[%s]", w.mi, c.emitterConst(lastOwner(ir), leaf))))
	}
	c.methods = append(c.methods, fmt.Sprintf("func (s *state) %s(%s) rt.Opt[%s] {\n%s\treturn %s\n}\n\n", name, keyParams(p), goBase(p), w.sb.String(), val))
	return name
}

// keepsInput reports whether a rule's write to a leaf keeps the input of the field apart (a scalar).
func keepsInput(leaf *Field) bool {
	switch leaf.Kind {
	case KString, KBool, KInt, KFloat, KAny:
		return true
	default:
		return false
	}
}

// keptInput is the Go expression of the input of a scalar leaf that a rule has written; fm is its meta.
func keptInput(leaf *Field) string {
	switch leaf.Kind {
	case KString:
		return "s.meta.inputText(fm)"
	case KAny:
		return "s.meta.inputAny(fm)"
	default:
		return fmt.Sprintf("s.meta.Kept[fm.Ref(s.meta)].(%s)", fieldTy(leaf))
	}
}

// keepStmt is the statement of a setter that keeps the input of a leaf before the write. c and fm
// are the Go expressions of the struct that holds the leaf and of its meta.
func keepStmt(leaf *Field, c string) string {
	old := c + "." + leaf.Access
	guard := "fm.keeps(s.meta)"
	if leaf.Ptr {
		old = "*" + old
		guard += fmt.Sprintf(" && %s.%s != nil", c, leaf.Access)
	}
	switch leaf.Kind {
	case KString:
		return fmt.Sprintf("if %s {\n\t\ts.meta.keepText(fm, string(%s))\n\t}", guard, old)
	case KAny:
		return fmt.Sprintf("if %s {\n\t\tif fm.Ref(s.meta) != 0 {\n\t\t\tfm.setIn(inText)\n\t\t} else {\n\t\t\ts.meta.keepValue(fm, %s)\n\t\t}\n\t}", guard, old)
	case KBool, KInt, KFloat:
		return fmt.Sprintf("if %s {\n\t\ts.meta.keepValue(fm, %s(%s))\n\t}", guard, fieldTy(leaf), old)
	default:
		return ""
	}
}

// asWritten is the statement of a @userconfig getter that returns the text a file wrote for a value
// that held a reference. The field itself has the resolved text by the time most rules read it; the
// decoder kept the text as written in Meta.Refs (FieldMeta.Ref). meta is the field's FieldMeta.
func asWritten(leaf *Field, meta string) string {
	text := "s.meta.Refs[r]"
	if leaf.Kind == KAny {
		text = "any(" + text + ")"
	}
	return fmt.Sprintf("if r := %s.Ref(s.meta); r != 0 {\n\t\treturn rt.Some(%s)\n\t}", meta, text)
}

func (c *compiler) genHas(p *ppath) string {
	if c.isPreList(p) {
		c.genPreList(p)
		return c.methodName("hasPre", p)
	}
	name := c.methodName("has", p)
	if c.emitted[name] {
		return name
	}
	c.emitted[name] = true
	ir := c.lower(p, false)
	w := &walker{c: c, fail: "return false"}
	if ir.leaf != nil {
		leaf := w.walkTo(ir)
		if w.elem != nil {
			if p.user {
				w.line("if fm := %s; fm.In() == inWorking && fm.Pos(s.meta).Line == 0 {\n\t\treturn false\n\t}", w.elem.meta())
			}
			w.line("_, _ = %s, %s\n\treturn true", w.elem.val(), w.mi)
			c.methods = append(c.methods, fmt.Sprintf("func (s *state) %s(%s) bool {\n%s}\n\n", name, keyParams(p), w.sb.String()))
			return name
		}
		if leaf == nil {
			panic("has of a leaf")
		}
		w.line("if %s {\n\t\treturn false\n\t}", presentCond(p, w.mi, c.emitterConst(lastOwner(ir), leaf)))
		if leaf.Ptr && p.user {
			w.line("return %s.F[%s].In() != inWorking || %s.%s != nil", w.mi, c.emitterConst(lastOwner(ir), leaf), w.ci, leaf.Access)
		} else if leaf.Ptr {
			w.line("return %s.%s != nil", w.ci, leaf.Access)
		} else {
			w.line("_ = %s\n\treturn true", w.ci)
		}
	} else if last := ir.steps[len(ir.steps)-1]; last.kind == stepField && last.field.Kind == KObj && last.field.Ptr && !p.pre {
		// An object a file wrote as one reference is there before the reference is resolved: its
		// pointer is nil until then, and its meta holds the reference.
		w.walkTo(c.lower(&ppath{segs: p.segs[:len(p.segs)-1]}, false))
		cn := c.emitterConst(last.owner, last.field)
		if p.user {
			// the input of the field: a file wrote the object, whatever a rule did to it since
			w.line("_ = %s\n\treturn %s.F[%s].hasInput(s.meta)", w.ci, w.mi, cn)
		} else {
			w.line("return %s.%s != nil || %s.F[%s].Pres() == Set && %s.F[%s].Ref(s.meta) != 0", w.ci, last.field.Access, w.mi, cn, w.mi, cn)
		}
	} else {
		w.walkTo(ir)
		// A list of objects or a map is there when its field is set: the walk ends at the struct that
		// holds it, which may exist without the field.
		if last := ir.steps[len(ir.steps)-1]; last.kind == stepField && (last.field.Kind == KList || last.field.Kind == KMap) {
			w.line("if %s {\n\t\treturn false\n\t}", presentCond(p, w.mi, c.emitterConst(last.owner, last.field)))
		}
		w.line("_ = %s\n\treturn true", w.ci)
	}
	c.methods = append(c.methods, fmt.Sprintf("func (s *state) %s(%s) bool {\n%s}\n\n", name, keyParams(p), w.sb.String()))
	return name
}

// genWritten is the accessor of the number of places where the files wrote the field a path ends
// at: 0 for a field no file wrote, and a key written as null is written.
func (c *compiler) genWritten(p *ppath) (string, error) {
	ir := c.lower(p, false)
	last := ir.steps[len(ir.steps)-1]
	if last.kind != stepField || len(p.segs) < 2 {
		return "", errors.New("defs(field) needs a field of a struct")
	}
	name := c.methodName("written", p)
	if c.emitted[name] {
		return name, nil
	}
	c.emitted[name] = true
	w := &walker{c: c, fail: "return 0"}
	w.walkTo(c.lower(&ppath{segs: p.segs[:len(p.segs)-1]}, false))
	w.line("return s.meta.written(%s.F[%s])", w.mi, c.emitterConst(last.owner, last.field))
	c.methods = append(c.methods, fmt.Sprintf("func (s *state) %s(%s) int64 {\n%s}\n\n", name, keyParams(p), w.sb.String()))
	return name, nil
}

// genPending is the accessor of whether the leaf a path ends at holds a reference that is not
// resolved yet.
func (c *compiler) genPending(p *ppath) (string, error) {
	name := c.methodName("pending", p)
	if c.emitted[name] {
		return name, nil
	}
	ir := c.lower(p, false)
	w := &walker{c: c, fail: "return false"}
	leaf := w.walkTo(ir)
	if leaf == nil || w.elem != nil {
		return "", errors.New("@resolved of a number needs a field of a struct")
	}
	c.emitted[name] = true
	cn := c.emitterConst(lastOwner(ir), leaf)
	w.line("_ = %s\n\treturn %s.F[%s].hasRef() && %s.F[%s].In() == inWorking", w.ci, w.mi, cn, w.mi, cn)
	c.methods = append(c.methods, fmt.Sprintf("func (s *state) %s(%s) bool {\n%s}\n\n", name, keyParams(p), w.sb.String()))
	return name, nil
}

func (c *compiler) genRef(p *ppath) string {
	name := c.methodName("ref", p)
	if c.emitted[name] {
		return name
	}
	c.emitted[name] = true
	ir := c.lower(p, false)
	var u *Unit
	switch last := ir.steps[len(ir.steps)-1]; last.kind {
	case stepMapKey:
		u = ir.steps[len(ir.steps)-2].field.Elem.Unit
	case stepListIndex:
		u = last.field.Elem.Unit
	default:
		u = last.field.Unit
	}
	w := &walker{c: c, fail: "return nil, nil", create: true}
	w.walkTo(ir)
	c.methods = append(c.methods, fmt.Sprintf("func (s *state) %s(%s) (*%s, *%sMeta) {\n%s\treturn %s, %s\n}\n\n", name, keyParams(p), u.GoType, c.ident(u), w.sb.String(), w.ci, w.mi))
	return name
}

// genEntry emits the accessor of the entry a path ends at, a map entry or an element of a list of
// objects, with its meta. Both are nil when either is missing: it is a read, unlike genRef.
func (c *compiler) genEntry(p *ppath) string {
	name := c.methodName("entry", p)
	if c.emitted[name] {
		return name
	}
	c.emitted[name] = true
	a := c.anchorsOf(p)
	last := a[len(a)-1]
	w := &walker{c: c, fail: "return nil, nil"}
	w.walkTo(c.lower(p, false))
	c.methods = append(c.methods, fmt.Sprintf("func (s *state) %s(%s) (%s, %s) {\n%s\treturn %s, %s\n}\n\n", name, keyParams(p), last.cType, last.mType, w.sb.String(), w.ci, w.mi))
	return name
}

func (c *compiler) genKeys(p *ppath) string {
	name := c.methodName("keys", p)
	if c.emitted[name] {
		return name
	}
	c.emitted[name] = true
	// the keys of a missing map are none: an empty list, not an absent value
	w := &walker{c: c, fail: "return rt.Some([]string{})"}
	w.walkTo(c.lower(p, true))
	// the walk leaves the map vars pending; a wildcard path ends at the map field
	mc, mm := w.mapC, w.mapM
	if mc == "" {
		panic("keys of a path that is not a map")
	}
	// an entry of a map of scalars has a FieldMeta value; an entry of a map of objects a pointer
	present := mm + "[k] != nil"
	if plainScalar(w.mapField.Elem) {
		present = mm + "[k].Pres() == Set"
	}
	body := fmt.Sprintf("\tkeys := make([]string, 0, len(%s))\n\tfor k := range %s {\n\t\tif %s {\n\t\t\tkeys = append(keys, %s)\n\t\t}\n\t}\n\tslices.Sort(keys)\n", mc, mc, present, keyExpr(w.mapField, "k"))
	// A map at a fixed path is looped over by every node of its entries: its sorted keys are kept
	// while the map has as many entries as when they were listed (see state.keys).
	if keyParams(p) == "" {
		n := c.keyCaches
		c.keyCaches++
		body = fmt.Sprintf("\tkc := &s.keys[%d]\n\tif kc.keys != nil && kc.n == len(%s) && kc.nm == len(%s) {\n\t\treturn rt.Some(kc.keys)\n\t}\n%s\tkc.keys, kc.n, kc.nm = keys, len(%s), len(%s)\n", n, mc, mm, body, mc, mm)
	}
	body += "\treturn rt.Some(keys)\n"
	c.methods = append(c.methods, fmt.Sprintf("func (s *state) %s(%s) rt.Opt[[]string] {\n%s%s}\n\n", name, keyParams(p), w.sb.String(), body))
	return name
}

func (c *compiler) genSet(p *ppath) string {
	ir := c.lower(p, false)
	// a default's set of an omitempty leaf lists the field in ForceSendFields when it is empty
	last := ir.steps[len(ir.steps)-1]
	fs := c.defaultSet && last.kind == stepField && forceSendable(last.field)
	// the write of an input rule (inputSet)
	in := c.inputSet && last.kind == stepField && keepsInput(last.field) && !listWithMetas(p)
	prefix := "set"
	if fs {
		prefix = "setD"
	}
	if in {
		prefix = "setIn"
	}
	name := c.methodName(prefix, p)
	if c.emitted[name] {
		return name
	}
	c.emitted[name] = true
	w := &walker{c: c, fail: "return", create: true}
	leaf := w.walkTo(ir)
	if w.elem != nil {
		params := keyParams(p)
		sep := ""
		if params != "" {
			sep = ", "
		}
		// the metas grow with the list when a rule writes an element of a list it did not decode
		w.line("%s", c.touch(p))
		body := fmt.Sprintf("\t\tfor len(%[1]s) < len(%[2]s) {\n\t\t\t%[1]s = append(%[1]s, FieldMeta{})\n\t\t}\n", w.elem.metaSlice, w.elem.slice)
		body += fmt.Sprintf("\t\tfm := &%s[%s]\n\t\ts.meta.keepText(fm, %s)\n", w.elem.metaSlice, w.elem.ix, w.elem.val())
		body += fmt.Sprintf("\t\tif v.Ok {\n\t\t\t%s = %s(v.V)\n\t\t\tfm.wrote(s.meta)\n\t\t} else {\n\t\t\t%s = \"\"\n\t\t\tfm.place(s.meta, Pos{}, Absent)\n\t\t}\n",
			w.elem.val(), valType(leaf), w.elem.val())
		c.methods = append(c.methods, fmt.Sprintf("func (s *state) %s(%s%sv rt.Opt[%s]) {\n%s%s}\n\n", name, params, sep, goBase(p), w.sb.String(), body))
		return name
	}
	if leaf == nil || leaf != ir.steps[len(ir.steps)-1].field {
		panic("set of an object path")
	}
	cn := c.emitterConst(lastOwner(ir), leaf)
	base := goBase(p)
	var assign string
	// an omitempty field set to its empty value is listed in ForceSendFields, and unlisted when cleared
	forceSend := fs
	fsList := fmt.Sprintf("&%s.%s", w.ci, leaf.ForceSend)
	clear := fmt.Sprintf("\t\t%s.%s = %s\n", w.ci, leaf.Access, zeroOf(leaf))
	if forceSend {
		assign = fmt.Sprintf("\t\tfsv := %s(v.V)\n\t\t%s.%s = fsv\n\t\tif fsv == %s {\n\t\t\trt.AddForceSend(%s, %q)\n\t\t}\n", valType(leaf), w.ci, leaf.Access, zeroOf(leaf), fsList, leaf.Name)
		clear += fmt.Sprintf("\t\trt.RemoveForceSend(%s, %q)\n", fsList, leaf.Name)
	} else if leaf.Ptr {
		assign = fmt.Sprintf("\t\tx := %s(v.V)\n\t\t%s.%s = &x\n", valType(leaf), w.ci, leaf.Access)
	} else if leaf.Kind == KAny {
		assign = fmt.Sprintf("\t\t%s.%s = v.V\n", w.ci, leaf.Access)
	} else {
		assign = fmt.Sprintf("\t\t%s.%s = %s(v.V)\n", w.ci, leaf.Access, valType(leaf))
	}
	w.line("%s", c.touch(p))
	w.line("fm := &%s.F[%s]", w.mi, cn)
	switch {
	case in:
		// An input rule gives the value of the files after the target merge. A value it leaves as it is
		// keeps its location. Another value is the input from here on when the files wrote the field
		// (a target's value over the root's); a field they did not write gets no input, as from any
		// rule. Absent leaves the field without an input.
		if leaf.Kind != KAny {
			cur := w.ci + "." + leaf.Access
			if leaf.Ptr {
				cur = fmt.Sprintf("%[1]s != nil && *%[1]s", cur)
			}
			w.line("if v.Ok && fm.Pres() == Set && %s == %s(v.V) {\n\t\treturn\n\t}", cur, valType(leaf))
		}
		kept := "s.meta.keepValue(fm, v.V)"
		if leaf.Kind == KString {
			kept = "fm.setRef(s.meta, int32(len(s.meta.Refs)))\n\t\t\ts.meta.Refs = append(s.meta.Refs, v.V)\n\t\t\tfm.setIn(inText)"
		}
		w.line("had := fm.hasInput(s.meta)\n\tfm.setIn(inWorking)\n\tfm.setRef(s.meta, 0)")
		w.line("if v.Ok {\n%s\t\tfm.wrote(s.meta)\n\t\tif had {\n\t\t\t%s\n\t\t}\n\t} else {\n%s\t\tfm.setPres(Absent)\n\t}", assign, kept, clear)
	case listWithMetas(p):
		w.line("s.meta.keepList(fm, %s.%s, %s.%sMeta)", w.ci, leaf.Access, w.mi, leaf.Name)
		w.line("if v.Ok {\n%s\t\tfm.wrote(s.meta)\n\t} else {\n%s\t\tfm.setPres(Absent)\n\t}", assign, clear)
	default:
		// a rule's write leaves the value without a location, as Go's writes do; the input of the
		// field is kept apart (@userconfig)
		if k := keepStmt(leaf, w.ci); k != "" {
			w.line("%s", k)
		}
		w.line("if v.Ok {\n%s\t\tfm.wrote(s.meta)\n\t} else {\n%s\t\tfm.setPres(Absent)\n\t}", assign, clear)
	}
	params := keyParams(p)
	sep := ""
	if params != "" {
		sep = ", "
	}
	c.methods = append(c.methods, fmt.Sprintf("func (s *state) %s(%s%sv rt.Opt[%s]) {\n%s}\n\n", name, params, sep, base, w.sb.String()))
	return name
}

// forceSendable is whether a leaf is an omitempty scalar of a struct that lists ForceSendFields.
func forceSendable(f *Field) bool {
	return f.OmitEmpty && f.ForceSend != "" && !f.Ptr && f.Kind != KAny
}

// lastOwner is the unit that holds the last field of a lowered path.
func lastOwner(ir *irPath) *Unit { return ir.steps[len(ir.steps)-1].owner }

// zeroOf is the zero value expression of a leaf field's Go type.
func zeroOf(f *Field) string {
	if f.Ptr {
		return "nil"
	}
	switch f.Kind {
	case KString:
		return `""`
	case KBool:
		return "false"
	case KInt, KFloat:
		return "0"
	default:
		// other kinds need no action here
	}
	return "nil"
}

// emitterConst is the F index constant of a field of a unit, as the generated types name it.
func (c *compiler) emitterConst(u *Unit, f *Field) string {
	return c.emit.constName(u, f)
}

// ident is the identifier of a unit in the generated code.
func (c *compiler) ident(u *Unit) string { return c.emit.id(u) }

// setObjFunc writes a whole object into its path: the owner's field gets the struct and its meta.
func (c *compiler) setObjFunc(p *ppath) string {
	name := c.methodName("setObj", p)
	if c.emitted[name] {
		return "s." + name
	}
	c.emitted[name] = true
	ir := c.lower(p, false)
	parent := c.lower(&ppath{segs: p.segs[:len(p.segs)-1]}, false)
	last := ir.steps[len(ir.steps)-1]
	w := &walker{c: c, fail: "return", create: true}
	w.walkTo(parent)
	f := last.field
	ptrOrValue := "obj"
	if !f.Ptr {
		ptrOrValue = "*obj"
	}
	w.line("%s", c.touch(p))
	w.line("%s.%s = %s", w.ci, f.Access, ptrOrValue)
	w.line("%s.%sMeta = mm", w.mi, f.Name)
	w.line("%s.F[%s] = placed(s.meta, %s.F[%s].Pos(s.meta), Set)", w.mi, c.emitterConst(last.owner, f), w.mi, c.emitterConst(last.owner, f))
	params := keyParams(&ppath{segs: p.segs[:len(p.segs)-1]})
	sep := ""
	if params != "" {
		sep = ", "
	}
	c.methods = append(c.methods, fmt.Sprintf("func (s *state) %s(%s%sobj *%s, mm *%sMeta) {\n%s}\n\n", name, params, sep, f.Unit.GoType, c.ident(f.Unit), w.sb.String()))
	return "s." + name
}

// dropObjFunc removes the object at a path: the owner's field is emptied, with its meta. A missing
// owner has nothing to remove.
func (c *compiler) dropObjFunc(p *ppath) string {
	name := c.methodName("dropObj", p)
	if c.emitted[name] {
		return "s." + name
	}
	c.emitted[name] = true
	parent := &ppath{segs: p.segs[:len(p.segs)-1]}
	f, owner := p.segs[len(p.segs)-1].field, p.segs[len(p.segs)-1].owner
	w := &walker{c: c, fail: "return"}
	w.walkTo(c.lower(parent, false))
	empty := "nil"
	if !f.Ptr {
		empty = f.Unit.GoType + "{}"
	}
	w.line("%s", c.touch(p))
	w.line("%s.%s = %s", w.ci, f.Access, empty)
	w.line("%s.%sMeta = nil", w.mi, f.Name)
	w.line("%s.F[%s] = %s.F[%s].dropped(s.meta)", w.mi, c.emitterConst(owner, f), w.mi, c.emitterConst(owner, f))
	c.methods = append(c.methods, fmt.Sprintf("func (s *state) %s(%s) {\n%s}\n\n", name, keyParams(parent), w.sb.String()))
	return "s." + name
}

// resolveFunc resolves the references of a string leaf, in place. The value is written without
// touching its meta: a resolved value keeps the location of the reference, as in Go, so it is still
// a value a file wrote (@userconfig).
func (c *compiler) resolveFunc(p *ppath) string {
	name := c.methodName("resolve", p)
	if c.emitted[name] {
		return "s." + name
	}
	c.emitted[name] = true
	c.noteRead(p)
	ir := c.lower(p, false)
	w := &walker{c: c, fail: "return"}
	leaf := w.walkTo(ir)
	var lv string
	switch {
	case w.elem != nil:
		w.line("_ = %s", w.mi)
		lv = w.elem.val()
	case leaf == nil:
		panic("resolve of an object path " + p.shape())
	default:
		lv = w.ci + "." + leaf.Access
		if leaf.Ptr {
			w.line("if %s == nil {\n\t\treturn\n\t}", lv)
			lv = "*" + lv
		}
		w.line("if %s.F[%s].Pres() != Set {\n\t\treturn\n\t}", w.mi, c.emitterConst(lastOwner(ir), leaf))
	}
	w.line("if r := s.resolveText(rt.Some(string(%s))); r.V != string(%s) {\n\t\t%s = %s(r.V)\n\t\t%s\n\t}", lv, lv, lv, valType(leaf), c.touch(p))
	c.methods = append(c.methods, fmt.Sprintf("func (s *state) %s(%s) {\n%s}\n\n", name, keyParams(p), w.sb.String()))
	return "s." + name
}

// readsCurrentUser reports whether a walk from the root goes through workspace.current_user, which
// the effect user fills in (engine/effects.go).
func readsCurrentUser(steps []irStep) bool {
	return len(steps) >= 2 && steps[0].kind == stepField && steps[0].field.JSON == "workspace" &&
		steps[1].kind == stepField && steps[1].field.JSON == "current_user"
}
