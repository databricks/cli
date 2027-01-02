package configsync

import (
	"path"
	"reflect"
	"slices"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/bundle/libraries"
	"github.com/databricks/cli/libs/structs/structdiff"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/databricks-sdk-go/service/compute"
)

// LocalLibraryFields returns the library fields that hold a local path. Before the build, or
// after a failed one, these are all the fields with a local library.
func LocalLibraryFields(b *bundle.Bundle) []*structpath.PathNode {
	var paths []*structpath.PathNode
	r := &b.Config.Resources
	libs := func(p *structpath.PathNode, libs *[]compute.Library) bool {
		if slices.ContainsFunc(*libs, func(l compute.Library) bool {
			return libraries.IsLibraryLocal(l.Whl) || libraries.IsLibraryLocal(l.Jar)
		}) {
			paths = append(paths, p)
		}
		return true
	}
	deps := func(p *structpath.PathNode, deps *[]string) bool {
		if slices.ContainsFunc(*deps, libraries.IsEnvironmentDependencyLocal) {
			paths = append(paths, p)
		}
		return true
	}
	value := func(p *structpath.PathNode, s *string) bool {
		if libraries.IsLibraryLocal(*s) {
			paths = append(paths, p)
		}
		return true
	}
	r.IterateTaskLibraries(false, libs)
	r.IterateTaskLibraries(true, libs)
	r.IterateAiRuntimeCodeSources(false, value)
	r.IterateAiRuntimeCodeSources(true, value)
	r.IterateJobEnvironmentDependencies(deps)
	r.IteratePipelineEnvironmentDependencies(deps)
	r.IterateClusterLibraries(libs)
	return paths
}

// DropRebuiltLibraries removes each change that touches one of fields, the library fields that
// held a local path before a successful build, when nobody edited the library it touches in the
// workspace. The build points such a field at the library it has just built, whose upload path
// differs from the deployed one when the version does, such as with artifacts_dynamic_version, so
// the plan reports a change nobody made. Writing it would put the deployed path in place of the
// local one, and the next deploy deletes that upload.
//
// Each library is decided on its own: one whose deployed element is still in the workspace was
// not edited, whatever else was added to or removed from its list. A change of another library,
// such as one added to or removed from a cluster, is written as before, and so is a library
// removed or replaced in the workspace. A change whose remote value is a list that still holds
// the deployed element, such as a task's libraries once their number changes, would write the
// deployed path too, whether or not the build gave the library a new one, so it is marked for
// ResolveChanges to leave unapplied.
func DropRebuiltLibraries(b *bundle.Bundle, plan *deployplan.Plan, changes Changes, fields []*structpath.PathNode) {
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
			list, key, ok := editScope(fields, resolved.path, path, change.Operation)
			if !ok {
				continue
			}
			own := planChanges[fieldPath]
			switch {
			case !structdiff.IsEqual(own.Old, own.Remote):
				// Edited in the workspace, so written unless a list it is in still holds a
				// rebuilt library's deployed element.
				if remoteKeepsReplaced(planChanges, path) {
					change.holdsRebuiltLibrary = true
				}
			case key == "":
				// Compared by position, the remote value at path is the deployed one, so the
				// change carries no edit.
				delete(resourceChanges, fieldPath)
			default:
				// The plan keys an element by its library path, which the build changes, so the
				// rebuilt library shows as the built one removed and the deployed one added, and
				// a library removed or replaced in the workspace as its deployed element gone.
				// The keys do not say which deployed element a built one replaces.
				switch kept, gone := replacedElements(planChanges, list, key); {
				case !gone:
					delete(resourceChanges, fieldPath)
				case kept:
					// The remote value at fieldPath can be the deployed one, but the removal
					// of the gone element has no change of its own, as the config does not
					// hold it either, so leaving this change unapplied loses that edit.
					change.holdsRebuiltLibrary = true
					change.remoteUnchanged = false
				}
			}
		}
		if len(resourceChanges) == 0 {
			delete(changes, resourceKey)
		}
	}
}

