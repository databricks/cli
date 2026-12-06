package bitmap

import (
	"reflect"
	"slices"

	"github.com/databricks/cli/libs/structs/structvar"
)

// MarkChanges sets the bits of what after holds that before does not: fields
// before lacks, values that differ, and the fields on the way to them. Both are
// rooted at the configuration root. A list element equal to any element of
// before is unchanged wherever it moved; a changed one is compared with the
// element of before that has the same key field (see listKeys), or, without
// one, with the element at the same position.
func (b *Builder) MarkChanges(before, after structvar.View) {
	if b == nil {
		return
	}
	b.markChangedChildren(before.Written(), after.Written(), "")
}

// markChanged marks after at pattern where it differs from before, and reports
// whether it marked anything.
func (b *Builder) markChanged(before, after structvar.View, pattern string) bool {
	if _, ok := b.index[pattern]; !ok || after.Kind() == structvar.KindNil {
		return false
	}
	switch {
	case before.Kind() != after.Kind():
		b.mark(after, pattern, false)
		return true
	case after.Kind() == structvar.KindMap || after.Kind() == structvar.KindSequence:
		if !b.markChangedChildren(before, after, pattern) {
			return false
		}
		setBit(b.index, b.bits, pattern)
		return true
	case equalValues(before, after):
		return false
	default:
		b.mark(after, pattern, false)
		return true
	}
}

// markChangedChildren is markChanged for the map entries and list elements of
// after, and reports whether it marked any.
func (b *Builder) markChangedChildren(before, after structvar.View, pattern string) bool {
	changed := false
	switch after.Kind() {
	case structvar.KindMap:
		for key, child := range after.MapItems() {
			changed = b.markChanged(before.Get(key), child, b.childPattern(pattern, key)) || changed
		}
	case structvar.KindSequence:
		var prev []structvar.View
		if before.Kind() == structvar.KindSequence {
			for _, elem := range before.Sequence() {
				prev = append(prev, elem)
			}
		}
		for i, elem := range after.Sequence() {
			// Unchanged, wherever it moved: a list Python reorders or prepends to
			// keeps the elements it received. The same position is checked first so
			// that an unchanged list costs one comparison per element.
			if i < len(prev) && equalValues(prev[i], elem) ||
				slices.ContainsFunc(prev, func(old structvar.View) bool { return equalValues(old, elem) }) {
				continue
			}
			changed = b.markChanged(previousElement(prev, elem, i), elem, pattern+listSuffix) || changed
		}
	default:
	}
	return changed
}

// listKeys are the fields that identify an element of a keyed list (job tasks,
// job clusters, environments, pipeline clusters, parameters, app resources).
var listKeys = []string{"task_key", "job_cluster_key", "environment_key", "label", "name"}

// previousElement returns the element of prev that elem is a changed version
// of: the one with the same key when elem has a key field, otherwise the one at
// the same position. A keyed element with no match is new.
func previousElement(prev []structvar.View, elem structvar.View, i int) structvar.View {
	for _, key := range listKeys {
		id, ok := elem.Get(key).AsString()
		if !ok {
			continue
		}
		for _, old := range prev {
			if oldID, ok := old.Get(key).AsString(); ok && oldID == id {
				return old
			}
		}
		return structvar.View{}
	}
	if i < len(prev) {
		return prev[i]
	}
	return structvar.View{}
}

// equalValues reports whether a and b hold the same configuration, ignoring
// locations.
func equalValues(a, b structvar.View) bool {
	return a.Kind() == b.Kind() && reflect.DeepEqual(a.AsAny(), b.AsAny())
}
