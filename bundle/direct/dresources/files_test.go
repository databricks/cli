package dresources

import (
	"context"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/libs/filer"
	"github.com/databricks/cli/libs/sync"
	"github.com/databricks/cli/libs/testserver"
	"github.com/databricks/cli/libs/vfs"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/service/workspace"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var testFilesRemotePath = "/Workspace/Users/" + testserver.TestUser.UserName + "/.bundle/test/files"

// withTestFilesSyncOptions attaches sync options for a new local root that holds a.txt, and
// returns the root.
func withTestFilesSyncOptions(t *testing.T, ctx context.Context) (context.Context, string) {
	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, "a.txt"), []byte("a"), 0o600))
	localRoot := vfs.MustNew(root)
	return WithFilesSyncOptions(ctx, sync.SyncOptions{
		WorktreeRoot:     localRoot,
		LocalRoot:        localRoot,
		Paths:            []string{"."},
		RemotePath:       testFilesRemotePath,
		SnapshotBasePath: t.TempDir(),
		CurrentUser:      &testserver.TestUser,
	}), root
}

func readRemoteFile(t *testing.T, client *databricks.WorkspaceClient, name string) string {
	f, err := filer.NewWorkspaceFilesClient(client, testFilesRemotePath)
	require.NoError(t, err)
	r, err := f.Read(t.Context(), name)
	require.NoError(t, err)
	defer r.Close()
	b, err := io.ReadAll(r)
	require.NoError(t, err)
	return string(b)
}

func TestFilesCreateAndUpdateSyncFiles(t *testing.T) {
	_, client := setupTestServerClient(t)
	ctx, root := withTestFilesSyncOptions(t, t.Context())
	r := (*ResourceFiles)(nil).New(client)
	state := r.PrepareState(&resources.Files{RemotePath: testFilesRemotePath, ContentHash: "hash1"})

	id, _, err := r.DoCreate(ctx, state)
	require.NoError(t, err)
	assert.Equal(t, testFilesRemotePath, id)
	assert.Equal(t, "a", readRemoteFile(t, client, "a.txt"))

	remote, err := r.DoRead(ctx, id)
	require.NoError(t, err)
	assert.Equal(t, &FilesState{RemotePath: testFilesRemotePath}, r.RemapState(remote))

	require.NoError(t, os.WriteFile(filepath.Join(root, "a.txt"), []byte("changed"), 0o600))
	// The incremental sync uploads a file only when its mtime moved past the snapshot's, which a
	// coarse filesystem clock may not show for two writes this close together.
	later := time.Now().Add(time.Hour)
	require.NoError(t, os.Chtimes(filepath.Join(root, "a.txt"), later, later))
	require.NoError(t, os.WriteFile(filepath.Join(root, "b.txt"), []byte("b"), 0o600))
	state.ContentHash = "hash2"
	_, err = r.DoUpdate(ctx, id, state, &PlanEntry{})
	require.NoError(t, err)
	assert.Equal(t, "changed", readRemoteFile(t, client, "a.txt"))
	assert.Equal(t, "b", readRemoteFile(t, client, "b.txt"))
}

// The local sync snapshot still lists the files of a deleted remote directory as uploaded, so a
// create there must upload every file.
func TestFilesCreateAfterRemoteDirectoryDeleted(t *testing.T) {
	_, client := setupTestServerClient(t)
	ctx, _ := withTestFilesSyncOptions(t, t.Context())
	r := (*ResourceFiles)(nil).New(client)
	state := r.PrepareState(&resources.Files{RemotePath: testFilesRemotePath, ContentHash: "hash1"})

	_, _, err := r.DoCreate(ctx, state)
	require.NoError(t, err)
	require.NoError(t, client.Workspace.Delete(ctx, workspace.Delete{Path: testFilesRemotePath, Recursive: true}))
	_, err = r.DoRead(ctx, testFilesRemotePath)
	require.True(t, apierr.IsMissing(err), "DoRead after delete: %v", err)

	_, _, err = r.DoCreate(ctx, state)
	require.NoError(t, err)
	assert.Equal(t, "a", readRemoteFile(t, client, "a.txt"))
}

