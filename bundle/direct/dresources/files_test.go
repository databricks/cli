package dresources

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/libs/sync"
	"github.com/databricks/cli/libs/testserver"
	"github.com/databricks/cli/libs/vfs"
	"github.com/databricks/databricks-sdk-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var testFilesRemotePath = "/Workspace/Users/" + testserver.TestUser.UserName + "/.bundle/test/files"

// testFilesSyncOptions returns sync options for a new local root that holds a.txt, and the root.
func testFilesSyncOptions(t *testing.T, client *databricks.WorkspaceClient) (sync.SyncOptions, string) {
	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, "a.txt"), []byte("a"), 0o600))
	localRoot := vfs.MustNew(root)
	return sync.SyncOptions{
		WorktreeRoot:     localRoot,
		LocalRoot:        localRoot,
		Paths:            []string{"."},
		RemotePath:       testFilesRemotePath,
		SnapshotBasePath: t.TempDir(),
		CurrentUser:      &testserver.TestUser,
		WorkspaceClient:  client,
	}, root
}

// runSync uploads the files as the deploy's own sync does, which saves the local sync snapshot.
func runSync(t *testing.T, opts sync.SyncOptions) {
	s, err := sync.New(t.Context(), opts)
	require.NoError(t, err)
	defer s.Close()
	_, err = s.RunOnce(t.Context())
	require.NoError(t, err)
}

func filesChanged(t *testing.T, ctx context.Context) bool {
	remote, err := (*ResourceFiles)(nil).New(nil).DoRead(ctx, testFilesRemotePath)
	require.NoError(t, err)
	assert.Equal(t, &FilesState{RemotePath: testFilesRemotePath}, (*ResourceFiles)(nil).RemapState(remote))
	return remote.FilesChanged
}

// The node uploads nothing: with no workspace client, any workspace call would fail.
func TestFilesCreateAndUpdateOnlyRecordState(t *testing.T) {
	r := (*ResourceFiles)(nil).New(nil)
	state := r.PrepareState(&resources.Files{RemotePath: testFilesRemotePath, ContentHash: "hash1"})

	id, remote, err := r.DoCreate(t.Context(), state)
	require.NoError(t, err)
	assert.Equal(t, testFilesRemotePath, id)
	assert.Nil(t, remote)

	state.ContentHash = "hash2"
	remote, err = r.DoUpdate(t.Context(), id, state, &PlanEntry{})
	require.NoError(t, err)
	assert.Nil(t, remote)
}

func TestFilesDoReadWithoutSyncOptions(t *testing.T) {
	assert.False(t, filesChanged(t, t.Context()))
}

func TestFilesDoReadFollowsLocalSyncSnapshot(t *testing.T) {
	_, client := setupTestServerClient(t)
	opts, root := testFilesSyncOptions(t, client)
	ctx := WithFilesSyncOptions(t.Context(), opts, "")

	// No snapshot yet: the deploy's sync uploads every file.
	assert.True(t, filesChanged(t, ctx))

	runSync(t, opts)
	assert.False(t, filesChanged(t, ctx))

	// The sync picks files by modification time, so a newer one counts even with the same bytes.
	later := time.Now().Add(time.Hour)
	require.NoError(t, os.Chtimes(filepath.Join(root, "a.txt"), later, later))
	assert.True(t, filesChanged(t, ctx))

	runSync(t, opts)
	require.NoError(t, os.WriteFile(filepath.Join(root, "b.txt"), []byte("b"), 0o600))
	assert.True(t, filesChanged(t, ctx))

	runSync(t, opts)
	require.NoError(t, os.Remove(filepath.Join(root, "b.txt")))
	assert.True(t, filesChanged(t, ctx))
}

func TestFilesDoReadIgnoresGivenFile(t *testing.T) {
	_, client := setupTestServerClient(t)
	opts, root := testFilesSyncOptions(t, client)
	runSync(t, opts)

	require.NoError(t, os.WriteFile(filepath.Join(root, "plan.json"), []byte("{}"), 0o600))
	assert.True(t, filesChanged(t, WithFilesSyncOptions(t.Context(), opts, "")))
	assert.False(t, filesChanged(t, WithFilesSyncOptions(t.Context(), opts, "plan.json")))
}

// A result given for the node's path wins over the snapshot, which here shows no change.
func TestFilesDoReadUsesGivenFilesChanged(t *testing.T) {
	_, client := setupTestServerClient(t)
	opts, _ := testFilesSyncOptions(t, client)
	runSync(t, opts)
	ctx := WithFilesSyncOptions(t.Context(), opts, "")
	require.False(t, filesChanged(t, ctx))

	assert.True(t, filesChanged(t, WithFilesChanged(ctx, testFilesRemotePath, true)))
	assert.False(t, filesChanged(t, WithFilesChanged(ctx, testFilesRemotePath, false)))
	// Without sync options too, so the snapshot isn't read.
	assert.True(t, filesChanged(t, WithFilesChanged(t.Context(), testFilesRemotePath, true)))
}

// A result given for another path leaves DoRead reading the snapshot, which here has none.
func TestFilesDoReadIgnoresFilesChangedForAnotherPath(t *testing.T) {
	_, client := setupTestServerClient(t)
	opts, _ := testFilesSyncOptions(t, client)
	ctx := WithFilesSyncOptions(t.Context(), opts, "")
	assert.True(t, filesChanged(t, WithFilesChanged(ctx, testFilesRemotePath+"2", false)))
	assert.False(t, filesChanged(t, WithFilesChanged(t.Context(), testFilesRemotePath+"2", true)))
}

// Options for another path, such as a stale attach, don't decide for this node.
func TestFilesDoReadIgnoresOptionsForAnotherPath(t *testing.T) {
	_, client := setupTestServerClient(t)
	opts, _ := testFilesSyncOptions(t, client)
	opts.RemotePath += "2"
	assert.False(t, filesChanged(t, WithFilesSyncOptions(t.Context(), opts, "")))
}
