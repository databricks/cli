package libraries

import (
	"context"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/patchwheel"
	"github.com/databricks/cli/libs/structs/structpath"
)

type checkForSameNameLibraries struct{}

type libraryPattern struct {
	pattern dyn.Pattern
	isLocal func(string) bool
}

var patterns = []libraryPattern{
	{taskLibrariesPattern.Append(dyn.AnyIndex(), dyn.Key("whl")), IsLibraryLocal},
	{taskLibrariesPattern.Append(dyn.AnyIndex(), dyn.Key("jar")), IsLibraryLocal},
	{forEachTaskLibrariesPattern.Append(dyn.AnyIndex(), dyn.Key("whl")), IsLibraryLocal},
	{forEachTaskLibrariesPattern.Append(dyn.AnyIndex(), dyn.Key("jar")), IsLibraryLocal},
	{clusterLibrariesPattern.Append(dyn.AnyIndex(), dyn.Key("whl")), IsLibraryLocal},
	{clusterLibrariesPattern.Append(dyn.AnyIndex(), dyn.Key("jar")), IsLibraryLocal},
	{envDepsPattern.Append(dyn.AnyIndex()), IsEnvironmentDependencyLocal},
	{pipelineEnvDepsPattern.Append(dyn.AnyIndex()), IsEnvironmentDependencyLocal},
	{pipelineTestingEnvDepsPattern.Append(dyn.AnyIndex()), IsEnvironmentDependencyLocal},
	// The AI Runtime task's code_source_path is a local archive (typically an
	// artifact-built .tar.gz) that must be uploaded and referenced by its remote
	// path, exactly like a wheel or jar library.
	{aiRuntimeCodeSourcePattern, IsLibraryLocal},
	{forEachAiRuntimeCodeSourcePattern, IsLibraryLocal},
}

type libData struct {
	// localPath is the file the upload reads, so that two spellings of one path
	// (./dist/a.whl and dist/a.whl) are not a duplicate.
	localPath  string
	fullPath   string
	locations  []diag.Location
	paths      []*structpath.PathNode
	otherPaths []string
}

func (c checkForSameNameLibraries) Apply(ctx context.Context, b *bundle.Bundle) diag.Diagnostics {
	var diags diag.Diagnostics
	libs := make(map[string]*libData)

	err := b.Config.Mutate(func(rootConfig dyn.Value) (dyn.Value, error) {
		var err error
		for _, p := range patterns {
			rootConfig, err = dyn.MapByPattern(rootConfig, p.pattern, func(dp dyn.Path, libraryValue dyn.Value) (dyn.Value, error) {
				libPath, ok := libraryValue.AsString()
				if !ok {
					return libraryValue, nil
				}

				// If not local library, skip the check
				if !p.isLocal(libPath) {
					return libraryValue, nil
				}

				// The upload drops pip extras, so wheels that differ only in their
				// extras are the same file and wheels with different extras can collide.
				libPath, _ = patchwheel.SplitWheelExtras(libPath)
				localPath := filepath.Join(b.SyncRootPath, libPath)
				lib := filepath.Base(libPath)
				// If the same basename was seen already but full path is different
				// then it's a duplicate. Add the location to the location list.
				lp, ok := libs[lib]
				if !ok {
					libs[lib] = &libData{
						localPath:  localPath,
						fullPath:   libPath,
						locations:  []diag.Location{libraryValue.Location()},
						paths:      dyn.ToStructPaths(dp),
						otherPaths: []string{},
					}
				} else if lp.localPath != localPath {
					lp.locations = append(lp.locations, libraryValue.Location())
					lp.paths = append(lp.paths, dyn.ToStructPath(dp))
					lp.otherPaths = append(lp.otherPaths, libPath)
				}

				return libraryValue, nil
			})
			if err != nil {
				return dyn.InvalidValue, err
			}
		}

		if err != nil {
			return dyn.InvalidValue, err
		}

		return rootConfig, nil
	})

	// Iterate over all the libraries and check if there are any duplicates.
	// Duplicates will have more than one location.
	// If there are duplicates, add a diagnostic.
	for _, lib := range slices.Sorted(maps.Keys(libs)) {
		lv := libs[lib]
		if len(lv.locations) > 1 {
			diags = append(diags, diag.Diagnostic{
				Severity:  diag.Error,
				Summary:   "Duplicate local library names: " + lib,
				Detail:    "Local library names must be unique but found libraries with the same name: " + filepath.ToSlash(lv.fullPath) + ", " + filepath.ToSlash(strings.Join(lv.otherPaths, ", ")),
				Locations: lv.locations,
				Paths:     lv.paths,
			})
		}
	}
	if err != nil {
		diags = diags.Extend(diag.FromErr(err))
	}

	return diags
}

func (c checkForSameNameLibraries) Name() string {
	return "CheckForSameNameLibraries"
}

func CheckForSameNameLibraries() bundle.Mutator {
	return checkForSameNameLibraries{}
}
