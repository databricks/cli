package main

import (
	"fmt"
	"strings"
)

// drop_empty.go generates the walkers of the rule that drops the empty strings of a resource (Go
// drop_empty_strings.go): an omitempty string that is empty is taken out of ForceSendFields, so the
// result leaves it out. The decoder lists a written "" there, as Go's conversion of a file does. The
// rule is a step of the engine (stepDropEmptyStrings); it needs every string field of every type
// below resources, which the generator knows.

// dropEmptyWalkers writes dropEmptyOf<Unit> for every unit, and the entry over the resources.
func (c *compiler) dropEmptyWalkers() string {
	var sb strings.Builder
	for _, u := range c.schema.Sorted() {
		fmt.Fprintf(&sb, "// dropEmptyOf%s stops sending the empty strings of a %s.\n", c.ident(u), u.Name)
		fmt.Fprintf(&sb, "func dropEmptyOf%s(o *%s) {\n", c.ident(u), u.GoType)
		for _, f := range u.Fields {
			// lifecycle configures the bundle and keeps its empty strings; the description of an app
			// is sent empty, since leaving it out would not clear it.
			if f.JSON == "lifecycle" || (u.Name == "resources.App" && f.JSON == "description") {
				continue
			}
			sb.WriteString(c.dropEmptyField("o."+f.Access, "o", f, 0))
		}
		sb.WriteString("}\n\n")
	}
	res := fieldByJSON(c.schema.Units["config.Root"], "resources")
	fmt.Fprintf(&sb, "// dropEmptyResources stops sending the empty strings of every resource.\n")
	fmt.Fprintf(&sb, "func (s *state) dropEmptyResources() {\n\tdropEmptyOf%s(&s.cfg.%s)\n}\n\n", c.ident(res.Unit), res.Access)
	return sb.String()
}

// dropEmptyField is the statement for field f, whose value is lv; owner is the struct that holds it.
func (c *compiler) dropEmptyField(lv, owner string, f *Field, depth int) string {
	if f.Ptr && f.Kind == KObj {
		return fmt.Sprintf("if %s != nil {\n%s}\n", lv, c.dropEmptyVal("(*"+lv+")", owner, f, depth))
	}
	return c.dropEmptyVal(lv, owner, f, depth)
}

func (c *compiler) dropEmptyVal(lv, owner string, f *Field, depth int) string {
	switch f.Kind {
	case KString:
		if !forceSendable(f) || owner == "" {
			return ""
		}
		return fmt.Sprintf("if %s == \"\" {\n\trt.RemoveForceSend(&%s.%s, %q)\n}\n", lv, owner, f.ForceSend, f.Name)
	case KObj:
		return fmt.Sprintf("dropEmptyOf%s(&%s)\n", c.ident(f.Unit), lv)
	case KList:
		if f.Elem.Kind != KObj {
			return ""
		}
		i := fmt.Sprintf("i%d", depth)
		return fmt.Sprintf("for %s := range %s {\n%s}\n", i, lv, c.dropEmptyField(fmt.Sprintf("%s[%s]", lv, i), "", f.Elem, depth+1))
	case KMap:
		if f.Elem.Kind != KObj {
			return ""
		}
		// the entries of a map of objects are pointers, or copies that are written back
		e := fmt.Sprintf("e%d", depth)
		k := fmt.Sprintf("k%d", depth)
		if f.Elem.Ptr {
			return fmt.Sprintf("for _, %s := range %s {\nif %s != nil {\ndropEmptyOf%s(%s)\n}\n}\n", e, lv, e, c.ident(f.Elem.Unit), e)
		}
		return fmt.Sprintf("for %s, %s := range %s {\ndropEmptyOf%s(&%s)\n%s[%s] = %s\n}\n", k, e, lv, c.ident(f.Elem.Unit), e, lv, k, e)
	default:
		return ""
	}
}
