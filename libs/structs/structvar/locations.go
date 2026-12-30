package structvar

import (
	"fmt"
	"iter"
	"maps"
	"slices"

	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/structs/structpath"
)

// Locations records the source locations of the values of a typed value, as a tree
// that follows the value: one node per map key or sequence index.
//
// Locations is immutable: operations that change it return a new tree that shares
// unchanged subtrees, so copies of a struct holding one can share it safely.
// A nil *Locations is an empty tree.
type Locations struct {
	locs []diag.Location
	// keyLocs are the locations of the map key that names the value.
	keyLocs []diag.Location
	keys    map[string]*Locations
	elems   []*Locations
}

// pathComponent is a key or an index of a path.
type pathComponent struct {
	key   string
	index int
	isKey bool
}

// components returns the keys and indices of p, and false if p has a component that has
// no position in a value, such as the key-value selector tasks[task_key='x']: resolve
// selectors to indices first. Such a path finds no value and changes none.
func components(p *structpath.PathNode) ([]pathComponent, bool) {
	var out []pathComponent
	for _, n := range p.AsSlice() {
		if k, ok := n.StringKey(); ok {
			out = append(out, pathComponent{key: k, isKey: true})
		} else if i, ok := n.Index(); ok {
			out = append(out, pathComponent{index: i})
		} else {
			return nil, false
		}
	}
	return out, true
}

// canonical returns the components of p and p spelled the way references are keyed:
// with [structpath.NewStringKey] for keys, so items['x'] is items.x. It returns an error
// for a path that [components] rejects.
func canonical(p *structpath.PathNode) ([]pathComponent, *structpath.PathNode, error) {
	cs, ok := components(p)
	if !ok {
		return nil, nil, fmt.Errorf("unsupported path %s: resolve key-value selectors to indices first", p)
	}
	same := true
	for _, n := range p.AsSlice() {
		if k, ok := n.StringKey(); ok && n.IsDotString() != structpath.NewStringKey(nil, k).IsDotString() {
			same = false
			break
		}
	}
	if same {
		return cs, p, nil
	}
	var out *structpath.PathNode
	for _, c := range cs {
		out = c.child(out)
	}
	return cs, out, nil
}

func (l *Locations) child(c pathComponent) *Locations {
	if l == nil {
		return nil
	}
	if c.isKey {
		return l.keys[c.key]
	}
	if c.index < 0 || c.index >= len(l.elems) {
		return nil
	}
	return l.elems[c.index]
}

// Key returns the locations of map key or struct field k.
func (l *Locations) Key(k string) *Locations {
	return l.child(pathComponent{key: k, isKey: true})
}

// Index returns the locations of sequence element i.
func (l *Locations) Index(i int) *Locations {
	return l.child(pathComponent{index: i})
}

// KeyItems returns the keys of l that have locations recorded below them, and their trees.
func (l *Locations) KeyItems() iter.Seq2[string, *Locations] {
	return func(yield func(string, *Locations) bool) {
		if l == nil {
			return
		}
		for k, c := range l.keys {
			if c != nil && !yield(k, c) {
				return
			}
		}
	}
}

// Elems returns the sequence indices of l that have locations recorded below them, and
// their trees.
func (l *Locations) Elems() iter.Seq2[int, *Locations] {
	return func(yield func(int, *Locations) bool) {
		if l == nil {
			return
		}
		for i, c := range l.elems {
			if c != nil && !yield(i, c) {
				return
			}
		}
	}
}

// Get returns the locations recorded for the value itself.
func (l *Locations) Get() []diag.Location {
	if l == nil {
		return nil
	}
	return slices.Clone(l.locs)
}

// KeyLocations returns the locations of the map key that names the value, for diagnostics
// about the key being there at all rather than about its value.
func (l *Locations) KeyLocations() []diag.Location {
	if l == nil {
		return nil
	}
	return slices.Clone(l.keyLocs)
}

