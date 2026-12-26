package rules_test

import (
	"testing"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/bundle/config/rules"
	"github.com/databricks/cli/bundle/internal/bundletest"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/databricks-sdk-go/service/iam"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newBundle(w config.Workspace) *bundle.Bundle {
	w.CurrentUser = &config.User{User: &iam.User{UserName: "jane@doe.com"}}
	return &bundle.Bundle{
		Config: config.Root{
			Bundle:    config.Bundle{Name: "test", Target: "dev"},
			Workspace: w,
		},
	}
}

func apply(t *testing.T, b *bundle.Bundle) {
	t.Helper()
	ctx := env.Set(t.Context(), "__TEST_DATABRICKS_IMMUTABLE_FOLDER", "")
	diags := rules.Workspace(ctx, b)
	require.NoError(t, diags.Error())
}

func TestDefaultWorkspacePaths(t *testing.T) {
	b := newBundle(config.Workspace{})
	apply(t, b)
	w := b.Config.Workspace
	assert.Equal(t, "/Workspace/Users/jane@doe.com/.bundle/test/dev", w.RootPath)
	assert.Equal(t, "/Workspace/Users/jane@doe.com/.bundle/test/dev/files", w.FilePath)
	assert.Equal(t, "/Workspace/Users/jane@doe.com/.bundle/test/dev/artifacts", w.ArtifactPath)
	assert.Equal(t, "/Workspace/Users/jane@doe.com/.bundle/test/dev/state", w.StatePath)
	assert.Equal(t, "/Workspace/Users/jane@doe.com/.bundle/test/dev/resources", w.ResourcePath)
	assert.True(t, b.RootPathIsNameTargetScoped)
}

func TestWrittenWorkspacePathsKeepTheirValue(t *testing.T) {
	b := newBundle(config.Workspace{
		RootPath:     "/Workspace/root",
		FilePath:     "/Workspace/foo/bar",
		ResourcePath: "/Workspace/foo/bar",
		ArtifactPath: "/Workspace/foo/bar",
		StatePath:    "/Workspace/foo/bar",
	})
	apply(t, b)
	w := b.Config.Workspace
	assert.Equal(t, "/Workspace/foo/bar", w.FilePath)
	assert.Equal(t, "/Workspace/foo/bar", w.ResourcePath)
	assert.Equal(t, "/Workspace/foo/bar", w.ArtifactPath)
	assert.Equal(t, "/Workspace/foo/bar", w.StatePath)
}

func TestWorkspacePrefix(t *testing.T) {
	tcases := []struct {
		path     string
		expected string
	}{
		{"/Users/test", "/Workspace/Users/test"},
		{"/Shared/test", "/Workspace/Shared/test"},
		{"/Workspace/Users/test", "/Workspace/Users/test"},
		{"/Volumes/Users/test", "/Volumes/Users/test"},
		{"${workspace.file_path}/test", "${workspace.file_path}/test"},
	}
	for _, tc := range tcases {
		t.Run(tc.path, func(t *testing.T) {
			b := newBundle(config.Workspace{
				RootPath:     tc.path,
				ArtifactPath: tc.path,
				FilePath:     tc.path,
				StatePath:    tc.path,
				ResourcePath: tc.path,
			})
			apply(t, b)
			w := b.Config.Workspace
			assert.Equal(t, tc.expected, w.RootPath)
			assert.Equal(t, tc.expected, w.ArtifactPath)
			assert.Equal(t, tc.expected, w.FilePath)
			assert.Equal(t, tc.expected, w.StatePath)
			assert.Equal(t, tc.expected, w.ResourcePath)
		})
	}
}

func TestWorkspacePrefixPreservesLocations(t *testing.T) {
	b := newBundle(config.Workspace{RootPath: "/Users/test"})
	locations := []diag.Location{{File: "databricks.yml", Line: 42, Column: 5}}
	bundletest.SetLocation(b, "workspace.root_path", locations)
	apply(t, b)
	assert.Equal(t, "/Workspace/Users/test", b.Config.Workspace.RootPath)
	assert.Equal(t, locations, b.Config.GetLocations("workspace.root_path"))
}

func TestExpandWorkspaceRoot(t *testing.T) {
	b := newBundle(config.Workspace{RootPath: "~/foo"})
	apply(t, b)
	assert.Equal(t, "/Workspace/Users/jane@doe.com/foo", b.Config.Workspace.RootPath)
	assert.Equal(t, "/Workspace/Users/jane@doe.com/foo/files", b.Config.Workspace.FilePath)
}

