package fakeworkspace

import (
	"context"
	"net/http"
	"testing"

	"github.com/databricks/cli/internal/testutil"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/service/jobs"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type otherBackend struct{}

func (otherBackend) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, http.ErrNotSupported
}
func (otherBackend) Close(context.Context) error { return nil }

func TestInternalWorkspace(t *testing.T) {
	testutil.CleanupEnvironment(t)
	ctx := env.Set(t.Context(), EnvVar, "")

	s, err := Open(ctx, Identity{Host: "https://my-workspace.test"}, t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { _ = CloseAll(ctx) })

	w, err := databricks.NewWorkspaceClient((*databricks.Config)(s.NewConfig()))
	require.NoError(t, err)
	created, err := w.Jobs.Create(ctx, jobs.CreateJob{Name: "my job"})
	require.NoError(t, err)

	ws := InternalWorkspace(s)
	require.NotNil(t, ws)
	assert.Contains(t, ws.Jobs, created.JobId)

	assert.Nil(t, InternalWorkspace(nil))
	assert.Nil(t, InternalWorkspace(&Session{backend: otherBackend{}}))
}
