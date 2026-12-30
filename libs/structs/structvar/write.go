package structvar

import (
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/databricks/cli/libs/structs/structinfo"

	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/structs/structaccess"
	"github.com/databricks/cli/libs/structs/structpath"
)

// The methods in this file change sv.Value (a pointer) and keep sv.Refs and
// sv.Locations in sync. Values along the path are allocated as needed (nil pointers,
// nil maps), and map values are written back, so maps of structs can be changed too.
// Refs is copied on its first change, so the map a StructVar was created with (e.g. one
// a saved copy of the configuration holds) is not changed; later changes are made to
// that copy in place, so a series of writes does not copy it every time.

// Set sets value at path, like setting it in the configuration tree: a zero value
// is kept as explicitly set (it is added to the governing ForceSendFields), and nil makes
// the value absent (it is removed from ForceSendFields), like structaccess.Set. The
// locations recorded for path are kept; references at and below path are dropped.
func (sv *StructVar) Set(path *structpath.PathNode, value any) error {
	cs, path, err := canonical(path)
	if err != nil {
		return err
	}
	scalar := false
	err = update(reflect.ValueOf(sv.Value), cs, func(dst reflect.Value) (bool, error) {
		scalar = isScalarType(dst.Type())
		rv := reflect.ValueOf(value)
		if !rv.IsValid() {
			dst.SetZero()
			return false, nil
		}
		if err := setGoValue(dst, rv); err != nil {
			return false, fmt.Errorf("cannot set %s: %w", path, err)
		}
		return rv.IsZero(), nil
	})
	if err != nil {
		return err
	}
	if value == nil && len(cs) > 0 && cs[len(cs)-1].isKey {
		last := cs[len(cs)-1].key
		err = walkTo(reflect.ValueOf(sv.Value), cs[:len(cs)-1], func(v reflect.Value) error {
			if v = derefAlloc(v); v.Kind() == reflect.Struct {
				removeForceSend(v, structinfo.StructOf(v.Type()), last)
			}
			return nil
		})
		if err != nil {
			return err
		}
	}
	sv.dropRefs(path, scalar)
	// The value keeps its own locations; those of the values it replaced below it are
	// dropped. Rewriting the tree clones every ancestor (e.g. the map of all jobs), so
	// it is skipped when there is nothing to drop.
	cur := sv.Locations.Sub(path)
	switch {
	case cur == nil:
	case value == nil:
		sv.Locations = sv.Locations.With(path, nil)
	case len(cur.keys) > 0 || len(cur.elems) > 0:
		sv.Locations = sv.Locations.With(path, (*Locations)(nil).WithLocations(cur.Get()))
	}
	// Keep a slot for each element the value has, also for an element appended here.
	if _, isIndex := path.Index(); isIndex && path.Parent() != nil {
		path = path.Parent()
	}
	if sub, v := sv.Locations.Sub(path), sv.View().Lookup(path); v.IsValid() {
		if shaped := withShape(sub, v); shaped != sub {
			sv.Locations = sv.Locations.With(path, shaped)
		}
	}
	return nil
}

func setGoValue(dst, src reflect.Value) error {
	for src.Kind() == reflect.Interface || (src.Kind() == reflect.Pointer && dst.Kind() != reflect.Pointer) {
		if src.IsNil() {
			dst.SetZero()
			return nil
		}
		src = src.Elem()
	}
	switch {
	case src.Type().AssignableTo(dst.Type()):
		dst.Set(src)
	case dst.Kind() == reflect.Pointer && src.Type().AssignableTo(dst.Type().Elem()):
		p := reflect.New(dst.Type().Elem())
		p.Elem().Set(src)
		dst.Set(p)
	case src.CanInt() || src.CanUint() || src.CanFloat():
		if !dst.CanInt() && !dst.CanUint() && !dst.CanFloat() {
			return fmt.Errorf("cannot assign %s to %s", src.Type(), dst.Type())
		}
		v, err := structaccess.ConvertNumeric(src, dst.Type())
		if err != nil {
			return err
		}
		dst.Set(v)
	case isScalarKind(src.Kind()) && isScalarKind(dst.Kind()) && src.Type().ConvertibleTo(dst.Type()) && (src.Kind() == reflect.String) == (dst.Kind() == reflect.String):
		dst.Set(src.Convert(dst.Type()))
	default:
		return fmt.Errorf("cannot assign %s to %s", src.Type(), dst.Type())
	}
	return nil
}

