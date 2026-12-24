package structvar

import (
	"cmp"
	"maps"
	"reflect"
	"slices"

	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/structs/structpath"
	"go.yaml.in/yaml/v4"
)

// YAMLDocument is a parsed YAML document of File; Node is nil if it is empty.
type YAMLDocument struct {
	File string
	Node *yaml.Node
}

// MergeYAML merges the documents into the value, in order, the way decoding each with
// [DecodeYAMLNode] and merging it with [StructVar.Merge] (from a [View.WrittenAll] view)
// does, and returns the diagnostics of decoding each document, in the same order. A
// value that only one document sets is decoded straight into place: no document is
// decoded into a value of its own. The documents must be valid (see [ValidateYAMLNode]).
//
// Where merging the documents one by one can fail (two values of different kinds at the
// same path), they are merged one by one, so that the error and the configuration it
// leaves are the same.
func (sv *StructVar) MergeYAML(docs []YAMLDocument) ([]diag.Diagnostics, error) {
	m := yamlMerger{docIndex: map[*yamlSource]int{}}
	m.d.asMerged = true
	m.refs = maps.Clone(sv.Refs)
	root := reflect.ValueOf(sv.Value).Elem()
	var parts []mergePart
	for i, doc := range docs {
		if doc.Node == nil {
			continue
		}
		src, err := newYAMLSource(doc.File, doc.Node, nil)
		if err != nil || src.kind() != KindMap {
			return sv.mergeYAMLOneByOne(docs)
		}
		m.docIndex[src] = i
		parts = append(parts, mergePart{src: src})
	}
	plan, ok, err := m.prepare(sv.View().Written(), root.Type(), parts, nil)
	if err != nil || !ok {
		return sv.mergeYAMLOneByOne(docs)
	}
	locs, err := m.apply(root, sv.Locations, plan, nil)
	if err != nil {
		return nil, err
	}
	sv.Refs = m.refs
	sv.Locations = locs
	return m.diagnostics(len(docs)), nil
}

// mergeYAMLOneByOne decodes each document and merges it into the value, stopping at the
// first error.
func (sv *StructVar) mergeYAMLOneByOne(docs []YAMLDocument) ([]diag.Diagnostics, error) {
	out := make([]diag.Diagnostics, len(docs))
	var decoded []*StructVar
	for i, doc := range docs {
		d, diags, err := DecodeYAMLNode(doc.File, doc.Node, reflect.New(reflect.TypeOf(sv.Value).Elem()).Interface(), nil)
		out[i] = diags
		if err != nil {
			return out[:i+1], &DocumentError{Index: i, Err: err}
		}
		decoded = append(decoded, d)
	}
	for _, d := range decoded {
		if err := sv.Merge(nil, d.View().WrittenAll()); err != nil {
			return out, err
		}
	}
	return out, nil
}

// DocumentError is the error of decoding document Index of [StructVar.MergeYAML]; the
// diagnostics returned with it end with that document's.
type DocumentError struct {
	Index int
	Err   error
}

func (e *DocumentError) Error() string { return e.Err.Error() }
func (e *DocumentError) Unwrap() error { return e.Err }

type yamlMerger struct {
	merger
	d decoder

	// docIndex maps the source of each document to its index, to sort the diagnostics.
	docIndex map[*yamlSource]int
}

// mergePart is the value of one document at the path being merged.
type mergePart struct {
	src    source
	keyLoc []diag.Location
}

// mergePlan describes how to merge parts, all mappings, into a value that is a map: it is
// computed first, so that a merge that may fail changes nothing (see [yamlMerger.prepare]).
type mergePlan struct {
	// The locations of the parts, which the value's locations are extended with.
	locs     []diag.Location
	children []mergeChild
}

// mergeChild describes how to merge the parts' values at key into the value's.
type mergeChild struct {
	key string

	// set is the value of the first part, decoded, where the destination has none.
	set  reflect.Value
	setN *dnode

	// merge merges the rest, all mappings, into a map, with the key location of the last.
	merge       *mergePlan
	mergeKeyLoc []diag.Location

	// views are the rest, decoded on their own, to merge one by one.
	views []View
}

