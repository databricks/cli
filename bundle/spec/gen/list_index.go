package main

import (
	"fmt"
	"strings"
)

// Element slots of a path. A header "x[*]" names every element of the list x: the element is an int
// slot of the accessors (the list's Go index), so the node that names it runs once per element and its
// rules read the element through the same accessors as a map entry. A map key slot is an rt.Opt[string]
// named k<n>; an element slot is an int named i<n>. The names tell the two apart (slotDecl).

// slotDecl is the Go parameter declaration of a path slot.
func slotDecl(name string) string {
	if isIndexSlot(name) {
		return name + " int"
	}
	return name + " rt.Opt[string]"
}

// isIndexSlot reports whether a slot name is an element index (i0, i1, ...).
func isIndexSlot(name string) bool {
	digits, ok := strings.CutPrefix(name, "i")
	if !ok || digits == "" {
		return false
	}
	for _, r := range digits {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// contextPaths are the paths of the names "res" (the enclosing resource entry, resources.<group>.<key>)
// and "task" (the enclosing task: the element of the last tasks list, or its for_each_task.task when
// the node is under it), for a node under resources. A node outside resources has neither.
func contextPaths(p *ppath, pattern string) (res, task *ppath) {
	if !strings.HasPrefix(pattern, "resources.") {
		return nil, nil
	}
	// the first key follows the group: resources.<group>.<key>
	if len(p.segs) > 2 && p.segs[2].isKey {
		res = &ppath{segs: p.segs[:3], unit: p.segs[1].field.Elem.Unit}
	}
	for i := len(p.segs) - 1; i >= 1; i-- {
		if !p.segs[i].isIdx {
			continue
		}
		if list := p.segs[i-1].field; list.JSON == "tasks" {
			task = &ppath{segs: p.segs[:i+1], unit: list.Elem.Unit}
			// under for_each_task.task the task is that one, the task that runs (the † of a header)
			if len(p.segs) > i+2 && p.segs[i+1].field != nil && p.segs[i+1].field.JSON == "for_each_task" && p.segs[i+2].field != nil && p.segs[i+2].field.JSON == "task" {
				task = &ppath{segs: p.segs[:i+3], unit: p.segs[i+2].field.Unit}
			}
		}
		break
	}
	return res, task
}

// countFunc is the accessor of the number of elements of the list at path p, which ends at the list
// field. A missing list has none.
func (c *compiler) countFunc(p *ppath) string {
	name := c.methodName("count", p)
	if c.emitted[name] {
		return "s." + name
	}
	c.emitted[name] = true
	ir := c.lower(p, false)
	last := ir.steps[len(ir.steps)-1]
	if last.kind != stepField || last.field.Kind != KList {
		panic("count of a path that is not a list: " + p.shape())
	}
	w := &walker{c: c, fail: "return 0"}
	w.walkTo(ir)
	c.methods = append(c.methods, fmt.Sprintf("func (s *state) %s(%s) int {\n%s\t_ = %s\n\treturn len(%s.%s)\n}\n\n", name, keyParams(p), w.sb.String(), w.mi, w.listC, last.field.Access))
	return "s." + name
}

// nodeLoops writes the loops that run a node once per slot value, outermost slot first: a map key
// loops over the keys of its map, an element over the count of its list. The slots of a path are
// nested, so an element of a list inside a map entry is counted in that entry.
func (c *compiler) nodeLoops(sb *strings.Builder, path *ppath, call string, stop func(indent string)) {
	var args []string
	all := c.anchorsOf(path)
	defer func() { curAnchors = nil }()
	depth := 1
	for i, s := range path.segs {
		if !s.isKey && !s.isIdx {
			continue
		}
		ind := strings.Repeat("\t", depth)
		prefix := &ppath{segs: path.segs[:i]}
		if s.isKey {
			fmt.Fprintf(sb, "%sfor _, %s := range %s.V {\n", ind, s.key, c.keysFunc(prefix)+"("+strings.Join(prefix.keyArgs(), ", ")+")")
			args = append(args, "rt.Some("+s.key+")")
		} else {
			fmt.Fprintf(sb, "%sfor %s := range %s(%s) {\n", ind, s.key, c.countFunc(prefix), strings.Join(prefix.keyArgs(), ", "))
			args = append(args, s.key)
		}
		depth++
		// The entry of the slot is looked up here, once, and every later loop and the node start there.
		if n := len(curAnchors); n < len(all) {
			a := all[n]
			entry := &ppath{segs: a.segs}
			slot := s.key
			if s.isKey {
				slot = "rt.Some(" + s.key + ")"
			}
			fmt.Fprintf(sb, "%s\t%s, %s := s.%s(%s)\n", ind, a.c, a.m, c.genEntry(entry), argList(append(prefix.keyArgs(), slot)...))
			curAnchors = all[:n+1]
		}
	}
	ind := strings.Repeat("\t", depth)
	fmt.Fprintf(sb, "%s%s(%s)\n", ind, call, strings.Join(append(args, anchorArgs()...), ", "))
	stop(ind)
	for d := depth - 1; d >= 1; d-- {
		sb.WriteString(strings.Repeat("\t", d) + "}\n")
	}
}
