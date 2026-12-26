package structvar

import (
	"fmt"
	"maps"
	"reflect"
	"slices"

	"github.com/databricks/cli/libs/structs/structpath"
)

// Merge merges the values present in src into the value at path, like merge.Merge:
// maps are merged recursively, sequences are concatenated, primitive values are
// replaced, and a nil value on either side yields the other one. Which written zeros
// are present, and so replace the value they are merged into, is up to the view: src
// is taken as at least [View.Written], where a zero of an omitempty field that
// ForceSendFields cannot record (`branch: ""` of bundle.git) is absent and keeps the
// value it is merged over, as main does for target overrides. Pass a
// [View.WrittenAll] view to merge such zeros too, as main does for included files.
// Locations accumulate like merge.Merge accumulates them. A failed merge changes nothing:
// a value src holds that the destination type cannot (an unknown key, a string for an
// integer) is an error, found before anything is merged.
func (sv *StructVar) Merge(path *structpath.PathNode, src View) error {
	return sv.merge(path, src, merger{refs: maps.Clone(sv.Refs)}, nil)
}

// MergeOwned merges all of src, a value of the same type as sv's that is not used
// afterwards, into sv: a value that src has where sv has none or a nil one is moved into
// sv rather than decoded again. For src decoded with [DecodeYAMLNodeToMerge] it is the same as
// [StructVar.Merge] of its [View.WrittenAll] view; with [DecodeYAMLNode], a moved value
// keeps the locations of written nulls that the view leaves out.
func (sv *StructVar) MergeOwned(src *StructVar) error {
	return sv.merge(nil, src.View().WrittenAll(), merger{refs: maps.Clone(sv.Refs), move: true}, src.Refs)
}

func (sv *StructVar) merge(path *structpath.PathNode, src View, m merger, srcRefs map[string]string) error {
	// Merging nothing changes nothing.
	if !src.IsValid() {
		return nil
	}
	cs, path, err := canonical(path)
	if err != nil {
		return err
	}
	// A written zero replaces the value it is merged into (see [View.Written]).
	src = src.Written()
	dstView := sv.View().Written().Lookup(path)
	if err := CheckMerge(dstView, src); err != nil {
		return err
	}
	if err := checkDecodes(typeAt(reflect.TypeOf(sv.Value), cs), src, path); err != nil {
		return err
	}

	var locs *Locations
	err = update(reflect.ValueOf(sv.Value), cs, func(dst reflect.Value) (bool, error) {
		dstView.v = dst
		var err error
		locs, err = m.merge(dst, dstView, src, path)
		return isZeroScalar(src), err
	})
	if err != nil {
		return err
	}
	m.moveRefs(srcRefs)
	sv.Refs = m.refs
	sv.Locations = sv.Locations.With(path, locs)
	return nil
}

// moveRefs copies the references of src below the values the merge moved.
func (m *merger) moveRefs(srcRefs map[string]string) {
	if len(m.moved) == 0 || len(srcRefs) == 0 {
		return
	}
	if m.refs == nil {
		m.refs = map[string]string{}
	}
	if _, ok := m.moved[""]; ok {
		// The whole value was moved.
		maps.Copy(m.refs, srcRefs)
		return
	}
	for k, ref := range srcRefs {
		p, ok := ParseRefKey(k)
		if !ok {
			continue
		}
		for q := p; q != nil; q = q.Parent() {
			if _, ok := m.moved[q.String()]; ok {
				m.refs[k] = ref
				break
			}
		}
	}
}

// checkDecodes returns an error if src holds a value that a value of type t cannot,
// which decoding would drop with a warning. A source of type t holds none.
func checkDecodes(t reflect.Type, src View, path *structpath.PathNode) error {
	if t == nil || t.Kind() == reflect.Interface {
		return nil
	}
	if st := src.Reflect().Type(); st == t || st.Kind() == reflect.Pointer && st.Elem() == t {
		return nil
	}
	var d decoder
	if _, _, err := d.decode(reflect.New(t).Elem(), viewSource{src}, path); err != nil {
		return err
	}
	if len(d.diags) > 0 {
		w := d.diags[0]
		return fmt.Errorf("cannot merge at %s: %s", w.Paths[0], w.Summary)
	}
	return nil
}

// typeAt returns the type of the value at path in values of type t, or nil if a value
// on the way is held in an interface.
func typeAt(t reflect.Type, path []pathComponent) reflect.Type {
	for _, c := range path {
		for t.Kind() == reflect.Pointer {
			t = t.Elem()
		}
		switch {
		case c.isKey && t.Kind() == reflect.Struct:
			index, ok := GetStructInfo(t).Fields[c.key]
			if !ok {
				return nil
			}
			t = t.FieldByIndex(index).Type
		case c.isKey && t.Kind() == reflect.Map, !c.isKey && t.Kind() == reflect.Slice:
			t = t.Elem()
		default:
			return nil
		}
	}
	return t
}

