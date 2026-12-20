package engine

import (
	"errors"
	"fmt"

	"github.com/databricks/cli/libs/diag"
	"go.yaml.in/yaml/v4"
)

// The node load (LoadNodesAt) keeps the files as YAML nodes until they are merged, and decodes the
// merged tree once. This file is its per-file pass: it walks one file against the flat schema, reports
// what the decoder would report for the file (unknown field, wrong kind, null scalar, duplicate key),
// and removes from the tree what the decoder would drop, so the merge sees only values that count.
// What is written (a zero, a null, an empty block) stays a fact of the node.

// A node of a merged tree carries the index of its file in the high bits of its line: a yaml.Node
// has no field for it. With a 32-bit int that leaves 127 files of 16 million lines.
const (
	fileShift = 24
	lineMask  = 1<<fileShift - 1
)

// nodeChecker checks one file. It is a decoder that stores nothing: the scalar helpers give the
// warnings and the verdict.
type nodeChecker struct {
	decoder
	// seen is the index of the keys of a large mapping, reused from one mapping to the next.
	seen map[string]int
	err  error
}

// stamp writes the file of the checker into the line of n, once.
func (c *nodeChecker) stamp(n *yaml.Node) {
	if n.Line>>fileShift == 0 {
		n.Line |= int(c.file) << fileShift
	}
}

// checkFile checks the document of a file in place. The error is one the old loader ends the load
// with (spec L2).
func checkFile(meta *Meta, file int32, doc *yaml.Node) (diag.Diagnostics, error) {
	c := &nodeChecker{decoder: decoder{meta: meta, file: file, packed: true, check: true}}
	if len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		return nil, nil
	}
	root := doc.Content[0]
	c.stamp(root)
	c.mapping(root)
	c.fields(root, schemaRoot)
	return c.diags, c.err
}

// value checks the value in slot against the type t. ok is whether the decoder stores a value for
// it, present whether it records the value as written (a null, or a reference in a field of another
// type, is written and not stored).
func (c *nodeChecker) value(slot **yaml.Node, t uint32) (ok, present bool) {
	n := *slot
	if n.Kind == yaml.AliasNode && n.Alias != nil {
		// An alias gets its own copy: the tree is edited in place, and the two places may have
		// different types.
		n = copyTree(n.Alias)
		*slot = n
	}
	c.stamp(n)
	st := &schemaTypes[t]
	var fm FieldMeta
	switch st.kind {
	case skString:
		_, ok = c.str(n, &fm)
	case skBool:
		_, ok = c.boolean(n, &fm)
	case skInt:
		_, ok = c.integer(n, &fm)
	case skFloat:
		_, ok = c.float(n, &fm)
	case skAny:
		return !isNull(n), true
	case skObj:
		if ok, present = c.container(n, yaml.MappingNode, "map"); ok {
			c.mapping(n)
			c.fields(n, t)
		}
		return ok, present
	case skMap:
		if ok, present = c.container(n, yaml.MappingNode, "map"); ok {
			c.mapping(n)
			c.entries(n, st)
		}
		return ok, present
	case skList:
		if ok, present = c.container(n, yaml.SequenceNode, "sequence"); ok {
			c.items(n, st.ref)
		}
		return ok, present
	}
	return ok, fm.Pres != Absent
}

// container is decoder.object and decoder.sequence without their results: a null or a whole
// reference is written and not stored, any other kind is a warning.
func (c *nodeChecker) container(n *yaml.Node, kind yaml.Kind, name string) (ok, present bool) {
	switch {
	case n.Kind == kind:
		return true, true
	case n.Kind == yaml.ScalarNode && n.ShortTag() == "!!null":
		return false, true
	case n.Kind == yaml.ScalarNode && n.ShortTag() == "!!str" && isPureRef(n.Value):
		return false, true
	}
	c.mismatch(n, name)
	return false, false
}

// fields checks the fields of a struct mapping and removes the ones the decoder drops.
func (c *nodeChecker) fields(n *yaml.Node, t uint32) {
	st := &schemaTypes[t]
	w := 0
	for i := 0; i+1 < len(n.Content); i += 2 {
		k := n.Content[i]
		c.stamp(k)
		f := st.field(k.Value)
		if f == nil {
			// A key that only holds anchors for other values to use is not a field (Go
			// libs/dyn/convert/normalize.go isAnchorContainer).
			if !isAnchorContainer(n.Content[i+1]) {
				c.unknown(k)
			}
			continue
		}
		c.pushKey(k.Value)
		_, present := c.value(&n.Content[i+1], uint32(f.typ))
		c.pop()
		if present {
			n.Content[w], n.Content[w+1] = k, n.Content[i+1]
			w += 2
		}
	}
	n.Content = n.Content[:w]
}

