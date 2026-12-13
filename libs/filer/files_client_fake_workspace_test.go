package filer

import (
	"context"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/databricks/cli/internal/testutil"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/fakeworkspace"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/service/catalog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// recordingBackend answers every request with an empty success and records it.
type recordingBackend struct {
	mu       sync.Mutex
	requests []string
}

func (b *recordingBackend) RoundTrip(req *http.Request) (*http.Response, error) {
	b.mu.Lock()
	b.requests = append(b.requests, req.Method+" "+req.URL.Host+req.URL.Path)
	b.mu.Unlock()
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": {"application/json"}},
		Body:       io.NopCloser(strings.NewReader("{}")),
		Request:    req,
	}, nil
}

func (b *recordingBackend) Close(context.Context) error { return nil }

func TestFilesClientGoesThroughFakeWorkspace(t *testing.T) {
	testutil.CleanupEnvironment(t)
	ctx := env.Set(t.Context(), fakeworkspace.EnvVar, "")

	backend := &recordingBackend{}
	t.Cleanup(fakeworkspace.SetBackendForTesting(func(context.Context, fakeworkspace.BackendOptions) (fakeworkspace.Backend, error) {
		return backend, nil
	}))
	// Anything that misses the fake fails instead of reaching the network.
	t.Cleanup(fakeworkspace.InstallBackstop())

	s, err := fakeworkspace.Open(ctx, fakeworkspace.Identity{Host: "https://my-workspace.cloud.databricks.com"}, t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { _ = fakeworkspace.CloseAll(ctx) })

	w, err := databricks.NewWorkspaceClient((*databricks.Config)(s.NewConfig()))
	require.NoError(t, err)

	f, err := NewFilesClient(ctx, w, "/Volumes/main/default/vol")
	require.NoError(t, err)
	require.NoError(t, f.Write(ctx, "a.txt", strings.NewReader("abc"), OverwriteIfExists))

	assert.Contains(t, backend.requests, "PUT my-workspace.cloud.databricks.com/api/2.0/fs/files/Volumes/main/default/vol/a.txt")
}

func TestFilesClientTransferClientUsesFakeWorkspace(t *testing.T) {
	testutil.CleanupEnvironment(t)
	backend := &recordingBackend{}
	cfg := (&fakeworkspace.Session{}).NewConfig()
	cfg.HTTPTransport = backend

	// A presigned URL of another host goes to the fake too.
	ctx := env.Set(t.Context(), fakeworkspace.EnvVar, "")
	resp, err := transferClientFor(ctx, cfg).Get("https://bucket.storage.test/part-1?sig=x")
	require.NoError(t, err)
	_ = resp.Body.Close()
	assert.Equal(t, []string{"GET bucket.storage.test/part-1"}, backend.requests)

	// Outside the mode, the transfer client is the usual one.
	assert.NotSame(t, backend, transferClientFor(t.Context(), cfg).Transport)
}

// The files filer sends presigned transfers through an HTTP client of its own. The fake
// offers no presigned URLs, so a file goes to the workspace host through the session.
func TestInternalBackendFilesThroughFiler(t *testing.T) {
	testutil.CleanupEnvironment(t)
	ctx := env.Set(t.Context(), fakeworkspace.EnvVar, "")
	t.Cleanup(fakeworkspace.InstallBackstop())

	s, err := fakeworkspace.Open(ctx, fakeworkspace.Identity{Host: "https://my-workspace.test"}, t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { _ = fakeworkspace.CloseAll(ctx) })

	w, err := databricks.NewWorkspaceClient((*databricks.Config)(s.NewConfig()))
	require.NoError(t, err)

	_, err = w.Volumes.Create(ctx, catalog.CreateVolumeRequestContent{
		CatalogName: "main",
		SchemaName:  "default",
		Name:        "vol",
		VolumeType:  catalog.VolumeTypeManaged,
	})
	require.NoError(t, err)

	f, err := NewFilesClient(ctx, w, "/Volumes/main/default/vol")
	require.NoError(t, err)
	require.NoError(t, f.Write(ctx, "dir/hello.txt", strings.NewReader("hello"), CreateParentDirectories))

	r, err := f.Read(ctx, "dir/hello.txt")
	require.NoError(t, err)
	defer r.Close()
	data, err := io.ReadAll(r)
	require.NoError(t, err)
	assert.Equal(t, "hello", string(data))
}
