package paths

import (
	"github.com/databricks/cli/libs/dyn"
)

var clusterLibrariesPattern = dyn.NewPattern(
	dyn.Key("resources"),
	dyn.Key("clusters"),
	dyn.AnyKey(),
	dyn.Key("libraries"),
	dyn.AnyIndex(),
)

// VisitClusterLibrariesPaths visits the local library paths of cluster resources, which
// the deploy uploads like the libraries of a job task.
func VisitClusterLibrariesPaths(value dyn.Value, fn VisitFunc) (dyn.Value, error) {
	return dyn.MapByPattern(value, clusterLibrariesPattern, func(p dyn.Path, library dyn.Value) (dyn.Value, error) {
		// A library can still be a reference to another library, which is visited where
		// it is defined.
		if _, ok := library.AsMap(); !ok {
			return library, nil
		}

		var err error
		for _, key := range []string{"whl", "jar"} {
			library, err = dyn.MapByPattern(library, dyn.NewPattern(dyn.Key(key)), func(lp dyn.Path, v dyn.Value) (dyn.Value, error) {
				return fn(p.Append(lp...), TranslateModeLocalRelative, v)
			})
			if err != nil {
				return dyn.InvalidValue, err
			}
		}
		return library, nil
	})
}
