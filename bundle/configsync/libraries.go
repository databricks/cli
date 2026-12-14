package configsync

import (
	"slices"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/libraries"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/databricks-sdk-go/service/compute"
)

// LocalLibraryFields returns the library fields that hold a local path. After a failed
// build these are all the fields with a local library, which the plan compares with the
// deployed path.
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
