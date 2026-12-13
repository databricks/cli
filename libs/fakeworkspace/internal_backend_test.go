package fakeworkspace

import (
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/databricks/cli/internal/testutil"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/filer"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/client"
	"github.com/databricks/databricks-sdk-go/service/catalog"
	"github.com/databricks/databricks-sdk-go/service/iam"
	"github.com/databricks/databricks-sdk-go/service/jobs"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type countingTransport struct {
	next  http.RoundTripper
	count atomic.Int32
}

func (c *countingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	c.count.Add(1)
	return c.next.RoundTrip(req)
}

func TestInternalBackendThroughSDK(t *testing.T) {
	testutil.CleanupEnvironment(t)
	ctx := env.Set(t.Context(), EnvVar, "")

	s, err := Open(ctx, Identity{Host: "https://my-workspace.test"}, t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { _ = CloseAll(ctx) })

	cfg := s.NewConfig()
	counter := &countingTransport{next: cfg.HTTPTransport}
	cfg.HTTPTransport = counter

	w, err := databricks.NewWorkspaceClient((*databricks.Config)(cfg))
	require.NoError(t, err)

	me, err := w.CurrentUser.Me(ctx, iam.MeRequest{})
	require.NoError(t, err)
	assert.Equal(t, "tester@databricks.com", me.UserName)

	created, err := w.Jobs.Create(ctx, jobs.CreateJob{Name: "my job"})
	require.NoError(t, err)
	job, err := w.Jobs.GetByJobId(ctx, created.JobId)
	require.NoError(t, err)
	assert.Equal(t, "my job", job.Settings.Name)

	// The same session is shared, so a second client sees the job.
	again, err := Open(ctx, Identity{Host: "https://my-workspace.test/"}, s.Root)
	require.NoError(t, err)
	assert.Same(t, s, again)

	// An unknown route fails at once, with an error naming it.
	c, err := client.New(cfg)
	require.NoError(t, err)
	before := counter.count.Load()
	err = c.Do(ctx, http.MethodGet, "/api/2.0/no/such/thing", nil, nil, nil, nil)
	assert.ErrorContains(t, err, "the built-in fake workspace does not model GET /api/2.0/no/such/thing")
	assert.Equal(t, int32(1), counter.count.Load()-before, "the SDK must not retry")

	require.NoError(t, CloseAll(ctx))
}

// The files filer sends presigned transfers through an HTTP client of its own. The fake
// offers no presigned URLs, so a file goes to the workspace host through the session.
func TestInternalBackendFilesThroughFiler(t *testing.T) {
	t.Skip("libs/filer builds its Files API client without the config's HTTP transport")
	testutil.CleanupEnvironment(t)
	ctx := env.Set(t.Context(), EnvVar, "")

	s, err := Open(ctx, Identity{Host: "https://my-workspace.test"}, t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { _ = CloseAll(ctx) })

	w, err := databricks.NewWorkspaceClient((*databricks.Config)(s.NewConfig()))
	require.NoError(t, err)

	_, err = w.Volumes.Create(ctx, catalog.CreateVolumeRequestContent{
		CatalogName: "main",
		SchemaName:  "default",
		Name:        "vol",
		VolumeType:  catalog.VolumeTypeManaged,
	})
	require.NoError(t, err)

	f, err := filer.NewFilesClient(ctx, w, "/Volumes/main/default/vol")
	require.NoError(t, err)
	require.NoError(t, f.Write(ctx, "dir/hello.txt", strings.NewReader("hello"), filer.CreateParentDirectories))

	r, err := f.Read(ctx, "dir/hello.txt")
	require.NoError(t, err)
	defer r.Close()
	data, err := io.ReadAll(r)
	require.NoError(t, err)
	assert.Equal(t, "hello", string(data))
}
