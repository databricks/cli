package engine

import (
	"go.yaml.in/yaml/v4"
)

// nodeMerger merges the values several files wrote for one place into one node (spec §4): maps per
// key, scalars later wins, lists by the class of their field. The flat schema says which a value is.
// A value only one file wrote is the node of that file, shared, so the cost of a merge is the size of
// what overlaps, and nothing is copied.
type nodeMerger struct {
	// target is set for the merge of the selected target into the root: the last value is the target's.
	target bool
	// vals is the stack of the value lists of the fields being merged.
	vals []*yaml.Node
	d    decoder
}

// merge is the merge of the values of one place, in the order of their files, with the type t. class
// and key are those of the field when it is a list.
func (m *nodeMerger) merge(vals []*yaml.Node, t uint32, class uint8, key uint32) *yaml.Node {
	// a null is absent (K2); when every value is one, the first stands for the place
	w := 0
	for _, v := range vals {
		if v = deref(v); !isNull(v) {
			vals[w] = v
			w++
		}
	}
	if w == 0 {
		return vals[0]
	}
	vals = vals[:w]
	last := vals[len(vals)-1]
	if len(vals) == 1 {
		return last
	}
	st := &schemaTypes[t]
	kind := yaml.MappingNode
	switch st.kind {
	case skObj, skMap:
	case skList:
		kind = yaml.SequenceNode
	default:
		return last
	}
	for _, v := range vals {
		if v.Kind != kind {
			// a whole reference among containers: the later value stands
			return last
		}
	}
	switch st.kind {
	case skObj:
		return m.object(vals, st)
	case skMap:
		return m.entries(vals, st)
	default:
		return m.list(vals, st, class, key)
	}
}

// object merges struct mappings field by field: the fields in the order they are first written.
func (m *nodeMerger) object(maps []*yaml.Node, st *schemaType) *yaml.Node {
	// the position is the later file's, as the typed merge keeps it for a struct
	last := maps[len(maps)-1]
	out := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map", Line: last.Line, Column: last.Column}
	for mi, mp := range maps {
	next:
		for i := 0; i+1 < len(mp.Content); i += 2 {
			k := mp.Content[i]
			for j := 0; j < len(out.Content); j += 2 {
				if out.Content[j].Value == k.Value {
					continue next
				}
			}
			f := st.field(k.Value)
			if f == nil {
				continue
			}
			base := len(m.vals)
			for _, other := range maps[mi:] {
				if v := mapValue(other, k.Value); v != nil {
					m.vals = append(m.vals, v)
				}
			}
			if m.target && len(m.vals)-base > 1 && m.zeroIsAbsent(m.vals[len(m.vals)-1], f) {
				m.vals = m.vals[:len(m.vals)-1]
			}
			v := m.merge(m.vals[base:], uint32(f.typ), f.class, f.key)
			m.vals = m.vals[:base]
			out.Content = append(out.Content, k, v)
		}
	}
	return out
}

// zeroIsAbsent is whether the target's value of a field does not count: a zero of an omitempty
// field of a struct without ForceSendFields. Go converts the target to its struct and back before it
// merges it, which loses such a zero, so a target's "" keeps the value of the root while an included
// file's "" replaces it.
func (m *nodeMerger) zeroIsAbsent(v *yaml.Node, f *schemaField) bool {
	if f.flags&sfOmitEmpty == 0 || f.flags&sfForceSend != 0 || v.Kind != yaml.ScalarNode {
		return false
	}
	m.d.check = true
	var fm FieldMeta
	switch schemaTypes[f.typ].kind {
	case skString:
		x, ok := m.d.str(v, &fm)
		return ok && x == ""
	case skBool:
		x, ok := m.d.boolean(v, &fm)
		return ok && !x
	case skInt:
		x, ok := m.d.integer(v, &fm)
		return ok && x == 0
	case skFloat:
		x, ok := m.d.float(v, &fm)
		return ok && x == 0
	default:
		return false
	}
}

