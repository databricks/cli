package configsync

import (
	"reflect"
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
//
// When the workspace only added libraries next to the deployed ones, such a change is removed
// all the same, and a change that adds a library on its own, as in a cluster's libraries, is
// written as before. A change whose remote value holds the added libraries along with the
// deployed ones, such as a task's whole library list, would write the deployed path too, so it
// is marked for ResolveChanges to leave unapplied.
func DropRebuiltLibraries(b *bundle.Bundle, plan *deployplan.Plan, changes Changes, fields []dyn.Path) {
	for resourceKey, resourceChanges := range changes {
		resourcePath := resourceKeyPath(resourceKey).String()
		planChanges := plan.Plan[resourceKey].Changes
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
			// A library removed or replaced in the workspace is written back.
			if !ok || !remoteOnlyAddedAt(planChanges, scope) {
				continue
			}
			own := planChanges[fieldPath]
			switch {
			case structdiff.IsEqual(own.Old, own.Remote):
				delete(resourceChanges, fieldPath)
			case isSet(own.Old):
				change.holdsRebuiltLibrary = true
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

// remoteOnlyAddedAt reports whether the remote value at path is the deployed one, with at most
// values or list elements added to it. The plan has a change, skipped ones included, at each path
// where the config differs from the deployed or the remote value, so the values differ at path
// only if they differ in such a change at, under or above it.
func remoteOnlyAddedAt(planChanges deployplan.Changes, path *structpath.PathNode) bool {
	for planPath, change := range planChanges {
		p, err := structpath.ParsePath(planPath)
		if err != nil {
			return false
		}
		if (p.HasPrefix(path) || path.HasPrefix(p)) && !onlyAdded(change.Old, change.Remote) {
			return false
		}
	}
	return true
}

// onlyAdded reports whether remote is deployed, a value where deployed has none, or a list that
// still holds each element of the deployed one. The element-wise check works for a list the plan
// compares as a whole once its length changes, such as a task's libraries.
func onlyAdded(deployed, remote any) bool {
	d, r := indirect(reflect.ValueOf(deployed)), indirect(reflect.ValueOf(remote))
	if !d.IsValid() || structdiff.IsEqual(deployed, remote) {
		return true
	}
	if d.Kind() != reflect.Slice || !r.IsValid() || r.Kind() != reflect.Slice {
		return false
	}
	for i := range d.Len() {
		j := 0
		for j < r.Len() && !structdiff.IsEqual(d.Index(i).Interface(), r.Index(j).Interface()) {
			j++
		}
		if j == r.Len() {
			return false
		}
	}
	return true
}

// isSet reports whether v holds a value, not nil or a nil pointer.
func isSet(v any) bool {
	return indirect(reflect.ValueOf(v)).IsValid()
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
