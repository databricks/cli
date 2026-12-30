package validate

import (
	"testing"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/libs/diag"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestValidateVolumePathNotAbsolute(t *testing.T) {
	for _, tc := range []struct {
		name      string
		workspace config.Workspace
		want      []string
	}{
		{
			name: "absolute paths",
			workspace: config.Workspace{
				RootPath:     "/Workspace/Users/me/.bundle/x",
				FilePath:     "/Workspace/Users/me/.bundle/x/files",
				ArtifactPath: "/Volumes/main/default/v",
			},
		},
		{
			name: "leading reference is left for later resolution",
			workspace: config.Workspace{
				FilePath:     "${resources.snapshots.files.full_path}/files",
				ArtifactPath: "${resources.volumes.v.volume_path}/artifacts",
			},
		},
		{
			name: "reference after a scheme",
			workspace: config.Workspace{
				ArtifactPath: "dbfs:/${resources.volumes.v.volume_path}",
			},
			want: []string{"workspace.artifact_path dbfs:/${resources.volumes.v.volume_path} is not an absolute path: it must start with /, for example /Workspace/... or /Volumes/..."},
		},
		{
			name: "relative file, state and resource paths",
			workspace: config.Workspace{
				FilePath:     "files",
				StatePath:    "state",
				ResourcePath: "resources",
			},
			want: []string{
				"workspace.file_path files is not an absolute path: it must start with /, for example /Workspace/...",
				"workspace.state_path state is not an absolute path: it must start with /, for example /Workspace/...",
				"workspace.resource_path resources is not an absolute path: it must start with /, for example /Workspace/...",
			},
		},
		{
			name: "relative root path is the only error reported",
			workspace: config.Workspace{
				RootPath: "my/root",
				FilePath: "my/root/files",
			},
			want: []string{"workspace.root_path my/root is not an absolute path: it must start with /, for example /Workspace/..."},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := &bundle.Bundle{Config: config.Root{Workspace: tc.workspace}}
			diags := ValidateVolumePath().Apply(t.Context(), b)

			var got []string
			for _, d := range diags {
				got = append(got, d.Summary)
			}
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestValidateVolumePathNotAbsoluteWarnsOnTeardown(t *testing.T) {
	b := &bundle.Bundle{
		Config:                 config.Root{Workspace: config.Workspace{ArtifactPath: "dbfs:/my/artifacts"}},
		AllowStarInResourceKey: true,
	}
	diags := ValidateVolumePath().Apply(t.Context(), b)
	require.Len(t, diags, 1)
	assert.Equal(t, diag.Warning, diags[0].Severity)
}