// entries merges maps key by key: the keys in the order they are first written. A key one file
// wrote keeps that file's node.
func (m *nodeMerger) entries(maps []*yaml.Node, st *schemaType) *yaml.Node {
	total := 0
	for _, mp := range maps {
		total += len(mp.Content)
	}
	// the position is the first file's, as the typed merge keeps it for a map
	out := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map", Line: maps[0].Line, Column: maps[0].Column}
	out.Content = make([]*yaml.Node, 0, total)
	var index map[string]int
	if total > 64 {
		index = make(map[string]int, total/2)
	}
	// more holds, per key of out, the values of the later files; nil while every key has one value
	var more [][]*yaml.Node
	for _, mp := range maps {
		for i := 0; i+1 < len(mp.Content); i += 2 {
			k, v := mp.Content[i], mp.Content[i+1]
			at := -1
			if index != nil {
				if j, ok := index[k.Value]; ok {
					at = j
				}
			} else {
				for j := 0; j < len(out.Content); j += 2 {
					if out.Content[j].Value == k.Value {
						at = j
						break
					}
				}
			}
			if at < 0 {
				if index != nil {
					index[k.Value] = len(out.Content)
				}
				out.Content = append(out.Content, k, v)
				continue
			}
			if more == nil {
				more = make([][]*yaml.Node, total/2)
			}
			if more[at/2] == nil {
				more[at/2] = append(more[at/2], out.Content[at+1])
			}
			more[at/2] = append(more[at/2], v)
		}
	}
	for i, vals := range more {
		if vals != nil {
			out.Content[2*i+1] = m.merge(vals, st.ref, scAppend, 0)
		}
	}
	return out
}

// list merges lists by their class: appended, appended unless equal to an element that is there, or
// merged with the element of the same key.
func (m *nodeMerger) list(seqs []*yaml.Node, st *schemaType, class uint8, key uint32) *yaml.Node {
	out := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq", Line: seqs[0].Line, Column: seqs[0].Column}
	keyName := ""
	if class == scKeyed {
		keyName = schemaName(key)
	}
	for _, seq := range seqs {
	next:
		for _, el := range seq.Content {
			el = deref(el)
			switch class {
			case scSet:
				for _, have := range out.Content {
					if nodesEqual(have, el) {
						continue next
					}
				}
			case scKeyed:
				k := nodeKeyText(el, keyName)
				for i, have := range out.Content {
					if nodeKeyText(have, keyName) == k {
						out.Content[i] = m.merge([]*yaml.Node{have, el}, st.ref, scAppend, 0)
						continue next
					}
				}
			}
			out.Content = append(out.Content, el)
		}
	}
	return out
}

// mapValue is the value of a key of a mapping, or nil.
func mapValue(n *yaml.Node, key string) *yaml.Node {
	if n == nil || n.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		if n.Content[i].Value == key {
			return n.Content[i+1]
		}
	}
	return nil
}

// nodeKeyText is the key of an element of a keyed list: the text of its key field, "" without one.
func nodeKeyText(el *yaml.Node, key string) string {
	v := mapValue(el, key)
	if v == nil {
		return ""
	}
	if v = deref(v); v.Kind != yaml.ScalarNode {
		return ""
	}
	text, _ := scalarText(v)
	return text
}

// nodesEqual is whether two values are the same: scalars by their text, lists in order, maps by key.
func nodesEqual(a, b *yaml.Node) bool {
	a, b = deref(a), deref(b)
	if a.Kind != b.Kind || len(a.Content) != len(b.Content) {
		return false
	}
	switch a.Kind {
	case yaml.ScalarNode:
		ta, _ := scalarText(a)
		tb, _ := scalarText(b)
		return ta == tb && isNull(a) == isNull(b)
	case yaml.SequenceNode:
		for i := range a.Content {
			if !nodesEqual(a.Content[i], b.Content[i]) {
				return false
			}
		}
	case yaml.MappingNode:
		for i := 0; i+1 < len(a.Content); i += 2 {
			v := mapValue(b, a.Content[i].Value)
			if v == nil || !nodesEqual(a.Content[i+1], v) {
				return false
			}
		}
	default:
		return false
	}
	return true
}
