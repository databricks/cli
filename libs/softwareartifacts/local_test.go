package softwareartifacts

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	cerrdefs "github.com/containerd/errdefs"
	"github.com/databricks/cli/internal/testutil"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/testserver"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/config"
	"github.com/google/go-containerregistry/pkg/name"
	v1 "github.com/google/go-containerregistry/pkg/v1"
	"github.com/google/go-containerregistry/pkg/v1/random"
	"github.com/google/go-containerregistry/pkg/v1/remote"
	"github.com/google/go-containerregistry/pkg/v1/remote/transport"
	"github.com/google/go-containerregistry/pkg/v1/tarball"
	"github.com/moby/moby/client"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const localSource = "nvidia/cuda:13.4.1"

func TestPushLocalImage(t *testing.T) {
	isolateHome(t)
	tempDir := isolateTempDir(t)
	img, err := random.Image(1024, 2)
	require.NoError(t, err)
	dar := newTestRegistry(t, acceptBasic("oauthtoken", darToken))
	daemon := &fakeDocker{image: img}
	var stderr bytes.Buffer
	ctx := cmdio.InContext(t.Context(), cmdio.NewTestIOWith(strings.NewReader(""), io.Discard, &stderr, cmdio.TestOptions{}))

	got, err := push(ctx, parseReference(t, localSource), localNames(), destination{host: dar.host, tokens: staticTokens(darToken)}, &localStore{client: daemon})
	require.NoError(t, err)

	assert.Equal(t, "Reading "+localSource+" from the local Docker image store\n", stderr.String())
	inspected, err := daemon.ImageInspect(ctx, localSource)
	require.NoError(t, err)
	pushed, err := remote.Image(parseReference(t, got.RegistryImage), darAuth())
	require.NoError(t, err)
	configDigest, err := pushed.ConfigName()
	require.NoError(t, err)
	assert.Equal(t, inspected.ID, configDigest.String())
	pushedDigest, err := pushed.Digest()
	require.NoError(t, err)
	assert.Equal(t, pushedDigest.String(), got.Digest)
	assert.Equal(t, 1, daemon.saved)
	assert.Empty(t, exportFiles(t, tempDir))
}

func TestPushReadsRegistryWhenTheLocalStoreCannotServe(t *testing.T) {
	for _, tt := range []struct {
		name  string
		store func(*testing.T) *localStore
	}{
		{
			name:  "image not in the local store",
			store: func(*testing.T) *localStore { return &localStore{client: &fakeDocker{}} },
		},
		{
			name:  "daemon not reachable",
			store: unreachableStore,
		},
		{
			name:  "missing Docker context",
			store: func(*testing.T) *localStore { return &localStore{missingContext: contextNotFoundError{name: "gone"}} },
		},
		{
			name:  "pull",
			store: func(*testing.T) *localStore { return nil },
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			isolateHome(t)
			src := newTestRegistry(t, nil)
			img, err := random.Image(1024, 1)
			require.NoError(t, err)
			srcRef := parseReference(t, src.host+"/"+localSource)
			require.NoError(t, remote.Push(srcRef, img))
			dar := newTestRegistry(t, acceptBasic("oauthtoken", darToken))
			var stderr bytes.Buffer
			ctx := cmdio.InContext(t.Context(), cmdio.NewTestIOWith(strings.NewReader(""), io.Discard, &stderr, cmdio.TestOptions{}))
			n := localNames()
			n.source = srcRef.String()

			got, err := push(ctx, srcRef, n, destination{host: dar.host, tokens: staticTokens(darToken)}, tt.store(t))
			require.NoError(t, err)

			assert.Equal(t, "Reading "+srcRef.String()+" from its registry\n", stderr.String())
			want, err := img.Digest()
			require.NoError(t, err)
			assert.Equal(t, want.String(), got.Digest)
		})
	}
}

func TestPushFailsOnOtherDaemonErrors(t *testing.T) {
	isolateHome(t)
	daemonErr := errors.New("the daemon broke")
	var stderr bytes.Buffer
	ctx := cmdio.InContext(t.Context(), cmdio.NewTestIOWith(strings.NewReader(""), io.Discard, &stderr, cmdio.TestOptions{}))
	store := &localStore{client: &fakeDocker{inspectErr: daemonErr}}

	_, err := push(ctx, parseReference(t, localSource), localNames(), destination{host: "dar.invalid", tokens: staticTokens(darToken)}, store)

	assert.EqualError(t, err, "inspect "+localSource+" in the local Docker image store: the daemon broke")
	assert.ErrorIs(t, err, daemonErr)
	assert.Empty(t, stderr.String())
}

