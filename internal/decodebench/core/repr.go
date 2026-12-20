package core


// BuildPathMap indexes entries by their rendered path.
func BuildPathMap(r *Result) map[string]*Entry {
	out := make(map[string]*Entry, len(r.Entries))
	paths := make([]string, len(r.Entries))
	for i := range r.Entries {
		e := &r.Entries[i]
		var p string
		if e.Parent >= 0 {
			p = paths[e.Parent]
			if e.Index >= 0 {
				p += "[" + itoa(int(e.Index)) + "]"
			} else {
				p += "." + e.Key
			}
		}
		paths[i] = p
		out[p] = e
	}
	return out
}

func itoa(i int) string {
	if i == 0 {
		return "0"
	}
	var b [20]byte
	n := len(b)
	for i > 0 {
		n--
		b[n] = byte('0' + i%10)
		i /= 10
	}
	return string(b[n:])
}

// Node is a side tree mirroring the value.
type Node struct {
	Entry *Entry
	Keys  map[string]*Node
	Elems []*Node
}

func BuildTree(r *Result) *Node {
	nodes := make([]Node, len(r.Entries))
	for i := range r.Entries {
		e := &r.Entries[i]
		nodes[i].Entry = e
		if e.Parent < 0 {
			continue
		}
		p := &nodes[e.Parent]
		if e.Index >= 0 {
			p.Elems = append(p.Elems, &nodes[i])
		} else {
			if p.Keys == nil {
				p.Keys = map[string]*Node{}
			}
			p.Keys[e.Key] = &nodes[i]
		}
	}
	if len(nodes) == 0 {
		return &Node{}
	}
	return &nodes[0]
}

// Seg is one path component: a key, or an index when Index >= 0.
type Seg struct {
	Key   string
	Index int
}

// EntrySegs returns the path of entry i as segments.
func (r *Result) EntrySegs(i int32) []Seg {
	var out []Seg
	for ; i >= 0 && r.Entries[i].Parent >= 0; i = r.Entries[i].Parent {
		e := &r.Entries[i]
		out = append(out, Seg{Key: e.Key, Index: int(e.Index)})
	}
	for a, b := 0, len(out)-1; a < b; a, b = a+1, b-1 {
		out[a], out[b] = out[b], out[a]
	}
	return out
}

func (n *Node) Lookup(p []Seg) *Entry {
	for _, c := range p {
		if n == nil {
			return nil
		}
		if c.Index < 0 {
			n = n.Keys[c.Key]
		} else {
			i := c.Index
			if i >= len(n.Elems) {
				return nil
			}
			n = n.Elems[i]
		}
	}
	if n == nil {
		return nil
	}
	return n.Entry
}
