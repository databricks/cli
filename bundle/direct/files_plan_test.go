package direct

import (
	"testing"

	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/bundle/direct/dresources"
	"github.com/databricks/cli/libs/structs/structdiff"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// planFiles classifies the files node the way CalculatePlan does for a node in state whose
// remote exists: it diffs the saved state and the remapped remote against the local state.
func planFiles(t *testing.T, saved, local *dresources.FilesState, remote *dresources.FilesRemote) (deployplan.ActionType, deployplan.Changes) {
	t.Helper()
	adapters, err := dresources.InitAll(nil)
	require.NoError(t, err)
	adapter := adapters["internal_files"]

	localDiff, err := structdiff.GetStructDiff(saved, local, nil)
	require.NoError(t, err)
	remoteComparable, err := adapter.RemapState(remote)
	require.NoError(t, err)
	remoteDiff, err := structdiff.GetStructDiff(remoteComparable, local, nil)
	require.NoError(t, err)

	changes, err := prepareChanges(t.Context(), adapter, localDiff, remoteDiff, saved, remoteComparable)
	require.NoError(t, err)
	require.NoError(t, addPerFieldActions(t.Context(), adapter, changes, local, remote, nil))
	return getMaxAction(changes), changes
}

func TestFilesPlan(t *testing.T) {
	const path = "/Workspace/Users/someone/.bundle/files"
	saved := &dresources.FilesState{RemotePath: path, ContentHash: "hash1"}
	unchanged := &dresources.FilesRemote{RemotePath: path, FilesChanged: false}
	filesChanged := &dresources.FilesRemote{RemotePath: path, FilesChanged: true}

	tests := []struct {
		name   string
		local  *dresources.FilesState
		remote *dresources.FilesRemote
		action deployplan.ActionType
	}{
		{
			// The remote side has no content hash, which must not read as drift.
			name:   "nothing changed",
			local:  &dresources.FilesState{RemotePath: path, ContentHash: "hash1"},
			remote: unchanged,
			action: deployplan.Skip,
		},
		{
			// The sync would upload a file whose modification time moved, even with the same bytes.
			name:   "synced files changed by modification time",
			local:  &dresources.FilesState{RemotePath: path, ContentHash: "hash1"},
			remote: filesChanged,
			action: deployplan.Update,
		},
		{
			// As for an artifact with new bytes.
			name:   "content hash changed",
			local:  &dresources.FilesState{RemotePath: path, ContentHash: "hash2"},
			remote: unchanged,
			action: deployplan.Update,
		},
		{
			name:   "synced files and content hash changed",
			local:  &dresources.FilesState{RemotePath: path, ContentHash: "hash2"},
			remote: filesChanged,
			action: deployplan.Update,
		},
		{
			name:   "remote path changed",
			local:  &dresources.FilesState{RemotePath: path + "2", ContentHash: "hash1"},
			remote: unchanged,
			action: deployplan.Recreate,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			action, changes := planFiles(t, saved, tc.local, tc.remote)
			assert.Equal(t, tc.action, action, "changes: %v", changes)
		})
	}
}

// With an unchanged config, the remote's empty content hash is classified as a skip because the
// field is missing in the remote, not as an update.
func TestFilesPlanContentHashIsNotRemoteDrift(t *testing.T) {
	state := &dresources.FilesState{RemotePath: "/p", ContentHash: "hash1"}
	_, changes := planFiles(t, state, state, &dresources.FilesRemote{RemotePath: "/p"})

	require.Contains(t, changes, "content_hash")
	assert.Equal(t, deployplan.Skip, changes["content_hash"].Action)
	assert.Equal(t, deployplan.ReasonMissingInRemote, changes["content_hash"].Reason)
}

func TestFilesPlanFilesChangedReason(t *testing.T) {
	state := &dresources.FilesState{RemotePath: "/p", ContentHash: "hash1"}
	_, changes := planFiles(t, state, state, &dresources.FilesRemote{RemotePath: "/p", FilesChanged: true})

	require.Contains(t, changes, "content_hash")
	assert.Equal(t, deployplan.Update, changes["content_hash"].Action)
	assert.Equal(t, "files_changed", changes["content_hash"].Reason)
}