// Exact returns the locations of the value at path. Values without recorded locations
// (e.g. set by code) have none.
func (l *Locations) Exact(path *structpath.PathNode) []diag.Location {
	p, ok := components(path)
	if !ok {
		return nil
	}
	return l.lookup(p).Get()
}

// HasExact reports whether [Locations.Exact] of path has any, without copying them.
func (l *Locations) HasExact(path *structpath.PathNode) bool {
	p, ok := components(path)
	if !ok {
		return false
	}
	n := l.lookup(p)
	return n != nil && len(n.locs) > 0
}

// Nearest returns the locations of the value at path or, if it has none, of the
// closest ancestor that has some. Use it to point diagnostics at the most specific
// place there is, not to decide where a value was defined.
func (l *Locations) Nearest(path *structpath.PathNode) []diag.Location {
	var nearest []diag.Location
	n := l
	// A path that has a key-value selector gets the locations of the value before it.
	p, _ := components(path)
	for _, c := range p {
		if n == nil {
			break
		}
		if len(n.locs) > 0 {
			nearest = n.locs
		}
		n = n.child(c)
	}
	if n != nil && len(n.locs) > 0 {
		nearest = n.locs
	}
	return slices.Clone(nearest)
}

func (l *Locations) lookup(path []pathComponent) *Locations {
	n := l
	for _, c := range path {
		n = n.child(c)
		if n == nil {
			return nil
		}
	}
	return n
}

// Sub returns the locations of the value at path and below.
func (l *Locations) Sub(path *structpath.PathNode) *Locations {
	p, ok := components(path)
	if !ok {
		return nil
	}
	return l.lookup(p)
}

// With returns a copy of l where the locations of the value at path and below are sub.
func (l *Locations) With(path *structpath.PathNode, sub *Locations) *Locations {
	p, ok := components(path)
	if !ok {
		return l
	}
	// Rewriting the tree clones every ancestor (e.g. the map of all jobs): skip it when
	// nothing changes, e.g. for a resolved reference that keeps its locations.
	if l.lookup(p).isSameLeaf(sub) {
		return l
	}
	return l.with(p, sub)
}

// isSameLeaf reports whether l and o have no values below them and the same locations.
// The key locations of o replace those of l unless it has none.
func (l *Locations) isSameLeaf(o *Locations) bool {
	if l == nil || o == nil {
		return l == o
	}
	return len(l.keys) == 0 && len(l.elems) == 0 && len(o.keys) == 0 && len(o.elems) == 0 && slices.Equal(l.locs, o.locs) &&
		(len(o.keyLocs) == 0 || slices.Equal(l.keyLocs, o.keyLocs))
}

// Batch runs fn, where writes to sv through [StructVar.Assign] change in place the
// nodes of sv.Locations that an earlier write in fn built, instead of copying them. Many
// writes below one map (e.g. a resolved reference in every job) then copy the map once
// and not once per write. In fn, a subtree of sv.Locations may change with later writes:
// don't keep one, e.g. with [Locations.Sub], beyond the write that follows. After fn,
// sv.Locations is immutable again.
func (sv *StructVar) Batch(fn func()) {
	sv.batch = true
	sv.ownedLocs = map[*Locations]struct{}{}
	sv.ownedRoot = nil
	defer func() {
		sv.batch = false
		sv.refKeys = nil
		sv.ownedLocs = nil
		sv.ownedRoot = nil
	}()
	fn()
}

// setLocations sets the locations of the value at path and below to sub, as
// [Locations.With] does. In a [StructVar.Batch], it changes in place the nodes it built
// before: they are held by sv.Locations alone. Once another write replaces
// sv.Locations, its nodes may be shared, and they are copied again.
func (sv *StructVar) setLocations(path *structpath.PathNode, sub *Locations) {
	if sv.ownedLocs == nil {
		sv.Locations = sv.Locations.With(path, sub)
		return
	}
	p, ok := components(path)
	if !ok || sv.Locations.lookup(p).isSameLeaf(sub) {
		return
	}
	if sv.Locations != sv.ownedRoot {
		clear(sv.ownedLocs)
	}
	sv.Locations = sv.withOwned(sv.Locations, p, sub)
	sv.ownedRoot = sv.Locations
}

