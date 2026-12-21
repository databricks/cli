package main

import (
	"fmt"
	"slices"
	"strings"
)

// refs.go generates the typed side of the reference kernel (spec §5): the walkers that find the
// references of the config, and the lookup of the paths a reference can name. The resolution itself
// is engine/refs.go.
//
// A walker of a unit visits each string, free-form value and object of the unit, and each field of
// another kind that was written as one reference (its text is pending in the meta). It queues, in
// s.refUpd, the update of each reference that resolves. The queued updates are applied after the
// walk, so a round reads the values of its start, as Go's rounds do (resolve_variable_references.go).

// refWalkDepth bounds the lookup paths: bundle and workspace have no deeper scalar that a reference
// needs. A path below the bound is left as written.
const refWalkDepth = 4

// refRoots are the roots whose fields a reference resolves to at initialize, besides the variables
// (spec ref_policy, Go defaultPrefixes).
var refRoots = []string{"bundle", "workspace"}

// pendingKind reports whether a field of this kind keeps a whole-value reference as pending text
// in its meta: the decoder cannot store the text in the field itself.
func pendingKind(f *Field) bool {
	switch f.Kind {
	case KBool, KInt, KFloat, KObj, KList, KMap, KText:
		return true
	default:
		return false
	}
}

// refWalkers writes the walker of every unit, and the entry the engine calls.
func (c *compiler) refWalkers() string {
	var sb strings.Builder
	for _, u := range c.schema.Sorted() {
		id := c.ident(u)
		pending := slices.ContainsFunc(u.Fields, pendingKind)
		if pending {
			// the JSON key of each field that can hold a pending reference, by its F index
			fmt.Fprintf(&sb, "var refPending%s = [...]string{\n", id)
			for _, f := range u.Fields {
				if pendingKind(f) {
					fmt.Fprintf(&sb, "\t%s: %q,\n", c.emitterConst(u, f), f.JSON)
				}
			}
			fmt.Fprintf(&sb, "\t%d: \"\",\n}\n\n", len(u.Fields))
		}
		fmt.Fprintf(&sb, "// refsOf%s queues the reference updates of a %s (see refs.go). m is nil when the value has no meta.\n", id, u.Name)
		fmt.Fprintf(&sb, "func (s *state) refsOf%s(o *%s, m *%sMeta) {\n", id, u.GoType, id)
		if pending {
			fmt.Fprintf(&sb, "\tif m != nil {\n\t\tfor i := range m.F {\n\t\t\tif m.F[i].Ref(s.meta) == 0 || m.F[i].Pres() != Set || refPending%s[i] == \"\" {\n\t\t\t\tcontinue\n\t\t\t}\n", id)
			fmt.Fprintf(&sb, "\t\t\tif d := s.refPending(&m.F[i], refPending%s[i]); d != nil {\n", id)
			// The decoder of the unit sets the one field of the mapping. It also writes the unit's own
			// meta, which is kept, and it warns about a key that is written twice, so the field's meta
			// is cleared first.
			fmt.Fprintf(&sb, "\t\t\t\ts.refUpd = append(s.refUpd, func() {\n\t\t\t\t\tself := m.Self\n\t\t\t\t\tm.F[i] = FieldMeta{}\n\t\t\t\t\td.sreflInto(0, o, m)\n\t\t\t\t\tm.Self = self\n\t\t\t\t\ts.refDecoded(d)\n\t\t\t\t})\n")
			sb.WriteString("\t\t\t}\n\t\t}\n\t}\n")
		}
		for _, f := range u.Fields {
			// The targets are not part of the config once one is selected (L10): the old pipeline
			// drops them, so it never resolves a reference written in a target that is not selected,
			// and reports no error for one. The selected target's values are resolved where the
			// merge put them.
			if u.Name == "config.Root" && (f.JSON == "targets" || f.JSON == "environments") {
				continue
			}
			sb.WriteString(c.refWalkField(u, f))
		}
		sb.WriteString("}\n\n")
	}
	root := c.schema.Units["config.Root"]
	fmt.Fprintf(&sb, "// collectRefUpdates queues the reference updates of the whole config.\n")
	fmt.Fprintf(&sb, "func (s *state) collectRefUpdates() {\n\ts.refsOf%s(s.cfg, s.root)\n}\n\n", c.ident(root))
	return sb.String()
}

