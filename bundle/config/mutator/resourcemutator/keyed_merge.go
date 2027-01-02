package resourcemutator

import (
	"slices"
)

// keyedMergeIsNoop reports whether merging elems by key leaves them unchanged: every key
// is non-empty and unique (and sorted, if the merge sorts by key). Callers check that the
// sequence is not a reference. Mutators skip such a merge, which would rewrite the
// locations of the sequence for nothing.
func keyedMergeIsNoop[T any](elems []T, key func(T) string, sorted bool) bool {
	keys := make([]string, 0, len(elems))
	for _, e := range elems {
		k := key(e)
		if k == "" || slices.Contains(keys, k) {
			return false
		}
		keys = append(keys, k)
	}
	return !sorted || slices.IsSorted(keys)
}
