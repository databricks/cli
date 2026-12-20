package main

import (
	"errors"
	"fmt"
	"strings"

	"github.com/databricks/cli/bundle/spec/dspec"
)

// scalarMap is the accessor pair of one entry of a map of scalars (presets.tags): has and set, taking
// the map's parent through the walker, then the key. A map of scalars has no entry object, so its
// presence is the meta entry of the map (the TagsMeta of the parent's meta, as the decoder writes it).
type scalarMap struct {
	has, set, get string
}

// scalarMapOf is the accessor pair of the map path p, generated once per shape.
func (c *compiler) scalarMapOf(p *ppath) (scalarMap, error) {
	n := len(p.segs)
	mf := p.segs[n-1].field
	if mf.Kind != KMap || mf.Elem == nil || mf.Elem.Ptr || !plainScalar(mf.Elem) {
		return scalarMap{}, errors.New("a map of scalars is written here only")
	}
	parent := &ppath{segs: p.segs[:n-1], unit: p.segs[n-1].owner}
	if len(parent.segs) == 0 {
		return scalarMap{}, errors.New("a map of scalars at the root is not compiled")
	}
	ir := c.lower(parent, false)
	elem := mf.Elem.GoType
	meta := mf.Name + "Meta"
	keys := keyParams(p)
	sep := ""
	if keys != "" {
		sep = ", "
	}
	hasName := c.methodName("entryHas", p)
	if !c.emitted[hasName] {
		c.emitted[hasName] = true
		w := &walker{c: c, fail: "return false"}
		w.walkTo(ir)
		w.line("if !k.Ok {\n\t\treturn false\n\t}")
		w.line("_, ok := %s.%s[k.V]\n\treturn ok && %s.%s[k.V].Pres == Set", w.ci, mf.Access, w.mi, meta)
		c.methods = append(c.methods, fmt.Sprintf("func (s *state) %s(%s%sk rt.Opt[string]) bool {\n%s}\n\n", hasName, keys, sep, w.sb.String()))
	}
	getName := c.methodName("entryGet", p)
	if !c.emitted[getName] {
		c.emitted[getName] = true
		w := &walker{c: c, fail: "return rt.Opt[" + elem + "]{}"}
		w.walkTo(ir)
		w.line("if !k.Ok {\n\t\treturn rt.Opt[%s]{}\n\t}", elem)
		w.line("v, ok := %s.%s[k.V]\n\tif !ok || %s.%s[k.V].Pres != Set {\n\t\treturn rt.Opt[%s]{}\n\t}\n\treturn rt.Some(v)", w.ci, mf.Access, w.mi, meta, elem)
		c.methods = append(c.methods, fmt.Sprintf("func (s *state) %s(%s%sk rt.Opt[string]) rt.Opt[%s] {\n%s}\n\n", getName, keys, sep, elem, w.sb.String()))
	}
	setName := c.methodName("entrySet", p)
	if !c.emitted[setName] {
		c.emitted[setName] = true
		w := &walker{c: c, fail: "return", create: true}
		w.walkTo(ir)
		w.line("if !k.Ok {\n\t\treturn\n\t}")
		w.line("%s", c.touch(p))
		w.line("if %s.%s == nil {\n\t\t%s.%s = map[string]%s{}\n\t}", w.ci, mf.Access, w.ci, mf.Access, elem)
		w.line("if %s.%s == nil {\n\t\t%s.%s = map[string]FieldMeta{}\n\t}", w.mi, meta, w.mi, meta)
		w.line("if !v.Ok {\n\t\tdelete(%s.%s, k.V)\n\t\tdelete(%s.%s, k.V)\n\t\treturn\n\t}", w.ci, mf.Access, w.mi, meta)
		w.line("%s.%s[k.V] = %s(v.V)\n\t%s.%s[k.V] = FieldMeta{Pres: Set}", w.ci, mf.Access, elem, w.mi, meta)
		c.methods = append(c.methods, fmt.Sprintf("func (s *state) %s(%s%sk rt.Opt[string], v rt.Opt[%s]) {\n%s}\n\n", setName, keys, sep, elem, w.sb.String()))
	}
	return scalarMap{has: hasName, set: setName, get: getName}, nil
}

// plainScalar is a scalar a map of scalars holds: a string, bool, int or float, not an object or a list.
func plainScalar(f *Field) bool {
	return f.Kind == KString || f.Kind == KBool || f.Kind == KInt || f.Kind == KFloat
}

// fillScalarMap is a fill of a map of scalars with a literal map: each key that is absent is added
// with its value; a present key keeps its value, as Go's fill does (spec §0 fill). The map is created
// when a key is added.
func (c *compiler) fillScalarMap(sc *scope, ml *dspec.MapLit) (string, error) {
	p := sc.this.path
	sm, err := c.scalarMapOf(p)
	if err != nil {
		return "", err
	}
	var sb strings.Builder
	for i, k := range ml.Keys {
		v, err := c.eval(ml.Vals[i], sc)
		if err != nil {
			return "", err
		}
		args := append(append([]string{}, p.keyArgs()...), "rt.Some("+goLiteral(k)+")")
		fmt.Fprintf(&sb, "if !s.%s(%s) {\n\ts.%s(%s, %s)\n}\n", sm.has, strings.Join(args, ", "), sm.set, strings.Join(args, ", "), c.opt(v))
	}
	return sb.String(), nil
}

// mapPresentOf is the presence accessor of a map path (is_set of a map). A map is set when a file wrote
// it, even as {}, which is its F entry, or when a rule put entries in it: Go's map is non-nil then.
func (c *compiler) mapPresentOf(p *ppath) (string, error) {
	n := len(p.segs)
	mf := p.segs[n-1].field
	if n < 2 {
		return "", errors.New("presence of a map at the root is not compiled")
	}
	name := c.methodName("mapPresent", p)
	if c.emitted[name] {
		return name, nil
	}
	c.emitted[name] = true
	parent := &ppath{segs: p.segs[:n-1], unit: p.segs[n-1].owner}
	w := &walker{c: c, fail: "return false"}
	w.walkTo(c.lower(parent, false))
	idx := c.emitterConst(p.segs[n-1].owner, mf)
	c.methods = append(c.methods, fmt.Sprintf("func (s *state) %s(%s) bool {\n%s\treturn %s.F[%s].Pres == Set || len(%s.%s) > 0\n}\n\n",
		name, keyParams(p), w.sb.String(), w.mi, idx, w.ci, mf.Access))
	return name, nil
}
