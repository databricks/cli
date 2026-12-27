package rules

import (
	"fmt"
	"path/filepath"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/cli/libs/vfs"
)

// relativeToBundleRoot makes the values of the sync key (paths, include or exclude) relative to the
// bundle root: each is joined with the directory of the file it was defined in. toSlash gives
// Unix-style slashes, which the file matching of include and exclude needs.
//
// For example: the bundle root is /foo, the value is defined in /foo/bar/baz.yml, and the value is
// "somefile.*". The result is "bar/somefile.*".
func relativeToBundleRoot(root config.Root, bundleRoot, key string, values []string, toSlash bool) ([]string, error) {
	if values == nil {
		return nil, nil
	}
	out := make([]string, len(values))
	for i, v := range values {
		loc := root.GetLocationOfExact(structpath.NewPath(nil, "sync", key, i))
		rel, err := filepath.Rel(bundleRoot, filepath.Dir(loc.File))
		if err != nil {
			return nil, err
		}
		p := filepath.Join(rel, v)
		if toSlash {
			p = filepath.ToSlash(p)
		}
		out[i] = p
	}
	return out, nil
}

// The sync paths, relative to the bundle root. The paths the user sets are made relative to the bundle
// root (the file they are defined in); unset ones are the default, ["."], which already is.
//
//spec:let
//spec:arg defaulted sync.paths@defaulted
//spec:arg raw sync.paths@raw
//spec:arg root b.Config
//spec:arg bundleRoot b.BundleRootPath
func bundleRelativePaths(defaulted, raw []string, root config.Root, bundleRoot string) ([]string, diag.Diagnostics) {
	if raw == nil {
		return defaulted, nil
	}
	out, err := relativeToBundleRoot(root, bundleRoot, "paths", raw, false)
	return out, diag.FromErr(err)
}

//spec:let
//spec:arg raw sync.include@raw
//spec:arg root b.Config
//spec:arg bundleRoot b.BundleRootPath
func bundleRelativeInclude(raw []string, root config.Root, bundleRoot string) ([]string, diag.Diagnostics) {
	out, err := relativeToBundleRoot(root, bundleRoot, "include", raw, true)
	return out, diag.FromErr(err)
}

//spec:let
//spec:arg raw sync.exclude@raw
//spec:arg root b.Config
//spec:arg bundleRoot b.BundleRootPath
func bundleRelativeExclude(raw []string, root config.Root, bundleRoot string) ([]string, diag.Diagnostics) {
	out, err := relativeToBundleRoot(root, bundleRoot, "exclude", raw, true)
	return out, diag.FromErr(err)
}

// The default sync path is the bundle root, which the sync paths are relative to. A reference
// written in place of the sequence is resolved later, so the default is not set then.
//
//spec:default sync.paths
//spec:arg reference sync.paths@raw
func defaultSyncPaths(reference string) []string {
	if reference != "" {
		return nil
	}
	return []string{"."}
}

// computeSyncRoot finds the innermost path that contains the specified path. It traverses up the
// root path until it finds the innermost path. If the path does not exist, it returns an empty
// string.
//
// See "sync_test.go" for examples.
func computeSyncRoot(path, root string) string {
	for !filepath.IsLocal(path) {
		// Break if we have reached the root of the filesystem.
		dir := filepath.Dir(root)
		if dir == root {
			return ""
		}

		// Update the sync path as we navigate up the directory tree.
		path = filepath.Join(filepath.Base(root), path)

		// Move up the directory tree.
		root = dir
	}

	return filepath.Clean(root)
}

// syncRoot is the root path of the files to synchronize, and the bundle root relative to it.
type syncRoot struct {
	path string
	rel  string
}

// syncRootOf infers the root path of all files to synchronize: the sync root may be the bundle root
// or an ancestor of it, but never a descendant. Every sync path must be below it. The sync paths are
// relative to the bundle root, so every path that escapes the filesystem is reported.
//
//spec:let
//spec:arg root b.Config
//spec:arg bundleRoot b.BundleRootPath
func syncRootOf(bundleRelativePaths []string, root config.Root, bundleRoot string) (syncRoot, diag.Diagnostics) {
	// Use the bundle root path as the starting point for inferring the sync root path.
	bundleRootPath := filepath.Clean(bundleRoot)

	// Infer the sync root path by looking at each one of the sync paths.
	// Every sync path must be a descendant of the final sync root path.
	syncRootPath := bundleRootPath
	for _, path := range bundleRelativePaths {
		computedPath := computeSyncRoot(path, bundleRootPath)
		if computedPath == "" {
			continue
		}

		// Update sync root path if the computed root path is an ancestor of the current sync root path.
		if len(computedPath) < len(syncRootPath) {
			syncRootPath = computedPath
		}
	}

	// The new sync root path can only be an ancestor of the previous root path.
	// Compute the relative path from the sync root to the bundle root.
	rel, err := filepath.Rel(syncRootPath, bundleRootPath)
	if err != nil {
		return syncRoot{}, diag.FromErr(err)
	}

	// If during computation of the sync root path we hit the root of the filesystem,
	// then one or more of the sync paths are outside the filesystem.
	// Check if this happened by verifying that none of the paths escape the root
	// when joined with the sync root path.
	var diags diag.Diagnostics
	for i, path := range bundleRelativePaths {
		if filepath.IsLocal(filepath.Join(rel, path)) {
			continue
		}

		syncPath := structpath.NewPath(nil, "sync", "paths", i)
		diags = append(diags, diag.Diagnostic{
			Severity:  diag.Error,
			Summary:   fmt.Sprintf("invalid sync path %q", path),
			Locations: root.GetLocationsOf(syncPath),
			Paths:     []*structpath.PathNode{syncPath},
		})
	}
	return syncRoot{path: syncRootPath, rel: rel}, diags
}

// The sync paths are relative to the sync root.
//
//spec:rewrite sync.paths
func pathsRelativeToSyncRoot(bundleRelativePaths []string, syncRootOf syncRoot) []string {
	out := make([]string, len(bundleRelativePaths))
	for i, p := range bundleRelativePaths {
		out[i] = filepath.Join(syncRootOf.rel, p)
	}
	return out
}

// The include and exclude patterns are relative to the sync root, with Unix-style slashes: the file
// matching of include and exclude needs them.
//
//spec:rewrite sync.include
func includeRelativeToSyncRoot(bundleRelativeInclude []string, syncRootOf syncRoot) []string {
	return patternsRelativeToSyncRoot(bundleRelativeInclude, syncRootOf)
}

//spec:rewrite sync.exclude
func excludeRelativeToSyncRoot(bundleRelativeExclude []string, syncRootOf syncRoot) []string {
	return patternsRelativeToSyncRoot(bundleRelativeExclude, syncRootOf)
}

func patternsRelativeToSyncRoot(patterns []string, syncRootOf syncRoot) []string {
	out := make([]string, len(patterns))
	for i, p := range patterns {
		out[i] = filepath.ToSlash(filepath.Join(syncRootOf.rel, p))
	}
	return out
}

//spec:output SyncRoot
func syncRootFS(syncRootOf syncRoot) vfs.Path {
	return vfs.MustNew(syncRootOf.path)
}

//spec:output SyncRootPath
func syncRootPathOf(syncRootOf syncRoot) string {
	return syncRootOf.path
}
