package softwareartifacts

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	cerrdefs "github.com/containerd/errdefs"
	"github.com/databricks/cli/internal/testutil"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/testserver"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/config"
	"github.com/databricks/databricks-sdk-go/service/catalog"
	"github.com/google/go-containerregistry/pkg/name"
	v1 "github.com/google/go-containerregistry/pkg/v1"
	"github.com/google/go-containerregistry/pkg/v1/mutate"
	"github.com/google/go-containerregistry/pkg/v1/random"
	"github.com/google/go-containerregistry/pkg/v1/remote"
	"github.com/google/go-containerregistry/pkg/v1/remote/transport"
	"github.com/google/go-containerregistry/pkg/v1/tarball"
	"github.com/moby/moby/client"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const localSource = "nvidia/cuda:13.4.1"

func TestPushLocalImageKeepsTheExportedConfig(t *testing.T) {
	for _, tt := range []struct {
		name       string
		manifestID bool
	}{
		{name: "classic image store, where the image ID is the config digest"},
		{name: "containerd image store, where the image ID is the manifest digest", manifestID: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			isolateHome(t)
			tempDir := isolateTempDir(t)
			img := platformImage(t, v1.Platform{OS: "linux", Architecture: "arm64", Variant: "v8"})
			dar := newTestRegistry(t, acceptBasic("oauthtoken", darToken))
			daemon := &fakeDocker{image: img, manifestID: tt.manifestID}
			var stderr bytes.Buffer
			ctx := cmdio.InContext(t.Context(), cmdio.NewTestIOWith(strings.NewReader(""), io.Discard, &stderr, cmdio.TestOptions{}))

			got, err := push(ctx, parseReference(t, localSource), localNames(), destination{host: dar.host, tokens: staticTokens(darToken)}, &localStore{client: daemon}, progressInterval)
			require.NoError(t, err)

			assert.Equal(t, "Exporting "+localSource+" from the local Docker image store\nReading "+localSource+" from the local Docker image store (linux/arm64/v8)\n", stderr.String())
			pushed, err := remote.Image(parseReference(t, got.RegistryImage), darAuth())
			require.NoError(t, err)
			pushedConfig, err := pushed.ConfigName()
			require.NoError(t, err)
			exportedConfig, err := img.ConfigName()
			require.NoError(t, err)
			assert.Equal(t, exportedConfig, pushedConfig)
			pushedDigest, err := pushed.Digest()
			require.NoError(t, err)
			assert.Equal(t, pushedDigest.String(), got.Digest)
			assert.Len(t, daemon.saved, 1)
			assert.Empty(t, exportFiles(t, tempDir))
		})
	}
}

func TestPushGivesTheDaemonAnExplicitReference(t *testing.T) {
	img := platformImage(t, v1.Platform{OS: "linux", Architecture: "amd64"})
	digest, err := img.Digest()
	require.NoError(t, err)
	for _, tt := range []struct {
		name   string
		source string
		want   string
	}{
		{name: "untagged", source: "trainer", want: "index.docker.io/library/trainer:latest"},
		{name: "tagged", source: "registry.example.test/team/trainer:1.4", want: "registry.example.test/team/trainer:1.4"},
		{name: "digest", source: "registry.example.test/team/trainer@" + digest.String(), want: "registry.example.test/team/trainer@" + digest.String()},
	} {
		t.Run(tt.name, func(t *testing.T) {
			isolateHome(t)
			isolateTempDir(t)
			dar := newTestRegistry(t, acceptBasic("oauthtoken", darToken))
			daemon := &fakeDocker{image: img}
			n := localNames()
			n.source = tt.source

			_, err := push(cmdio.MockDiscard(t.Context()), parseReference(t, tt.source), n, destination{host: dar.host, tokens: staticTokens(darToken)}, &localStore{client: daemon}, progressInterval)
			require.NoError(t, err)

			assert.Equal(t, []string{tt.want}, daemon.inspected)
			assert.Equal(t, []string{tt.want}, daemon.saved)
		})
	}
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
			name:  "connection refused",
			store: func(t *testing.T) *localStore { return daemonStore(t, closedPort()) },
		},
		{
			name:  "socket or named pipe does not exist",
			store: func(t *testing.T) *localStore { return daemonStore(t, missingSocket(t)) },
		},
		{
			name:  "socket file without a listener",
			store: func(t *testing.T) *localStore { return daemonStore(t, staleSocket(t)) },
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
			store := tt.store(t)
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

			got, err := push(ctx, srcRef, n, destination{host: dar.host, tokens: staticTokens(darToken)}, store, progressInterval)
			require.NoError(t, err)

			assert.Equal(t, "Reading "+srcRef.String()+" from its registry\n", stderr.String())
			want, err := img.Digest()
			require.NoError(t, err)
			assert.Equal(t, want.String(), got.Digest)
		})
	}
}

