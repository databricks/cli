package sync

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/databricks/cli/internal/testutil"
	"github.com/databricks/cli/libs/vfs"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func pendingOptions(t *testing.T) (SyncOptions, string) {
	dir := t.TempDir()
	root := vfs.MustNew(dir)
	return SyncOptions{
		WorktreeRoot:     root,
		LocalRoot:        root,
		Paths:            []string{"."},
		RemotePath:       "/Workspace/remote",
		SnapshotBasePath: t.TempDir(),
		WorkspaceClient:  &databricks.WorkspaceClient{Config: &config.Config{Host: "https://example.test"}},
	}, dir
}

// saveSnapshot saves the snapshot a sync of the current files leaves. With reset, it saves the
// one NewSnapshot rebuilds from the deployment state instead.
func saveSnapshot(t *testing.T, opts SyncOptions, reset bool) {
	require.NoError(t, resolveSnapshotHost(&opts))
	files, err := SyncedFiles(t.Context(), opts)
	require.NoError(t, err)
	var s *Snapshot
	if reset {
		s, err = NewSnapshot(files, &opts)
		require.NoError(t, err)
	} else {
		s, err = newSnapshot(t.Context(), &opts)
		require.NoError(t, err)
		_, err = s.diff(t.Context(), files, nil)
		require.NoError(t, err)
	}
	require.NoError(t, s.Save(t.Context()))
}

func pending(t *testing.T, opts SyncOptions, ignore string) bool {
	changed, err := HasPendingChanges(t.Context(), opts, ignore)
	require.NoError(t, err)
	return changed
}

// A sync of no files saves no snapshot, so an empty root without one has nothing to upload.
func TestHasPendingChangesEmptyRoot(t *testing.T) {
	opts, _ := pendingOptions(t)
	assert.False(t, pending(t, opts, ""))
}

func TestHasPendingChangesFollowsSnapshot(t *testing.T) {
	opts, dir := pendingOptions(t)
	testutil.WriteFile(t, filepath.Join(dir, "a.txt"), "a")
	assert.True(t, pending(t, opts, ""))

	saveSnapshot(t, opts, false)
	assert.False(t, pending(t, opts, ""))
}

// A snapshot rebuilt from the deployment state records the epoch for every file, so the sync
// uploads them all.
func TestHasPendingChangesRebuiltSnapshot(t *testing.T) {
	opts, dir := pendingOptions(t)
	testutil.WriteFile(t, filepath.Join(dir, "a.txt"), "a")
	saveSnapshot(t, opts, true)
	assert.True(t, pending(t, opts, ""))
}

func TestHasPendingChangesIgnoresDeletedIgnoredFile(t *testing.T) {
	opts, dir := pendingOptions(t)
	testutil.WriteFile(t, filepath.Join(dir, "a.txt"), "a")
	testutil.WriteFile(t, filepath.Join(dir, "plan.json"), "{}")
	saveSnapshot(t, opts, false)

	require.NoError(t, os.Remove(filepath.Join(dir, "plan.json")))
	assert.True(t, pending(t, opts, ""))
	assert.False(t, pending(t, opts, "plan.json"))

	// Another deleted file still counts.
	require.NoError(t, os.Remove(filepath.Join(dir, "a.txt")))
	assert.True(t, pending(t, opts, "plan.json"))
}
