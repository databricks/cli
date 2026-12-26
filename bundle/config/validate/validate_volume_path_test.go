package validate

import (
	"testing"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/stretchr/testify/assert"
)

// A source-linked deployment ignores workspace.file_path (ApplySyncMode warns about it),
// so a relative one is not an error there. Acceptance tests can't run in that mode: it
// needs the Databricks Runtime.
func TestValidateVolumePathRelativeFilePathIgnoredWhenSourceLinked(t *testing.T) {
	for _, tc := range []struct {
		name     string
		syncMode config.SyncMode
		errors   int
	}{
		{
			name:     "source-linked",
			syncMode: config.SyncModeInPlace,
		},
		{
			name:     "overwrite",
			syncMode: config.SyncModeOverwrite,
			errors:   1,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := &bundle.Bundle{
				Config: config.Root{
					Workspace: config.Workspace{
						RootPath: "/Workspace/Users/someone@example.com/root",
						FilePath: "relative/files",
						SyncMode: tc.syncMode,
					},
				},
			}
			diags := ValidateVolumePath().Apply(t.Context(), b)
			assert.Len(t, diags, tc.errors)
		})
	}
}

// An immutable deployment uploads artifacts into the snapshot, so a written artifact_path
// is never sent and a relative one is not an error there.
func TestValidateVolumePathRelativeArtifactPathIgnoredWhenImmutable(t *testing.T) {
	for _, tc := range []struct {
		name     string
		syncMode config.SyncMode
		errors   int
	}{
		{
			name:     "immutable",
			syncMode: config.SyncModeImmutable,
		},
		{
			name:     "overwrite",
			syncMode: config.SyncModeOverwrite,
			errors:   1,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := &bundle.Bundle{
				Config: config.Root{
					Workspace: config.Workspace{
						RootPath:     "/Workspace/Users/someone@example.com/root",
						ArtifactPath: "relative/artifacts",
						SyncMode:     tc.syncMode,
					},
				},
			}
			diags := ValidateVolumePath().Apply(t.Context(), b)
			assert.Len(t, diags, tc.errors)
		})
	}
}