// isZeroScalar reports whether src is a present zero scalar, which must be kept as an
// explicitly set value.
func isZeroScalar(src View) bool {
	k := src.Kind()
	return k != KindNil && k != KindMap && k != KindSequence && src.isZero()
}

// isEmptyStruct reports whether v is a struct value without present fields, such as
// `git:` written as null. Merged into a value that is not a map (a reference to the whole
// struct), it is nil to merge.Merge, which keeps the reference.
func isEmptyStruct(v View) bool {
	if rv, _ := v.deref(); rv.Kind() != reflect.Struct || v.Kind() != KindMap {
		return false
	}
	for range v.MapItems() {
		return false
	}
	return true
}

// isNil reports whether v is a nil pointer, map, slice or interface.
func isNil(v reflect.Value) bool {
	switch v.Kind() {
	case reflect.Pointer, reflect.Map, reflect.Slice, reflect.Interface:
		return v.IsNil()
	default:
		return false
	}
}

// CheckMerge returns the error [StructVar.Merge] would return for merging src into dst.
func CheckMerge(dst, src View) error {
	ak, bk := dst.Kind(), src.Kind()
	if ak == KindInvalid || ak == KindNil || bk == KindInvalid || bk == KindNil {
		return nil
	}
	if ak != KindMap && isEmptyStruct(src) {
		return nil
	}
	switch ak {
	case KindMap:
		if bk != KindMap {
			return fmt.Errorf("cannot merge map with %s", bk)
		}
		for k, sc := range src.MapItems() {
			if err := CheckMerge(dst.Get(k), sc); err != nil {
				return err
			}
		}
		return nil
	case KindSequence:
		if bk != KindSequence {
			return fmt.Errorf("cannot merge sequence with %s", bk)
		}
		return nil
	default:
		if ak != bk {
			return fmt.Errorf("cannot merge %s with %s", ak, bk)
		}
		return nil
	}
}

type merger struct {
	// refs is a copy of the references, owned by the merge.
	refs map[string]string

	// move moves a source value whose destination is absent or nil instead of decoding it,
	// for a source that is not used after the merge and is merged at its own path;
	// moved holds the paths of the moved values.
	move  bool
	moved map[string]struct{}
}

// assign sets dst to src (see [StructVar.Assign]) and returns its locations.
func (m *merger) assign(dst reflect.Value, src View, path *structpath.PathNode) (*Locations, error) {
	var d decoder
	n, ok, err := d.decode(dst, viewSource{src}, path)
	if err != nil {
		return nil, err
	}
	if !ok {
		dst.SetZero()
	}
	// m.refs is the merge's own copy: change it in place rather than copying it for
	// every merged value. A merge assigns only where the destination is absent, nil, a
	// scalar or a reference (it recurses into maps and sequences), so the only reference
	// it replaces is the one at path.
	if len(m.refs) > 0 {
		delete(m.refs, path.String())
	}
	n.collectRefs(path, func(p *structpath.PathNode, ref string) {
		if m.refs == nil {
			m.refs = map[string]string{}
		}
		m.refs[p.String()] = ref
	})
	return n.locations(), nil
}

// movable returns the value of src to move into dst: src's own value, or the one it
// points to, if it has dst's type.
func (m *merger) movable(dst reflect.Value, src View) (reflect.Value, bool) {
	if !m.move {
		return reflect.Value{}, false
	}
	v := src.v
	if v.Type() != dst.Type() && v.Kind() == reflect.Pointer && !v.IsNil() {
		v = v.Elem()
	}
	return v, v.Type() == dst.Type()
}

// moveValue sets dst to v, the value of src, and returns its locations.
func (m *merger) moveValue(dst, v reflect.Value, src View, path *structpath.PathNode) *Locations {
	dst.Set(v)
	key := path.String()
	delete(m.refs, key)
	if m.moved == nil {
		m.moved = map[string]struct{}{}
	}
	m.moved[key] = struct{}{}
	return src.loc
}

