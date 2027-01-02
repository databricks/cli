package mutator

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/dyn/dynvar"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/cli/libs/vfs"
)

type syncInferRoot struct{}

// SyncInferRoot is a mutator that infers the root path of all files to synchronize by looking at the
// paths in the sync configuration. The sync root may be different from the bundle root
// when the user intends to synchronize files outside the bundle root.
//
// The sync root can be equivalent to or an ancestor of the bundle root, but not a descendant.
// That is, the sync root must contain the bundle root.
//
// This mutator requires all sync-related paths and patterns to be relative to the bundle root path.
// This is done by the [RewriteSyncPaths] mutator, which must run before this mutator.
func SyncInferRoot() bundle.Mutator {
	return &syncInferRoot{}
}

func (m *syncInferRoot) Name() string {
	return "SyncInferRoot"
}

// computeRoot finds the innermost path that contains the specified path.
// It traverses up the root path until it finds the innermost path.
// If the path does not exist, it returns an empty string.
//
// See "sync_infer_root_internal_test.go" for examples.
func (m *syncInferRoot) computeRoot(path, root string) string {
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

func (m *syncInferRoot) Apply(ctx context.Context, b *bundle.Bundle) diag.Diagnostics {
	var diags diag.Diagnostics

	// Use the bundle root path as the starting point for inferring the sync root path.
	bundleRootPath := filepath.Clean(b.BundleRootPath)

	// Infer the sync root path by looking at each one of the sync paths.
	// Every sync path must be a descendant of the final sync root path.
	syncRootPath := bundleRootPath
	for _, path := range b.Config.Sync.Paths {
		computedPath := m.computeRoot(path, bundleRootPath)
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
		return diag.FromErr(err)
	}

	// If during computation of the sync root path we hit the root of the filesystem,
	// then one or more of the sync paths are outside the filesystem.
	// Check if this happened by verifying that none of the paths escape the root
	// when joined with the sync root path.
	for i, path := range b.Config.Sync.Paths {
		if filepath.IsLocal(filepath.Join(rel, path)) {
			continue
		}

		syncPath := structpath.NewPath(nil, "sync", "paths", i)
		diags = append(diags, diag.Diagnostic{
			Severity:  diag.Error,
			Summary:   fmt.Sprintf("invalid sync path %q", path),
			Locations: b.Config.GetLocationsOf(syncPath),
			Paths:     []*structpath.PathNode{syncPath},
		})
	}

	if diags.HasError() {
		return diags
	}

	// Update all paths in the sync configuration to be relative to the sync root.
	for i, p := range b.Config.Sync.Paths {
		b.Config.Sync.Paths[i] = filepath.Join(rel, p)
	}

	// Convert include and exclude in the sync block to use Unix-style slashes.
	// This is required for the ignore.GitIgnore we use in libs/fileset to work correctly.
	for i, p := range b.Config.Sync.Include {
		b.Config.Sync.Include[i] = rebasePattern(rel, p)
	}
	for i, p := range b.Config.Sync.Exclude {
		b.Config.Sync.Exclude[i] = rebasePattern(rel, p)
	}

	// Configure the sync root path.
	b.SyncRoot = vfs.MustNew(syncRootPath)
	b.SyncRootPath = syncRootPath
	return nil
}

// rebasePattern rewrites a gitignore-style include or exclude pattern that is
// relative to the bundle root into one relative to the sync root, where rel is
// the bundle root relative to the sync root.
func rebasePattern(rel, pattern string) string {
	// A leading "!" negates the pattern, so it must stay in front.
	pattern, negated := strings.CutPrefix(pattern, "!")

	if rel != "." && !strings.Contains(pattern, "/") && !dynvar.ContainsVariableReference(pattern) {
		// A pattern without a slash matches at any depth. Joining it with rel
		// would anchor it to rel, so match it at any depth below rel instead.
		// The leading slash roots it: go-gitignore leaves "rel/**/name"
		// unrooted, so it would also match "other/rel/x/name".
		// When the sync root is the bundle root (rel is "."), no prefix is needed.
		// Variables resolve after this mutator and may hold a slash, so a
		// pattern with a reference keeps the plain join.
		pattern = "/" + filepath.ToSlash(filepath.Join(rel, "**", pattern))
	} else {
		joined := filepath.ToSlash(filepath.Join(rel, pattern))
		// A pattern that leaves the sync root, such as "/../x" at the bundle root, gets
		// no slash: libs/fileset cleans "/../x" to "/x", which matches inside the sync
		// root. "../x" matches nothing.
		// The sync root itself, which "/" and "./" at the bundle root become, gets no
		// slash either: libs/fileset would clean "/." to "/", which matches every path,
		// while "." matches nothing.
		if namesOrLeavesRoot(joined) {
			pattern = joined
		} else {
			// filepath.Join drops a leading slash, and it cleans away the "../" that
			// anchors "../x" when the sync root is above the bundle root: "app" and
			// "../x" give "x", and "a/app" and "../x" give "a/x", both of which match
			// at any depth.
			pattern = keepAnchor(pattern, joined)
		}
	}

	if negated {
		return "!" + pattern
	}
	return pattern
}
