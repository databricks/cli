package rules_test

import (
	"fmt"
	"path/filepath"
	"testing"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/rules"
	"github.com/databricks/cli/bundle/internal/bundletest"
	"github.com/databricks/cli/libs/diag"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// locate places every sync value of b in the databricks.yml of the bundle root, as a loaded bundle has them.
func locate(b *bundle.Bundle) {
	file := filepath.Join(b.BundleRootPath, "databricks.yml")
	for i := range b.Config.Sync.Paths {
		bundletest.SetLocation(b, fmt.Sprintf("sync.paths[%d]", i), []diag.Location{{File: file}})
	}
	for i := range b.Config.Sync.Include {
		bundletest.SetLocation(b, fmt.Sprintf("sync.include[%d]", i), []diag.Location{{File: file}})
	}
	for i := range b.Config.Sync.Exclude {
		bundletest.SetLocation(b, fmt.Sprintf("sync.exclude[%d]", i), []diag.Location{{File: file}})
	}
}

func syncBundle(root string, sync config.Sync) *bundle.Bundle {
	return &bundle.Bundle{BundleRootPath: root, Config: config.Root{Sync: sync}}
}

func TestSyncPathsAreRelativeToTheFileTheyAreDefinedIn(t *testing.T) {
	b := syncBundle(".", config.Sync{
		Paths:   []string{".", "lib"},
		Include: []string{"foo", "bar"},
		Exclude: []string{"baz", "qux"},
	})
	bundletest.SetLocation(b, "sync.paths[0]", []diag.Location{{File: "./databricks.yml"}})
	bundletest.SetLocation(b, "sync.paths[1]", []diag.Location{{File: "./databricks.yml"}})
	bundletest.SetLocation(b, "sync.include[0]", []diag.Location{{File: "./file.yml"}})
	bundletest.SetLocation(b, "sync.include[1]", []diag.Location{{File: "./a/file.yml"}})
	bundletest.SetLocation(b, "sync.exclude[0]", []diag.Location{{File: "./a/b/file.yml"}})
	bundletest.SetLocation(b, "sync.exclude[1]", []diag.Location{{File: "./a/b/c/file.yml"}})

	diags := rules.Sync(t.Context(), b)
	require.NoError(t, diags.Error())
	assert.Equal(t, ".", b.SyncRootPath)
	assert.Equal(t, []string{".", "lib"}, b.Config.Sync.Paths)
	assert.Equal(t, []string{"foo", "a/bar"}, b.Config.Sync.Include)
	assert.Equal(t, []string{"a/b/baz", "a/b/c/qux"}, b.Config.Sync.Exclude)
}

func TestSyncPathsInAnAbsoluteBundleRoot(t *testing.T) {
	b := syncBundle("/tmp/dir", config.Sync{
		Paths:   []string{".", "sub"},
		Include: []string{"foo", "bar"},
		Exclude: []string{"baz", "qux"},
	})
	bundletest.SetLocation(b, "sync.paths[0]", []diag.Location{{File: "/tmp/dir/databricks.yml"}})
	bundletest.SetLocation(b, "sync.paths[1]", []diag.Location{{File: "/tmp/dir/databricks.yml"}})
	bundletest.SetLocation(b, "sync.include[0]", []diag.Location{{File: "/tmp/dir/file.yml"}})
	bundletest.SetLocation(b, "sync.include[1]", []diag.Location{{File: "/tmp/dir/a/file.yml"}})
	bundletest.SetLocation(b, "sync.exclude[0]", []diag.Location{{File: "/tmp/dir/a/b/file.yml"}})
	bundletest.SetLocation(b, "sync.exclude[1]", []diag.Location{{File: "/tmp/dir/a/b/c/file.yml"}})

	diags := rules.Sync(t.Context(), b)
	require.NoError(t, diags.Error())
	assert.Equal(t, filepath.FromSlash("/tmp/dir"), b.SyncRootPath)
	assert.Equal(t, []string{".", "sub"}, b.Config.Sync.Paths)
	assert.Equal(t, []string{"foo", "a/bar"}, b.Config.Sync.Include)
	assert.Equal(t, []string{"a/b/baz", "a/b/c/qux"}, b.Config.Sync.Exclude)
}

func TestSyncEmptyIncludeAndExcludeStayEmpty(t *testing.T) {
	b := syncBundle(".", config.Sync{Include: []string{}, Exclude: []string{}})
	diags := rules.Sync(t.Context(), b)
	assert.NoError(t, diags.Error())
	assert.Empty(t, b.Config.Sync.Include)
	assert.Empty(t, b.Config.Sync.Exclude)
}

func TestSyncDefaultPathIsTheBundleRoot(t *testing.T) {
	b := syncBundle("/tmp/some/dir", config.Sync{})
	diags := rules.Sync(t.Context(), b)
	require.NoError(t, diags.Error())
	assert.Equal(t, []string{"."}, b.Config.Sync.Paths)
	assert.Equal(t, filepath.FromSlash("/tmp/some/dir"), b.SyncRootPath)
}

func TestSyncDefaultPathIsKeptWhenSet(t *testing.T) {
	tcases := []struct {
		name   string
		paths  []string
		expect []string
	}{
		{name: "nil", paths: nil, expect: []string{"."}},
		{name: "empty sequence", paths: []string{}, expect: []string{}},
		{name: "non-empty sequence", paths: []string{"something"}, expect: []string{"something"}},
	}

	for _, tcase := range tcases {
		t.Run(tcase.name, func(t *testing.T) {
			b := syncBundle(".", config.Sync{Paths: tcase.paths})
			diags := rules.Sync(t.Context(), b)
			require.NoError(t, diags.Error())
			assert.Equal(t, tcase.expect, b.Config.Sync.Paths)
		})
	}
}

func TestSyncInferRootNominal(t *testing.T) {
	tcases := []struct {
		name    string
		root    string
		syncDir string
	}{
		{name: "absolute", root: "/tmp/some/dir", syncDir: "/tmp/some/dir"},
		{name: "relative", root: "./some/dir", syncDir: "some/dir"},
	}
	for _, tcase := range tcases {
		t.Run(tcase.name, func(t *testing.T) {
			b := syncBundle(tcase.root, config.Sync{
				Paths:   []string{"."},
				Include: []string{"foo", "bar"},
				Exclude: []string{"baz", "qux"},
			})
			locate(b)

			diags := rules.Sync(t.Context(), b)
			require.NoError(t, diags.Error())
			assert.Equal(t, filepath.FromSlash(tcase.syncDir), b.SyncRootPath)

			// The paths are unchanged: the sync root is the bundle root.
			assert.Equal(t, []string{"."}, b.Config.Sync.Paths)
			assert.Equal(t, []string{"foo", "bar"}, b.Config.Sync.Include)
			assert.Equal(t, []string{"baz", "qux"}, b.Config.Sync.Exclude)
		})
	}
}

func TestSyncInferRootParentDirectories(t *testing.T) {
	tcases := []struct {
		name    string
		root    string
		path    string
		syncDir string
		paths   []string
		include []string
	}{
		{
			name:    "parent directory",
			root:    "/tmp/some/dir",
			path:    "../common",
			syncDir: "/tmp/some",
			paths:   []string{"common"},
			include: []string{"dir/foo", "dir/bar"},
		},
		{
			name:    "many parent directories",
			root:    "/tmp/some/dir/that/is/very/deeply/nested",
			path:    "../../../../../../common",
			syncDir: "/tmp/some",
			paths:   []string{"common"},
			include: []string{"dir/that/is/very/deeply/nested/foo", "dir/that/is/very/deeply/nested/bar"},
		},
	}
	for _, tcase := range tcases {
		t.Run(tcase.name, func(t *testing.T) {
			b := syncBundle(tcase.root, config.Sync{
				Paths:   []string{tcase.path},
				Include: []string{"foo", "bar"},
			})
			locate(b)

			diags := rules.Sync(t.Context(), b)
			require.NoError(t, diags.Error())
			assert.Equal(t, filepath.FromSlash(tcase.syncDir), b.SyncRootPath)
			assert.Equal(t, tcase.paths, b.Config.Sync.Paths)
			assert.Equal(t, tcase.include, b.Config.Sync.Include)
		})
	}
}

func TestSyncInferRootMultiplePaths(t *testing.T) {
	b := syncBundle("/tmp/some/bundle/root", config.Sync{
		Paths: []string{"./foo", "../common", "./bar", "../../baz"},
	})
	locate(b)

	diags := rules.Sync(t.Context(), b)
	require.NoError(t, diags.Error())
	assert.Equal(t, filepath.FromSlash("/tmp/some"), b.SyncRootPath)
	assert.Equal(t, filepath.FromSlash("bundle/root/foo"), b.Config.Sync.Paths[0])
	assert.Equal(t, filepath.FromSlash("bundle/common"), b.Config.Sync.Paths[1])
	assert.Equal(t, filepath.FromSlash("bundle/root/bar"), b.Config.Sync.Paths[2])
	assert.Equal(t, filepath.FromSlash("baz"), b.Config.Sync.Paths[3])
}

func TestSyncInferRootSyncRootFromSyncPaths(t *testing.T) {
	tcases := []struct {
		root string
		path string
		out  string
	}{
		// A subdirectory or the bundle root itself doesn't change the sync root.
		{root: "/tmp/some/dir", path: ".", out: "/tmp/some/dir"},
		{root: "/tmp/some/dir", path: "sub", out: "/tmp/some/dir"},
		// The sync root is cleaned even if it doesn't change.
		{root: "/tmp/some/../dir", path: "sub", out: "/tmp/dir"},
		// A parent directory moves the sync root up to the innermost common ancestor.
		{root: "/tmp/some/dir", path: "../common", out: "/tmp/some"},
		{root: "/tmp", path: "../common", out: "/"},
		{root: "foo/bar", path: "../common", out: "foo"},
	}
	for _, tcase := range tcases {
		t.Run(tcase.root+" "+tcase.path, func(t *testing.T) {
			b := syncBundle(tcase.root, config.Sync{Paths: []string{tcase.path}})
			locate(b)

			diags := rules.Sync(t.Context(), b)
			require.NoError(t, diags.Error())
			assert.Equal(t, filepath.FromSlash(tcase.out), filepath.FromSlash(b.SyncRootPath))
		})
	}
}

func TestSyncInferRootInvalidPaths(t *testing.T) {
	b := syncBundle("/tmp/some/dir", config.Sync{
		Paths: []string{
			"../../../../error",
			"../../../thisworks",
			"../../../../../error",
		},
	})
	locate(b)

	diags := rules.Sync(t.Context(), b)
	require.Len(t, diags, 2)
	assert.Equal(t, `invalid sync path "../../../../error"`, diags[0].Summary)
	assert.Equal(t, "/tmp/some/dir/databricks.yml:0:0", diags[0].Locations[0].String())
	assert.Equal(t, "sync.paths[0]", diags[0].Paths[0].String())
	assert.Equal(t, `invalid sync path "../../../../../error"`, diags[1].Summary)
	assert.Equal(t, "/tmp/some/dir/databricks.yml:0:0", diags[1].Locations[0].String())
	assert.Equal(t, "sync.paths[2]", diags[1].Paths[0].String())
}

func TestSyncWithoutSyncBlockUsesTheBundleRoot(t *testing.T) {
	b := &bundle.Bundle{BundleRootPath: "."}
	diags := rules.Sync(t.Context(), b)
	assert.NoError(t, diags.Error())
	assert.Equal(t, []string{"."}, b.Config.Sync.Paths)
	assert.Equal(t, ".", b.SyncRootPath)
}
