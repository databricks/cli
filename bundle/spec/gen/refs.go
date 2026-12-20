package main

import (
	"fmt"
	"strings"
)

// refs.go generates the reference walkers of the reference kernel (spec §5, X4). A walker of a unit
// visits each string, free-form value and object of the unit and queues, in s.refUpd, the update of
// each reference it finds that the lookup resolves. The queued updates are applied after the walk,
// so a round reads the values of its start, as Go's rounds do (resolve_variable_references.go).

// refWalkDepth bounds the lookup paths: bundle, workspace and presets have no deeper scalar that a
// reference needs.
const refWalkDepth = 4

// refWalkers writes the walker of every unit, and the entry the engine calls.
func (c *compiler) refWalkers() string {
	var sb strings.Builder
	for _, u := range c.schema.Sorted() {
		fmt.Fprintf(&sb, "// refsOf%s queues the reference updates of a %s (see refs.go).\n", c.ident(u), u.Name)
		fmt.Fprintf(&sb, "func (s *state) refsOf%s(o *%s) {\n", c.ident(u), u.GoType)
		for _, f := range u.Fields {
			sb.WriteString(c.refWalkField("o."+f.Access, f, 0))
		}
		sb.WriteString("}\n\n")
	}
	root := c.schema.Units["config.Root"]
	fmt.Fprintf(&sb, "// collectRefUpdates queues the reference updates of the whole config.\n")
	fmt.Fprintf(&sb, "func (s *state) collectRefUpdates() {\n\ts.refsOf%s(s.cfg)\n}\n\n", c.ident(root))
	return sb.String()
}

// refWalkField is refWalkVal for a field that may be a pointer. lv is the field's lvalue.
func (c *compiler) refWalkField(lv string, f *Field, depth int) string {
	if f.Ptr {
		return fmt.Sprintf("if %s != nil {\n%s}\n", lv, c.refWalkVal("(*"+lv+")", f, depth))
	}
	return c.refWalkVal(lv, f, depth)
}

// refWalkVal visits the value lv of field f (the non-pointer form). depth names the loop variables.
func (c *compiler) refWalkVal(lv string, f *Field, depth int) string {
	switch f.Kind {
	case KString:
		// A named string type (apps.AppDeploymentMode) is read and written through its own type.
		base := strings.TrimPrefix(f.GoType, "*")
		read, write := lv, "nv"
		if base != "string" {
			read, write = "string("+lv+")", base+"(nv)"
		}
		return fmt.Sprintf("if nv := s.refText(%[1]s); nv != %[1]s {\n\ts.refUpd = append(s.refUpd, func() { %[2]s = %[3]s })\n}\n", read, lv, write)
	case KAny:
		return fmt.Sprintf("if nv, ok := s.refAny(%[1]s); ok {\n\ts.refUpd = append(s.refUpd, func() { %[1]s = nv })\n}\n", lv)
	case KObj:
		return fmt.Sprintf("s.refsOf%s(&%s)\n", c.ident(f.Unit), lv)
	case KList:
		i := fmt.Sprintf("i%d", depth)
		body := c.refWalkField(fmt.Sprintf("%s[%s]", lv, i), f.Elem, depth+1)
		if body == "" {
			return ""
		}
		return fmt.Sprintf("for %s := range %s {\n%s}\n", i, lv, body)
	case KMap:
		// A map entry is not addressable: its value is walked as a copy, and the copy is written
		// back after the updates of its own references, only when there are some.
		k, t := fmt.Sprintf("k%d", depth), fmt.Sprintf("e%d", depth)
		body := c.refWalkField(t, f.Elem, depth+1)
		if body == "" {
			return ""
		}
		return fmt.Sprintf("for %[1]s, %[2]s := range %[3]s {\nn := len(s.refUpd)\n%[4]s"+
			"if len(s.refUpd) > n {\n\ts.refUpd = append(s.refUpd, func() { %[3]s[%[1]s] = %[2]s })\n}\n}\n",
			k, t, lv, body)
	default:
		// bool, int and float fields hold no reference yet (see the decoder)
		return ""
	}
}

// refLookupCases writes the reference paths the lookup knows: every scalar of bundle, workspace and
// presets, at any depth of their objects, by its JSON path. A reference to any other path (a
// resource, a list, a free-form value) is left as written.
func (c *compiler) refLookupCases() string {
	var sb strings.Builder
	root := c.schema.Units["config.Root"]
	for _, name := range []string{"bundle", "workspace", "presets"} {
		outer := fieldByJSON(root, name)
		c.refCases(&sb, name, []pseg{{field: outer, owner: root}}, outer.Unit, 1)
	}
	return sb.String()
}

// refCases writes the cases of the scalars of unit u, whose path so far is prefix and whose segments
// are segs (ending with the field of u that holds the value).
func (c *compiler) refCases(sb *strings.Builder, prefix string, segs []pseg, u *Unit, depth int) {
	for _, f := range u.Fields {
		path := prefix + "." + f.JSON
		next := append(append([]pseg{}, segs...), pseg{field: f, owner: u})
		if f.Kind == KObj && depth < refWalkDepth {
			c.refCases(sb, path, next, f.Unit, depth+1)
			continue
		}
		if fieldTy(f) == "" || f.Kind == KAny || f.Kind == KObj {
			continue
		}
		p := &ppath{segs: next, leaf: f}
		fmt.Fprintf(sb, "\tcase %q:\n\t\treturn rt.Text(%s), true\n", path, c.getterCall(p))
	}
}
