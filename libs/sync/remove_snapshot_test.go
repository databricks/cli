package sync

import (
	"context"
	"os"
	"testing"

	"github.com/databricks/cli/libs/vfs"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// RemoveSnapshot removes the file that New loads the snapshot from, and succeeds when there is none.
func TestRemoveSnapshot(t *testing.T) {
	localRoot := vfs.MustNew(t.TempDir())
	w, err := databricks.NewWorkspaceClient(&databricks.Config{
		Host:  "https://example.test",
		Token: "x",
		HostMetadataResolver: func(context.Context, string) (*config.HostMetadata, error) {
			return &config.HostMetadata{}, nil
		},
	})
	require.NoError(t, err)
	opts := SyncOptions{
		WorktreeRoot:         localRoot,
		LocalRoot:            localRoot,
		Paths:                []string{"."},
		RemotePath:           "/Workspace/remote",
		SnapshotBasePath:     t.TempDir(),
		WorkspaceClient:      w,
		NoValidateRemotePath: true,
	}
	s, err := New(t.Context(), opts)
	require.NoError(t, err)
	defer s.Close()
	require.NoError(t, os.WriteFile(s.snapshot.snapshotPath, []byte("{}"), 0o600))

	require.NoError(t, RemoveSnapshot(opts))
	assert.NoFileExists(t, s.snapshot.snapshotPath)
	require.NoError(t, RemoveSnapshot(opts))
}