func TestWorkspaceRootOfAnotherUser(t *testing.T) {
	b := newBundle(config.Workspace{RootPath: "/Users/charly@doe.com/foo"})
	apply(t, b)
	assert.Equal(t, "/Workspace/Users/charly@doe.com/foo", b.Config.Workspace.RootPath)
}

// The default paths are taken from the root before its /Workspace prefix: a root of /Workspace
// gets the prefix, the paths below it do not.
func TestDefaultPathsUnderWorkspaceFolder(t *testing.T) {
	b := newBundle(config.Workspace{RootPath: "/Workspace"})
	apply(t, b)
	assert.Equal(t, "/Workspace/Workspace", b.Config.Workspace.RootPath)
	assert.Equal(t, "/Workspace/files", b.Config.Workspace.FilePath)
}

func TestWorkspaceRootWithoutCurrentUser(t *testing.T) {
	// A current user written without a name is not read again, and has no home folder.
	b := newBundle(config.Workspace{RootPath: "~/foo"})
	b.Config.Workspace.CurrentUser = &config.User{User: &iam.User{}}
	diags := rules.Workspace(t.Context(), b)
	require.ErrorContains(t, diags.Error(), "unable to expand workspace root: current user not set")
}

func TestDefaultWorkspaceRootWithoutTarget(t *testing.T) {
	b := newBundle(config.Workspace{})
	b.Config.Bundle.Target = ""
	diags := rules.Workspace(t.Context(), b)
	require.ErrorContains(t, diags.Error(), "unable to define default workspace root: bundle target not selected")
}

func TestRootPathIsNameTargetScoped(t *testing.T) {
	tcases := []struct {
		name     string
		rootPath string
		scoped   bool
	}{
		{"defaulted", "", true},
		{"name and target references", "~/.bundle/${bundle.name}/${bundle.target}", true},
		{"references under another prefix", "/Workspace/Shared/${bundle.name}/${bundle.target}", true},
		{"trailing slash", "~/.bundle/${bundle.name}/${bundle.target}/", true},
		// Already-resolved segments are indistinguishable from a literal path that
		// happens to match, so they do not count.
		{"resolved values", "~/.bundle/test/dev", false},
		{"target only", "~/.bundle/${bundle.target}", false},
		{"name only", "~/.bundle/${bundle.name}", false},
		{"extra segment below", "~/.bundle/${bundle.name}/${bundle.target}/inner", false},
		{"unrelated path", "/Workspace/Shared/some/path", false},
	}
	for _, tc := range tcases {
		t.Run(tc.name, func(t *testing.T) {
			b := newBundle(config.Workspace{RootPath: tc.rootPath})
			apply(t, b)
			assert.Equal(t, tc.scoped, b.RootPathIsNameTargetScoped)
		})
	}
}

func TestImmutableFolderFromTestVariable(t *testing.T) {
	ctx := env.Set(t.Context(), "__TEST_DATABRICKS_IMMUTABLE_FOLDER", "true")
	b := newBundle(config.Workspace{})
	diags := rules.Workspace(ctx, b)
	require.NoError(t, diags.Error())
	assert.Equal(t, config.SyncModeImmutable, b.Config.Workspace.SyncMode)
	assert.Equal(t, resources.SnapshotFullPathRef+"/files", b.Config.Workspace.FilePath)
	assert.Equal(t, resources.SnapshotFullPathRef+"/artifacts", b.Config.Workspace.ArtifactPath)
}

func TestSyncModeWithoutTestVariable(t *testing.T) {
	b := newBundle(config.Workspace{})
	apply(t, b)
	assert.Empty(t, b.Config.Workspace.SyncMode)

	// An immutable sync mode is kept when the variable is not set.
	b = newBundle(config.Workspace{SyncMode: config.SyncModeImmutable})
	apply(t, b)
	assert.Equal(t, config.SyncModeImmutable, b.Config.Workspace.SyncMode)
}

func TestImmutableFolderFromDeprecatedSetting(t *testing.T) {
	b := newBundle(config.Workspace{})
	b.Config.Experimental = &config.Experimental{ImmutableFolder: new(true)}
	apply(t, b)
	assert.Empty(t, b.Config.Workspace.SyncMode)
	assert.Equal(t, resources.SnapshotFullPathRef+"/files", b.Config.Workspace.FilePath)
}