func (sv *StructVar) withOwned(l *Locations, path []pathComponent, sub *Locations) *Locations {
	if len(path) == 0 {
		return sub
	}
	old := l.child(path[0])
	child := sv.withOwned(old, path[1:], sub)
	if len(path) == 1 {
		child = child.withKeyOf(old, sub)
	}
	out := l
	if _, ok := sv.ownedLocs[l]; !ok || l == nil {
		out = l.clone()
		sv.ownedLocs[out] = struct{}{}
	}
	out.setChild(path[0], child)
	return out
}

func (l *Locations) with(path []pathComponent, sub *Locations) *Locations {
	if len(path) == 0 {
		return sub
	}
	old := l.child(path[0])
	child := old.with(path[1:], sub)
	if len(path) == 1 {
		child = child.withKeyOf(old, sub)
	}
	return l.withChild(path[0], child)
}

// withKeyOf returns l with the key locations of b or, if b has none, of a: a value that
// replaces or is merged with another keeps the key written last.
func (l *Locations) withKeyOf(a, b *Locations) *Locations {
	locs := b.KeyLocations()
	if len(locs) == 0 {
		locs = a.KeyLocations()
	}
	if slices.Equal(locs, l.KeyLocations()) {
		return l
	}
	c := l.clone()
	c.keyLocs = locs
	return c
}

func (l *Locations) clone() *Locations {
	if l == nil {
		return &Locations{}
	}
	c := *l
	c.keys = maps.Clone(l.keys)
	c.elems = slices.Clone(l.elems)
	return &c
}

func (l *Locations) withChild(c pathComponent, child *Locations) *Locations {
	out := l.clone()
	out.setChild(c, child)
	return out
}

// setChild sets the child c of l in place. Only use it on a node the caller owns,
// e.g. one just returned by [Locations.WithLocations], which builds a fresh node.
func (l *Locations) setChild(c pathComponent, child *Locations) {
	if c.isKey {
		if child == nil {
			delete(l.keys, c.key)
			return
		}
		if l.keys == nil {
			l.keys = map[string]*Locations{}
		}
		l.keys[c.key] = child
		return
	}
	if c.index < 0 {
		return
	}
	for len(l.elems) <= c.index {
		l.elems = append(l.elems, nil)
	}
	l.elems[c.index] = child
}

// WithLocations returns a copy of l where the value itself has the locations locs.
func (l *Locations) WithLocations(locs []diag.Location) *Locations {
	c := l.clone()
	c.locs = slices.Clone(locs)
	return c
}

// WithSequence returns a copy of l where the elements of the sequence at path are
// rebuilt from the old ones: new element i has the locations of old elements sources[i]
// merged (see [MergeLocations]). Use it after reordering, merging, splitting or
// dropping sequence elements.
func (l *Locations) WithSequence(path *structpath.PathNode, sources [][]int) *Locations {
	p, ok := components(path)
	if !ok {
		return l
	}
	c, changed := l.lookup(p).rebuiltSequence(sources)
	if !changed {
		return l
	}
	return l.with(p, c)
}

// keepsEveryElement reports whether new element i of sources is old element i alone.
func keepsEveryElement(sources [][]int) bool {
	for i, src := range sources {
		if len(src) != 1 || src[0] != i {
			return false
		}
	}
	return true
}

