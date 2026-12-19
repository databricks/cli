package configsync

import (
	"slices"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/libraries"
	"github.com/databricks/cli/libs/dyn"
)

// LocalLibraryFields returns the library fields that hold a local path. After a failed
// build these are all the fields with a local library, which the plan compares with the
// deployed path.
func LocalLibraryFields(b *bundle.Bundle) []dyn.Path {
	var paths []dyn.Path
	for _, pattern := range libraries.FieldPatterns() {
		_, _ = dyn.MapByPattern(b.Config.Value(), pattern, func(p dyn.Path, v dyn.Value) (dyn.Value, error) {
			if holdsLocalLibrary(v) {
				paths = append(paths, p)
			}
			return v, nil
		})
	}
	return paths
}

func holdsLocalLibrary(v dyn.Value) bool {
	isLocal := func(v dyn.Value) bool {
		s, ok := v.AsString()
		return ok && config.IsLibraryLocal(s)
	}
	isDepLocal := func(v dyn.Value) bool {
		s, ok := v.AsString()
		return ok && config.IsEnvironmentDependencyLocal(s)
	}
	seq, _ := v.AsSequence()
	return isLocal(v) || slices.ContainsFunc(seq, func(lib dyn.Value) bool {
		return isDepLocal(lib) || isLocal(lib.Get("whl")) || isLocal(lib.Get("jar"))
	})
}
