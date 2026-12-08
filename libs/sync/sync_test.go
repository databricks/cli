package sync

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/databricks/cli/libs/filer"
	"github.com/databricks/cli/libs/vfs"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/config"
	"github.com/databricks/databricks-sdk-go/experimental/mocks"
	"github.com/databricks/databricks-sdk-go/service/iam"
	"github.com/databricks/databricks-sdk-go/service/workspace"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

// saveSnapshotFromOlderCLI saves a snapshot for opts without RemoteObjectID, as an
// older CLI does, and returns its path. Its mtime for name is later than the file's,
// so the file is uploaded only if the sync does not trust that mtime.
func saveSnapshotFromOlderCLI(t *testing.T, opts *SyncOptions, name string) string {
	snapshotPath, err := SnapshotPath(opts)
	require.NoError(t, err)
	saved := &Snapshot{
		snapshotPath: snapshotPath,
		Version:      LatestSnapshotVersion,
		Host:         opts.Host,
		RemotePath:   opts.RemotePath,
		SnapshotState: &SnapshotState{
			LastModifiedTimes:  map[string]time.Time{name: time.Now().Add(time.Hour)},
			LocalToRemoteNames: map[string]string{name: name},
			RemoteToLocalNames: map[string]string{name: name},
		},
	}
	require.NoError(t, saved.Save(t.Context()))
	return snapshotPath
}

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
	saveSnapshotFromOlderCLI(t, &opts, "foo.txt")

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

// A snapshot from an older CLI cannot tell whether the remote directory is the one it
// was saved for: an older CLI created a deleted directory again empty and kept it. So
// its files are uploaded once, and the sync saves it with the remote object ID.
func TestRunOnceSavesObjectIDInSnapshotFromOlderCLI(t *testing.T) {
	tcs := []struct {
		name    string
		dryRun  bool
		savedID int64
	}{
		{
			name:    "sync",
			savedID: 4001,
		},
		{
			name:   "dry run",
			dryRun: true,
		},
	}

	for _, tc := range tcs {
		t.Run(tc.name, func(t *testing.T) {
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
				DryRun:           tc.dryRun,
			}
			snapshotPath := saveSnapshotFromOlderCLI(t, &opts, "foo.txt")

			m := mocks.NewMockWorkspaceClient(t)
			m.WorkspaceClient.Config = &config.Config{Host: opts.Host}
			opts.WorkspaceClient = m.WorkspaceClient
			m.GetMockWorkspaceAPI().EXPECT().GetStatusByPath(mock.Anything, remotePath).
				Return(&workspace.ObjectInfo{ObjectType: workspace.ObjectTypeDirectory, ObjectId: 4001, Path: remotePath}, nil).
				Once()

			s, err := New(t.Context(), opts)
			require.NoError(t, err)
			remoteDir := t.TempDir()
			s.filer, err = filer.NewLocalClient(remoteDir)
			require.NoError(t, err)
			_, err = s.RunOnce(t.Context())
			require.NoError(t, err)
			assert.Equal(t, FileCounts{Uploaded: 1}, s.FileCounts())
			if tc.dryRun {
				assert.NoFileExists(t, filepath.Join(remoteDir, "foo.txt"))
			} else {
				assert.FileExists(t, filepath.Join(remoteDir, "foo.txt"))
			}

			data, err := os.ReadFile(snapshotPath)
			require.NoError(t, err)
			var saved Snapshot
			require.NoError(t, json.Unmarshal(data, &saved))
			assert.Equal(t, tc.savedID, saved.RemoteObjectID)
		})
	}
}