func isScalarKind(k reflect.Kind) bool {
	switch k {
	case reflect.String, reflect.Bool, reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Float32, reflect.Float64:
		return true
	default:
		return false
	}
}

// Delete removes the value at path: a map entry or slice element is deleted (the
// elements after it move down, with their locations and references), a struct field is
// zeroed.
func (sv *StructVar) Delete(path *structpath.PathNode) error {
	p, path, err := canonical(path)
	if err != nil {
		return err
	}
	if len(p) == 0 {
		return errors.New("cannot delete the root")
	}
	parent, last := p[:len(p)-1], p[len(p)-1]
	// Deleting below a value that is not there deletes nothing: walking to it must not
	// create the values on the way.
	if !exists(reflect.ValueOf(sv.Value), parent) {
		sv.dropRefs(path, false)
		sv.Locations = sv.Locations.With(path, nil)
		return nil
	}
	shifted := false
	err = walkTo(reflect.ValueOf(sv.Value), parent, func(v reflect.Value) error {
		v = derefAlloc(v)
		if v.Kind() == reflect.Interface && !v.IsNil() {
			// A value held in an interface (e.g. a complex variable default) is changed
			// as a copy and stored back.
			holder := v
			v = reflect.New(holder.Elem().Type()).Elem()
			v.Set(holder.Elem())
			defer holder.Set(v)
			v = derefAlloc(v)
		}
		switch {
		case v.Kind() == reflect.Map && last.isKey:
			if !v.IsNil() {
				v.SetMapIndex(reflect.ValueOf(last.key).Convert(v.Type().Key()), reflect.Value{})
			}
		case v.Kind() == reflect.Slice && !last.isKey:
			if last.index < 0 || last.index >= v.Len() {
				return fmt.Errorf("index %d out of range at %s", last.index, path.Parent())
			}
			n := v.Len()
			sv.dropRefs(path, false)
			sv.Locations = sv.Locations.With(path, nil)
			shifted = true
			// A new backing array, as copies of this StructVar may share the old one.
			rest := reflect.MakeSlice(v.Type(), 0, n-1)
			rest = reflect.AppendSlice(rest, v.Slice(0, last.index))
			v.Set(reflect.AppendSlice(rest, v.Slice(last.index+1, n)))
			for i := last.index + 1; i < n; i++ {
				sv.MoveMetadata(structpath.NewIndex(path.Parent(), i), structpath.NewIndex(path.Parent(), i-1))
			}
			// The sequence is one element shorter: drop the last element's (now moved)
			// locations, so a later merge of the sequence lines up.
			keep := make([][]int, n-1)
			for i := range keep {
				keep[i] = []int{i}
			}
			sv.Locations = sv.Locations.WithSequence(path.Parent(), keep)
		case v.Kind() == reflect.Struct && last.isKey:
			info := structinfo.StructOf(v.Type())
			index, ok := info.Index(last.key)
			if !ok {
				return fmt.Errorf("no field %q at %s", last.key, path.Parent())
			}
			if f := structinfo.FieldByIndex(v, index); f.IsValid() {
				f.SetZero()
			}
			removeForceSend(v, info, last.key)
		default:
			return fmt.Errorf("cannot delete %s", path)
		}
		return nil
	})
	if err != nil {
		return err
	}
	if !shifted {
		sv.dropRefs(path, false)
		sv.Locations = sv.Locations.With(path, nil)
	}
	return nil
}

// MoveMetadata moves the locations and references of the value at from and below it
// to to, replacing those at to. Values are not changed: the caller moves them.
func (sv *StructVar) MoveMetadata(from, to *structpath.PathNode) {
	_, from, errFrom := canonical(from)
	_, to, errTo := canonical(to)
	if errFrom != nil || errTo != nil {
		return
	}
	sv.CopyMetadataAt(from, to)
	sv.Locations = sv.Locations.With(from, nil)
	sv.dropRefs(from, false)
}

