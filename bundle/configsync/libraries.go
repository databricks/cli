package configsync

import (
	"slices"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/bundle/libraries"
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/structs/structdiff"
	"github.com/databricks/cli/libs/structs/structpath"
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

// DropRebuiltLibraries removes each change that touches one of fields, the library fields that
// held a local path before a successful build, when nobody edited what it touches in the
// workspace. The build points such a field at the library it has just built, whose upload path
// differs from the deployed one when the version does, such as with artifacts_dynamic_version, so
// the plan reports a change nobody made. Writing it would put the deployed path in place of the
// local one, and the next deploy deletes that upload.
func DropRebuiltLibraries(b *bundle.Bundle, plan *deployplan.Plan, changes Changes, fields []dyn.Path) {
	for resourceKey, resourceChanges := range changes {
		resourcePath := resourceKeyPath(resourceKey).String()
		for fieldPath, change := range resourceChanges {
			path, err := structpath.ParsePath(fieldPath)
			if err != nil {
				continue
			}
			// A path that does not resolve is kept for ResolveChanges, which reports it.
			resolved, err := resolveSelectors(resourcePath+"."+fieldPath, b, change.Operation)
			if err != nil {
				continue
			}
			scope, ok := editScope(fields, resolved.path, path, change.Operation)
			if ok && remoteUnchangedAt(plan.Plan[resourceKey].Changes, scope) {
				delete(resourceChanges, fieldPath)
			}
		}
		if len(resourceChanges) == 0 {
			delete(changes, resourceKey)
		}
	}
}

// editScope returns the path under which the plan shows a remote edit of what path, a change at
// a resource, touches in fields, and false if it touches none of them. resolved is the full path
// with merged indices (see resolveSelectors). The scope is path itself, except in a keyed list
// such as a cluster's libraries, where it is the whole list: the plan keys an element by its
// library path, which the build changes, so a library removed or replaced in the workspace shows
// under other keys.
func editScope(fields []dyn.Path, resolved *structpath.PatternNode, path *structpath.PathNode, operation OperationType) (*structpath.PathNode, bool) {
	nodes := path.AsSlice()
	resourceDepth := resolved.Len() - len(nodes)
	for i, field := range fields {
		if !touchesFields(fields[i:i+1], resolved, operation) {
			continue
		}
		// The component of path that selects an element of the field, if path reaches one.
		element := len(field) - resourceDepth
		if element < len(nodes) {
			if _, _, keyed := nodes[element].KeyValue(); keyed {
				return path.Prefix(element), true
			}
		}
		return path, true
	}
	return nil, false
}

// remoteUnchangedAt reports whether the remote value at path is still the deployed one. The plan
// has a change, skipped ones included, at each path where the config differs from the deployed
// or the remote value, so the values differ at path only if they differ in such a change at,
// under or above it.
func remoteUnchangedAt(planChanges deployplan.Changes, path *structpath.PathNode) bool {
	for planPath, change := range planChanges {
		p, err := structpath.ParsePath(planPath)
		if err != nil {
			return false
		}
		if (p.HasPrefix(path) || path.HasPrefix(p)) && !structdiff.IsEqual(change.Old, change.Remote) {
			return false
		}
	}
	return true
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
