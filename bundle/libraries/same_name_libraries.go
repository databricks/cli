package libraries

import (
	"context"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/structs/structpath"
)

type checkForSameNameLibraries struct{}

type libData struct {
	fullPath   string
	locations  []diag.Location
	paths      []*structpath.PathNode
	otherPaths []string
}

type checkSameNameUploadsMutator struct {
	libs map[string][]LocationToUpdate
}

	err := visitLibraryValues(&b.Config.Resources, false, func(p *structpath.PathNode, s *string, isLocal func(string) bool) error {
		libPath := *s

		// If not local library, skip the check
		if !isLocal(libPath) {
			return nil
		}

		lib := filepath.Base(libPath)
		loc := b.Config.GetLocationOfExact(p)
		// If the same basename was seen already but full path is different
		// then it's a duplicate. Add the location to the location list.
		lp, ok := libs[lib]
		if !ok {
			libs[lib] = &libData{
				fullPath:   libPath,
				locations:  []diag.Location{loc},
				paths:      []*structpath.PathNode{p},
				otherPaths: []string{},
			}
		} else if lp.fullPath != libPath {
			lp.locations = append(lp.locations, loc)
			lp.paths = append(lp.paths, p)
			lp.otherPaths = append(lp.otherPaths, libPath)
		}

		return nil
	})

	// Iterate over all the libraries and check if there are any duplicates.
	// Duplicates will have more than one location.
	// If there are duplicates, add a diagnostic.
	for lib, lv := range libs {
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

	var diags diag.Diagnostics
	for _, name := range slices.Sorted(maps.Keys(byName)) {
		sources := byName[name]
		if len(sources) < 2 {
			continue
		}
		var shown []string
		var locations []diag.Location
		var paths []*structpath.PathNode
		seen := make(map[string]bool)
		for _, source := range sources {
			shown = append(shown, displayLibraryPath(b, source.path))
			for _, l := range source.locations {
				configPath := configPathOfSource(l.configPath)
				if seen[configPath.String()] {
					continue
				}
				seen[configPath.String()] = true
				// Glob matches and the default files entry of an artifact have no
				// location in the configuration.
				if l.location.File != "" {
					locations = append(locations, l.location)
				}
				paths = append(paths, dyn.ToStructPath(configPath))
			}
		}
		diags = append(diags, diag.Diagnostic{
			Severity:  diag.Error,
			Summary:   "Duplicate local library names: " + name,
			Detail:    "Local library names must be unique but found libraries with the same name: " + strings.Join(shown, ", "),
			Locations: locations,
			Paths:     paths,
		})
	}
	return diags
}

// sameFile returns whether a and b name one file. A file that can't be read matches
// only the same path; deploy reports it in [CheckSources], before the cleanup.
func sameFile(a, b string) bool {
	if a == b {
		return true
	}
	ai, err := os.Stat(a)
	if err != nil {
		return false
	}
	bi, err := os.Stat(b)
	if err != nil {
		return false
	}
	return os.SameFile(ai, bi)
}

// displayLibraryPath returns source relative to the sync root, as the configuration names it.
func displayLibraryPath(b *bundle.Bundle, source string) string {
	rel, err := filepath.Rel(b.SyncRootPath, source)
	if err != nil {
		return filepath.ToSlash(source)
	}
	return filepath.ToSlash(rel)
}

// configPathOfSource returns the configuration field that names a library. For an
// artifact file, collectLocalLibraries records the remote_path field it sets, and the
// file is named by the source field next to it.
func configPathOfSource(p dyn.Path) dyn.Path {
	if len(p) > 0 && p[len(p)-1].Key() == "remote_path" {
		return append(slices.Clone(p[:len(p)-1]), dyn.Key("source"))
	}
	return p
}
