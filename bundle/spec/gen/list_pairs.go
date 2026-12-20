package main

import (
	"errors"
	"fmt"
	"strings"
)

// listPairs are the accessors of a keyed list of objects that a fill of pairs writes (tag lists: models,
// experiments). has reports whether an element with the key is in the list; add appends an element with
// the key and the value, and its meta. The list keeps its order: a new element goes to the end.
type listPairs struct {
	has, add string
}

// keyedListOf is the accessor pair of the list path p, generated once per shape. The list is a list of
// {key, value} objects: the key is the element's field "key" (not the merge class, which stays append for
// tags), and the value is its field "value". A fill of pairs only adds elements; it never merges them.
func (c *compiler) keyedListOf(p *ppath) (listPairs, error) {
	n := len(p.segs)
	lf := p.segs[n-1].field
	if lf.Kind != KList || lf.Elem == nil || lf.Elem.Kind != KObj || lf.Elem.Unit == nil {
		return listPairs{}, errors.New("a fill of pairs into a list is for a list of objects")
	}
	if n < 2 {
		return listPairs{}, errors.New("a list at the root is not compiled")
	}
	eu := lf.Elem.Unit
	kf, vf := fieldByJSON(eu, "key"), fieldByJSON(eu, "value")
	if kf == nil || vf == nil || vf.Kind != KString || kf.Kind != KString {
		return listPairs{}, errors.New("a keyed list of pairs has string key and value fields")
	}
	parent := &ppath{segs: p.segs[:n-1], unit: p.segs[n-1].owner}
	name := c.methodName("listPairs", p)
	hasName := name + "Has"
	addName := name + "Add"
	if c.emitted[hasName] {
		return listPairs{has: hasName, add: addName}, nil
	}
	c.emitted[hasName] = true
	c.emitted[addName] = true
	keys := keyParams(p)
	sep := ""
	if keys != "" {
		sep = ", "
	}

	w := &walker{c: c, fail: "return false"}
	w.walkTo(c.lower(parent, false))
	w.line("if !k.Ok {\n\t\treturn false\n\t}")
	w.line("for _, e := range %s.%s {\n\t\tif e.%s == k.V {\n\t\t\treturn true\n\t\t}\n\t}\n\treturn false", w.ci, lf.Access, kf.Access)
	c.methods = append(c.methods, fmt.Sprintf("func (s *state) %s(%s%sk rt.Opt[string]) bool {\n%s}\n\n", hasName, keys, sep, w.sb.String()))

	w = &walker{c: c, fail: "return", create: true}
	w.walkTo(c.lower(parent, false))
	w.line("if !k.Ok || !v.Ok {\n\t\treturn\n\t}")
	w.line("%s", c.touch(p))
	w.line("%s.%s = append(%s.%s, %s{%s: k.V, %s: v.V})", w.ci, lf.Access, w.ci, lf.Access, lf.Elem.GoType, kf.Access, vf.Access)
	w.line("%s.%sMeta = append(%s.%sMeta, %sMeta{Self: FieldMeta{Pres: Set}})", w.mi, lf.Name, w.mi, lf.Name, c.ident(eu))
	c.methods = append(c.methods, fmt.Sprintf("func (s *state) %s(%s%sk rt.Opt[string], v rt.Opt[string]) {\n%s}\n\n", addName, keys, sep, w.sb.String()))
	return listPairs{has: hasName, add: addName}, nil
}

// keyedListSink writes the pairs of a stream into the keyed list at the rule's path: a pair whose key is
// already in the list is skipped, as Go's ContainsFunc checks do (apply_presets.go models, experiments).
func (c *compiler) keyedListSink(sc *scope) (pairSink, error) {
	p := sc.this.path
	lp, err := c.keyedListOf(p)
	if err != nil {
		return nil, err
	}
	args := strings.Join(p.keyArgs(), ", ")
	sep := ""
	if args != "" {
		sep = ", "
	}
	return func(k, v val) (string, error) {
		return fmt.Sprintf("if kk := %s; kk.Ok && !s.%s(%s%skk) {\n\ts.%s(%s%skk, %s)\n}\n",
			c.opt(k), lp.has, args, sep, lp.add, args, sep, c.opt(v)), nil
	}, nil
}