// editScope reports whether path, a change at a resource, touches one of fields. resolved is the
// full path with merged indices (see resolveSelectors). In a keyed list such as a cluster's
// libraries, it also returns the list and the key of the element path selects; in a list compared
// by position, the key is empty.
func editScope(fields []*structpath.PathNode, resolved *structpath.PatternNode, path *structpath.PathNode, operation OperationType) (*structpath.PathNode, string, bool) {
	nodes := path.AsSlice()
	resourceDepth := resolved.Len() - len(nodes)
	for i, field := range fields {
		if !touchesFields(fields[i:i+1], resolved, operation) {
			continue
		}
		// The component of path that selects an element of the field, if path reaches one.
		element := field.Len() - resourceDepth
		if element < len(nodes) {
			if key, _, keyed := nodes[element].KeyValue(); keyed {
				return path.Prefix(element), key, true
			}
		}
		return path, "", true
	}
	return nil, "", false
}

// remoteKeepsReplaced reports whether a change at or above path holds a list whose remote value
// still holds a deployed element that the config replaced, such as a library the build gave a new
// path, or that the build put in the config, a library it uploaded to the same path as before.
// The plan compares a list as a whole once its length changes, so writing it would write the
// deployed element too.
func remoteKeepsReplaced(planChanges deployplan.Changes, path *structpath.PathNode) bool {
	for planPath, change := range planChanges {
		p, err := structpath.ParsePath(planPath)
		if err != nil || !path.HasPrefix(p) {
			continue
		}
		deployed := indirect(reflect.ValueOf(change.Old))
		if deployed.Kind() != reflect.Slice {
			continue
		}
		config, remote := indirect(reflect.ValueOf(change.New)), indirect(reflect.ValueOf(change.Remote))
		for i := range deployed.Len() {
			element := deployed.Index(i).Interface()
			if containsElement(remote, element) && (!containsElement(config, element) || isUploaded(element)) {
				return true
			}
		}
	}
	return false
}

// replacedElements reports, for the elements of list with the given key that are deployed and no
// longer in the config, whether the workspace kept any of them, and whether it removed or replaced
// one in the upload directory. A rebuilt library keeps its kind, so its deployed element has the
// same key as the built one, and it is in the upload directory. Any other element gone from both
// the config and the workspace, such as a removal an earlier sync wrote before a deploy, leaves
// nothing to write.
func replacedElements(planChanges deployplan.Changes, list *structpath.PathNode, key string) (kept, gone bool) {
	for planPath, change := range planChanges {
		p, err := structpath.ParsePath(planPath)
		if err != nil || p.Len() != list.Len()+1 || !p.HasPrefix(list) || !isSet(change.Old) || isSet(change.New) {
			continue
		}
		if k, _, ok := p.KeyValue(); !ok || k != key {
			continue
		}
		if structdiff.IsEqual(change.Old, change.Remote) {
			kept = true
		} else if isUploaded(change.Old) {
			gone = true
		}
	}
	return kept, gone
}

// containsElement reports whether list is a slice that holds element.
func containsElement(list reflect.Value, element any) bool {
	if list.Kind() != reflect.Slice {
		return false
	}
	for i := range list.Len() {
		if structdiff.IsEqual(list.Index(i).Interface(), element) {
			return true
		}
	}
	return false
}

// isUploaded reports whether element, a library or a dependency, names a file directly in an
// upload directory, where the build points each local library (see
// libraries.ReplaceWithRemotePath).
func isUploaded(element any) bool {
	switch v := element.(type) {
	case compute.Library:
		return inUploadDirectory(v.Whl) || inUploadDirectory(v.Jar)
	case string:
		return inUploadDirectory(v)
	}
	return false
}

func inUploadDirectory(p string) bool {
	return path.Base(path.Dir(p)) == libraries.InternalDirName
}

// isSet reports whether v holds a value, not nil or a nil pointer.
func isSet(v any) bool {
	return indirect(reflect.ValueOf(v)).IsValid()
}