func TestPushReportsTheLocalStoreAndTheRegistryFailure(t *testing.T) {
	for _, tt := range []struct {
		name        string
		store       func(*testing.T) *localStore
		unreachable func(*localStore) string
	}{
		{
			name:        "daemon not reachable",
			store:       unreachableStore,
			unreachable: func(s *localStore) string { return "the Docker daemon at " + s.endpoint.host + " is not reachable: " },
		},
		{
			name:        "missing Docker context",
			store:       func(*testing.T) *localStore { return &localStore{missingContext: contextNotFoundError{name: "gone"}} },
			unreachable: func(*localStore) string { return `the current Docker context "gone" does not exist` },
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			isolateHome(t)
			src := newTestRegistry(t, nil)
			srcRef := parseReference(t, src.host+"/"+localSource)
			store := tt.store(t)

			_, err := push(cmdio.MockDiscard(t.Context()), srcRef, localNames(), destination{host: "dar.invalid", tokens: staticTokens(darToken)}, store)

			require.ErrorContains(t, err, "read source image "+srcRef.String()+": ")
			assert.ErrorContains(t, err, ". The local Docker image store was not checked, because "+tt.unreachable(store))
			registryErr, ok := errors.AsType[*transport.Error](err)
			require.True(t, ok)
			assert.Equal(t, http.StatusNotFound, registryErr.StatusCode)
		})
	}
}

func TestPushRemovesTheExportFile(t *testing.T) {
	for _, tt := range []struct {
		name    string
		newDAR  func(*testing.T) string
		export  func(cancel context.CancelCauseFunc, tempDir string) io.Reader
		wantErr string
	}{
		{
			name:   "push succeeds",
			newDAR: func(t *testing.T) string { return newTestRegistry(t, acceptBasic("oauthtoken", darToken)).host },
		},
		{
			name:    "push fails",
			newDAR:  func(t *testing.T) string { return newRejectingRegistry(t, http.StatusForbidden) },
			wantErr: "has no access to schema main.training",
		},
		{
			name:    "export is not a tarball",
			newDAR:  func(t *testing.T) string { return newTestRegistry(t, acceptBasic("oauthtoken", darToken)).host },
			export:  func(context.CancelCauseFunc, string) io.Reader { return strings.NewReader("not a tarball") },
			wantErr: "read the export of " + localSource,
		},
		{
			name:   "context is canceled during the export",
			newDAR: func(t *testing.T) string { return newTestRegistry(t, acceptBasic("oauthtoken", darToken)).host },
			export: func(cancel context.CancelCauseFunc, tempDir string) io.Reader {
				return &cancelingExport{cancel: cancel, dir: tempDir}
			},
			wantErr: "export " + localSource + " from the local Docker image store: interrupt signal received",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			isolateHome(t)
			tempDir := isolateTempDir(t)
			img, err := random.Image(1024, 1)
			require.NoError(t, err)
			ctx, cancel := context.WithCancelCause(cmdio.MockDiscard(t.Context()))
			defer cancel(nil)
			daemon := &fakeDocker{image: img}
			if tt.export != nil {
				daemon.export = tt.export(cancel, tempDir)
			}

			_, err = push(ctx, parseReference(t, localSource), localNames(), destination{host: tt.newDAR(t), tokens: staticTokens(darToken)}, &localStore{client: daemon})
			if tt.wantErr == "" {
				require.NoError(t, err)
			} else {
				assert.ErrorContains(t, err, tt.wantErr)
			}
			if canceling, ok := daemon.export.(*cancelingExport); ok {
				assert.Equal(t, 1, canceling.files)
			}
			assert.Empty(t, exportFiles(t, tempDir))
		})
	}
}

func TestOpenLocalStore(t *testing.T) {
	for _, tt := range []struct {
		name            string
		env             map[string]string
		want            *localStore
		wantUnsupported bool
	}{
		{
			name: "TCP endpoint",
			env:  map[string]string{"DOCKER_HOST": "tcp://docker.test:2375"},
			want: &localStore{endpoint: dockerEndpoint{host: "tcp://docker.test:2375"}},
		},
		{
			name: "missing Docker context",
			env:  map[string]string{"DOCKER_CONTEXT": "gone"},
			want: &localStore{missingContext: contextNotFoundError{name: "gone"}},
		},
		{
			name:            "unsupported endpoint",
			env:             map[string]string{"DOCKER_HOST": "ssh://me@docker.test"},
			wantUnsupported: true,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx := env.Set(t.Context(), "DOCKER_CONFIG", t.TempDir())
			ctx = env.Set(ctx, "DOCKER_HOST", tt.env["DOCKER_HOST"])
			ctx = env.Set(ctx, "DOCKER_CONTEXT", tt.env["DOCKER_CONTEXT"])

			got, err := openLocalStore(ctx)
			if tt.wantUnsupported {
				_, ok := errors.AsType[unsupportedDockerEndpointError](err)
				assert.True(t, ok, "error: %v", err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want.endpoint, got.endpoint)
			assert.Equal(t, tt.want.missingContext, got.missingContext)
			assert.Equal(t, tt.want.missingContext == nil, got.client != nil)
			got.close(ctx)
		})
	}
}

