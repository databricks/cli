package resourcemutator

import (
	"slices"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/libs/structs/structpath"
)

// keyedMergeIsNoop reports whether merging the elements of the sequence at path by key
// leaves it unchanged: the sequence is not a reference, and every key is non-empty and
// unique (and sorted, if the merge sorts by key). The merge operates on the dynamic
// configuration, which is built from the whole typed configuration, so mutators skip
// it when it would have no effect.
func keyedMergeIsNoop[T any](b *bundle.Bundle, path *structpath.PathNode, elems []T, key func(T) string, sorted bool) bool {
	if b.Config.IsReferenceAt(path) {
		return false
	}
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
