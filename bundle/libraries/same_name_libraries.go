package libraries

import (
	"context"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/dyn"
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
}

type libData struct {
	// absPaths holds the local files seen with this name, so a library and the
	// artifact file it refers to count as one.
	absPaths   map[string]bool
	fullPath   string
	locations  []diag.Location
	paths      []*structpath.PathNode
	otherPaths []string
}

func (c checkForSameNameLibraries) Apply(ctx context.Context, b *bundle.Bundle) diag.Diagnostics {
	var diags diag.Diagnostics
	libs := make(map[string]*libData)

	add := func(absPath, displayPath string, location diag.Location, path dyn.Path) {
		lib := filepath.Base(absPath)
		// If the same basename was seen already but full path is different
		// then it's a duplicate. Add the location to the location list.
		lp, ok := libs[lib]
		if !ok {
			libs[lib] = &libData{
				absPaths:   map[string]bool{absPath: true},
				fullPath:   displayPath,
				locations:  []diag.Location{location},
				paths:      dyn.ToStructPaths(path),
				otherPaths: []string{},
			}
		} else if !lp.absPaths[absPath] {
			lp.absPaths[absPath] = true
			lp.locations = append(lp.locations, location)
			lp.paths = append(lp.paths, dyn.ToStructPath(path))
			lp.otherPaths = append(lp.otherPaths, displayPath)
		}
	}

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

				add(filepath.Join(b.SyncRootPath, libPath), libPath, libraryValue.Location(), dp)
				return libraryValue, nil
			})
			if err != nil {
				return dyn.InvalidValue, err
			}
		}

		return rootConfig, nil
	})

	// Artifact files are uploaded to the same directory as the libraries, also
	// when no library refers to them.
	for _, name := range slices.Sorted(maps.Keys(b.Config.Artifacts)) {
		artifact := b.Config.Artifacts[name]
		if artifact == nil {
			continue
		}
		for i, file := range artifact.Files {
			path := dyn.NewPath(dyn.Key("artifacts"), dyn.Key(name), dyn.Key("files"), dyn.Index(i), dyn.Key("source"))
			displayPath := file.Source
			if rel, err := filepath.Rel(b.SyncRootPath, file.Source); err == nil {
				displayPath = filepath.ToSlash(rel)
			}
			add(file.Source, displayPath, b.Config.GetLocation(fmt.Sprintf("artifacts.%s.files[%d].source", name, i)), path)
		}
	}

	// Iterate over all the libraries and check if there are any duplicates.
	// Duplicates will have more than one location.
	// If there are duplicates, add a diagnostic.
	for lib, lv := range libs {
		if len(lv.locations) > 1 {
			diags = append(diags, diag.Diagnostic{
				Severity:  diag.Error,
				Summary:   "Duplicate local library names: " + lib,
				Detail:    "Local library names must be unique but found libraries with the same name: " + lv.fullPath + ", " + strings.Join(lv.otherPaths, ", "),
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