// strConv are the read and write forms of a string value lv of field f: a named string type
// (apps.AppDeploymentMode) is read and written through its own type.
func strConv(lv string, f *Field) (read, write string) {
	base := strings.TrimPrefix(f.GoType, "*")
	if base != "string" {
		return "string(" + lv + ")", base + "(nv)"
	}
	return lv, "nv"
}

// refWalkField visits field f of unit u. The value is o.<Access> and its child meta m.<Name>Meta.
func (c *compiler) refWalkField(u *Unit, f *Field) string {
	lv := "o." + f.Access
	name := fmt.Sprintf("%q", f.JSON)
	switch f.Kind {
	case KString:
		val := lv
		open, end := "", ""
		if f.Ptr {
			val, open, end = "(*"+lv+")", "if "+lv+" != nil {\n", "}\n"
		}
		read, write := strConv(val, f)
		write = strings.Replace(write, "nv", "refKept(nv)", 1)
		return open + fmt.Sprintf("if nv := s.refText(%s, %s); nv != %s {\n\ts.refUpd = append(s.refUpd, func() { %s = %s })\n}\n", read, name, read, val, write) + end
	case KAny:
		val := lv
		open, end := "", ""
		if f.Ptr {
			val, open, end = "(*"+lv+")", "if "+lv+" != nil {\n", "}\n"
		}
		return open + fmt.Sprintf("if nv, ok := s.refAny(%s, %s); ok {\n\ts.refUpd = append(s.refUpd, func() { %s = nv })\n}\n", val, name, val) + end
	case KObj:
		id := c.ident(f.Unit)
		meta := fmt.Sprintf("var cm *%sMeta\nif m != nil {\n\tcm = m.%sMeta\n}\n", id, f.Name)
		call := fmt.Sprintf("s.refPush(%s)\ns.refsOf%s(%s, cm)\ns.refPop()\n", name, id, "%s")
		if f.Ptr {
			return fmt.Sprintf("if %s != nil {\n%s%s}\n", lv, meta, fmt.Sprintf(call, lv))
		}
		// A struct held by value has a meta when a file or a rule wrote it: without one it is empty.
		return fmt.Sprintf("if m != nil && m.%sMeta != nil {\n\tcm := m.%sMeta\n%s}\n", f.Name, f.Name, fmt.Sprintf(call, "&"+lv))
	case KList:
		body := c.refWalkElem(f, lv+"[i]", "i", "lm")
		if body == "" {
			return ""
		}
		meta := ""
		if f.Elem.Kind == KObj {
			meta = fmt.Sprintf("var lm []%sMeta\nif m != nil {\n\tlm = m.%sMeta\n}\n", c.ident(f.Elem.Unit), f.Name)
		}
		compact := ""
		if f.Elem.Kind == KString && !f.Elem.Ptr {
			// an element whose reference names a map or a list is dropped (refText): the list is
			// compacted after the updates of its elements
			metas := "nil"
			if hasElemMetas(f) {
				meta = fmt.Sprintf("var lm *[]FieldMeta\nif m != nil {\n\tlm = &m.%sMeta\n}\n", f.Name)
				metas = "lm"
			}
			meta += "n := len(s.refUpd)\n"
			compact = fmt.Sprintf("if len(s.refUpd) > n {\n\ts.refUpd = append(s.refUpd, func() { %s = refCompact(%s, %s) })\n}\n", lv, lv, metas)
		}
		return fmt.Sprintf("if len(%s) > 0 {\n%ss.refPush(%s)\nfor i := range %s {\n\ts.refIndex(i)\n%s\ts.refPop()\n}\ns.refPop()\n%s}\n", lv, meta, name, lv, body, compact)
	case KMap:
		// A map entry is not addressable: its value is walked as a copy, and the copy is written
		// back after the updates of its own references, only when there are some.
		body := c.refWalkElem(f, "e", "k", "mm")
		if body == "" {
			return ""
		}
		meta := ""
		if f.Elem.Kind == KObj {
			meta = fmt.Sprintf("var mm map[%s]*%sMeta\nif m != nil {\n\tmm = m.%sMeta\n}\n", f.KeyType, c.ident(f.Elem.Unit), f.Name)
		}
		back := lv + "[k] = e"
		if f.Elem.Kind == KString && !f.Elem.Ptr {
			// an entry whose reference names a map or a list is dropped (refText), with its meta
			meta = fmt.Sprintf("var mm map[%s]FieldMeta\nif m != nil {\n\tmm = m.%sMeta\n}\n", f.KeyType, f.Name)
			back = fmt.Sprintf("if string(e) == refDropped {\n\tdelete(%s, k)\n\tdelete(mm, k)\n} else {\n\t%s\n}", lv, back)
		}
		return fmt.Sprintf("if len(%[1]s) > 0 {\n%[2]ss.refPush(%[3]s)\nfor k, e := range %[1]s {\n\tn := len(s.refUpd)\n\ts.refPush(string(k))\n%[4]s\ts.refPop()\n"+
			"\tif len(s.refUpd) > n {\n\t\ts.refUpd = append(s.refUpd, func() { %[5]s })\n\t}\n}\ns.refPop()\n}\n",
			lv, meta, name, body, back)
	default:
		// a bool, an int or a float holds a reference only as pending text (see refWalkers)
		return ""
	}
}

