package sync

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/databricks/cli/libs/vfs"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/config"
	"github.com/databricks/databricks-sdk-go/experimental/mocks"
	"github.com/databricks/databricks-sdk-go/service/iam"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

// The snapshot of a deleted remote path must be gone before the path is created again:
// a run interrupted after that would otherwise leave it for the next run, which finds
// the path and would trust it (https://github.com/databricks/cli/issues/1976).
func TestNewRemovesSnapshotBeforeCreatingMissingRemotePath(t *testing.T) {
	const remotePath = "/Workspace/Users/u/.bundle/b/default/files"
	localDir := t.TempDir()
	opts := SyncOptions{
		WorktreeRoot:     vfs.MustNew(localDir),
		LocalRoot:        vfs.MustNew(localDir),
		Paths:            []string{"."},
		RemotePath:       remotePath,
		Host:             "https://example.test",
		SnapshotBasePath: t.TempDir(),
		CurrentUser:      &iam.User{UserName: "u"},
	}
	snapshotPath, err := SnapshotPath(&opts)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(snapshotPath, []byte("{}"), 0o644))

	m := mocks.NewMockWorkspaceClient(t)
	m.WorkspaceClient.Config = &config.Config{Host: opts.Host}
	opts.WorkspaceClient = m.WorkspaceClient
	api := m.GetMockWorkspaceAPI()
	api.EXPECT().GetStatusByPath(mock.Anything, remotePath).
		Return(nil, &apierr.APIError{StatusCode: http.StatusNotFound, ErrorCode: "RESOURCE_DOES_NOT_EXIST"}).
		Once()
	// Stands in for a run that dies once the directory is created.
	createErr := errors.New("interrupted")
	api.EXPECT().MkdirsByPath(mock.Anything, remotePath).
		Run(func(context.Context, string) {
			assert.NoFileExists(t, snapshotPath)
		}).
		Return(createErr).
		Once()

	_, err = New(t.Context(), opts)
	assert.ErrorIs(t, err, createErr)
	assert.NoFileExists(t, snapshotPath)
}

// A dry run over a missing remote path has object ID 0, like a snapshot from an older
// CLI, so only the missing path keeps New from loading that snapshot.
func TestNewDryRunOverMissingRemotePathIgnoresIDLessSnapshot(t *testing.T) {
	const remotePath = "/Workspace/Users/u/.bundle/b/default/files"
	localDir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(localDir, "foo.txt"), []byte("foo"), 0o644))
	opts := SyncOptions{
		WorktreeRoot:     vfs.MustNew(localDir),
		LocalRoot:        vfs.MustNew(localDir),
		Paths:            []string{"."},
		RemotePath:       remotePath,
		Host:             "https://example.test",
		SnapshotBasePath: t.TempDir(),
		CurrentUser:      &iam.User{UserName: "u"},
		DryRun:           true,
	}
	snapshotPath, err := SnapshotPath(&opts)
	require.NoError(t, err)
	// Saved without RemoteObjectID, as an older CLI does. Its mtime is later than the
	// file's, so a loaded snapshot would treat foo.txt as already synced.
	saved := &Snapshot{
		snapshotPath: snapshotPath,
		Version:      LatestSnapshotVersion,
		Host:         opts.Host,
		RemotePath:   remotePath,
		SnapshotState: &SnapshotState{
			LastModifiedTimes:  map[string]time.Time{"foo.txt": time.Now().Add(time.Hour)},
			LocalToRemoteNames: map[string]string{"foo.txt": "foo.txt"},
			RemoteToLocalNames: map[string]string{"foo.txt": "foo.txt"},
		},
	}
	require.NoError(t, saved.Save(t.Context()))

	m := mocks.NewMockWorkspaceClient(t)
	m.WorkspaceClient.Config = &config.Config{Host: opts.Host}
	opts.WorkspaceClient = m.WorkspaceClient
	// No MkdirsByPath expectation: a dry run must not create the directory.
	m.GetMockWorkspaceAPI().EXPECT().GetStatusByPath(mock.Anything, remotePath).
		Return(nil, &apierr.APIError{StatusCode: http.StatusNotFound, ErrorCode: "RESOURCE_DOES_NOT_EXIST"}).
		Once()

	s, err := New(t.Context(), opts)
	require.NoError(t, err)
	_, err = s.RunOnce(t.Context())
	require.NoError(t, err)
	assert.Equal(t, FileCounts{Uploaded: 1}, s.FileCounts())
}