func TestPushFailsWhenTheDaemonCannotBeUsed(t *testing.T) {
	for _, tt := range []struct {
		name    string
		store   func(*testing.T) *localStore
		wantErr string
	}{
		{
			name:    "permission denied on the socket",
			store:   func(t *testing.T) *localStore { return daemonStore(t, deniedSocket(t)) },
			wantErr: "permission denied",
		},
		{
			name:    "host name does not resolve",
			store:   func(t *testing.T) *localStore { return daemonStore(t, "tcp://docker.invalid:2375") },
			wantErr: "lookup docker.invalid",
		},
		{
			name: "second dial gets no answer",
			store: func(t *testing.T) *localStore {
				store, _ := redialStore(t, closedPort(), nil)
				return store
			},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			isolateHome(t)
			store := tt.store(t)
			var stderr bytes.Buffer
			ctx := cmdio.InContext(t.Context(), cmdio.NewTestIOWith(strings.NewReader(""), io.Discard, &stderr, cmdio.TestOptions{}))

			_, err := push(ctx, parseReference(t, localSource), localNames(), destination{host: "dar.invalid", tokens: staticTokens(darToken)}, store, progressInterval)

			require.ErrorContains(t, err, "connect to the Docker daemon at "+store.endpoint.host+": ")
			assert.ErrorContains(t, err, tt.wantErr)
			assert.ErrorContains(t, err, ". Fix access to Docker, or pass --pull to read the image from its registry")
			assert.Empty(t, stderr.String(), "the import read the registry")
		})
	}
}

func TestPushDialsAgainOnlyWithoutAProxy(t *testing.T) {
	for _, tt := range []struct {
		name         string
		host         func(*testing.T) string
		noProxy      string
		wantFallback bool
	}{
		{name: "HTTP_PROXY applies to a TCP daemon", host: func(*testing.T) string { return "tcp://docker.invalid:2375" }},
		{name: "NO_PROXY names the TCP daemon", host: func(*testing.T) string { return "tcp://docker.invalid:2375" }, noProxy: "docker.invalid", wantFallback: true},
		{name: "HTTP_PROXY does not apply to a socket", host: staleSocket, wantFallback: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			isolateHome(t)
			src := newTestRegistry(t, nil)
			img, err := random.Image(1024, 1)
			require.NoError(t, err)
			srcRef := parseReference(t, src.host+"/"+localSource)
			require.NoError(t, remote.Push(srcRef, img))
			dar := newTestRegistry(t, acceptBasic("oauthtoken", darToken))
			// The second dial is refused, so the import reads the registry when it dials again.
			store, daemon := redialStore(t, tt.host(t), refusedDial())
			var stderr bytes.Buffer
			ctx := cmdio.InContext(t.Context(), cmdio.NewTestIOWith(strings.NewReader(""), io.Discard, &stderr, cmdio.TestOptions{}))
			ctx = env.Set(ctx, "http_proxy", "")
			ctx = env.Set(ctx, "HTTP_PROXY", "http://proxy.test:3128")
			ctx = env.Set(ctx, "no_proxy", "")
			ctx = env.Set(ctx, "NO_PROXY", tt.noProxy)
			n := localNames()
			n.source = srcRef.String()

			_, err = push(ctx, srcRef, n, destination{host: dar.host, tokens: staticTokens(darToken)}, store, progressInterval)

			if tt.wantFallback {
				require.NoError(t, err)
				assert.Equal(t, 1, daemon.dials)
				assert.Equal(t, "Reading "+srcRef.String()+" from its registry\n", stderr.String())
				return
			}
			assert.ErrorContains(t, err, ". Fix access to Docker, or pass --pull to read the image from its registry")
			assert.Zero(t, daemon.dials)
			assert.Empty(t, stderr.String(), "the import read the registry")
		})
	}
}