// refWalkElem visits an element ev of the list or map f, whose slot is slot (an index or a key) and
// whose element metas are metas.
func (c *compiler) refWalkElem(f *Field, ev, slot, metas string) string {
	e := f.Elem
	val := ev
	open, end := "", ""
	if e.Ptr {
		val, open, end = "(*"+ev+")", "if "+ev+" != nil {\n", "}\n"
	}
	switch e.Kind {
	case KString:
		read, write := strConv(val, e)
		return open + fmt.Sprintf("if nv := s.refText(%s, \"\"); nv != %s {\n\ts.refUpd = append(s.refUpd, func() { %s = %s })\n}\n", read, read, val, write) + end
	case KAny:
		return open + fmt.Sprintf("if nv, ok := s.refAny(%s, \"\"); ok {\n\ts.refUpd = append(s.refUpd, func() { %s = nv })\n}\n", val, val) + end
	case KObj:
		id := c.ident(e.Unit)
		ptr := "&" + ev
		if e.Ptr {
			ptr = ev
		}
		if f.Kind == KMap {
			// an entry written as one reference has the reference in its own meta (refEntry)
			return open + fmt.Sprintf("if em := %[3]s[%[4]s]; em != nil && em.Self.hasRef() {\n\ts.refEntry(&em.Self, func(d *sdec) { d.sreflInto(0, %[2]s, em) })\n} else {\n\ts.refsOf%[1]s(%[2]s, em)\n}\n", id, ptr, metas, slot) + end
		}
		return open + fmt.Sprintf("var em *%[1]sMeta\nif %[2]s < len(%[3]s) {\n\tem = &%[3]s[%[2]s]\n}\nif em != nil && em.Self.hasRef() {\n\ts.refEntry(&em.Self, func(d *sdec) { d.sreflInto(0, %[4]s, em) })\n} else {\n\ts.refsOf%[1]s(%[4]s, em)\n}\n", id, slot, metas, ptr) + end
	default:
		// a list of lists or of numbers holds no reference the decoder keeps
		return ""
	}
}

