package fakeworkspace

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/databricks/cli/internal/testutil"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/service/iam"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type seenRequest struct {
	host, path, authorization string
}

func newRecordingFake(t *testing.T) (*httptest.Server, func() []seenRequest) {
	var mu sync.Mutex
	var seen []seenRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, seenRequest{host: r.Host, path: r.URL.Path, authorization: r.Header.Get("Authorization")})
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id": "1", "userName": "someone@example.com"}`))
	}))
	t.Cleanup(srv.Close)
	return srv, func() []seenRequest {
		mu.Lock()
		defer mu.Unlock()
		return append([]seenRequest(nil), seen...)
	}
}

func withConfigFile(t *testing.T, content string) context.Context {
	testutil.CleanupEnvironment(t)
	path := filepath.Join(t.TempDir(), ".databrickscfg")
	require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
	return env.Set(t.Context(), "DATABRICKS_CONFIG_FILE", path)
}

func TestExternalBackendSendsToTheFake(t *testing.T) {
	srv, seen := newRecordingFake(t)
	ctx := withConfigFile(t, "[my-fake]\nhost = "+srv.URL+"\ntoken = real-looking-secret\n")
	ctx = env.Set(ctx, EnvVar, "my-fake")

	s, err := Open(ctx, Identity{Host: "https://my-workspace.test"}, t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { _ = CloseAll(ctx) })

	w, err := databricks.NewWorkspaceClient((*databricks.Config)(s.NewConfig()))
	require.NoError(t, err)
	me, err := w.CurrentUser.Me(ctx, iam.MeRequest{})
	require.NoError(t, err)
	assert.Equal(t, "someone@example.com", me.UserName)

	require.Len(t, seen(), 1)
	assert.Equal(t, seenRequest{
		host:          "my-workspace.test",
		path:          "/api/2.0/preview/scim/v2/Me",
		authorization: "Bearer " + DummyToken,
	}, seen()[0])

	assert.Equal(t, filepath.Join(s.Root, ".databricks", "fake-workspace", "my-fake", "my-workspace.test"), s.Dir())
	require.NoError(t, CloseAll(ctx))
}

func TestExternalBackendReplacesCredentials(t *testing.T) {
	srv, seen := newRecordingFake(t)
	ctx := withConfigFile(t, "[my-fake]\nhost = "+srv.URL+"\n")
	b, err := newExternalBackend(ctx, BackendOptions{Name: "my-fake", Identity: Identity{Host: "https://my-workspace.test"}})
	require.NoError(t, err)
	t.Cleanup(func() { _ = b.Close(ctx) })

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://MY-WORKSPACE.test/api/2.0/x", nil)
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer real-looking-secret")
	req.Header.Set("X-Databricks-Azure-SP-Management-Token", "real-looking-secret")
	resp, err := b.RoundTrip(req)
	require.NoError(t, err)
	resp.Body.Close()
	assert.Same(t, req, resp.Request)
	assert.Equal(t, "Bearer real-looking-secret", req.Header.Get("Authorization"), "the caller's request is not changed")

	require.Len(t, seen(), 1)
	assert.Equal(t, "Bearer "+DummyToken, seen()[0].authorization)
}

func TestExternalBackendRefusesOtherHosts(t *testing.T) {
	srv, seen := newRecordingFake(t)
	ctx := withConfigFile(t, "[my-fake]\nhost = "+srv.URL+"\n")
	b, err := newExternalBackend(ctx, BackendOptions{Name: "my-fake", Identity: Identity{Host: "https://my-workspace.test"}})
	require.NoError(t, err)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://elsewhere.test/api/2.0/x", nil)
	require.NoError(t, err)
	resp, err := b.RoundTrip(req)
	if resp != nil {
		resp.Body.Close()
	}
	assert.ErrorContains(t, err, "does not answer requests to elsewhere.test")
	assert.Empty(t, seen())
}

func TestExternalBackendProfileErrors(t *testing.T) {
	for _, tc := range []struct {
		name, config, want string
	}{
		{"missing", "[other]\nhost = http://127.0.0.1:1\n", `no profile "my-fake" with a host`},
		{"not loopback", "[my-fake]\nhost = https://my-workspace.test\n", "is not a loopback address"},
		{"private address", "[my-fake]\nhost = http://10.0.0.1:8080\n", "is not a loopback address"},
		{"not http", "[my-fake]\nhost = ftp://127.0.0.1:21\n", "is not an http or https URL"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := withConfigFile(t, tc.config)
			_, err := newExternalBackend(ctx, BackendOptions{Name: "my-fake", Identity: Identity{Host: "https://my-workspace.test"}})
			assert.ErrorContains(t, err, EnvVar+"=my-fake: ")
			assert.ErrorContains(t, err, tc.want)
		})
	}
}

// A local port can be a tunnel to a real workspace, so only the fake's own address is reached
// directly, also when the fake hands out a URL on another port.
func TestExternalBackendRefusesOtherLoopbackPorts(t *testing.T) {
	var connections atomic.Int32
	other := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	other.Config.ConnState = func(net.Conn, http.ConnState) { connections.Add(1) }
	other.Start()
	t.Cleanup(other.Close)

	srv, seen := newRecordingFake(t)
	ctx := withConfigFile(t, "[my-fake]\nhost = "+srv.URL+"\n")
	b, err := newExternalBackend(ctx, BackendOptions{Name: "my-fake", Identity: Identity{Host: "https://my-workspace.test"}})
	require.NoError(t, err)
	t.Cleanup(func() { _ = b.Close(ctx) })

	for _, u := range []string{other.URL + "/handed/out", strings.Replace(srv.URL, "http://", "https://", 1) + "/x"} {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		require.NoError(t, err)
		resp, err := b.RoundTrip(req)
		if resp != nil {
			resp.Body.Close()
		}
		assert.ErrorContains(t, err, "the fake workspace does not answer requests to", u)
	}
	assert.Equal(t, int32(0), connections.Load(), "no connection to the other port")
	assert.Empty(t, seen())

	// The fake's own address, exactly as its profile gives it, is reached as it is.
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/handed/out", nil)
	require.NoError(t, err)
	resp, err := b.RoundTrip(req)
	require.NoError(t, err)
	resp.Body.Close()
	require.Len(t, seen(), 1)
	assert.Equal(t, "/handed/out", seen()[0].path)
	assert.Equal(t, "Bearer "+DummyToken, seen()[0].authorization)
}

func TestExternalBackendDialsOnlyLoopback(t *testing.T) {
	srv, _ := newRecordingFake(t)
	ctx := withConfigFile(t, "[my-fake]\nhost = "+srv.URL+"\n")
	b, err := newExternalBackend(ctx, BackendOptions{Name: "my-fake", Identity: Identity{Host: "https://my-workspace.test"}})
	require.NoError(t, err)
	t.Cleanup(func() { _ = b.Close(ctx) })

	// The address is checked before the connection is made, so this fails at once.
	_, err = b.(*externalBackend).transport.DialContext(ctx, "tcp", "192.0.2.1:80")
	assert.ErrorContains(t, err, "192.0.2.1:80 is not a loopback address")
}

func TestIsLoopbackHost(t *testing.T) {
	for host, want := range map[string]bool{
		"127.0.0.1":   true,
		"127.1.2.3":   true,
		"::1":         true,
		"localhost":   true,
		"LOCALHOST":   true,
		"10.0.0.1":    false,
		"example.com": false,
		"":            false,
	} {
		assert.Equal(t, want, isLoopbackHost(host), host)
	}
}