// entries checks the entries of a map.
func (c *nodeChecker) entries(n *yaml.Node, st *schemaType) {
	elem := &schemaTypes[st.ref]
	w := 0
	for i := 0; i+1 < len(n.Content); i += 2 {
		k := n.Content[i]
		c.stamp(k)
		var keep bool
		switch {
		case st.flags&stShorthand != 0:
			// the entry is checked as the decoder reads it, and kept as written: only its merge
			// key and its repeated keys are settled, which the shorthand rule must not see
			c.pushKey(k.Value)
			if a := n.Content[i+1]; a.Kind == yaml.AliasNode && a.Alias != nil {
				n.Content[i+1] = copyTree(a.Alias)
			}
			if n.Content[i+1].Kind == yaml.MappingNode {
				c.mapping(n.Content[i+1])
			}
			v := shorthandTargetVariable(n.Content[i+1])
			_, keep = c.value(&v, st.ref)
			c.pop()
		case st.flags&stNullEntry != 0 && isNull(n.Content[i+1]):
			keep = true
		default:
			c.pushKey(k.Value)
			ok, present := c.value(&n.Content[i+1], st.ref)
			c.pop()
			// a map of lists or of maps keeps the entries it stores; the others keep a null too
			keep = present
			if elem.kind == skList || elem.kind == skMap {
				keep = ok
			}
		}
		if keep {
			n.Content[w], n.Content[w+1] = k, n.Content[i+1]
			w += 2
		}
	}
	n.Content = n.Content[:w]
}

// items checks the elements of a list: the decoder keeps the ones it stores, and numbers them as kept.
func (c *nodeChecker) items(n *yaml.Node, elem uint32) {
	w := 0
	for i := range n.Content {
		c.pushIndex(w)
		ok, _ := c.value(&n.Content[i], elem)
		c.pop()
		if ok {
			n.Content[w] = n.Content[i]
			w++
		}
	}
	n.Content = n.Content[:w]
}

// mapping makes a mapping node plain before its entries are read: a merge key is replaced by the
// entries it brings, and of a key written twice the last value is kept, with the old loader's warning
// (libs/dyn/yamlloader/loader.go loadMapping, duplicates.go).
func (c *nodeChecker) mapping(n *yaml.Node) {
	plain := true
	for i := 0; i+1 < len(n.Content); i += 2 {
		k := n.Content[i]
		if k.Kind != yaml.ScalarNode {
			c.fail(n, "key is not a scalar")
			return
		}
		switch tag := k.ShortTag(); tag {
		case "!!str", "!!null":
		case "!!merge":
			plain = false
		default:
			c.fail(n, "invalid key tag: "+tag)
			return
		}
	}
	if !plain {
		n.Content = c.withMerged(n)
	}
	if c.err != nil || len(n.Content) < 4 {
		return
	}
	if len(n.Content) > 32 {
		c.dedupeLarge(n)
		return
	}
	for i := 2; i+1 < len(n.Content); i += 2 {
		for j := 0; j < i; j += 2 {
			if n.Content[j].Value == n.Content[i].Value {
				c.dedupe(n)
				return
			}
		}
	}
}

// dedupe keeps the last value of every key of a small mapping, at the place of the first.
func (c *nodeChecker) dedupe(n *yaml.Node) {
	w := 0
	for i := 0; i+1 < len(n.Content); i += 2 {
		k, v := n.Content[i], n.Content[i+1]
		first := -1
		for j := 0; j < w; j += 2 {
			if n.Content[j].Value == k.Value {
				first = j
				break
			}
		}
		if first < 0 {
			n.Content[w], n.Content[w+1] = k, v
			w += 2
			continue
		}
		c.duplicateKey(k, n.Content[first])
		n.Content[first+1] = v
	}
	n.Content = n.Content[:w]
}

