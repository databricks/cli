package libraries

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/structs/structpath"
)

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

// checkSameNameUploads reports the local files that the upload would write to the same
// remote path. Every file goes to <upload path>/<file name>, so two different files with
// one name overwrite each other and the resources that use them get the wrong one.
//
// libs is the upload list from collectLocalLibraries: it is checked after glob expansion
// and the switch to patched wheels, so it holds the files the upload writes, including
// artifact files that no resource references. Two keys that are the same file (one
// reached through a symlink, or spelled in another case on a case-insensitive file
// system) are uploaded once and are not a duplicate.
func checkSameNameUploads(b *bundle.Bundle, libs map[string][]LocationToUpdate) diag.Diagnostics {
	byName := make(map[string][]string)
	for _, source := range slices.Sorted(maps.Keys(libs)) {
		name := filepath.Base(source)
		if slices.ContainsFunc(byName[name], func(other string) bool { return sameFile(other, source) }) {
			continue
		}
		byName[name] = append(byName[name], source)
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
		for _, source := range sources {
			shown = append(shown, displayLibraryPath(b, source))
			first := libs[source][0]
			locations = append(locations, first.location)
			paths = append(paths, dyn.ToStructPath(configPathOfSource(first.configPath)))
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

// sameFile reports whether a and b name one file. A file that can't be read is compared
// by name only; the upload reports the error when it opens it.
func sameFile(a, b string) bool {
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
