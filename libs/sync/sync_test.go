package sync

import (
	"encoding/json"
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
// older CLI does, and returns its path. Its mtimes for names are later than the
// files', so a file is uploaded only if the sync does not trust its mtime.
func saveSnapshotFromOlderCLI(t *testing.T, opts *SyncOptions, names ...string) string {
	snapshotPath, err := SnapshotPath(opts)
	require.NoError(t, err)
	state := &SnapshotState{
		LastModifiedTimes:  map[string]time.Time{},
		LocalToRemoteNames: map[string]string{},
		RemoteToLocalNames: map[string]string{},
	}
	for _, name := range names {
		state.LastModifiedTimes[name] = time.Now().Add(time.Hour)
		state.LocalToRemoteNames[name] = name
		state.RemoteToLocalNames[name] = name
	}
	saved := &Snapshot{
		snapshotPath:  snapshotPath,
		Version:       LatestSnapshotVersion,
		Host:          opts.Host,
		RemotePath:    opts.RemotePath,
		SnapshotState: state,
	}
	require.NoError(t, saved.Save(t.Context()))
	return snapshotPath
}

// A run that creates a deleted remote path again but saves no snapshot ("bundle
// validate", or a deploy that fails) leaves the snapshot from an older CLI on disk.
// The next run finds the path, so it uploads every file again, and deleting a file
// the snapshot lists that is gone locally succeeds although the new directory lacks
// it too (https://github.com/databricks/cli/issues/1976).
func TestRunOnceAfterUnsavedRecreateOfRemotePathUploadsAllFiles(t *testing.T) {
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
	}
	snapshotPath := saveSnapshotFromOlderCLI(t, &opts, "foo.txt", "gone.txt")

	m := mocks.NewMockWorkspaceClient(t)
	m.WorkspaceClient.Config = &config.Config{Host: opts.Host}
	opts.WorkspaceClient = m.WorkspaceClient
	api := m.GetMockWorkspaceAPI()
	api.EXPECT().GetStatusByPath(mock.Anything, remotePath).
		Return(nil, &apierr.APIError{StatusCode: http.StatusNotFound, ErrorCode: "RESOURCE_DOES_NOT_EXIST"}).
		Once()
	api.EXPECT().MkdirsByPath(mock.Anything, remotePath).Return(nil).Once()
	api.EXPECT().GetStatusByPath(mock.Anything, remotePath).
		Return(&workspace.ObjectInfo{ObjectType: workspace.ObjectTypeDirectory, ObjectId: 4002, Path: remotePath}, nil).
		Twice()

	// Like "bundle validate": the path is created again, and nothing is synced or saved.
	_, err := New(t.Context(), opts)
	require.NoError(t, err)
	require.FileExists(t, snapshotPath)

	s, err := New(t.Context(), opts)
	require.NoError(t, err)
	remoteDir := t.TempDir()
	s.filer, err = filer.NewLocalClient(remoteDir)
	require.NoError(t, err)
	_, err = s.RunOnce(t.Context())
	require.NoError(t, err)
	assert.Equal(t, FileCounts{Uploaded: 1, Deleted: 1}, s.FileCounts())
	assert.FileExists(t, filepath.Join(remoteDir, "foo.txt"))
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
