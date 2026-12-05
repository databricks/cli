package sync

import (
	"context"
	"errors"
	"net/http"
	"os"
	"testing"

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