// CopyMetadataAt copies the locations and references of the value at from and below
// it to to, replacing those at to. Values are not changed: the caller copies them.
func (sv *StructVar) CopyMetadataAt(from, to *structpath.PathNode) {
	_, from, errFrom := canonical(from)
	_, to, errTo := canonical(to)
	if errFrom != nil || errTo != nil {
		return
	}
	sv.Locations = sv.Locations.With(to, sv.Locations.Sub(from))
	if len(sv.Refs) == 0 {
		return
	}
	fromKey := from.String()
	moved := map[string]string{}
	for k, v := range sv.Refs {
		if isUnder(k, fromKey) {
			if to, ok := rebaseKey(k, from, to); ok {
				moved[to] = v
			}
		}
	}
	sv.dropRefs(to, false)
	if len(moved) > 0 {
		for k, v := range moved {
			sv.addRef(k, v)
		}
	}
}

// CopyMetadata replaces the locations and references of the value at path and below it
// with those in src. Values are not changed: the caller copies them.
func (sv *StructVar) CopyMetadata(src *StructVar, path *structpath.PathNode) {
	_, path, err := canonical(path)
	if err != nil {
		return
	}
	sv.Locations = sv.Locations.With(path, src.Locations.Sub(path))
	if len(sv.Refs) == 0 && len(src.Refs) == 0 {
		return
	}
	prefix := path.String()
	sv.dropRefs(path, false)
	for k, v := range src.Refs {
		if isUnder(k, prefix) {
			sv.addRef(k, v)
		}
	}
}

// SetLocations sets the locations of the value at path and of every value below it,
// including values that have no locations yet (e.g. set in Go code).
func (sv *StructVar) SetLocations(path *structpath.PathNode, locs []diag.Location) {
	x := sv.View().Lookup(path)
	if !x.IsValid() {
		return
	}
	sv.setLocations(path, locationsOf(x, locs))
}

func locationsOf(x View, locs []diag.Location) *Locations {
	out := (*Locations)(nil).WithLocations(locs)
	switch x.Kind() {
	case KindMap:
		for k, c := range x.MapItems() {
			out.setChild(pathComponent{key: k, isKey: true}, locationsOf(c, locs))
		}
	case KindSequence:
		for i, c := range x.Sequence() {
			out.setChild(pathComponent{index: i}, locationsOf(c, locs))
		}
	default:
	}
	return out
}

// UpdateSequence records that the elements of the sequence at path were rebuilt from
// the old ones: new element i comes from old elements sources[i] (see
// [Locations.WithSequence]). References of the old elements move along. Sources that
// keep every element in place (e.g. a list where nothing was expanded) change nothing.
func (sv *StructVar) UpdateSequence(path *structpath.PathNode, sources [][]int) {
	cs, path, err := canonical(path)
	if err != nil {
		return
	}
	if seq, changed := sv.Locations.lookup(cs).rebuiltSequence(sources); changed {
		sv.setLocations(path, seq)
	}
	if len(sv.Refs) == 0 {
		return
	}
	// The references below each old element, by its index.
	prefix := path.String()
	byIndex := map[int][]string{}
	var elemKeys []string
	for _, k := range sv.refKeysUnder(prefix) {
		rest, ok := strings.CutPrefix(k, prefix+"[")
		if !ok {
			continue
		}
		end := strings.IndexByte(rest, ']')
		i, err := strconv.Atoi(rest[:max(end, 0)])
		if end < 0 || err != nil {
			continue
		}
		byIndex[i] = append(byIndex[i], k)
		elemKeys = append(elemKeys, k)
	}
	if len(elemKeys) == 0 {
		return
	}
	moved := map[string]string{}
	for i, src := range sources {
		to := structpath.NewIndex(path, i)
		for _, old := range src {
			from := structpath.NewIndex(path, old)
			for _, k := range byIndex[old] {
				if m, ok := rebaseKey(k, from, to); ok {
					moved[m] = sv.Refs[k]
				}
			}
		}
	}
	if len(moved) == len(elemKeys) && !slices.ContainsFunc(elemKeys, func(k string) bool {
		v, ok := moved[k]
		return !ok || v != sv.Refs[k]
	}) {
		return
	}
	refs := sv.ownedRefs()
	for _, k := range elemKeys {
		delete(refs, k)
	}
	for k, v := range moved {
		sv.addRef(k, v)
	}
}