// prepare plans merging parts (sources of mappings) into dst, a map value of type t (a
// struct or map type) at path. It reports false if merging one by one may fail.
func (m *yamlMerger) prepare(dst View, t reflect.Type, parts []mergePart, path *structpath.PathNode) (*mergePlan, bool, error) {
	var info *StructInfo
	if t.Kind() == reflect.Struct {
		info = GetStructInfo(t)
	}
	plan := &mergePlan{}
	var keys []string
	byKey := map[string][]mergePart{}
	for _, p := range parts {
		plan.locs = append(plan.locs, p.src.locations()...)
		pairs, err := p.src.pairs()
		if err != nil {
			return nil, false, err
		}
		for _, pair := range pairs {
			if info != nil {
				if _, ok := info.Fields[pair.key]; !ok {
					m.d.unknownField(info, pair, path)
					continue
				}
			}
			if _, ok := byKey[pair.key]; !ok {
				keys = append(keys, pair.key)
			}
			byKey[pair.key] = append(byKey[pair.key], mergePart{src: pair.value, keyLoc: pair.keyLocations()})
		}
	}
	for _, k := range keys {
		var ct reflect.Type
		if info != nil {
			ct = t.FieldByIndex(info.Fields[k]).Type
		} else {
			ct = t.Elem()
		}
		c, ok, err := m.prepareChild(dst.Get(k), t, ct, k, byKey[k], path)
		if err != nil || !ok {
			return nil, ok, err
		}
		plan.children = append(plan.children, c)
	}
	return plan, true, nil
}

// prepareChild plans merging parts into dst, the value at key k (of type ct) of a value
// of type t at path.
func (m *yamlMerger) prepareChild(dst View, t, ct reflect.Type, k string, parts []mergePart, path *structpath.PathNode) (mergeChild, bool, error) {
	c := mergeChild{key: k}
	cp := structpath.NewStringKey(path, k)

	// Where there is no value yet, the first mapping or sequence that decodes is
	// assigned, as merging assigns it. A scalar or null merges into an absent value
	// depending on how its type records it: it is merged as a decoded value below.
	for !dst.IsValid() && len(parts) > 0 && isContainer(parts[0].src) {
		v := reflect.New(ct).Elem()
		n, ok, err := m.d.decode(v, parts[0].src, cp)
		if err != nil {
			return c, false, err
		}
		keyLoc := parts[0].keyLoc
		parts = parts[1:]
		if !ok {
			// Decoding the document on its own drops the value too.
			continue
		}
		n.keyLocs = keyLoc
		c.set, c.setN = v, n
		dst = View{v: v, loc: n.locations(), refs: n.refs(nil, nil), valid: true, written: true}
	}
	if len(parts) == 0 {
		return c, true, nil
	}

	if dst.Kind() == KindMap && isMergeableMap(ct) && allMappings(parts) {
		plan, ok, err := m.prepare(dst, derefType(ct), parts, cp)
		c.merge, c.mergeKeyLoc = plan, parts[len(parts)-1].keyLoc
		return c, ok, err
	}

	// Decode each value as a document holding only it: a value that cannot be decoded
	// is absent, and so is a written zero that the type cannot record.
	var present []View
	if dst.IsValid() {
		present = append(present, dst)
	}
	for _, p := range parts {
		holder := reflect.New(t)
		n, _, err := m.d.decode(holder.Elem(), keyedSource{pair: sourcePair{key: k, keyLoc: firstOf(p.keyLoc), value: p.src}}, path)
		if err != nil {
			return c, false, err
		}
		v := NewView(holder.Interface(), n.refs(nil, nil), n.locations()).WrittenAll().Get(k)
		if !v.IsValid() {
			continue
		}
		c.views = append(c.views, v)
		present = append(present, v)
	}

	return c, pairwiseMergeable(present), nil
}

// pairwiseMergeable reports whether every two of the values can be merged, so that
// merging them one by one, in any order, cannot fail.
func pairwiseMergeable(values []View) bool {
	for i := range values {
		for j := i + 1; j < len(values); j++ {
			if CheckMerge(values[i], values[j]) != nil {
				return false
			}
		}
	}
	return true
}

