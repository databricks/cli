package libraries

import (
	"context"
	"fmt"
	"maps"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/patchwheel"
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
	// the patched path.
	patches := make(map[string]string) // original → patched
	sourcesByPatched := patchedWheelSources(ctx, b)
	for _, patchedPath := range slices.Sorted(maps.Keys(sourcesByPatched)) {
		for _, source := range sourcesByPatched[patchedPath] {
			patches[source] = patchedPath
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

	return slices.Sorted(maps.Keys(libs)), nil
}

// patchedWheelSources returns the patched path of each dynamic_version wheel artifact
// file, with the source wheels it was patched from: one source, or several when wheels
// with the same name and modification time are patched to one file. Build is skipped
// when applying a saved plan, so a file's source may still be the glob a build command's
// output was matched with. patchwheel.PatchWheel returns the cached result that the
// build or "bundle plan" created, without patching again.
func patchedWheelSources(ctx context.Context, b *bundle.Bundle) map[string][]string {
	result := make(map[string][]string)
	cacheDir, _ := b.LocalStateDir(ctx)
	if cacheDir == "" {
		return result
	}
	for _, artifactName := range slices.Sorted(maps.Keys(b.Config.Artifacts)) {
		artifact := b.Config.Artifacts[artifactName]
		if artifact == nil || artifact.Type != "whl" || !config.IsExplicitlyEnabled(artifact.DynamicVersion) {
			continue
		}
		for _, f := range artifact.Files {
			sources, _ := filepath.Glob(f.Source)
			sources = patchwheel.FilterLatestWheels(ctx, sources)
			for _, source := range sources {
				info, err := patchwheel.ParseWheelFilename(filepath.Base(source))
				if err != nil {
					continue
				}
				dir := patchwheel.CacheDir(cacheDir, artifactName, info.Distribution)
				patchedPath, _, err := patchwheel.PatchWheel(source, dir)
				if err == nil && !slices.Contains(result[patchedPath], source) {
					result[patchedPath] = append(result[patchedPath], source)
				}
			}
		}
	}
	return result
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

	diags = diags.Extend(checkSameNameUploads(b, libs, patchedWheelSources(ctx, b)))
	if diags.HasError() {
		return nil, diags
	}

	sources := slices.Sorted(maps.Keys(libs))

	// Update all the config paths to point to the uploaded location
	err = b.Config.Mutate(func(v dyn.Value) (dyn.Value, error) {
		for _, source := range sources {
			locations := libs[source]
			remotePath := path.Join(uploadPath, filepath.Base(source))

			for _, location := range locations {
				// Re-append the extras suffix that was stripped before upload.
				remotePathWithExtras := remotePath + location.extras
				v, err = dyn.SetByPath(v, location.configPath, dyn.NewValue(remotePathWithExtras, []diag.Location{location.location}))
				if err != nil {
					return v, fmt.Errorf("internal error: failed to update path %#v to %#v: %w", source, remotePathWithExtras, err)
				}
			}
		}

		return v, nil
	})
	if err != nil {
		diags = diags.Extend(diag.FromErr(err))
	}

	return libs, diags
}

// localLibraryFile returns the local file the upload reads for a library value, which is
// relative to the sync root, and the pip extras suffix the value names after a wheel.
func localLibraryFile(b *bundle.Bundle, value string) (string, string) {
	source, extras := patchwheel.SplitWheelExtras(value)
	return filepath.Join(b.SyncRootPath, source), extras
}

// Collect all libraries from the bundle configuration and their config paths.
// By this stage all glob references are expanded and we have a list of all libraries that need to be uploaded.
// We collect them from task libraries, foreach task libraries, environment dependencies, and artifacts.
// We return a map of library source to a list of config paths and locations where the library is used.
// We use map so we don't upload the same library multiple times.
// This map is later used to upload the libraries to the remote location and update the config paths to point to the uploaded location.
func collectLocalLibraries(b *bundle.Bundle) (map[string][]LocationToUpdate, error) {
	libs := make(map[string]([]LocationToUpdate))

	for _, lp := range config.LibraryUploadPatterns {
		err := b.Config.Mutate(func(v dyn.Value) (dyn.Value, error) {
			return dyn.MapByPattern(v, lp.Pattern, func(p dyn.Path, v dyn.Value) (dyn.Value, error) {
				source, ok := v.AsString()
				if !ok {
					return v, fmt.Errorf("expected string, got %s", v.Kind())
				}

				if !lp.IsLocal(source) {
					return v, nil
				}

				// The extras suffix is re-appended to the remote path afterwards.
				source, extras := localLibraryFile(b, source)
				libs[source] = append(libs[source], LocationToUpdate{
					configPath: p,
					location:   v.Location(),
					extras:     extras,
				})

				return v, nil
			})
		})
		if err != nil {
			return nil, err
		}
	}

	artifactPattern := dyn.NewPattern(
		dyn.Key("artifacts"),
		dyn.AnyKey(),
		dyn.Key("files"),
		dyn.AnyIndex(),
	)

	err := b.Config.Mutate(func(v dyn.Value) (dyn.Value, error) {
		return dyn.MapByPattern(v, artifactPattern, func(p dyn.Path, v dyn.Value) (dyn.Value, error) {
			file, ok := v.AsMap()
			if !ok {
				return v, fmt.Errorf("expected map, got %s", v.Kind())
			}

			sv, ok := file.GetByString("source")
			if !ok {
				return v, nil
			}

			source, ok := sv.AsString()
			if !ok {
				return v, fmt.Errorf("expected string, got %s", v.Kind())
			}

			if sv, ok = file.GetByString("patched"); ok {
				patched, ok := sv.AsString()
				if ok && patched != "" {
					source = patched
				}
			}

			libs[source] = append(libs[source], LocationToUpdate{
				configPath: p.Append(dyn.Key("remote_path")),
				location:   v.Location(),
			})

			return v, nil
		})
	})
	if err != nil {
		return nil, err
	}

	return libs, nil
}