// rebaseKey returns the refs key k, at or below from, moved to the same place below to.
func rebaseKey(k string, from, to *structpath.PathNode) (string, bool) {
	p, ok := ParseRefKey(k)
	if !ok {
		return "", false
	}
	return structpath.Join(to, p.SkipPrefix(from.Len()).AsSlice()...).String(), true
}

// isUnder reports whether the path string key is prefix or a path below it.
func isUnder(key, prefix string) bool {
	if prefix == "" || key == prefix {
		return true
	}
	if !strings.HasPrefix(key, prefix) {
		return false
	}
	c := key[len(prefix)]
	return c == '.' || c == '['
}

// ownedRefs returns Refs to change in place, copying it first if this StructVar has not
// copied it yet.
func (sv *StructVar) ownedRefs() map[string]string {
	if sv.Refs == nil || reflect.ValueOf(sv.Refs).UnsafePointer() != reflect.ValueOf(sv.owned).UnsafePointer() {
		sv.Refs = maps.Clone(sv.Refs)
		if sv.Refs == nil {
			sv.Refs = map[string]string{}
		}
		sv.owned = sv.Refs
	}
	return sv.Refs
}

// dropRefs removes the references at and below path. A value of a scalar type has none
// below it, so only its own key is looked up instead of every reference.
func (sv *StructVar) dropRefs(path *structpath.PathNode, scalar bool) {
	if len(sv.Refs) == 0 {
		return
	}
	prefix := path.String()
	if scalar {
		if _, ok := sv.Refs[prefix]; ok {
			delete(sv.ownedRefs(), prefix)
		}
		return
	}
	if drop := sv.refKeysUnder(prefix); len(drop) > 0 {
		refs := sv.ownedRefs()
		for _, k := range drop {
			delete(refs, k)
		}
	}
}

// UseSortedRefKeys gives sv the keys of its Refs in order, kept by its owner across
// StructVars (e.g. the bundle configuration), so that finding the references under a
// path does not visit all of them. keys is called at most once, and must return the keys
// Refs has now; sv keeps track of the keys it adds and deletes after.
func (sv *StructVar) UseSortedRefKeys(keys func() []string) {
	sv.sortedRefKeys = keys
}

// replaceRefs replaces Refs with refs, which the index of its keys does not cover.
func (sv *StructVar) replaceRefs(refs map[string]string) {
	sv.Refs = refs
	sv.refKeys = nil
	sv.sortedRefKeys = nil
	sv.addedBeforeIndex = nil
}

// addRef sets the reference of the path string key.
func (sv *StructVar) addRef(key, ref string) {
	refs := sv.ownedRefs()
	if _, ok := refs[key]; !ok {
		switch {
		case sv.refKeys != nil:
			sv.refKeys.added = append(sv.refKeys.added, key)
		case sv.sortedRefKeys != nil:
			sv.addedBeforeIndex = append(sv.addedBeforeIndex, key)
		}
	}
	refs[key] = ref
}

// refKeyIndex holds the keys of the references of a StructVar sorted, so that the keys
// under a path are found without visiting all of them. Keys deleted since are skipped;
// keys added since are kept in added until there are enough of them to sort again.
type refKeyIndex struct {
	sorted []string
	added  []string
}

// refKeysUnder returns the keys of the references at and below the path string prefix.
// In a [StructVar.Batch], it sorts the keys once: dropping or moving the references under
// each of many values, e.g. resolving a reference to a complex variable in every job,
// would visit every reference each time. Outside one, it visits them once.
func (sv *StructVar) refKeysUnder(prefix string) []string {
	refs := sv.Refs
	var out []string
	keep := func(k string) {
		if _, ok := refs[k]; ok && isUnder(k, prefix) {
			out = append(out, k)
		}
	}
	switch {
	case sv.refKeys == nil && sv.sortedRefKeys != nil:
		sv.refKeys = &refKeyIndex{sorted: sv.sortedRefKeys(), added: sv.addedBeforeIndex}
	case sv.refKeys == nil && !sv.batch:
		for k := range refs {
			keep(k)
		}
		return out
	case sv.refKeys == nil || len(sv.refKeys.added) > len(sv.refKeys.sorted)/4+16:
		sv.refKeys = &refKeyIndex{sorted: slices.Sorted(maps.Keys(refs))}
	}
	i, _ := slices.BinarySearch(sv.refKeys.sorted, prefix)
	for _, k := range sv.refKeys.sorted[i:] {
		if !strings.HasPrefix(k, prefix) {
			break
		}
		keep(k)
	}
	for _, k := range sv.refKeys.added {
		keep(k)
	}
	return out
}

