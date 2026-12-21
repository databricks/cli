package libraries

import (
	"context"
	"maps"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/patchwheel"
	"github.com/databricks/cli/libs/structs/structpath"
)

// LocalLibraryPaths returns the local file paths of all libraries in the bundle
// config that need to be uploaded. It expands any glob patterns that haven't
// been resolved yet (ExpandGlobReferences only runs during Build, not when
// applying a saved plan). For dynamic_version wheel artifacts it computes the
// patched path from the source file's mtime, reusing the cached file that
// "bundle plan" already created rather than re-patching.
func LocalLibraryPaths(ctx context.Context, b *bundle.Bundle) ([]string, error) {
	libs, err := collectLocalLibraries(b)
	if err != nil {
		return nil, err
	}

	// Expand any glob patterns in the collected paths. Job task library globs
	// (e.g. "./dist/*.whl") are expanded by ExpandGlobReferences during Build but
	// not when applying a saved plan, so they may still be present here.
	expanded := make(map[string][]LocationToUpdate, len(libs))
	for source, locs := range libs {
		if strings.ContainsAny(source, "*?[") {
			matches, _ := filepath.Glob(source)
			// Keep only the latest version of each wheel, as ExpandGlobReferences does.
			matches = patchwheel.FilterLatestWheels(ctx, matches)
			for _, match := range matches {
				expanded[match] = append(expanded[match], locs...)
			}
		} else {
			expanded[source] = locs
		}
	}
	libs = expanded

	// For dynamic_version wheel artifacts, replace the original source path with
	// the patched path. patchwheel.PatchWheel returns the already-cached result
	// without rebuilding.
	cacheDir, _ := b.LocalStateDir(ctx)
	if cacheDir != "" {
		patches := make(map[string]string) // original → patched
		for artifactName, artifact := range b.Config.Artifacts {
			if artifact == nil || artifact.Type != "whl" || !config.IsExplicitlyEnabled(artifact.DynamicVersion) {
				continue
			}
			for _, f := range artifact.Files {
				// Build is skipped when applying a saved plan, so f.Source may still be
				// the glob a build command's output was matched with.
				sources, _ := filepath.Glob(f.Source)
				sources = patchwheel.FilterLatestWheels(ctx, sources)
				for _, source := range sources {
					info, err := patchwheel.ParseWheelFilename(filepath.Base(source))
					if err != nil {
						continue
					}
					dir := patchwheel.CacheDir(cacheDir, artifactName, info.Distribution)
					patchedPath, _, err := patchwheel.PatchWheel(source, dir)
					if err == nil {
						patches[source] = patchedPath
					}
				}
			}
		}
		if len(patches) > 0 {
			patched := make(map[string][]LocationToUpdate, len(libs))
			for k, v := range libs {
				if p, ok := patches[k]; ok {
					patched[p] = append(patched[p], v...)
				} else {
					patched[k] = v
				}
			}
			libs = patched
		}
	}

	return slices.Sorted(maps.Keys(libs)), nil
}

// ReplaceWithRemotePath updates all the libraries paths to point to the remote location
// where the libraries will be uploaded later.
func ReplaceWithRemotePath(ctx context.Context, b *bundle.Bundle) (map[string][]LocationToUpdate, diag.Diagnostics) {
	_, uploadPath, diags := GetFilerForLibraries(ctx, b)
	if diags.HasError() {
		return nil, diags
	}

	libs, err := collectLocalLibraries(b)
	if err != nil {
		return nil, diag.FromErr(err)
	}

	sources := slices.Sorted(maps.Keys(libs))

	// Update all the config paths to point to the uploaded location
	var located []config.LocatedPath
	for _, source := range sources {
		remotePath := path.Join(uploadPath, filepath.Base(source))

		for _, location := range libs[source] {
			// Re-append the extras suffix that was stripped before upload.
			*location.value = remotePath + location.extras
			located = append(located, config.LocatedPath{Path: location.configPath, Locations: []diag.Location{location.location}})
		}
	}
	if err := b.Config.SetLocationsBatch(located); err != nil {
		diags = diags.Extend(diag.FromErr(err))
	}

	return libs, diags
}

// Collect all libraries from the bundle configuration and their config paths.
// By this stage all glob references are expanded and we have a list of all libraries that need to be uploaded.
// We collect them from task libraries, foreach task libraries, environment dependencies, and artifacts.
// We return a map of library source to a list of config paths and locations where the library is used.
// We use map so we don't upload the same library multiple times.
// This map is later used to upload the libraries to the remote location and update the config paths to point to the uploaded location.
func collectLocalLibraries(b *bundle.Bundle) (map[string][]LocationToUpdate, error) {
	libs := make(map[string]([]LocationToUpdate))

	// The AI Runtime task's code_source_path is a local archive (typically an
	// artifact-built .tar.gz) that must be uploaded and referenced by its remote
	// path, exactly like a wheel or jar library.
	r := &b.Config.Resources
	for _, field := range append(localLibraryFields(r), localCodeSources(r)...) {
		// Split off any pip extras suffix so the upload targets the real
		// file; the suffix is re-appended to the remote path afterwards.
		source, extras := patchwheel.SplitWheelExtras(*field.value)

		source = filepath.Join(b.SyncRootPath, source)
		libs[source] = append(libs[source], LocationToUpdate{
			configPath: field.path,
			location:   b.Config.GetLocationOf(field.path),
			value:      field.value,
			extras:     extras,
		})
	}

	for _, name := range slices.Sorted(maps.Keys(b.Config.Artifacts)) {
		artifact := b.Config.Artifacts[name]
		if artifact == nil {
			continue
		}
		for i := range artifact.Files {
			file := &artifact.Files[i]
			source := file.Source
			if source == "" {
				continue
			}
			if file.Patched != "" {
				source = file.Patched
			}

			path := structpath.NewPath(nil, "artifacts", name, "files", i)
			libs[source] = append(libs[source], LocationToUpdate{
				configPath: structpath.NewStringKey(path, "remote_path"),
				location:   b.Config.GetLocationOf(path),
				value:      &file.RemotePath,
			})
		}
	}

	return libs, nil
}
