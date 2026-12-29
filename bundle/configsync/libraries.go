package configsync

import (
	"slices"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/libraries"
	"github.com/databricks/cli/libs/dyn"
)

// LocalLibraryFields returns the library fields that hold a local path. Before the build, or
// after a failed one, these are all the fields with a local library.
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

// DropRebuiltLibraries removes the changes that touch fields, the library fields that held a
// local path before a successful build, and whose remote value is still the deployed one.
// The build points such a field at the library it has just built, whose upload path differs
// from the deployed one when the version does, such as with artifacts_dynamic_version, so the
// plan reports a change nobody made in the workspace. Writing it would put the deployed path
// in place of the local one, and the next deploy deletes that upload.
func DropRebuiltLibraries(b *bundle.Bundle, changes Changes, fields []dyn.Path) {
	for resourceKey, resourceChanges := range changes {
		resourcePath := resourceKeyPath(resourceKey).String()
		for fieldPath, change := range resourceChanges {
			if !change.remoteUnchanged {
				continue
			}
			// A path that does not resolve is kept for ResolveChanges, which reports it.
			resolved, err := resolveSelectors(resourcePath+"."+fieldPath, b, change.Operation)
			if err == nil && touchesFields(fields, resolved.path, change.Operation) {
				delete(resourceChanges, fieldPath)
			}
		}
		if len(resourceChanges) == 0 {
			delete(changes, resourceKey)
		}
	}
}

func holdsLocalLibrary(v dyn.Value) bool {
	isLocal := func(v dyn.Value) bool {
		s, ok := v.AsString()
		return ok && libraries.IsLibraryLocal(s)
	}
	isDepLocal := func(v dyn.Value) bool {
		s, ok := v.AsString()
		return ok && libraries.IsEnvironmentDependencyLocal(s)
	}
	seq, _ := v.AsSequence()
	return isLocal(v) || slices.ContainsFunc(seq, func(lib dyn.Value) bool {
		return isDepLocal(lib) || isLocal(lib.Get("whl")) || isLocal(lib.Get("jar"))
	})
}
