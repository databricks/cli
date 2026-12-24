package paths

import (
	"github.com/databricks/cli/libs/dyn"
)

var clusterLibraryEntriesPattern = dyn.NewPattern(
	dyn.Key("resources"),
	dyn.Key("clusters"),
	dyn.AnyKey(),
	dyn.Key("libraries"),
	dyn.AnyIndex(),
)

// VisitClusterLibrariesPaths visits the local library paths of cluster resources, which
// the deploy uploads like the libraries of a job task. The result keeps its "./", so a
// value that was local before, such as the glob "./lib[0-9]*.[jJ][aA][rR]", still is.
func VisitClusterLibrariesPaths(value dyn.Value, fn VisitFunc) (dyn.Value, error) {
	return dyn.MapByPattern(value, clusterLibraryEntriesPattern, func(p dyn.Path, library dyn.Value) (dyn.Value, error) {
		var err error
		for _, key := range []string{"whl", "jar"} {
			library, err = mapUnlessReference(library, p, dyn.NewPath(dyn.Key(key)), func(lp dyn.Path, v dyn.Value) (dyn.Value, error) {
				if s, ok := v.AsString(); ok && isNotLocalLibraryPath(s) {
					return v, nil
				}
				return fn(lp, TranslateModeLocalRelativeWithPrefix, v)
			})
			if err != nil {
				return dyn.InvalidValue, err
			}
		}
		return library, nil
	})
}