// refLookupFuncs writes the lookup of the paths a reference can name. src is the spec's text, for
// the lines of the rules the kernel reports under.
func (c *compiler) refLookupFuncs(src string) string {
	var sb strings.Builder
	root := c.schema.Units["config.Root"]

	// refTyped: every scalar of bundle and workspace, at any depth of their objects, by its JSON
	// path. An object, a list or a map is a known path without a value to substitute.
	var cases, names strings.Builder
	for _, name := range refRoots {
		outer := fieldByJSON(root, name)
		fmt.Fprintf(&cases, "\tcase %q:\n\t\treturn nil, refSkip\n", name)
		c.refCases(&cases, &names, name, []pseg{{field: outer, owner: root}}, outer.Unit, 1)
	}
	sb.WriteString("// refTyped is the value of a bundle or workspace path, for a reference to it. An unset scalar is\n")
	sb.WriteString("// its zero value. A path with no case is refUnknown: the engine decides whether it is an error.\n")
	sb.WriteString("func (s *state) refTyped(path string) (any, refStatus) {\n\tswitch path {\n" + cases.String() + "\t}\n\treturn nil, refUnknown\n}\n\n")
	sb.WriteString("// refFieldNames are the keys of the object at a bundle or workspace path, or nil when the path is\n")
	sb.WriteString("// not an object the lookup descends into. A key outside them does not exist.\n")
	sb.WriteString("func refFieldNames(path string) []string {\n\tswitch path {\n" + names.String() + "\t}\n\treturn nil\n}\n\n")

	// The variables: their names, and the value and the default of one.
	vars := fieldByJSON(root, "variables")
	unit := vars.Elem.Unit
	varPath := func(field string) *ppath {
		f := fieldByJSON(unit, field)
		return &ppath{segs: []pseg{{field: vars, owner: root}, {isKey: true, key: "rt.Some(key)"}, {field: f, owner: unit}}, leaf: f}
	}
	fmt.Fprintf(&sb, "// refVarValue and refVarDefault are the value and the default of variable key.\n")
	fmt.Fprintf(&sb, "func (s *state) refVarValue(key string) rt.Opt[any] {\n\treturn %s\n}\n\n", c.getterCall(varPath("value")))
	fmt.Fprintf(&sb, "func (s *state) refVarDefault(key string) rt.Opt[any] {\n\treturn %s\n}\n\n", c.getterCall(varPath("default")))
	fmt.Fprintf(&sb, "// refVarNames are the names of the variables.\n")
	fmt.Fprintf(&sb, "func (s *state) refVarNames() []string {\n\treturn %s().V\n}\n\n", c.keysFunc(&ppath{segs: []pseg{{field: vars, owner: root}}}))
	fmt.Fprintf(&sb, "// refVariableFields are the keys of a variable definition.\nvar refVariableFields = []string{%s}\n\n", quoted(knownKeys(unit)))

	sb.WriteString("// The spec lines the reference kernel reports under (§0 and §5), and the line of the check of\n// the target name, whose error a command recognizes (diag.NoSuchTarget).\nconst (\n")
	for _, l := range []struct{ name, text string }{
		{"ruleNoSuchTarget", ": no such target. Available targets:"},
		{"refRuleCycle", "cycle through user data"},
		{"refRuleRounds", "X4  "},
		{"refRuleUnknown", "X7  "},
		{"refRuleNormalize", "X8  "},
	} {
		fmt.Fprintf(&sb, "\t%s = %d\n", l.name, specLine(src, l.text))
	}
	sb.WriteString(")\n\n")
	return sb.String()
}

// specLine is the line of the spec that starts with text, or holds it when none starts with it.
func specLine(src, text string) int {
	lines := strings.Split(src, "\n")
	for i, l := range lines {
		if strings.HasPrefix(l, text) {
			return i + 1
		}
	}
	for i, l := range lines {
		if strings.Contains(l, text) {
			return i + 1
		}
	}
	panic("the spec has no line with " + text)
}

// knownKeys are all the JSON keys of a unit, sorted.
func knownKeys(u *Unit) []string {
	var out []string
	for k := range u.Known {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

func quoted(xs []string) string {
	var out []string
	for _, x := range xs {
		out = append(out, fmt.Sprintf("%q", x))
	}
	return strings.Join(out, ", ")
}

// refCases writes the lookup cases of unit u, whose path so far is prefix and whose segments are
// segs (ending with the field of u that holds the value), and the keys of u for refFieldNames.
func (c *compiler) refCases(cases, names *strings.Builder, prefix string, segs []pseg, u *Unit, depth int) {
	fmt.Fprintf(names, "\tcase %q:\n\t\treturn []string{%s}\n", prefix, quoted(knownKeys(u)))
	decoded := map[string]bool{}
	for _, f := range u.Fields {
		decoded[f.JSON] = true
		path := prefix + "." + f.JSON
		next := append(append([]pseg{}, segs...), pseg{field: f, owner: u})
		switch {
		case f.Kind == KObj && depth < refWalkDepth:
			fmt.Fprintf(cases, "\tcase %q:\n\t\treturn nil, refSkip\n", path)
			c.refCases(cases, names, path, next, f.Unit, depth+1)
		case fieldTy(f) == "" || f.Kind == KAny:
			// an object below the bound, a list, a map or a free-form value: not substituted
			fmt.Fprintf(cases, "\tcase %q:\n\t\treturn nil, refSkip\n", path)
		default:
			p := &ppath{segs: next, leaf: f}
			fmt.Fprintf(cases, "\tcase %q:\n\t\treturn refScalar(%s)\n", path, c.getterCall(p))
		}
	}
	// a key of the struct that the engine does not decode is a known path without a value
	for _, k := range knownKeys(u) {
		if !decoded[k] {
			fmt.Fprintf(cases, "\tcase %q:\n\t\treturn nil, refSkip\n", prefix+"."+k)
		}
	}
}
