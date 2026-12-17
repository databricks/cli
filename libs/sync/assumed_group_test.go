package sync

import (
	"sync/atomic"
	"testing"

	"github.com/databricks/cli/libs/iamutil"
	"github.com/databricks/cli/libs/iamutil/iamutiltest"
	"github.com/databricks/cli/libs/testserver"
	"github.com/databricks/databricks-sdk-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// assumedGroupSyncWorkspace returns a workspace whose caller is an assumed group, and counts the
// identity/me requests that reach the server.
func assumedGroupSyncWorkspace(t *testing.T) (*databricks.WorkspaceClient, *atomic.Int32) {
	t.Helper()
	iamutiltest.IsolateSCIMFallbackMemo(t)
	server := testserver.New(t)
	t.Cleanup(server.Close)
	var meCalls atomic.Int32
	server.Handle("GET", "/api/2.0/identity/me", func(req testserver.Request) any {
		meCalls.Add(1)
		return req.Workspace.IdentityMe(req.Token)
	})
	testserver.AddDefaultHandlers(server)
	w, err := databricks.NewWorkspaceClient(&databricks.Config{
		Host:  server.URL,
		Token: testserver.AssumedGroupTokenPrefix + "sync",
	})
	require.NoError(t, err)
	return w, &meCalls
}

// A standalone sync to a workspace folder does not derive a user folder, so an assumed group can
// sync there, and no current-user lookup is made.
func TestEnsureRemotePathIsUsableAssumedGroupSharedFolder(t *testing.T) {
	w, meCalls := assumedGroupSyncWorkspace(t)

	err := EnsureRemotePathIsUsable(t.Context(), w, "/Workspace/Shared/project", nil, true)
	require.NoError(t, err)
	assert.Equal(t, int32(0), meCalls.Load())
}

// A path under /Repos/ derives the user folder, so an assumed group is rejected there.
func TestEnsureRemotePathIsUsableAssumedGroupReposFolder(t *testing.T) {
	w, meCalls := assumedGroupSyncWorkspace(t)

	err := EnsureRemotePathIsUsable(t.Context(), w, "/Repos/someone/project", nil, true)
	require.ErrorIs(t, err, iamutil.ErrGroupPrincipal)
	assert.Equal(t, int32(1), meCalls.Load())
}