// dedupeLarge is dedupe with an index of the keys.
func (c *nodeChecker) dedupeLarge(n *yaml.Node) {
	if c.seen == nil {
		c.seen = map[string]int{}
	}
	clear(c.seen)
	w := 0
	for i := 0; i+1 < len(n.Content); i += 2 {
		k, v := n.Content[i], n.Content[i+1]
		first, dup := c.seen[k.Value]
		if !dup {
			c.seen[k.Value] = w
			n.Content[w], n.Content[w+1] = k, v
			w += 2
			continue
		}
		c.duplicateKey(k, n.Content[first])
		n.Content[first+1] = v
	}
	n.Content = n.Content[:w]
}

// duplicateKey is the old loader's warning for a key written again, at the later key.
func (c *nodeChecker) duplicateKey(k, first *yaml.Node) {
	c.stamp(k)
	c.pushKey(k.Value)
	c.warn(k, fmt.Sprintf("duplicate key %q (first defined at line %d, column %d); the last value is used", k.Value, first.Line&lineMask, first.Column))
	c.pop()
}

// withMerged is the content of a mapping with its merge key replaced: the entries of the merged
// mappings in their order, then the mapping's own, a later value of a key taking the place of an
// earlier one.
func (c *nodeChecker) withMerged(n *yaml.Node) []*yaml.Node {
	var merge *yaml.Node
	for i := 0; i+1 < len(n.Content); i += 2 {
		if n.Content[i].ShortTag() != "!!merge" {
			continue
		}
		if merge != nil {
			if c.err == nil {
				c.err = errors.New("duplicate YAML merge key ('<<') is not allowed; to merge multiple maps, use a sequence: '<<: [*anchor1, *anchor2]'")
			}
			return n.Content
		}
		merge = n.Content[i+1]
	}
	sources := []*yaml.Node{merge}
	if merge.Kind == yaml.SequenceNode {
		sources = merge.Content
	}
	var out []*yaml.Node
	for _, src := range sources {
		src = deref(src)
		if src.Kind != yaml.MappingNode {
			c.fail(merge, "map merge requires map or sequence of maps as the value")
			return n.Content
		}
		// the merged mapping is copied: its values are checked here against the types of this place
		m := copyTree(src)
		c.mapping(m)
		out = putAll(out, m.Content)
	}
	own := make([]*yaml.Node, 0, len(n.Content))
	for i := 0; i+1 < len(n.Content); i += 2 {
		if n.Content[i].ShortTag() != "!!merge" {
			own = append(own, n.Content[i], n.Content[i+1])
		}
	}
	return putAll(out, own)
}

// putAll adds the entries of a mapping to out: a key that is there takes the new value.
func putAll(out, entries []*yaml.Node) []*yaml.Node {
next:
	for i := 0; i+1 < len(entries); i += 2 {
		for j := 0; j+1 < len(out); j += 2 {
			if out[j].Value == entries[i].Value {
				out[j+1] = entries[i+1]
				continue next
			}
		}
		out = append(out, entries[i], entries[i+1])
	}
	return out
}

// fail records an error of the loader, with its text for a value at n (libs/dyn/yamlloader): the
// load ends with it.
func (c *nodeChecker) fail(n *yaml.Node, text string) {
	if c.err == nil {
		c.stamp(n)
		loc := c.location(n)
		c.err = fmt.Errorf("failed to load %s: yaml (%s:%d:%d): %s", loc.File, loc.File, loc.Line, loc.Column, text)
	}
}

// copyTree copies a node and what is under it, aliases followed. The loader has refused an alias
// that reaches itself, so the copy ends.
func copyTree(n *yaml.Node) *yaml.Node {
	n = deref(n)
	out := *n
	out.Anchor = ""
	if len(n.Content) > 0 {
		out.Content = make([]*yaml.Node, len(n.Content))
		for i, ch := range n.Content {
			out.Content[i] = copyTree(ch)
		}
	}
	return &out
}

// isAnchorContainer is whether a value is an anchor, or a list or a map made only of them.
func isAnchorContainer(n *yaml.Node) bool {
	if n.Anchor != "" {
		return true
	}
	if n.Kind != yaml.SequenceNode && n.Kind != yaml.MappingNode || len(n.Content) == 0 {
		return false
	}
	step := 1
	if n.Kind == yaml.MappingNode {
		step = 2
	}
	for i := step - 1; i < len(n.Content); i += step {
		if !isAnchorContainer(n.Content[i]) {
			return false
		}
	}
	return true
}