// isScalarType reports whether a value of type t holds a scalar, or a pointer to one.
func isScalarType(t reflect.Type) bool {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	return isScalarKind(t.Kind())
}

// SetReference sets the value at path to the reference ref. A string (or interface)
// field holds the reference itself; for other fields the typed value is set to zero,
// like decoding does, and the reference is recorded in Refs.
func (sv *StructVar) SetReference(path *structpath.PathNode, ref string) error {
	cs, path, err := canonical(path)
	if err != nil {
		return err
	}
	isText, scalar := false, false
	err = walkTo(reflect.ValueOf(sv.Value), cs, func(dst reflect.Value) error {
		scalar = isScalarType(dst.Type())
		switch dst.Kind() {
		case reflect.String, reflect.Interface:
			isText = true
		case reflect.Pointer:
			if k := dst.Type().Elem().Kind(); k == reflect.String || k == reflect.Interface {
				// A pointer to a string or interface holds the reference string itself,
				// as when it is decoded; a view does not look below it in Refs.
				isText = true
				return nil
			}
			// The reference is recorded on an allocated zero value, so it is present.
			dst.Set(reflect.New(dst.Type().Elem()))
		default:
			dst.SetZero()
		}
		return nil
	})
	if err != nil {
		return err
	}
	if isText {
		return sv.Set(path, ref)
	}
	locs := sv.Locations.Exact(path)
	sv.dropRefs(path, scalar)
	sv.addRef(path.String(), ref)
	sv.Locations = sv.Locations.With(path, (*Locations)(nil).WithLocations(locs))
	return nil
}

func addForceSend(v reflect.Value, info *structinfo.Struct, k string) {
	index, ok := info.ForceSendIndex(k)
	if !ok {
		return
	}
	fsf := structinfo.GetOrNewFieldByIndex(v, index)
	name := info.Field(k).GolangName
	if slices.Contains(fsf.Interface().([]string), name) {
		return
	}
	fsf.Set(reflect.Append(fsf, reflect.ValueOf(name)))
}

func removeForceSend(v reflect.Value, info *structinfo.Struct, k string) {
	index, ok := info.ForceSendIndex(k)
	if !ok {
		return
	}
	fsf := structinfo.FieldByIndex(v, index)
	if !fsf.IsValid() {
		return
	}
	name := info.Field(k).GolangName
	names := fsf.Interface().([]string)
	if i := slices.Index(names, name); i >= 0 {
		fsf.Set(reflect.ValueOf(slices.Delete(slices.Clone(names), i, i+1)))
	}
}

// derefAlloc follows pointers, allocating nil ones, and returns the value they point to.
func derefAlloc(v reflect.Value) reflect.Value {
	for v.Kind() == reflect.Pointer {
		if v.IsNil() {
			v.Set(reflect.New(v.Type().Elem()))
		}
		v = v.Elem()
	}
	return v
}

// exists reports whether the value at path is there, without creating anything: no nil
// pointer, interface, map or embedded struct on the way, no missing map key and no index
// out of range.
func exists(v reflect.Value, path []pathComponent) bool {
	for _, c := range path {
		for v.Kind() == reflect.Pointer || v.Kind() == reflect.Interface {
			if v.IsNil() {
				return false
			}
			v = v.Elem()
		}
		switch {
		case c.isKey && v.Kind() == reflect.Struct:
			index, ok := structinfo.StructOf(v.Type()).Index(c.key)
			if !ok {
				return false
			}
			v = structinfo.FieldByIndex(v, index)
			if !v.IsValid() {
				return false
			}
		case c.isKey && v.Kind() == reflect.Map:
			if v.IsNil() {
				return false
			}
			v = v.MapIndex(reflect.ValueOf(c.key).Convert(v.Type().Key()))
			if !v.IsValid() {
				return false
			}
		case !c.isKey && v.Kind() == reflect.Slice:
			if c.index < 0 || c.index >= v.Len() {
				return false
			}
			v = v.Index(c.index)
		default:
			return false
		}
	}
	for v.Kind() == reflect.Pointer || v.Kind() == reflect.Interface {
		if v.IsNil() {
			return false
		}
		v = v.Elem()
	}
	return true
}

