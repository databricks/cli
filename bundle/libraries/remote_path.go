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

// FindFieldsWithLocalLibraries returns the config paths of the library and dependency
// lists, and of the AI Runtime code sources, that hold a local path. After a successful
// build there are none: ReplaceWithRemotePath points each local library at its upload
// location.
func FindFieldsWithLocalLibraries(b *bundle.Bundle) []dyn.Path {
	patterns := []dyn.Pattern{
		taskLibrariesPattern,
		forEachTaskLibrariesPattern,
		clusterLibrariesPattern,
		envDepsPattern,
		pipelineEnvDepsPattern,
		pipelineTestingEnvDepsPattern,
		aiRuntimeCodeSourcePattern,
		forEachAiRuntimeCodeSourcePattern,
	}

	var paths []dyn.Path
	for _, pattern := range patterns {
		_, _ = dyn.MapByPattern(b.Config.Value(), pattern, func(p dyn.Path, v dyn.Value) (dyn.Value, error) {
			if holdsLocalLibrary(v) {
				paths = append(paths, p)
			}
			return v, nil
		})
	}
	return paths
}

func holdsLocalLibrary(v dyn.Value) bool {
	isLocal := func(v dyn.Value) bool {
		s, ok := v.AsString()
		return ok && IsLibraryLocal(s)
	}
	seq, _ := v.AsSequence()
	return isLocal(v) || slices.ContainsFunc(seq, func(lib dyn.Value) bool {
		return isLocal(lib) || isLocal(lib.Get("whl")) || isLocal(lib.Get("jar"))
	})
}

// Collect all libraries from the bundle configuration and their config paths.
// By this stage all glob references are expanded and we have a list of all libraries that need to be uploaded.
// We collect them from task libraries, foreach task libraries, environment dependencies, and artifacts.
// We return a map of library source to a list of config paths and locations where the library is used.
// We use map so we don't upload the same library multiple times.
// This map is later used to upload the libraries to the remote location and update the config paths to point to the uploaded location.
func collectLocalLibraries(b *bundle.Bundle) (map[string][]LocationToUpdate, error) {
	libs := make(map[string]([]LocationToUpdate))

	patterns := []dyn.Pattern{
		taskLibrariesPattern.Append(dyn.AnyIndex(), dyn.Key("whl")),
		taskLibrariesPattern.Append(dyn.AnyIndex(), dyn.Key("jar")),
		forEachTaskLibrariesPattern.Append(dyn.AnyIndex(), dyn.Key("whl")),
		forEachTaskLibrariesPattern.Append(dyn.AnyIndex(), dyn.Key("jar")),
		clusterLibrariesPattern.Append(dyn.AnyIndex(), dyn.Key("whl")),
		clusterLibrariesPattern.Append(dyn.AnyIndex(), dyn.Key("jar")),
		envDepsPattern.Append(dyn.AnyIndex()),
		pipelineEnvDepsPattern.Append(dyn.AnyIndex()),
		pipelineTestingEnvDepsPattern.Append(dyn.AnyIndex()),
		// The AI Runtime task's code_source_path is a local archive (typically an
		// artifact-built .tar.gz) that must be uploaded and referenced by its remote
		// path, exactly like a wheel or jar library.
		aiRuntimeCodeSourcePattern,
		forEachAiRuntimeCodeSourcePattern,
	}

	for _, pattern := range patterns {
		err := b.Config.Mutate(func(v dyn.Value) (dyn.Value, error) {
			return dyn.MapByPattern(v, pattern, func(p dyn.Path, v dyn.Value) (dyn.Value, error) {
				source, ok := v.AsString()
				if !ok {
					return v, fmt.Errorf("expected string, got %s", v.Kind())
				}

				if !IsLibraryLocal(source) {
					return v, nil
				}

				// Split off any pip extras suffix so the upload targets the real
				// file; the suffix is re-appended to the remote path afterwards.
				source, extras := patchwheel.SplitWheelExtras(source)

				source = filepath.Join(b.SyncRootPath, source)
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