// apply merges the plan into dst (settable), a map value at path with locations locs,
// and returns its new locations.
func (m *yamlMerger) apply(dst reflect.Value, locs *Locations, plan *mergePlan, path *structpath.PathNode) (*Locations, error) {
	out := locs.WithLocations(concatLocations(locs.Get(), plan.locs))
	v := derefAlloc(dst)
	for _, c := range plan.children {
		comp := pathComponent{key: c.key, isKey: true}
		cp := structpath.NewStringKey(path, c.key)
		if c.set.IsValid() {
			err := updateChild(v, comp, func(child reflect.Value) (bool, error) {
				child.Set(c.set)
				return false, nil
			})
			if err != nil {
				return nil, err
			}
			m.setRefs(c.setN, cp)
			out.setChild(comp, c.setN.locations())
		}
		if c.merge != nil {
			var childLocs *Locations
			err := updateChild(v, comp, func(child reflect.Value) (bool, error) {
				var err error
				childLocs, err = m.apply(child, out.Key(c.key), c.merge, cp)
				return false, err
			})
			if err != nil {
				return nil, err
			}
			out.setChild(comp, childLocs.withKeyOf(out.Key(c.key), &Locations{keyLocs: c.mergeKeyLoc}))
		}
		for _, sc := range c.views {
			// As [merger.merge] merges a key of a map, with the view of the value as it
			// is now.
			parent := View{v: v, loc: out, refs: m.refs, valid: true, written: true}
			if len(m.refs) > 0 {
				parent.path = path.String()
			}
			var childLocs *Locations
			err := updateChild(v, comp, func(child reflect.Value) (bool, error) {
				childView := parent.Get(c.key)
				childView.v = child
				var err error
				childLocs, err = m.merge(child, childView, sc, cp)
				return isZeroScalar(sc) || sc.Kind() == KindNil && isNil(child), err
			})
			if err != nil {
				return nil, err
			}
			out.setChild(comp, childLocs.withKeyOf(out.Key(c.key), sc.loc))
		}
	}
	return out, nil
}

// setRefs replaces the references at path with those of the decoded value n.
func (m *yamlMerger) setRefs(n *dnode, path *structpath.PathNode) {
	if len(m.refs) > 0 {
		delete(m.refs, path.String())
	}
	n.collectRefs(path, func(p *structpath.PathNode, ref string) {
		if m.refs == nil {
			m.refs = map[string]string{}
		}
		m.refs[p.String()] = ref
	})
}

// diagnostics returns the diagnostics of each of n documents in the order decoding the
// document on its own reports them: the order of the positions of their values.
func (m *yamlMerger) diagnostics(n int) []diag.Diagnostics {
	type entry struct {
		doc int
		pos []int
		d   diag.Diagnostic
	}
	var entries []entry
	for i, d := range m.d.diags {
		s := m.d.diagSources[i].(*yamlSource)
		entries = append(entries, entry{doc: m.docIndex[s.root()], pos: s.position(), d: d})
	}
	slices.SortStableFunc(entries, func(a, b entry) int {
		return cmp.Or(cmp.Compare(a.doc, b.doc), slices.Compare(a.pos, b.pos))
	})
	out := make([]diag.Diagnostics, n)
	for _, e := range entries {
		out[e.doc] = append(out[e.doc], e.d)
	}
	return out
}

func isContainer(s source) bool {
	return s.kind() == KindMap || s.kind() == KindSequence
}

func allMappings(parts []mergePart) bool {
	for _, p := range parts {
		if p.src.kind() != KindMap {
			return false
		}
	}
	return true
}

// isMergeableMap reports whether values of type t are maps merged key by key: structs
// (except SDK types held as strings) and maps.
func isMergeableMap(t reflect.Type) bool {
	t = derefType(t)
	return t.Kind() == reflect.Map || t.Kind() == reflect.Struct && !IsSDKNativeType(t)
}

func derefType(t reflect.Type) reflect.Type {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	return t
}

func firstOf(locs []diag.Location) diag.Location {
	if len(locs) == 0 {
		return diag.Location{}
	}
	return locs[0]
}

// keyedSource is a mapping that holds only pair.
type keyedSource struct {
	pair sourcePair
}

func (s keyedSource) kind() Kind                   { return KindMap }
func (s keyedSource) locations() []diag.Location   { return nil }
func (s keyedSource) anchor() bool                 { return false }
func (s keyedSource) scalar() any                  { return nil }
func (s keyedSource) pairs() ([]sourcePair, error) { return []sourcePair{s.pair}, nil }
func (s keyedSource) elems() ([]source, error)     { return nil, nil }
