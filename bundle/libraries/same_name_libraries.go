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

// CheckSameNameUploads rejects the libraries that the upload would write to the same
// remote path. The build checks the same right after it chooses the files; the deploy
// checks again before it cleans up the remote directory, because a predeploy script, or
// the time between "bundle plan" and "bundle deploy --plan", can change which files the
// paths name.
func CheckSameNameUploads(libs map[string][]LocationToUpdate) bundle.Mutator {
	return &checkSameNameUploadsMutator{libs: libs}
}

type checkSameNameUploadsMutator struct {
	libs map[string][]LocationToUpdate
}

func (m *checkSameNameUploadsMutator) Name() string {
	return "libraries.CheckSameNameUploads"
}

func (m *checkSameNameUploadsMutator) Apply(ctx context.Context, b *bundle.Bundle) diag.Diagnostics {
	return checkSameNameUploads(b, m.libs, patchedWheelSources(ctx, b))
}

// sameNameSource is one distinct local file that is uploaded to a given remote path.
type sameNameSource struct {
	path      string
	locations []LocationToUpdate
}

// checkSameNameUploads reports the local files that the upload would write to the same
// remote path. Every file goes to <upload path>/<file name>, so two different files with
// one name overwrite each other and the resources that use them get the wrong one.
//
// libs is the upload list: it is checked after glob expansion and the switch to patched
// wheels, so it holds the files the upload writes, including artifact files that no
// resource references. A patched dynamic_version wheel stands for the wheels it was
// patched from (patched, from [patchedWheelSources]): one wheel patched for two
// artifacts is one file, and two wheels patched to one name are two. Two paths that are
// the same file (one reached through a symlink, or spelled in another case on a
// case-insensitive file system) are uploaded once and are not a duplicate.
func checkSameNameUploads(b *bundle.Bundle, libs map[string][]LocationToUpdate, patched map[string][]string) diag.Diagnostics {
	byName := make(map[string][]*sameNameSource)
	for _, key := range slices.Sorted(maps.Keys(libs)) {
		sources := patched[key]
		if len(sources) == 0 {
			sources = []string{key}
		}
		// After the switch to patched wheels, a key patched from several wheels holds the
		// references to all of them, in no order that tells them apart, so each of its
		// sources gets all of them. Otherwise the first reference is enough to find it.
		locations := libs[key]
		if len(sources) == 1 && len(locations) > 1 {
			locations = locations[:1]
		}
		name := filepath.Base(key)
		for _, source := range sources {
			i := slices.IndexFunc(byName[name], func(s *sameNameSource) bool { return sameFile(s.path, source) })
			if i < 0 {
				byName[name] = append(byName[name], &sameNameSource{path: source, locations: locations})
			} else if len(byName[name][i].locations) == 0 {
				byName[name][i].locations = locations
			}
		}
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