// rebuiltSequence returns the locations of the sequence l rebuilt from sources (see
// [Locations.WithSequence]), and false if they are those of l: every element stays.
func (l *Locations) rebuiltSequence(sources [][]int) (*Locations, bool) {
	if l == nil {
		return nil, false
	}
	if len(sources) >= len(l.elems) && keepsEveryElement(sources) {
		return l, false
	}
	c := l.clone()
	c.elems = make([]*Locations, len(sources))
	for i, src := range sources {
		var merged *Locations
		for j, k := range src {
			if j == 0 {
				merged = l.Index(k)
				continue
			}
			merged = MergeLocations(merged, l.Index(k))
		}
		c.elems[i] = merged
	}
	return c, true
}

// MergeLocations returns the locations of the value obtained by merging the value
// described by b into the one described by a, like [StructVar.Merge]: maps and
// sequences keep a's locations and accumulate b's, other values take b's and
// accumulate a's. The key takes b's location, as the key written last.
func MergeLocations(a, b *Locations) *Locations {
	switch {
	case a == nil:
		return b
	case b == nil:
		return a
	}
	keyLocs := b.keyLocs
	if len(keyLocs) == 0 {
		keyLocs = a.keyLocs
	}
	isComposite := len(a.keys) > 0 || len(a.elems) > 0 || len(b.keys) > 0 || len(b.elems) > 0
	if !isComposite {
		c := b.WithLocations(concatLocations(b.locs, a.locs))
		c.keyLocs = keyLocs
		return c
	}
	c := a.clone()
	c.locs = concatLocations(a.locs, b.locs)
	c.keyLocs = keyLocs
	for k, bv := range b.keys {
		if c.keys == nil {
			c.keys = map[string]*Locations{}
		}
		c.keys[k] = MergeLocations(a.keys[k], bv)
	}
	c.elems = append(slices.Clone(a.elems), b.elems...)
	return c
}

// withShape returns l with an element slot for every element of each sequence in v, so
// that the locations of a sequence line up with its elements also when code set some of
// them: [MergeLocations] appends the elements of one sequence after the other's slots.
// It returns l itself when no slot is missing.
func withShape(l *Locations, v View) *Locations {
	out := l
	set := func(c pathComponent, child *Locations) {
		if out == l {
			out = l.clone()
		}
		out.setChild(c, child)
	}
	switch v.Kind() {
	case KindSequence:
		i := 0
		for _, e := range v.Sequence() {
			child := l.Index(i)
			if c := withShape(child, e); c != child || i >= elemCount(out) {
				set(pathComponent{index: i}, c)
			}
			i++
		}
	case KindMap:
		for k, e := range v.MapItems() {
			child := l.Key(k)
			if c := withShape(child, e); c != child {
				set(pathComponent{key: k, isKey: true}, c)
			}
		}
	default:
	}
	return out
}

func elemCount(l *Locations) int {
	if l == nil {
		return 0
	}
	return len(l.elems)
}

func concatLocations(a, b []diag.Location) []diag.Location {
	if len(b) == 0 {
		return a
	}
	return append(slices.Clone(a), b...)
}

// Map returns a copy of l where the locations of every value are replaced by fn(path, locations).
func (l *Locations) Map(fn func(path *structpath.PathNode, locs []diag.Location) []diag.Location) *Locations {
	return l.mapLocations(nil, fn)
}

func (l *Locations) mapLocations(path *structpath.PathNode, fn func(*structpath.PathNode, []diag.Location) []diag.Location) *Locations {
	if l == nil {
		return nil
	}
	c := l.clone()
	c.locs = fn(path, slices.Clone(l.locs))
	for k, v := range c.keys {
		c.keys[k] = v.mapLocations(structpath.NewStringKey(path, k), fn)
	}
	for i, v := range c.elems {
		c.elems[i] = v.mapLocations(structpath.NewIndex(path, i), fn)
	}
	return c
}

// child returns the path of this component below prefix.
func (c pathComponent) child(prefix *structpath.PathNode) *structpath.PathNode {
	if c.isKey {
		return structpath.NewStringKey(prefix, c.key)
	}
	return structpath.NewIndex(prefix, c.index)
}