// A create over an existing directory, such as a deployment's first after files.Upload, syncs from
// the snapshot, so it removes the remote copy of a file deleted locally. A full sync would keep it,
// since it starts from no snapshot.
func TestFilesCreateOverExistingDirectoryRemovesDeletedFiles(t *testing.T) {
	_, client := setupTestServerClient(t)
	ctx, root := withTestFilesSyncOptions(t, t.Context())
	r := (*ResourceFiles)(nil).New(client)
	state := r.PrepareState(&resources.Files{RemotePath: testFilesRemotePath, ContentHash: "hash1"})

	require.NoError(t, os.WriteFile(filepath.Join(root, "b.txt"), []byte("b"), 0o600))
	_, _, err := r.DoCreate(ctx, state)
	require.NoError(t, err)
	require.Equal(t, "b", readRemoteFile(t, client, "b.txt"))

	require.NoError(t, os.Remove(filepath.Join(root, "b.txt")))
	_, _, err = r.DoCreate(ctx, state)
	require.NoError(t, err)

	f, err := filer.NewWorkspaceFilesClient(client, testFilesRemotePath)
	require.NoError(t, err)
	_, err = f.Stat(t.Context(), "b.txt")
	assert.ErrorIs(t, err, fs.ErrNotExist)
	assert.Equal(t, "a", readRemoteFile(t, client, "a.txt"))
}

// A full sync removes the stale snapshot before it can fail, so a later create that finds the
// directory and syncs incrementally still uploads every file.
func TestFilesCreateRetryAfterFailedFullSync(t *testing.T) {
	_, client := setupTestServerClient(t)
	ctx, _ := withTestFilesSyncOptions(t, t.Context())
	r := (*ResourceFiles)(nil).New(client)
	state := r.PrepareState(&resources.Files{RemotePath: testFilesRemotePath, ContentHash: "hash1"})

	_, _, err := r.DoCreate(ctx, state)
	require.NoError(t, err)
	require.NoError(t, client.Workspace.Delete(ctx, workspace.Delete{Path: testFilesRemotePath, Recursive: true}))

	// The full sync (the directory is missing) fails locally, on a local root that is gone, before
	// it uploads or creates anything. The directory a partial upload would leave is then recreated
	// by hand.
	opts := ctx.Value(filesSyncOptionsType{}).(sync.SyncOptions)
	opts.LocalRoot = vfs.MustNew(filepath.Join(t.TempDir(), "missing"))
	opts.WorktreeRoot = opts.LocalRoot
	_, _, err = r.DoCreate(WithFilesSyncOptions(ctx, opts), state)
	require.Error(t, err)
	require.NoError(t, client.Workspace.MkdirsByPath(ctx, testFilesRemotePath))

	_, _, err = r.DoCreate(ctx, state)
	require.NoError(t, err)
	assert.Equal(t, "a", readRemoteFile(t, client, "a.txt"))
}

// The plan reads the directory, but it can be deleted before apply, as when a saved plan is
// applied later. The update then finds it missing and uploads every file, not only the changed
// ones the snapshot would pick.
func TestFilesUpdateAfterRemoteDirectoryDeleted(t *testing.T) {
	_, client := setupTestServerClient(t)
	ctx, root := withTestFilesSyncOptions(t, t.Context())
	r := (*ResourceFiles)(nil).New(client)
	state := r.PrepareState(&resources.Files{RemotePath: testFilesRemotePath, ContentHash: "hash1"})

	id, _, err := r.DoCreate(ctx, state)
	require.NoError(t, err)
	require.NoError(t, client.Workspace.Delete(ctx, workspace.Delete{Path: testFilesRemotePath, Recursive: true}))

	require.NoError(t, os.WriteFile(filepath.Join(root, "b.txt"), []byte("b"), 0o600))
	state.ContentHash = "hash2"
	_, err = r.DoUpdate(ctx, id, state, &PlanEntry{})
	require.NoError(t, err)
	assert.Equal(t, "a", readRemoteFile(t, client, "a.txt"))
	assert.Equal(t, "b", readRemoteFile(t, client, "b.txt"))
}

func TestFilesDoReadMissingDirectory(t *testing.T) {
	_, client := setupTestServerClient(t)
	r := (*ResourceFiles)(nil).New(client)
	_, err := r.DoRead(t.Context(), testFilesRemotePath)
	assert.True(t, apierr.IsMissing(err), "DoRead: %v", err)
}

func TestFilesSyncWithoutOptionsFails(t *testing.T) {
	_, client := setupTestServerClient(t)
	r := (*ResourceFiles)(nil).New(client)
	_, _, err := r.DoCreate(t.Context(), &FilesState{RemotePath: testFilesRemotePath})
	assert.ErrorContains(t, err, "no sync options")
}

// The options' ProtectedPaths are relative to their RemotePath, so a sync elsewhere is refused.
func TestFilesSyncToAnotherPathFails(t *testing.T) {
	_, client := setupTestServerClient(t)
	ctx, _ := withTestFilesSyncOptions(t, t.Context())
	r := (*ResourceFiles)(nil).New(client)
	_, _, err := r.DoCreate(ctx, &FilesState{RemotePath: testFilesRemotePath + "2"})
	assert.ErrorContains(t, err, "the sync options are for")
}
