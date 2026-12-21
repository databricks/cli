package libraries

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/patchwheel"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/databricks-sdk-go/service/compute"
)

type expand struct{}

func matchError(p *structpath.PathNode, l []diag.Location, message string) diag.Diagnostic {
	return diag.Diagnostic{
		Severity:  diag.Error,
		Summary:   message,
		Locations: l,
		Paths:     []*structpath.PathNode{p},
	}
}

func getLibDetails(lib compute.Library) (string, string, bool) {
	if lib.Whl != "" {
		return lib.Whl, "whl", true
	}

	if lib.Jar != "" {
		return lib.Jar, "jar", true
	}

	return "", "", false
}

func findMatches(ctx context.Context, b *bundle.Bundle, path string) ([]string, error) {
	matches, err := filepath.Glob(filepath.Join(b.SyncRootPath, path))
	if err != nil {
		return nil, err
	}

	if len(matches) == 0 {
		if isGlobPattern(path) {
			return nil, fmt.Errorf("no files match pattern: %s", path)
		} else {
			return nil, fmt.Errorf("file doesn't exist %s", path)
		}
	}

	matches = patchwheel.FilterLatestWheels(ctx, matches)

	// We make the matched path relative to the sync root path before storing it
	// to allow upload mutator to distinguish between local and remote paths
	for i, match := range matches {
		matches[i], err = filepath.Rel(b.SyncRootPath, match)
		if err != nil {
			return nil, err
		}
	}

	return matches, nil
}

// Checks if the path is a glob pattern
// It can contain *, [] or ? characters
func isGlobPattern(path string) bool {
	return strings.ContainsAny(path, "*?[")
}

// expandLibraries replaces the local libraries of a list by one library per matching
// file. It adds to located where the new libraries are to be located.
func expandLibraries(ctx context.Context, b *bundle.Bundle, list libraryList, located *[]config.LocatedPath) diag.Diagnostics {
	var diags diag.Diagnostics
	output := make([]compute.Library, 0, len(*list.libs))
	// from[i] is the index of the library that output[i] is, or -1 for a new one.
	var from []int
	changed := false

	for i, lib := range *list.libs {
		path, libType, supported := getLibDetails(lib)
		if !supported || !IsLibraryLocal(path) {
			output = append(output, lib)
			from = append(from, i)
			continue
		}

		changed = true
		lp := structpath.NewIndex(list.path, i)
		locations := b.Config.GetLocationsOf(lp)

		matches, err := findMatches(ctx, b, path)
		if err != nil {
			diags = diags.Append(matchError(structpath.NewStringKey(lp, libType), locations, err.Error()))
			continue
		}

		for _, match := range matches {
			// The new library and its path are located where the library was written.
			np := structpath.NewIndex(list.path, len(output))
			*located = append(*located,
				config.LocatedPath{Path: np, Locations: locations},
				config.LocatedPath{Path: structpath.NewStringKey(np, libType), Locations: locations},
			)
			if libType == "whl" {
				output = append(output, compute.Library{Whl: match})
			} else {
				output = append(output, compute.Library{Jar: match})
			}
			from = append(from, -1)
		}
	}

	if !changed {
		return diags
	}
	*list.libs = output
	if err := b.Config.MoveListElements(list.path, from); err != nil {
		diags = diags.Extend(diag.FromErr(err))
	}
	return diags
}

// expandEnvironmentDeps replaces the local dependencies of a list by one dependency per
// matching file, located where the dependency was written.
func expandEnvironmentDeps(ctx context.Context, b *bundle.Bundle, list dependencyList) diag.Diagnostics {
	var diags diag.Diagnostics
	output := make([]string, 0, len(*list.deps))
	var from []int
	changed := false

	for i, dep := range *list.deps {
		if !IsEnvironmentDependencyLocal(dep) {
			output = append(output, dep)
			from = append(from, i)
			continue
		}

		changed = true
		lp := structpath.NewIndex(list.path, i)

		// Strip extras before globbing so "[...]" isn't read as a glob class, then re-append.
		path, extras := patchwheel.SplitWheelExtras(dep)

		matches, err := findMatches(ctx, b, path)
		if err != nil {
			diags = diags.Append(matchError(lp, b.Config.GetLocationsOf(lp), err.Error()))
			continue
		}

		for _, match := range matches {
			output = append(output, match+extras)
			from = append(from, i)
		}
	}

	if !changed {
		return diags
	}
	*list.deps = output
	if err := b.Config.MoveListElements(list.path, from); err != nil {
		diags = diags.Extend(diag.FromErr(err))
	}
	return diags
}

func (e *expand) Apply(ctx context.Context, b *bundle.Bundle) diag.Diagnostics {
	var diags diag.Diagnostics
	var located []config.LocatedPath
	r := &b.Config.Resources

	for _, list := range taskLibraries(r, false) {
		diags = diags.Extend(expandLibraries(ctx, b, list, &located))
	}
	for _, list := range taskLibraries(r, true) {
		diags = diags.Extend(expandLibraries(ctx, b, list, &located))
	}
	for _, list := range jobEnvironmentDependencies(r) {
		diags = diags.Extend(expandEnvironmentDeps(ctx, b, list))
	}
	for _, list := range pipelineEnvironmentDependencies(r, false) {
		diags = diags.Extend(expandEnvironmentDeps(ctx, b, list))
	}
	for _, list := range pipelineEnvironmentDependencies(r, true) {
		diags = diags.Extend(expandEnvironmentDeps(ctx, b, list))
	}
	for _, list := range clusterLibraries(r) {
		diags = diags.Extend(expandLibraries(ctx, b, list, &located))
	}

	if err := b.Config.SetLocationsBatch(located); err != nil {
		diags = diags.Extend(diag.FromErr(err))
	}

	return diags
}

func (e *expand) Name() string {
	return "libraries.ExpandGlobReferences"
}

// ExpandGlobReferences expands any glob references in the libraries or environments section
// to corresponding local paths.
// We only expand local paths (i.e. paths that are relative to the sync root path).
// After expanding we make the paths relative to the sync root path to allow upload mutator later in the chain to
// distinguish between local and remote paths.
func ExpandGlobReferences() bundle.Mutator {
	return &expand{}
}