func TestDialDaemonEndsAtTheProbeTimeout(t *testing.T) {
	// The test context outlives the probe, so a dial that ignores probeTimeout ends only with the test context.
	ctx, cancel := context.WithTimeout(t.Context(), probeTimeout+10*time.Second)
	defer cancel()
	start := time.Now()

	err := dialDaemon(ctx, &redialDaemon{})

	assert.ErrorIs(t, err, context.DeadlineExceeded)
	assert.Less(t, time.Since(start), probeTimeout+5*time.Second)
}

func TestPushFailsOnOtherDaemonErrors(t *testing.T) {
	isolateHome(t)
	daemonErr := errors.New("the daemon broke")
	var stderr bytes.Buffer
	ctx := cmdio.InContext(t.Context(), cmdio.NewTestIOWith(strings.NewReader(""), io.Discard, &stderr, cmdio.TestOptions{}))
	store := &localStore{client: &fakeDocker{inspectErr: daemonErr}}

	_, err := push(ctx, parseReference(t, localSource), localNames(), destination{host: "dar.invalid", tokens: staticTokens(darToken)}, store, progressInterval)

	assert.EqualError(t, err, "inspect "+localSource+" in the local Docker image store: the daemon broke")
	assert.ErrorIs(t, err, daemonErr)
	assert.Empty(t, stderr.String())
}

