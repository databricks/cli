package fakeworkspace

import (
	"testing"

	"github.com/databricks/cli/internal/testutil"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/service/jobs"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The fake reports the workspace ID of the workspace it stands in for. The world is kept per
// host, so a command naming another ID for the same host sees the same objects under that ID.
func TestInternalBackendReportsTheWorkspaceID(t *testing.T) {
	testutil.CleanupEnvironment(t)
	ctx := env.Set(t.Context(), EnvVar, "")
	root := t.TempDir()

	open := func(workspaceID string) *databricks.WorkspaceClient {
		s, err := Open(ctx, Identity{Host: "https://my-workspace.test", WorkspaceID: workspaceID}, root)
		require.NoError(t, err)
		w, err := databricks.NewWorkspaceClient((*databricks.Config)(s.NewConfig()))
		require.NoError(t, err)
		return w
	}

	w := open("1234567890123456")
	id, err := w.CurrentWorkspaceID(ctx)
	require.NoError(t, err)
	assert.Equal(t, int64(1234567890123456), id)
	created, err := w.Jobs.Create(ctx, jobs.CreateJob{Name: "my job"})
	require.NoError(t, err)
	require.NoError(t, CloseAll(ctx))

	w = open("")
	id, err = w.CurrentWorkspaceID(ctx)
	require.NoError(t, err)
	assert.Equal(t, int64(900800700600), id)
	job, err := w.Jobs.GetByJobId(ctx, created.JobId)
	require.NoError(t, err)
	assert.Equal(t, "my job", job.Settings.Name)
	require.NoError(t, CloseAll(ctx))
}
