package configsync

import (
	"slices"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/libraries"
	"github.com/databricks/cli/libs/dyn"
)

// libraryFields are the fields a successful build points at the deployed libraries.
var libraryFields = []dyn.Pattern{
	dyn.NewPattern(dyn.Key("resources"), dyn.Key("jobs"), dyn.AnyKey(), dyn.Key("tasks"), dyn.AnyIndex(), dyn.Key("libraries")),
	dyn.NewPattern(dyn.Key("resources"), dyn.Key("jobs"), dyn.AnyKey(), dyn.Key("tasks"), dyn.AnyIndex(), dyn.Key("for_each_task"), dyn.Key("task"), dyn.Key("libraries")),
	dyn.NewPattern(dyn.Key("resources"), dyn.Key("jobs"), dyn.AnyKey(), dyn.Key("tasks"), dyn.AnyIndex(), dyn.Key("ai_runtime_task"), dyn.Key("code_source_path")),
	dyn.NewPattern(dyn.Key("resources"), dyn.Key("jobs"), dyn.AnyKey(), dyn.Key("tasks"), dyn.AnyIndex(), dyn.Key("for_each_task"), dyn.Key("task"), dyn.Key("ai_runtime_task"), dyn.Key("code_source_path")),
	dyn.NewPattern(dyn.Key("resources"), dyn.Key("jobs"), dyn.AnyKey(), dyn.Key("environments"), dyn.AnyIndex(), dyn.Key("spec"), dyn.Key("dependencies")),
	dyn.NewPattern(dyn.Key("resources"), dyn.Key("pipelines"), dyn.AnyKey(), dyn.Key("environment"), dyn.Key("dependencies")),
	dyn.NewPattern(dyn.Key("resources"), dyn.Key("pipelines"), dyn.AnyKey(), dyn.Key("testing"), dyn.Key("environment"), dyn.Key("dependencies")),
	dyn.NewPattern(dyn.Key("resources"), dyn.Key("clusters"), dyn.AnyKey(), dyn.Key("libraries")),
}

// LocalLibraryFields returns the library fields that hold a local path. After a failed
// build these are all the fields with a local library, which the plan compares with the
// deployed path.
func LocalLibraryFields(b *bundle.Bundle) []dyn.Path {
	var paths []dyn.Path
	for _, pattern := range libraryFields {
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
		return ok && libraries.IsLibraryLocal(s)
	}
	seq, _ := v.AsSequence()
	return isLocal(v) || slices.ContainsFunc(seq, func(lib dyn.Value) bool {
		return isLocal(lib) || isLocal(lib.Get("whl")) || isLocal(lib.Get("jar"))
	})
}