// walkTo calls fn with the settable value at path.
func walkTo(v reflect.Value, path []pathComponent, fn func(reflect.Value) error) error {
	if len(path) == 0 {
		return fn(v)
	}
	return withDeref(v, func(d reflect.Value) error {
		return updateChild(d, path[0], func(child reflect.Value) (bool, error) {
			return false, walkTo(child, path[1:], fn)
		})
	})
}

// withDeref calls fn with v dereferenced. A nil pointer on the way is allocated for fn
// and stored only if fn succeeds, so a failed write leaves no empty value behind.
func withDeref(v reflect.Value, fn func(reflect.Value) error) error {
	if v.Kind() != reflect.Pointer {
		return fn(v)
	}
	if !v.IsNil() {
		return withDeref(v.Elem(), fn)
	}
	p := reflect.New(v.Type().Elem())
	if err := withDeref(p.Elem(), fn); err != nil {
		return err
	}
	v.Set(p)
	return nil
}

// update calls fn with the settable value at path. If fn reports that it set a zero
// value into a struct field, the field is added to the governing ForceSendFields.
func update(v reflect.Value, path []pathComponent, fn func(reflect.Value) (bool, error)) error {
	if len(path) == 0 {
		if v.Kind() == reflect.Pointer && !v.CanSet() {
			v = v.Elem()
		}
		_, err := fn(v)
		return err
	}
	return walkTo(v, path[:len(path)-1], func(parent reflect.Value) error {
		return withDeref(parent, func(d reflect.Value) error {
			return updateChild(d, path[len(path)-1], fn)
		})
	})
}

// updateChild calls fn with the settable child c of v. Interfaces and map values are
// copied and written back; an index one past the end of a slice appends an element.
func updateChild(v reflect.Value, c pathComponent, fn func(reflect.Value) (bool, error)) error {
	if v.Kind() == reflect.Interface {
		if v.IsNil() {
			return errors.New("cannot index nil value")
		}
		cp := reflect.New(v.Elem().Type()).Elem()
		cp.Set(v.Elem())
		if err := updateChild(derefAlloc(cp), c, fn); err != nil {
			return err
		}
		v.Set(cp)
		return nil
	}

	switch {
	case c.isKey && v.Kind() == reflect.Struct:
		info := structinfo.StructOf(v.Type())
		index, ok := info.Index(c.key)
		if !ok {
			return fmt.Errorf("no field %q", c.key)
		}
		zero, err := fn(structinfo.GetOrNewFieldByIndex(v, index))
		if err != nil {
			return err
		}
		if zero {
			addForceSend(v, info, c.key)
		}
		return nil
	case c.isKey && v.Kind() == reflect.Map:
		// The entry is written back only on success: a failed update changes nothing.
		key := reflect.ValueOf(c.key).Convert(v.Type().Key())
		e := reflect.New(v.Type().Elem()).Elem()
		if !v.IsNil() {
			if old := v.MapIndex(key); old.IsValid() {
				e.Set(old)
			}
		}
		if _, err := fn(e); err != nil {
			return err
		}
		if v.IsNil() {
			v.Set(reflect.MakeMap(v.Type()))
		}
		v.SetMapIndex(key, e)
		return nil
	case !c.isKey && v.Kind() == reflect.Slice:
		if c.index == v.Len() {
			// Appended only on success, like a map entry.
			e := reflect.New(v.Type().Elem()).Elem()
			if _, err := fn(e); err != nil {
				return err
			}
			v.Set(reflect.Append(v, e))
			return nil
		}
		if c.index < 0 || c.index >= v.Len() {
			return fmt.Errorf("index %d out of range", c.index)
		}
		_, err := fn(v.Index(c.index))
		return err
	default:
		return fmt.Errorf("cannot index %s", v.Kind())
	}
}