func TestPushReportsTheLocalStoreAndTheRegistryFailure(t *testing.T) {
	for _, tt := range []struct {
		name  string
		store func(*testing.T) *localStore
		local func(*localStore) string
	}{
		{
			name: "image not in the local store",
			store: func(*testing.T) *localStore {
				return &localStore{client: &fakeDocker{}, endpoint: dockerEndpoint{host: "unix:///home/me/.colima/default/docker.sock", contextName: "colima"}}
			},
			local: func(*localStore) string {
				return `. The local Docker image store at unix:///home/me/.colima/default/docker.sock (Docker context "colima") does not have it`
			},
		},
		{
			name:  "connection refused",
			store: func(t *testing.T) *localStore { return daemonStore(t, closedPort()) },
			local: func(s *localStore) string {
				return ". The local Docker image store was not checked, because no Docker daemon runs at " + s.endpoint.host + ": "
			},
		},
		{
			name:  "missing Docker context",
			store: func(*testing.T) *localStore { return &localStore{missingContext: contextNotFoundError{name: "gone"}} },
			local: func(*localStore) string {
				return `. The local Docker image store was not checked, because the current Docker context "gone" does not exist`
			},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			isolateHome(t)
			src := newTestRegistry(t, nil)
			srcRef := parseReference(t, src.host+"/"+localSource)
			store := tt.store(t)

			_, err := push(cmdio.MockDiscard(t.Context()), srcRef, localNames(), destination{host: "dar.invalid", tokens: staticTokens(darToken)}, store, progressInterval)

			require.ErrorContains(t, err, "read source image "+srcRef.String()+": ")
			assert.ErrorContains(t, err, tt.local(store))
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
		export  func(t *testing.T, cancel context.CancelCauseFunc, tempDir string) io.Reader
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
			export:  func(*testing.T, context.CancelCauseFunc, string) io.Reader { return strings.NewReader("not a tarball") },
			wantErr: "read the export of " + localSource,
		},
		{
			name:    "export has two images",
			newDAR:  func(t *testing.T) string { return newTestRegistry(t, acceptBasic("oauthtoken", darToken)).host },
			export:  func(t *testing.T, _ context.CancelCauseFunc, _ string) io.Reader { return twoImageExport(t) },
			wantErr: "the export of " + localSource + " from the local Docker image store has 2 images, and the import takes one. Pass --pull to read the image from its registry",
		},
		{
			name:   "context is canceled during the export",
			newDAR: func(t *testing.T) string { return newTestRegistry(t, acceptBasic("oauthtoken", darToken)).host },
			export: func(_ *testing.T, cancel context.CancelCauseFunc, tempDir string) io.Reader {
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
				daemon.export = tt.export(t, cancel, tempDir)
			}

			_, err = push(ctx, parseReference(t, localSource), localNames(), destination{host: tt.newDAR(t), tokens: staticTokens(darToken)}, &localStore{client: daemon}, progressInterval)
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

func TestImportWithPullDoesNotResolveTheDockerEndpoint(t *testing.T) {
	testutil.CleanupEnvironment(t)
	isolateHome(t)
	source := newTestRegistry(t, nil)
	server := testserver.New(t)
	server.Handle("GET", "/api/2.0/preview/scim/v2/Me", func(testserver.Request) any {
		return testserver.Response{Headers: http.Header{"X-Databricks-Org-Id": {strconv.Itoa(testserver.TestWorkspaceID)}}, Body: map[string]any{}}
	})
	server.Handle("GET", "/api/2.1/unity-catalog/metastore_summary", func(testserver.Request) any {
		return catalog.GetMetastoreSummaryResponse{Region: "us-east-1"}
	})
	w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Credentials: config.NewTokenSourceStrategy("oauth-m2m", staticTokens("test-token"))})
	require.NoError(t, err)
	require.NoError(t, w.Config.Authenticate(&http.Request{Header: http.Header{}}))
	// The import rejects this endpoint when it resolves it.
	ctx := env.Set(cmdio.MockDiscard(t.Context()), "DOCKER_HOST", "ssh://example.invalid")
	ctx = env.Set(ctx, "DOCKER_TLS_VERIFY", "1")
	// The registry does not have the source, so the import stops after it reads the registry.
	sourceImage := source.host + "/team/trainer:1.4"
	opts := Options{Source: sourceImage, Catalog: "main", Schema: "training"}

	_, err = Import(ctx, w, opts)

	_, ok := errors.AsType[unsupportedDockerEndpointError](err)
	assert.True(t, ok, "error: %v", err)
	assert.Empty(t, source.authorizations(source.host, "GET /v2/team/trainer/manifests/"))

	opts.Pull = true
	_, err = Import(ctx, w, opts)

	assert.ErrorContains(t, err, "read source image "+sourceImage+": ")
	assert.NotEmpty(t, source.authorizations(source.host, "GET /v2/team/trainer/manifests/1.4"))
}

// fakeDocker is a local Docker daemon whose image store has image as every name, or no image when image is nil.
type fakeDocker struct {
	image      v1.Image
	inspectErr error
	// manifestID makes the image ID the manifest digest, as in the containerd image store of Docker.
	manifestID bool
	// export replaces the export of image.
	export    io.Reader
	inspected []string
	saved     []string
}

func (f *fakeDocker) ImageInspect(_ context.Context, imageID string, _ ...client.ImageInspectOption) (client.ImageInspectResult, error) {
	f.inspected = append(f.inspected, imageID)
	var result client.ImageInspectResult
	switch {
	case f.inspectErr != nil:
		return result, f.inspectErr
	case f.image == nil:
		return result, fmt.Errorf("no such image: %s: %w", imageID, cerrdefs.ErrNotFound)
	}
	digest := f.image.ConfigName
	if f.manifestID {
		digest = f.image.Digest
	}
	id, err := digest()
	if err != nil {
		return result, err
	}
	result.ID = id.String()
	return result, nil
}

func (f *fakeDocker) ImageSave(ctx context.Context, imageIDs []string, _ ...client.ImageSaveOption) (client.ImageSaveResult, error) {
	f.saved = append(f.saved, imageIDs...)
	if f.export != nil {
		return io.NopCloser(closingExport{ctx: ctx, export: f.export}), nil
	}
	ref, err := name.ParseReference(imageIDs[0])
	if err != nil {
		return nil, err
	}
	var export bytes.Buffer
	if err := tarball.Write(ref, f.image, &export); err != nil {
		return nil, err
	}
	return io.NopCloser(&export), nil
}

// Dialer fails, because the fake has no endpoint. The import dials only after a connection failure of the Moby client.
func (f *fakeDocker) Dialer() func(context.Context) (net.Conn, error) {
	return func(context.Context) (net.Conn, error) {
		return nil, errors.New("the fake Docker daemon has no endpoint")
	}
}

func (f *fakeDocker) Close() error {
	return nil
}

// closingExport fails each read after ctx ends, as the Moby client closes the body of an export when its context ends.
type closingExport struct {
	ctx    context.Context
	export io.Reader
}

func (e closingExport) Read(b []byte) (int, error) {
	if e.ctx.Err() != nil {
		return 0, errors.New("http: read on closed response body")
	}
	return e.export.Read(b)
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

// twoImageExport is an export that holds two images, as the export of a whole repository does.
func twoImageExport(t *testing.T) io.Reader {
	images := map[name.Reference]v1.Image{}
	for _, tag := range []string{"nvidia/cuda:13.4.0", "nvidia/cuda:13.4.1"} {
		img, err := random.Image(1024, 1)
		require.NoError(t, err)
		images[parseReference(t, tag)] = img
	}
	var export bytes.Buffer
	require.NoError(t, tarball.MultiRefWrite(images, &export))
	return &export
}

// platformImage is a random image whose config names platform.
func platformImage(t *testing.T, platform v1.Platform) v1.Image {
	img, err := random.Image(1024, 2)
	require.NoError(t, err)
	config, err := img.ConfigFile()
	require.NoError(t, err)
	config.OS = platform.OS
	config.Architecture = platform.Architecture
	config.Variant = platform.Variant
	img, err = mutate.ConfigFile(img, config)
	require.NoError(t, err)
	return img
}

// daemonStore has a real Moby client for host.
func daemonStore(t *testing.T, host string) *localStore {
	return &localStore{client: daemonClient(t, host), endpoint: dockerEndpoint{host: host}}
}

func daemonClient(t *testing.T, host string) *client.Client {
	c, err := client.New(client.WithHost(host))
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, c.Close()) })
	return c
}