func TestImportChecksTheLocalStoreOnlyWithoutPull(t *testing.T) {
	testutil.CleanupEnvironment(t)
	server := testserver.New(t)
	server.Handle("GET", "/api/2.0/preview/scim/v2/Me", func(testserver.Request) any {
		return testserver.Response{Headers: http.Header{"X-Databricks-Org-Id": {strconv.Itoa(testserver.TestWorkspaceID)}}, Body: map[string]any{}}
	})
	server.Handle("GET", "/api/2.1/unity-catalog/metastore_summary", func(testserver.Request) any {
		return testserver.Response{
			StatusCode: http.StatusNotFound,
			Body:       map[string]string{"error_code": "METASTORE_DOES_NOT_EXIST", "message": "No metastore assigned for the current workspace."},
		}
	})
	w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Credentials: config.NewTokenSourceStrategy("oauth-m2m", staticTokens("test-token"))})
	require.NoError(t, err)
	require.NoError(t, w.Config.Authenticate(&http.Request{Header: http.Header{}}))
	// An unsupported endpoint fails when the import opens the local store, before the metastore look-up.
	ctx := env.Set(cmdio.MockDiscard(t.Context()), "DOCKER_HOST", "ssh://me@docker.test")

	for _, tt := range []struct {
		pull    bool
		wantErr string
	}{
		{
			pull:    false,
			wantErr: `the endpoint in DOCKER_HOST uses the scheme "ssh"`,
		},
		{
			pull:    true,
			wantErr: "the workspace has no Unity Catalog metastore",
		},
	} {
		t.Run("pull="+strconv.FormatBool(tt.pull), func(t *testing.T) {
			_, err := Import(ctx, w, Options{Source: "registry.example.test/team/trainer:1.4", Catalog: "main", Schema: "training", Pull: tt.pull})
			assert.ErrorContains(t, err, tt.wantErr)
		})
	}
}

// fakeDocker is a local Docker daemon whose image store has image as every name, or no image when image is nil.
type fakeDocker struct {
	image      v1.Image
	inspectErr error
	// export replaces the export of image.
	export io.Reader
	saved  int
}

func (f *fakeDocker) ImageInspect(_ context.Context, imageID string, _ ...client.ImageInspectOption) (client.ImageInspectResult, error) {
	var result client.ImageInspectResult
	switch {
	case f.inspectErr != nil:
		return result, f.inspectErr
	case f.image == nil:
		return result, fmt.Errorf("no such image: %s: %w", imageID, cerrdefs.ErrNotFound)
	}
	id, err := f.image.ConfigName()
	if err != nil {
		return result, err
	}
	result.ID = id.String()
	return result, nil
}

func (f *fakeDocker) ImageSave(_ context.Context, imageIDs []string, _ ...client.ImageSaveOption) (client.ImageSaveResult, error) {
	f.saved++
	if f.export != nil {
		return io.NopCloser(f.export), nil
	}
	tag, err := name.NewTag(imageIDs[0])
	if err != nil {
		return nil, err
	}
	var export bytes.Buffer
	if err := tarball.Write(tag, f.image, &export); err != nil {
		return nil, err
	}
	return io.NopCloser(&export), nil
}

func (f *fakeDocker) Close() error {
	return nil
}

// cancelingExport cancels the context during the export, as a Ctrl-C does, and counts the export files that exist then.
// Its read fails as the Moby client does on a canceled export, with an error that does not name the cause.
type cancelingExport struct {
	cancel context.CancelCauseFunc
	dir    string
	files  int
}

func (e *cancelingExport) Read([]byte) (int, error) {
	files, err := filepath.Glob(filepath.Join(e.dir, exportFilePattern))
	if err != nil {
		return 0, err
	}
	e.files = len(files)
	e.cancel(errors.New("interrupt signal received"))
	return 0, errors.New("http: read on closed response body")
}

// unreachableStore has a real Moby client for an address that nothing listens on.
func unreachableStore(t *testing.T) *localStore {
	server := httptest.NewServer(http.NotFoundHandler())
	host := "tcp://" + server.Listener.Addr().String()
	server.Close()
	c, err := client.New(client.WithHost(host))
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, c.Close()) })
	return &localStore{client: c, endpoint: dockerEndpoint{host: host}}
}

func localNames() names {
	n := testNames
	n.source = localSource
	return n
}

// isolateTempDir points the temp directory at a new directory, so that a test can check which files remain in it.
func isolateTempDir(t *testing.T) string {
	dir := t.TempDir()
	for _, key := range []string{"TMPDIR", "TMP", "TEMP"} {
		t.Setenv(key, dir)
	}
	return dir
}

func exportFiles(t *testing.T, dir string) []string {
	files, err := filepath.Glob(filepath.Join(dir, exportFilePattern))
	require.NoError(t, err)
	return files
}
