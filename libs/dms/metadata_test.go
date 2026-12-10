package dms

import (
	"testing"

	"github.com/databricks/databricks-sdk-go/service/bundledeployments"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNextVersion(t *testing.T) {
	for _, tt := range []struct {
		last string
		want int
	}{
		{"", 1},
		{"4", 5},
	} {
		got, err := NextVersion(tt.last)
		require.NoError(t, err)
		assert.Equal(t, tt.want, got)
	}

	_, err := NextVersion("not-a-number")
	assert.ErrorContains(t, err, "last_version_id")
}

func TestResourceNames(t *testing.T) {
	// One format each, so a call only ever passes ids.
	assert.Equal(t, "deployments/dep-1", DeploymentName("dep-1"))
	assert.Equal(t, "deployments/dep-1/versions/2", VersionName("dep-1", 2))
}

func TestDeploymentIDFromName(t *testing.T) {
	id, err := DeploymentIDFromName("deployments/abc-123")
	require.NoError(t, err)
	assert.Equal(t, "abc-123", id)

	_, err = DeploymentIDFromName("abc-123")
	assert.Error(t, err)

	_, err = DeploymentIDFromName("deployments/")
	assert.Error(t, err)
}

func TestCleanPath(t *testing.T) {
	for _, tt := range []struct {
		in   string
		want string
	}{
		{
			in: "",
		},
		{
			in:   "/",
			want: "/",
		},
		{
			in:   "//",
			want: "/",
		},
		{
			in:   "/a/b",
			want: "/a/b",
		},
		{
			in:   "/a//b",
			want: "/a/b",
		},
		{
			in:   "/a/b/",
			want: "/a/b",
		},
		{
			in:   "//a///b//c///",
			want: "/a/b/c",
		},
	} {
		assert.Equal(t, tt.want, CleanPath(tt.in), "input %q", tt.in)
	}
}

func TestDeploymentCleansWorkspacePaths(t *testing.T) {
	m := Metadata{Workspace: &bundledeployments.WorkspaceInfo{
		RootPath:       "/Users//me/.bundle/x/",
		FilePath:       "/Users/me/.bundle/x//files/",
		GitFolderPath:  "",
		BundleRootPath: "sub/dir",
		SourceLinked:   true,
	}}
	ws := m.Deployment().WorkspaceInfo
	assert.Equal(t, "/Users/me/.bundle/x", ws.RootPath)
	assert.Equal(t, "/Users/me/.bundle/x/files", ws.FilePath)
	assert.Empty(t, ws.GitFolderPath)
	assert.Equal(t, "sub/dir", ws.BundleRootPath)
	assert.True(t, ws.SourceLinked)
	assert.Equal(t, "/Users//me/.bundle/x/", m.Workspace.RootPath, "the input is not modified")
	assert.Nil(t, Metadata{}.Deployment().WorkspaceInfo)
}

func TestStaleFieldsComparesCleanedConfigToStored(t *testing.T) {
	m := Metadata{DisplayName: "n", Workspace: &bundledeployments.WorkspaceInfo{RootPath: "/a//b/", FilePath: "/a/b//files"}}
	stored := &bundledeployments.Deployment{DisplayName: "n", WorkspaceInfo: &bundledeployments.WorkspaceInfo{RootPath: "/a/b", FilePath: "/a/b/files"}}
	assert.Empty(t, m.StaleFields(stored))

	// An unclean stored record is fixed by an update.
	stored.WorkspaceInfo.RootPath = "/a//b/"
	assert.Equal(t, "workspace_info", m.StaleFields(stored))

	stored.WorkspaceInfo.RootPath = "/a/c"
	assert.Equal(t, "workspace_info", m.StaleFields(stored))
}