// merge merges src into dst (settable; dstView is its view, invalid if absent).
func (m *merger) merge(dst reflect.Value, dstView, src View, path *structpath.PathNode) (*Locations, error) {
	ak, bk := dstView.Kind(), src.Kind()
	switch {
	case bk == KindInvalid:
		return dstView.loc, nil
	case ak == KindInvalid:
		if v, ok := m.movable(dst, src); ok {
			return m.moveValue(dst, v, src, path), nil
		}
		return m.assign(dst, src, path)
	case ak == KindNil:
		if v, ok := m.movable(dst, src); ok {
			return m.moveValue(dst, v, src, path).WithLocations(concatLocations(src.loc.Get(), dstView.loc.Get())), nil
		}
		locs, err := m.assign(dst, src, path)
		return locs.WithLocations(concatLocations(src.loc.Get(), dstView.loc.Get())), err
	case bk == KindNil, ak != KindMap && isEmptyStruct(src):
		return dstView.loc.WithLocations(concatLocations(dstView.loc.Get(), src.loc.Get())), nil
	}

	switch ak {
	case KindMap:
		out := dstView.loc.WithLocations(concatLocations(dstView.loc.Get(), src.loc.Get()))
		v := derefAlloc(dst)
		for k, sc := range src.MapItems() {
			c := pathComponent{key: k, isKey: true}
			cp := structpath.NewStringKey(path, k)
			var locs *Locations
			err := updateChild(v, c, func(child reflect.Value) (bool, error) {
				childView := dstView.Get(k)
				childView.v = child
				var err error
				locs, err = m.merge(child, childView, sc, cp)
				// A zero scalar, or a null that left the field empty, was written
				// explicitly and must stay set.
				return isZeroScalar(sc) || sc.Kind() == KindNil && isNil(child), err
			})
			if err != nil {
				return nil, err
			}
			out.setChild(c, locs.withKeyOf(dstView.loc.Key(k), sc.loc))
		}
		return out, nil
	case KindSequence:
		out := dstView.loc.WithLocations(concatLocations(dstView.loc.Get(), src.loc.Get()))
		v := derefAlloc(dst)
		holder := v
		if v.Kind() == reflect.Interface {
			// A sequence held in an interface (e.g. a complex variable default) is
			// appended to as a copy and stored back.
			v = reflect.New(holder.Elem().Type()).Elem()
			v.Set(holder.Elem())
		}
		for _, sc := range src.Sequence() {
			i := v.Len()
			e := reflect.New(v.Type().Elem()).Elem()
			locs, err := m.assign(e, sc, structpath.NewIndex(path, i))
			if err != nil {
				return nil, err
			}
			v.Set(reflect.Append(v, e))
			out.setChild(pathComponent{index: i}, locs)
		}
		if holder.Kind() == reflect.Interface {
			holder.Set(v)
		}
		return out, nil
	default:
		locs, err := m.assign(dst, src, path)
		return locs.WithLocations(concatLocations(src.loc.Get(), dstView.loc.Get())), err
	}
}

// MergeElementsByKey merges the elements of the sequence at path that have the same
// key, like merge.ElementsByKey: elements are merged into the first one with the same
// key (in order), the key field of every element is set to its key, and the keys are
// sorted if sortKeys is set. An empty key set in an omitempty field of a struct without
// ForceSendFields stays unset; in a field without omitempty it is set.
func (sv *StructVar) MergeElementsByKey(path *structpath.PathNode, keyField string, keyFn func(View) string, sortKeys bool) error {
	seq := sv.View().Written().Lookup(path)
	if seq.Kind() != KindSequence {
		return nil
	}

	var keys []string
	groups := map[string][]int{}
	for i, e := range seq.Sequence() {
		k := keyFn(e.Get(keyField))
		if _, ok := groups[k]; !ok {
			keys = append(keys, k)
		}
		groups[k] = append(groups[k], i)
	}
	if len(keys) == 0 {
		return nil
	}
	if sortKeys {
		slices.Sort(keys)
	}

	// Build the merged sequence separately: the first element of each group is
	// assigned, the others are merged into it.
	sliceType := seq.Reflect().Type()
	for sliceType.Kind() == reflect.Pointer {
		sliceType = sliceType.Elem()
	}
	tmp := &StructVar{Value: reflect.New(sliceType).Interface()}
	for i, k := range keys {
		elem := structpath.NewIndex(nil, i)
		for j, idx := range groups[k] {
			var err error
			if j == 0 {
				_, err = tmp.Assign(elem, seq.Index(idx))
			} else {
				err = tmp.Merge(elem, seq.Index(idx))
			}
			if err != nil {
				return err
			}
		}
		// The key field holds the key (e.g. a normalized one), keeping its location.
		keyPath := structpath.NewStringKey(elem, keyField)
		if err := tmp.Set(keyPath, k); err != nil {
			return err
		}
		// An empty key in a field without omitempty of a struct without ForceSendFields
		// (the name of a job parameter) is sent, so it is set like a written zero: it
		// takes the location of its element.
		if !tmp.View().Written().Lookup(keyPath).IsValid() {
			tmp.Locations = tmp.Locations.With(keyPath, (*Locations)(nil).WithLocations(tmp.Locations.Exact(elem)))
		}
	}
	tmp.Locations = tmp.Locations.WithLocations(seq.loc.Get())
	_, err := sv.Assign(path, tmp.View())
	return err
}
