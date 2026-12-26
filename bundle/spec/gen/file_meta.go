package main

import (
	"errors"
	"fmt"
)

// fieldMetaOf is the accessor of the meta of a scalar path: where its value was written. A path that is
// not in the tree has the zero meta, which file_of reads as the root file.
func (c *compiler) fieldMetaOf(p *ppath) (string, error) {
	name := c.methodName("meta", p)
	if c.emitted[name] {
		return name, nil
	}
	c.emitted[name] = true
	ir := c.lower(p, false)
	w := &walker{c: c, fail: "return FieldMeta{}"}
	leaf := w.walkTo(ir)
	if w.elem != nil {
		c.methods = append(c.methods, fmt.Sprintf("func (s *state) %s(%s) FieldMeta {\n%s\t_ = %s\n\treturn %s\n}\n\n", name, keyParams(p), w.sb.String(), w.ci, w.elem.meta()))
		return name, nil
	}
	if leaf == nil {
		return "", errors.New("the meta of an object path is not a scalar's")
	}
	idx := c.emitterConst(lastOwner(ir), leaf)
	c.methods = append(c.methods, fmt.Sprintf("func (s *state) %s(%s) FieldMeta {\n%s\t_ = %s\n\treturn %s.F[%s]\n}\n\n", name, keyParams(p), w.sb.String(), w.ci, w.mi, idx))
	return name, nil
}