// redialDaemon is a real Moby client whose second dial fails with dialErr, or gets no answer when dialErr is nil.
type redialDaemon struct {
	*client.Client
	dialErr error
	dials   int
}

func (d *redialDaemon) Dialer() func(context.Context) (net.Conn, error) {
	return func(ctx context.Context) (net.Conn, error) {
		d.dials++
		if d.dialErr != nil {
			return nil, d.dialErr
		}
		<-ctx.Done()
		return nil, ctx.Err()
	}
}

// redialStore is a store whose daemon at host is a redialDaemon.
func redialStore(t *testing.T, host string, dialErr error) (*localStore, *redialDaemon) {
	daemon := &redialDaemon{Client: daemonClient(t, host), dialErr: dialErr}
	return &localStore{client: daemon, endpoint: dockerEndpoint{host: host}}, daemon
}

// refusedDial is the error of a dial to an address where nothing listens.
func refusedDial() error {
	return &net.OpError{Op: "dial", Net: "tcp", Err: os.NewSyscallError("connect", connectionRefused)}
}

// closedPort returns a TCP endpoint where nothing listens.
func closedPort() string {
	server := httptest.NewServer(http.NotFoundHandler())
	host := "tcp://" + server.Listener.Addr().String()
	server.Close()
	return host
}

// missingSocket returns an endpoint whose socket, or named pipe on Windows, does not exist.
func missingSocket(t *testing.T) string {
	if runtime.GOOS == "windows" {
		return "npipe:////./pipe/databricks-cli-test-no-docker-engine"
	}
	return "unix://" + filepath.Join(socketDir(t), "docker.sock")
}

// staleSocket returns an endpoint whose socket file exists with no listener, as after a crash of the daemon.
func staleSocket(t *testing.T) string {
	skipOnWindows(t)
	path := filepath.Join(socketDir(t), "docker.sock")
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	require.NoError(t, err)
	listener.SetUnlinkOnClose(false)
	require.NoError(t, listener.Close())
	return "unix://" + path
}

// deniedSocket returns an endpoint whose socket has a listener, but gives no permission to connect.
func deniedSocket(t *testing.T) string {
	skipOnWindows(t)
	if os.Geteuid() == 0 {
		t.Skip("root can connect to any socket")
	}
	path := filepath.Join(socketDir(t), "docker.sock")
	listener, err := net.Listen("unix", path)
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, listener.Close()) })
	require.NoError(t, os.Chmod(path, 0))
	return "unix://" + path
}

func skipOnWindows(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Docker on Windows listens on a named pipe")
	}
}

// socketDir returns a new directory with a short path, for a socket.
func socketDir(t *testing.T) string {
	dir, err := os.MkdirTemp("", "docker") //nolint:usetesting // A socket path has a limit of 104 bytes on macOS, and t.TempDir paths can be longer.
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, os.RemoveAll(dir)) })
	return dir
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
