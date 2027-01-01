package mutator_test

import (
	"path/filepath"
	"testing"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/mutator"
	"github.com/databricks/cli/bundle/internal/bundletest"
	"github.com/databricks/cli/libs/diag"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSyncInferRoot_NominalAbsolute(t *testing.T) {
	b := &bundle.Bundle{
		BundleRootPath: "/tmp/some/dir",
		Config: config.Root{
			Sync: config.Sync{
				Paths: []string{
					".",
				},
				Include: []string{
					"foo",
					"bar",
				},
				Exclude: []string{
					"baz",
					"qux",
				},
			},
		},
	}

	ctx := t.Context()
	diags := bundle.Apply(ctx, b, mutator.SyncInferRoot())
	assert.NoError(t, diags.Error())
	assert.Equal(t, filepath.FromSlash("/tmp/some/dir"), b.SyncRootPath)

	// Check that the paths are unchanged.
	assert.Equal(t, []string{"."}, b.Config.Sync.Paths)
	assert.Equal(t, []string{"foo", "bar"}, b.Config.Sync.Include)
	assert.Equal(t, []string{"baz", "qux"}, b.Config.Sync.Exclude)
}

func TestSyncInferRoot_NominalRelative(t *testing.T) {
	b := &bundle.Bundle{
		BundleRootPath: "./some/dir",
		Config: config.Root{
			Sync: config.Sync{
				Paths: []string{
					".",
				},
				Include: []string{
					"foo",
					"bar",
				},
				Exclude: []string{
					"baz",
					"qux",
				},
			},
		},
	}

	ctx := t.Context()
	diags := bundle.Apply(ctx, b, mutator.SyncInferRoot())
	assert.NoError(t, diags.Error())
	assert.Equal(t, filepath.FromSlash("some/dir"), b.SyncRootPath)

	// Check that the paths are unchanged.
	assert.Equal(t, []string{"."}, b.Config.Sync.Paths)
	assert.Equal(t, []string{"foo", "bar"}, b.Config.Sync.Include)
	assert.Equal(t, []string{"baz", "qux"}, b.Config.Sync.Exclude)
}

func TestSyncInferRoot_ParentDirectory(t *testing.T) {
	b := &bundle.Bundle{
		BundleRootPath: "/tmp/some/dir",
		Config: config.Root{
			Sync: config.Sync{
				Paths: []string{
					"../common",
				},
				Include: []string{
					"foo",
					"bar",
				},
				Exclude: []string{
					"baz",
					"qux",
				},
			},
		},
	}

	ctx := t.Context()
	diags := bundle.Apply(ctx, b, mutator.SyncInferRoot())
	assert.NoError(t, diags.Error())
	assert.Equal(t, filepath.FromSlash("/tmp/some"), b.SyncRootPath)

	// Check that the paths are updated.
	// Patterns without a slash keep matching at any depth below the bundle root.
	assert.Equal(t, []string{"common"}, b.Config.Sync.Paths)
	assert.Equal(t, []string{"/dir/**/foo", "/dir/**/bar"}, b.Config.Sync.Include)
	assert.Equal(t, []string{"/dir/**/baz", "/dir/**/qux"}, b.Config.Sync.Exclude)
}

func TestSyncInferRoot_ManyParentDirectories(t *testing.T) {
	b := &bundle.Bundle{
		BundleRootPath: "/tmp/some/dir/that/is/very/deeply/nested",
		Config: config.Root{
			Sync: config.Sync{
				Paths: []string{
					"../../../../../../common",
				},
				Include: []string{
					"foo",
					"bar",
				},
				Exclude: []string{
					"baz",
					"qux",
				},
			},
		},
	}

	ctx := t.Context()
	diags := bundle.Apply(ctx, b, mutator.SyncInferRoot())
	assert.NoError(t, diags.Error())
	assert.Equal(t, filepath.FromSlash("/tmp/some"), b.SyncRootPath)

	// Check that the paths are updated.
	assert.Equal(t, []string{"common"}, b.Config.Sync.Paths)
	assert.Equal(t, []string{
		"/dir/that/is/very/deeply/nested/**/foo",
		"/dir/that/is/very/deeply/nested/**/bar",
	}, b.Config.Sync.Include)
	assert.Equal(t, []string{
		"/dir/that/is/very/deeply/nested/**/baz",
		"/dir/that/is/very/deeply/nested/**/qux",
	}, b.Config.Sync.Exclude)
}

func TestSyncInferRoot_MultiplePaths(t *testing.T) {
	b := &bundle.Bundle{
		BundleRootPath: "/tmp/some/bundle/root",
		Config: config.Root{
			Sync: config.Sync{
				Paths: []string{
					"./foo",
					"../common",
					"./bar",
					"../../baz",
				},
			},
		},
	}

	ctx := t.Context()
	diags := bundle.Apply(ctx, b, mutator.SyncInferRoot())
	assert.NoError(t, diags.Error())
	assert.Equal(t, filepath.FromSlash("/tmp/some"), b.SyncRootPath)

	// Check that the paths are updated.
	assert.Equal(t, filepath.FromSlash("bundle/root/foo"), b.Config.Sync.Paths[0])
	assert.Equal(t, filepath.FromSlash("bundle/common"), b.Config.Sync.Paths[1])
	assert.Equal(t, filepath.FromSlash("bundle/root/bar"), b.Config.Sync.Paths[2])
	assert.Equal(t, filepath.FromSlash("baz"), b.Config.Sync.Paths[3])
}

func TestSyncInferRoot_Error(t *testing.T) {
	b := &bundle.Bundle{
		BundleRootPath: "/tmp/some/dir",
		Config: config.Root{
			Sync: config.Sync{
				Paths: []string{
					"../../../../error",
					"../../../thisworks",
					"../../../../../error",
				},
			},
		},
	}

	bundletest.SetLocation(b, "sync.paths", []diag.Location{{File: "databricks.yml"}})

	ctx := t.Context()
	diags := bundle.Apply(ctx, b, mutator.SyncInferRoot())
	require.Len(t, diags, 2)
	assert.Equal(t, `invalid sync path "../../../../error"`, diags[0].Summary)
	assert.Equal(t, "databricks.yml:0:0", diags[0].Locations[0].String())
	assert.Equal(t, "sync.paths[0]", diags[0].Paths[0].String())
	assert.Equal(t, `invalid sync path "../../../../../error"`, diags[1].Summary)
	assert.Equal(t, "databricks.yml:0:0", diags[1].Locations[0].String())
	assert.Equal(t, "sync.paths[2]", diags[1].Paths[0].String())
}

// RewriteSyncPaths cleans each pattern before SyncInferRoot rebases it, so whether
// a pattern is anchored has to survive both mutators.
func TestSyncInferRoot_AfterRewriteSyncPaths(t *testing.T) {
	tcases := []struct {
		pattern string
		// The pattern relative to the sync root, when it is the bundle root
		// and when sync.paths reaches into the parent directory.
		atBundleRoot string
		atParentRoot string
	}{
		{
			pattern:      "*.csv",
			atBundleRoot: "*.csv",
			atParentRoot: "/app/**/*.csv",
		},
		{
			pattern:      "__pycache__/",
			atBundleRoot: "__pycache__",
			atParentRoot: "/app/**/__pycache__",
		},
		{
			pattern:      "build/",
			atBundleRoot: "build",
			atParentRoot: "/app/**/build",
		},
		{
			pattern:      "!x",
			atBundleRoot: "!x",
			atParentRoot: "!/app/**/x",
		},
		{
			pattern:      "/top.csv",
			atBundleRoot: "/top.csv",
			atParentRoot: "/app/top.csv",
		},
		{
			pattern:      "/build/",
			atBundleRoot: "/build",
			atParentRoot: "/app/build",
		},
		{
			pattern:      "./a.txt",
			atBundleRoot: "/a.txt",
			atParentRoot: "/app/a.txt",
		},
		// go-gitignore matches "build/output" at any depth, so it needs the leading slash too.
		{
			pattern:      "/build/output/",
			atBundleRoot: "/build/output",
			atParentRoot: "/app/build/output",
		},
		{
			pattern:      "./build/output",
			atBundleRoot: "/build/output",
			atParentRoot: "/app/build/output",
		},
		{
			pattern:      "!/build/output",
			atBundleRoot: "!/build/output",
			atParentRoot: "!/app/build/output",
		},
		{
			pattern:      "!/keep.csv",
			atBundleRoot: "!/keep.csv",
			atParentRoot: "!/app/keep.csv",
		},
		{
			pattern:      "!./keep.csv",
			atBundleRoot: "!/keep.csv",
			atParentRoot: "!/app/keep.csv",
		},
		// A pattern that leaves the sync root gets no leading slash: libs/fileset would
		// clean "/../sibling/skip.txt" to "/sibling/skip.txt" and "!/../x" to "!/x".
		// Under the parent root, it stays inside the sync root and keeps the slash.
		{
			pattern:      "./../sibling/skip.txt",
			atBundleRoot: "../sibling/skip.txt",
			atParentRoot: "/sibling/skip.txt",
		},
		{
			pattern:      "!./../x",
			atBundleRoot: "!../x",
			atParentRoot: "!/x",
		},
		{
			pattern:      "/../shared/skip.txt",
			atBundleRoot: "../shared/skip.txt",
			atParentRoot: "/shared/skip.txt",
		},
		// A negation that leaves the sync root by two levels stays a negation that
		// matches nothing: libs/fileset cleans only what follows the "!", so the first
		// ".." can't cancel it into the positive "x" (TestGlobNegationOutsideRoot).
		{
			pattern:      "!./../../x",
			atBundleRoot: "!../../x",
			atParentRoot: "!../x",
		},
		{
			pattern:      "!./../../*",
			atBundleRoot: "!../../*",
			atParentRoot: "!../*",
		},
		{
			pattern:      "!/../../x",
			atBundleRoot: "!../../x",
			atParentRoot: "!../x",
		},
		{
			pattern:      "!../../x",
			atBundleRoot: "!../../x",
			atParentRoot: "!../x",
		},
		// The slash in the middle anchors "../top.txt" too. Under the parent root, the
		// join cleans it away, so it gets a leading slash instead of matching at any depth.
		{
			pattern:      "../top.txt",
			atBundleRoot: "../top.txt",
			atParentRoot: "/top.txt",
		},
		{
			pattern:      "!../top.txt",
			atBundleRoot: "!../top.txt",
			atParentRoot: "!/top.txt",
		},
		{
			pattern:      "../*.md",
			atBundleRoot: "../*.md",
			atParentRoot: "/*.md",
		},
		// The join also cleans away the "../" when a slash is left, and go-gitignore
		// matches "docs/README.md" at any depth, so it gets a leading slash too.
		{
			pattern:      "../docs/README.md",
			atBundleRoot: "../docs/README.md",
			atParentRoot: "/docs/README.md",
		},
		{
			pattern:      "!../docs/README.md",
			atBundleRoot: "!../docs/README.md",
			atParentRoot: "!/docs/README.md",
		},
		// "../.." and "../**" get no slash under the parent root: libs/fileset would
		// clean "/.." to "/", which matches every path, and go-gitignore matches no
		// relative path with a leading "/**".
		{
			pattern:      "../..",
			atBundleRoot: "../..",
			atParentRoot: "..",
		},
		{
			pattern:      "../**",
			atBundleRoot: "../**",
			atParentRoot: "**",
		},
		{
			pattern:      "/../**",
			atBundleRoot: "../**",
			atParentRoot: "**",
		},
		// The bundle root itself matches nothing at the default sync root, as before:
		// libs/fileset would clean "/." to "/", which matches every path. Under the
		// parent root, "/app" matches every file in the bundle folder.
		{
			pattern:      "./",
			atBundleRoot: ".",
			atParentRoot: "/app",
		},
		{
			pattern:      "/",
			atBundleRoot: ".",
			atParentRoot: "/app",
		},
		{
			pattern:      "!./",
			atBundleRoot: "!.",
			atParentRoot: "!/app",
		},
		{
			pattern:      "!/",
			atBundleRoot: "!.",
			atParentRoot: "!/app",
		},
		{
			pattern:      "src/*.csv",
			atBundleRoot: "src/*.csv",
			atParentRoot: "app/src/*.csv",
		},
		// go-gitignore matches no relative path with a leading "/**",
		// so "/**" and "./**" stay "**" at the bundle root.
		{
			pattern:      "/**",
			atBundleRoot: "**",
			atParentRoot: "/app/**/**",
		},
		{
			pattern:      "./**",
			atBundleRoot: "**",
			atParentRoot: "/app/**/**",
		},
		{
			pattern:      "!/**",
			atBundleRoot: "!**",
			atParentRoot: "!/app/**/**",
		},
		{
			pattern:      "/**/x",
			atBundleRoot: "**/x",
			atParentRoot: "app/**/x",
		},
		{
			pattern:      "**",
			atBundleRoot: "**",
			atParentRoot: "/app/**/**",
		},
		{
			pattern:      "**/x",
			atBundleRoot: "**/x",
			atParentRoot: "app/**/x",
		},
	}

	for _, tc := range tcases {
		got := rewriteSyncPatterns(t, "databricks.yml", []string{"."}, tc.pattern)
		assert.Equal(t, []string{tc.atBundleRoot}, got.Include, tc.pattern)
		assert.Equal(t, []string{tc.atBundleRoot}, got.Exclude, tc.pattern)

		got = rewriteSyncPatterns(t, "databricks.yml", []string{".", "../shared"}, tc.pattern)
		assert.Equal(t, []string{tc.atParentRoot}, got.Include, tc.pattern)
		assert.Equal(t, []string{tc.atParentRoot}, got.Exclude, tc.pattern)
	}
}

// An anchored pattern in an included file is anchored to that file's directory.
func TestSyncInferRoot_AfterRewriteSyncPathsInIncludedFile(t *testing.T) {
	tcases := []struct {
		pattern      string
		atBundleRoot string
		atParentRoot string
	}{
		{
			pattern:      "/foo",
			atBundleRoot: "/resources/foo",
			atParentRoot: "/app/resources/foo",
		},
		{
			pattern:      "./foo",
			atBundleRoot: "/resources/foo",
			atParentRoot: "/app/resources/foo",
		},
		// The slash in the middle anchors the pattern, but joining cleans it away.
		{
			pattern:      "../top.csv",
			atBundleRoot: "/top.csv",
			atParentRoot: "/app/top.csv",
		},
		{
			pattern:      "../sub/x.txt",
			atBundleRoot: "/sub/x.txt",
			atParentRoot: "/app/sub/x.txt",
		},
		// From resources/, "../../x" leaves the bundle root, so its "../" adds no slash:
		// it still matches nothing at the default sync root.
		{
			pattern:      "../../x",
			atBundleRoot: "../x",
			atParentRoot: "/x",
		},
	}

	for _, tc := range tcases {
		got := rewriteSyncPatterns(t, "resources/sync.yml", []string{"."}, tc.pattern)
		assert.Equal(t, []string{tc.atBundleRoot}, got.Include, tc.pattern)
		assert.Equal(t, []string{tc.atBundleRoot}, got.Exclude, tc.pattern)

		got = rewriteSyncPatterns(t, "resources/sync.yml", []string{".", "../shared"}, tc.pattern)
		assert.Equal(t, []string{tc.atParentRoot}, got.Include, tc.pattern)
		assert.Equal(t, []string{tc.atParentRoot}, got.Exclude, tc.pattern)
	}
}

// With the sync root two levels above the bundle root, the join keeps a slash in
// "../top.txt", and go-gitignore would match "some/top.txt" at any depth.
func TestSyncInferRoot_AfterRewriteSyncPathsAtGrandparentRoot(t *testing.T) {
	tcases := []struct {
		pattern string
		out     string
	}{
		{
			pattern: "../top.txt",
			out:     "/some/top.txt",
		},
		{
			pattern: "./../top.txt",
			out:     "/some/top.txt",
		},
		{
			pattern: "!../top.txt",
			out:     "!/some/top.txt",
		},
		{
			pattern: "../../x",
			out:     "/x",
		},
		{
			pattern: "../../../x",
			out:     "../x",
		},
	}

	for _, tc := range tcases {
		got := rewriteSyncPatterns(t, "databricks.yml", []string{".", "../../shared"}, tc.pattern)
		assert.Equal(t, []string{tc.out}, got.Include, tc.pattern)
		assert.Equal(t, []string{tc.out}, got.Exclude, tc.pattern)
	}
}

// rewriteSyncPatterns runs RewriteSyncPaths and SyncInferRoot, like the initialize
// phase does, on a bundle whose databricks.yml has paths in sync.paths and whose file
// (relative to the bundle root) has pattern in sync.include and sync.exclude.
func rewriteSyncPatterns(t *testing.T, file string, paths []string, pattern string) config.Sync {
	b := &bundle.Bundle{
		BundleRootPath: "/tmp/some/app",
		Config: config.Root{
			Sync: config.Sync{
				Paths:   paths,
				Include: []string{pattern},
				Exclude: []string{pattern},
			},
		},
	}
	bundletest.SetLocation(b, "sync", []diag.Location{{File: "/tmp/some/app/databricks.yml"}})
	bundletest.SetLocation(b, "sync.include", []diag.Location{{File: filepath.Join("/tmp/some/app", file)}})
	bundletest.SetLocation(b, "sync.exclude", []diag.Location{{File: filepath.Join("/tmp/some/app", file)}})
	diags := bundle.ApplySeq(t.Context(), b, mutator.RewriteSyncPaths(), mutator.SyncInferRoot())
	require.NoError(t, diags.Error())
	return b.Config.Sync
}
