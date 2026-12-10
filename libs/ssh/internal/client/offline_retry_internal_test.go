package client

import (
	"context"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/filer"
	"github.com/databricks/cli/libs/httptransport"
	"github.com/databricks/cli/libs/ssh/proxy"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/config"
	"github.com/databricks/databricks-sdk-go/experimental/mocks"
	"github.com/databricks/databricks-sdk-go/service/iam"
	"github.com/databricks/databricks-sdk-go/service/workspace"
	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

// testHostKey is any valid authorized_keys line; pinServerHostKey only parses it.
const testHostKey = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAICTzJweKcgiNoBUAyuvCY2Qu1Od8mKBON5aJeA03Nl+D"

// offlineDialError is what an API call returns while the laptop has no network:
// the request never leaves the machine.
func offlineDialError() error {
	return &net.OpError{Op: "dial", Net: "tcp", Err: &net.DNSError{Err: "no such host", Name: "ws.example.test", IsNotFound: true}}
}

// newProxyModeTestClient returns a mock workspace client whose config points at srv, so the
// calls that do not go through the mocked APIs (the capabilities probe, the websocket dial)
// reach a real HTTP server.
func newProxyModeTestClient(t *testing.T, srv *httptest.Server) *mocks.MockWorkspaceClient {
	m := mocks.NewMockWorkspaceClient(t)
	w, err := databricks.NewWorkspaceClient((*databricks.Config)(&config.Config{
		Host:        srv.URL,
		Token:       "test-token",
		WorkspaceID: "123",
		HostMetadataResolver: func(context.Context, string) (*config.HostMetadata, error) {
			return nil, nil
		},
	}))
	require.NoError(t, err)
	m.WorkspaceClient.Config = w.Config
	return m
}

func proxyModeTestOptions(t *testing.T) ClientOptions {
	return ClientOptions{
		ProxyMode:      true,
		ConnectionName: "my-conn",
		ServerMetadata: "spark-user,7772,cluster-123",
		SSHKeysDir:     filepath.Join(t.TempDir(), "keys"),
		KnownHostsDir:  filepath.Join(t.TempDir(), "known-hosts"),
	}
}

func secretValue(v string) *workspace.GetSecretResponse {
	return &workspace.GetSecretResponse{Value: base64.StdEncoding.EncodeToString([]byte(v))}
}

// expectProxyModeStartup sets up the API calls of a proxy-mode Run with server metadata, up to
// the capabilities probe.
func expectProxyModeStartup(m *mocks.MockWorkspaceClient) {
	m.GetMockCurrentUserAPI().EXPECT().Me(mock.Anything, iam.MeRequest{}).Return(&iam.User{UserName: "me@example.test"}, nil).Once()

	const scope = "me@example.test-ssh-tunnel-keys"
	secrets := m.GetMockSecretsAPI().EXPECT()
	secrets.ListSecretsByScope(mock.Anything, scope).Return(nil, databricks.ErrResourceDoesNotExist)
	secrets.CreateScope(mock.Anything, workspace.CreateScope{Scope: scope}).Return(nil)
	secrets.GetSecret(mock.Anything, workspace.GetSecretRequest{Scope: scope, Key: "client-private-key-conn-my-conn"}).Return(secretValue("private"), nil)
	secrets.GetSecret(mock.Anything, workspace.GetSecretRequest{Scope: scope, Key: "client-public-key-conn-my-conn"}).Return(secretValue("public"), nil)
	secrets.GetSecret(mock.Anything, workspace.GetSecretRequest{Scope: scope, Key: "server-public-key-conn-my-conn"}).Return(secretValue(testHostKey), nil)
}

// A ProxyCommand saved by the IDE carries --metadata, so after a CLI upgrade it can reconnect
// to a server that the previous CLI version started. That server authorizes the client key of
// the scope its session had to itself and published its host key there, and the per-user scope
// has no keys for the session yet. The mocks are strict: a write to either scope fails the test.
func TestRunWithMetadataReadsKeysOfLegacyScope(t *testing.T) {
	// Serves nothing: Run ends with ErrConnectFailed at the websocket dial, after every key was read.
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	m := newProxyModeTestClient(t, srv)

	m.GetMockCurrentUserAPI().EXPECT().Me(mock.Anything, iam.MeRequest{}).Return(&iam.User{UserName: "me@example.test"}, nil)

	const scope = "me@example.test-ssh-tunnel-keys"
	const legacyScope = "me@example.test-my-conn-ssh-tunnel-keys"
	secrets := m.GetMockSecretsAPI().EXPECT()
	secrets.ListSecretsByScope(mock.Anything, scope).Return(nil, databricks.ErrResourceDoesNotExist)
	secrets.CreateScope(mock.Anything, workspace.CreateScope{Scope: scope}).Return(nil)
	secrets.GetSecret(mock.Anything, workspace.GetSecretRequest{Scope: scope, Key: "client-private-key-conn-my-conn"}).Return(nil, databricks.ErrResourceDoesNotExist)

	secrets.ListSecretsByScope(mock.Anything, legacyScope).Return(&workspace.ListSecretsResponse{}, nil)
	secrets.ListScopesAll(mock.Anything).Return([]workspace.SecretScope{{Name: legacyScope, BackendType: workspace.ScopeBackendTypeDatabricks}}, nil)
	secrets.ListAclsAll(mock.Anything, workspace.ListAclsRequest{Scope: legacyScope}).
		Return([]workspace.AclItem{{Principal: "me@example.test", Permission: workspace.AclPermissionManage}}, nil)
	secrets.GetSecret(mock.Anything, workspace.GetSecretRequest{Scope: legacyScope, Key: "client-private-key"}).Return(secretValue("legacy-private"), nil)
	secrets.GetSecret(mock.Anything, workspace.GetSecretRequest{Scope: legacyScope, Key: "client-public-key"}).Return(secretValue("legacy-public"), nil)
	secrets.GetSecret(mock.Anything, workspace.GetSecretRequest{Scope: legacyScope, Key: "server-public-key"}).Return(secretValue(testHostKey), nil)

	opts := proxyModeTestOptions(t)
	err := Run(cmdio.MockDiscard(t.Context()), m.WorkspaceClient, opts)
	require.ErrorIs(t, err, proxy.ErrConnectFailed)

	privateKey, err := os.ReadFile(filepath.Join(opts.SSHKeysDir, "my-conn"))
	require.NoError(t, err)
	assert.Equal(t, "legacy-private", string(privateKey))
	knownHosts, err := os.ReadFile(filepath.Join(opts.KnownHostsDir, "my-conn"))
	require.NoError(t, err)
	assert.Equal(t, "my-conn "+testHostKey+"\n", string(knownHosts))
}

// The legacy scope is for a server of an earlier CLI version, which only a --metadata reconnect
// can reach. Without legacy keys the reconnect generates the client key pair in the per-user
// scope, as it does when that scope is all there is.
func TestRunWithMetadataGeneratesKeysWithoutLegacyScope(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	m := newProxyModeTestClient(t, srv)

	m.GetMockCurrentUserAPI().EXPECT().Me(mock.Anything, iam.MeRequest{}).Return(&iam.User{UserName: "me@example.test"}, nil)

	const scope = "me@example.test-ssh-tunnel-keys"
	secrets := m.GetMockSecretsAPI().EXPECT()
	secrets.ListSecretsByScope(mock.Anything, scope).Return(nil, databricks.ErrResourceDoesNotExist)
	secrets.CreateScope(mock.Anything, workspace.CreateScope{Scope: scope}).Return(nil)
	secrets.GetSecret(mock.Anything, workspace.GetSecretRequest{Scope: scope, Key: "client-private-key-conn-my-conn"}).Return(nil, databricks.ErrResourceDoesNotExist)
	secrets.ListSecretsByScope(mock.Anything, "me@example.test-my-conn-ssh-tunnel-keys").Return(nil, databricks.ErrResourceDoesNotExist)
	var stored []string
	secrets.PutSecret(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, req workspace.PutSecret) error {
		stored = append(stored, req.Scope+"/"+req.Key)
		return nil
	})
	secrets.GetSecret(mock.Anything, workspace.GetSecretRequest{Scope: scope, Key: "server-public-key-conn-my-conn"}).Return(secretValue(testHostKey), nil)

	err := Run(cmdio.MockDiscard(t.Context()), m.WorkspaceClient, proxyModeTestOptions(t))
	require.ErrorIs(t, err, proxy.ErrConnectFailed)
	assert.Equal(t, []string{scope + "/client-private-key-conn-my-conn", scope + "/client-public-key-conn-my-conn"}, stored)
}

// A fresh ProxyCommand child started while the network is down must wait for it instead of
// exiting on its first API call, so the IDE's reconnect can reattach to the running server.
func TestRunProxyModeRetriesStartupWhileOffline(t *testing.T) {
	shortenOfflineBackoff(t)

	// Serves nothing: the capabilities probe and the websocket dial both get 404, so Run ends
	// with ErrConnectFailed, which proves every startup API call before the dial went through.
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	m := newProxyModeTestClient(t, srv)

	m.GetMockCurrentUserAPI().EXPECT().Me(mock.Anything, iam.MeRequest{}).Return(nil, offlineDialError()).Once()
	expectProxyModeStartup(m)

	opts := proxyModeTestOptions(t)
	opts.StartupDeadline = time.Now().Add(time.Minute)
	err := Run(cmdio.MockDiscard(t.Context()), m.WorkspaceClient, opts)
	assert.ErrorIs(t, err, proxy.ErrConnectFailed)
}

// Without a deadline (outside proxy mode) the startup keeps failing on the first offline error.
func TestRunProxyModeWithoutDeadlineFailsFastWhileOffline(t *testing.T) {
	shortenOfflineBackoff(t)

	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	m := newProxyModeTestClient(t, srv)

	m.GetMockCurrentUserAPI().EXPECT().Me(mock.Anything, iam.MeRequest{}).Return(nil, offlineDialError()).Once()

	err := Run(cmdio.MockDiscard(t.Context()), m.WorkspaceClient, proxyModeTestOptions(t))
	var dnsErr *net.DNSError
	assert.ErrorAs(t, err, &dnsErr)
}

// shortenOfflineBackoff makes RetryWhileOffline wait milliseconds instead of seconds.
func shortenOfflineBackoff(t *testing.T) {
	initial, maxBackoff := offlineRetryInitialBackoff, offlineRetryMaxBackoff
	offlineRetryInitialBackoff, offlineRetryMaxBackoff = time.Millisecond, 5*time.Millisecond
	t.Cleanup(func() {
		offlineRetryInitialBackoff, offlineRetryMaxBackoff = initial, maxBackoff
	})
}

// refusedDialError returns the error of a real HTTP request to a port nothing listens on.
func refusedDialError(t *testing.T) error {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	addr := l.Addr().String()
	require.NoError(t, l.Close())
	resp, err := http.Get("http://" + addr)
	if resp != nil {
		resp.Body.Close()
	}
	require.Error(t, err)
	return err
}

// proxyConnectURLError is what a request through a transport with reportProxyConnectStatus
// returns when the proxy answers CONNECT with status.
func proxyConnectURLError(status int) error {
	return &url.Error{Op: "Get", URL: "https://ws.example.test", Err: &ProxyConnectError{
		StatusCode: status,
		Status:     fmt.Sprintf("%d %s", status, http.StatusText(status)),
	}}
}

func TestIsOffline(t *testing.T) {
	dialErr := &net.OpError{Op: "dial", Net: "tcp", Err: &net.DNSError{Err: "no such host", Name: "ws.example.test", IsNotFound: true}}
	for _, tc := range []struct {
		name string
		err  error
		want bool
	}{
		{"connection refused", refusedDialError(t), true},
		{"DNS error in url.Error", &url.Error{Op: "Get", URL: "https://ws.example.test", Err: &net.DNSError{IsNotFound: true}}, true},
		{"dial error", dialErr, true},
		{"proxy unreachable", &net.OpError{Op: "proxyconnect", Net: "tcp", Err: &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connect: network is unreachable")}}, true},
		{"server metadata lookup", errors.Join(errServerMetadata, dialErr), true},
		{"wrapped", fmt.Errorf("failed to get current user: %w", dialErr), true},
		{"proxy CONNECT 502", proxyConnectURLError(http.StatusBadGateway), true},
		{"proxy CONNECT 503", proxyConnectURLError(http.StatusServiceUnavailable), true},
		{"proxy CONNECT 504", proxyConnectURLError(http.StatusGatewayTimeout), true},

		{"nil", nil, false},
		{"proxy TLS error", &net.OpError{Op: "proxyconnect", Net: "tcp", Err: x509.UnknownAuthorityError{}}, false},
		{"read error", &net.OpError{Op: "read", Net: "tcp", Err: errors.New("connection reset by peer")}, false},
		{"API 503", &apierr.APIError{StatusCode: http.StatusServiceUnavailable}, false},
		{"API 401", &apierr.APIError{StatusCode: http.StatusUnauthorized}, false},
		{"API 403", &apierr.APIError{StatusCode: http.StatusForbidden}, false},
		{"driver proxy forbidden", errDriverProxyForbidden, false},
		{"proxy CONNECT 407", proxyConnectURLError(http.StatusProxyAuthRequired), false},
		{"proxy CONNECT 403", proxyConnectURLError(http.StatusForbidden), false},
		// A CONNECT status from a transport without reportProxyConnectStatus: net/http reports it untyped.
		{"untyped CONNECT status", &url.Error{Op: "Get", URL: "https://ws.example.test", Err: errors.New("Bad Gateway")}, false},
		{"plain error", errors.New("boom"), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, isOffline(tc.err))
		})
	}
}

func TestRetryWhileOffline(t *testing.T) {
	t.Run("offline failures then success", func(t *testing.T) {
		shortenOfflineBackoff(t)
		calls := 0
		err := RetryWhileOffline(t.Context(), time.Now().Add(time.Minute), func(context.Context) error {
			calls++
			if calls <= 3 {
				return offlineDialError()
			}
			return nil
		})
		assert.NoError(t, err)
		assert.Equal(t, 4, calls)
	})

	t.Run("non-offline error is not retried", func(t *testing.T) {
		shortenOfflineBackoff(t)
		want := errors.New("boom")
		calls := 0
		err := RetryWhileOffline(t.Context(), time.Now().Add(time.Minute), func(context.Context) error {
			calls++
			return want
		})
		assert.Same(t, want, err)
		assert.Equal(t, 1, calls)
	})

	t.Run("zero deadline runs once", func(t *testing.T) {
		shortenOfflineBackoff(t)
		calls := 0
		err := RetryWhileOffline(t.Context(), time.Time{}, func(context.Context) error {
			calls++
			return offlineDialError()
		})
		assert.True(t, isOffline(err))
		assert.Equal(t, 1, calls)
	})

	t.Run("budget exhausted returns the step's error", func(t *testing.T) {
		shortenOfflineBackoff(t)
		want := offlineDialError()
		calls := 0
		deadline := time.Now().Add(50 * time.Millisecond)
		err := RetryWhileOffline(t.Context(), deadline, func(context.Context) error {
			calls++
			return want
		})
		assert.Same(t, want, err)
		assert.GreaterOrEqual(t, calls, 2)
		assert.False(t, time.Now().Before(deadline))
		assert.Less(t, time.Since(deadline), 5*time.Second)
	})

	t.Run("a blocked retry cannot overrun the budget", func(t *testing.T) {
		shortenOfflineBackoff(t)
		calls := 0
		start := time.Now()
		err := RetryWhileOffline(t.Context(), start.Add(50*time.Millisecond), func(ctx context.Context) error {
			calls++
			if calls == 1 {
				return offlineDialError()
			}
			// A request that hangs while the network is down: only the deadline ends it.
			<-ctx.Done()
			return ctx.Err()
		})
		assert.ErrorIs(t, err, context.DeadlineExceeded)
		assert.Equal(t, 2, calls)
		assert.Less(t, time.Since(start), 5*time.Second)
		assert.NoError(t, t.Context().Err())
	})

	t.Run("first attempt runs past the deadline and succeeds", func(t *testing.T) {
		shortenOfflineBackoff(t)
		deadline := time.Now().Add(20 * time.Millisecond)
		calls := 0
		err := RetryWhileOffline(t.Context(), deadline, func(ctx context.Context) error {
			calls++
			// A slow step, such as waiting for a cluster to start: the deadline must not end it.
			for time.Now().Before(deadline.Add(30 * time.Millisecond)) {
				time.Sleep(5 * time.Millisecond)
			}
			return ctx.Err()
		})
		assert.NoError(t, err)
		assert.Equal(t, 1, calls)
	})

	t.Run("step called after the deadline gets a live context", func(t *testing.T) {
		shortenOfflineBackoff(t)
		calls := 0
		err := RetryWhileOffline(t.Context(), time.Now().Add(-time.Minute), func(ctx context.Context) error {
			calls++
			_, ok := ctx.Deadline()
			assert.False(t, ok)
			return ctx.Err()
		})
		assert.NoError(t, err)
		assert.Equal(t, 1, calls)
	})

	t.Run("offline step called after the deadline runs once", func(t *testing.T) {
		shortenOfflineBackoff(t)
		want := offlineDialError()
		calls := 0
		err := RetryWhileOffline(t.Context(), time.Now().Add(-time.Minute), func(context.Context) error {
			calls++
			return want
		})
		assert.Same(t, want, err)
		assert.Equal(t, 1, calls)
	})

	t.Run("zero deadline passes the context through", func(t *testing.T) {
		err := RetryWhileOffline(t.Context(), time.Time{}, func(ctx context.Context) error {
			_, ok := ctx.Deadline()
			assert.False(t, ok)
			return nil
		})
		assert.NoError(t, err)
	})

	t.Run("canceled context stops the wait", func(t *testing.T) {
		shortenOfflineBackoff(t)
		// A wait far longer than the test, so only the cancellation can end it.
		offlineRetryInitialBackoff, offlineRetryMaxBackoff = time.Hour, time.Hour
		ctx, cancel := context.WithCancel(t.Context())
		want := offlineDialError()
		calls := 0
		start := time.Now()
		err := RetryWhileOffline(ctx, time.Now().Add(time.Hour), func(context.Context) error {
			calls++
			time.AfterFunc(10*time.Millisecond, cancel)
			return want
		})
		assert.Same(t, want, err)
		assert.Equal(t, 1, calls)
		assert.Less(t, time.Since(start), 5*time.Second)
	})
}

func TestRetryInitialDialWhileOffline(t *testing.T) {
	t.Run("offline failures then a connection", func(t *testing.T) {
		shortenOfflineBackoff(t)
		calls := 0
		dial := retryInitialDialWhileOffline(time.Now().Add(time.Minute), func(context.Context, proxy.DialRequest) (*websocket.Conn, error) {
			calls++
			if calls <= 2 {
				return nil, fmt.Errorf("failed to establish websocket connection: %w", offlineDialError())
			}
			return nil, nil
		})
		_, err := dial(t.Context(), proxy.DialRequest{ConnID: "c"})
		assert.NoError(t, err)
		assert.Equal(t, 3, calls)
	})

	t.Run("reattach is passed through", func(t *testing.T) {
		shortenOfflineBackoff(t)
		calls := 0
		dial := retryInitialDialWhileOffline(time.Now().Add(time.Minute), func(context.Context, proxy.DialRequest) (*websocket.Conn, error) {
			calls++
			return nil, offlineDialError()
		})
		_, err := dial(t.Context(), proxy.DialRequest{ConnID: "c", Reattach: true})
		assert.True(t, isOffline(err))
		assert.Equal(t, 1, calls)
	})

	// The auth handover dials a new connection long after the startup deadline.
	t.Run("handover dial past the deadline", func(t *testing.T) {
		shortenOfflineBackoff(t)
		calls := 0
		dial := retryInitialDialWhileOffline(time.Now().Add(-time.Minute), func(ctx context.Context, _ proxy.DialRequest) (*websocket.Conn, error) {
			calls++
			return nil, ctx.Err()
		})
		_, err := dial(t.Context(), proxy.DialRequest{ConnID: "c"})
		assert.NoError(t, err)
		assert.Equal(t, 1, calls)
	})

	t.Run("non-offline error is not retried", func(t *testing.T) {
		shortenOfflineBackoff(t)
		calls := 0
		want := errors.New("bad handshake")
		dial := retryInitialDialWhileOffline(time.Now().Add(time.Minute), func(context.Context, proxy.DialRequest) (*websocket.Conn, error) {
			calls++
			return nil, want
		})
		_, err := dial(t.Context(), proxy.DialRequest{ConnID: "c"})
		assert.Same(t, want, err)
		assert.Equal(t, 1, calls)
	})
}

// An offline lookup of the running server is retried rather than read as "no server running",
// which would submit a second server. Jobs.Submit has no mock expectation, so a submit fails
// the test.
func TestEnsureSSHServerIsRunningRetriesOfflineLookup(t *testing.T) {
	shortenOfflineBackoff(t)

	// The server's /metadata endpoint, reached through the driver proxy.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("spark-user"))
	}))
	defer srv.Close()
	m := newProxyModeTestClient(t, srv)

	me := m.GetMockCurrentUserAPI().EXPECT()
	me.Me(mock.Anything, iam.MeRequest{}).Return(nil, offlineDialError()).Once()
	me.Me(mock.Anything, iam.MeRequest{}).Return(&iam.User{UserName: "me@example.test"}, nil).Once()
	m.GetMockWorkspaceAPI().EXPECT().Download(mock.Anything, mock.Anything).
		Return(io.NopCloser(strings.NewReader(`{"port": 7772}`)), nil).Once()

	opts := ClientOptions{ClusterID: "cluster-123", StartupDeadline: time.Now().Add(time.Minute)}
	userName, port, clusterID, err := ensureSSHServerIsRunning(cmdio.MockDiscard(t.Context()), m.WorkspaceClient, "1.0.0", "scope", opts)
	require.NoError(t, err)
	assert.Equal(t, "spark-user", userName)
	assert.Equal(t, 7772, port)
	assert.Equal(t, "cluster-123", clusterID)
}

// A lookup still offline when the retries end fails the startup instead of reading as "no
// server running". Jobs.Submit has no mock expectation, so a submit fails the test.
func TestEnsureSSHServerIsRunningFailsOnOfflineLookupAfterDeadline(t *testing.T) {
	m := mocks.NewMockWorkspaceClient(t)
	m.GetMockCurrentUserAPI().EXPECT().Me(mock.Anything, iam.MeRequest{}).Return(nil, offlineDialError()).Once()

	// The deadline has passed, so the failed lookup is not retried.
	opts := ClientOptions{ClusterID: "cluster-123", StartupDeadline: time.Now()}
	_, _, _, err := ensureSSHServerIsRunning(cmdio.MockDiscard(t.Context()), m.WorkspaceClient, "1.0.0", "scope", opts)
	var dnsErr *net.DNSError
	assert.ErrorAs(t, err, &dnsErr)
}

// newConnectProxy starts an HTTP proxy that answers its first CONNECTs with statuses, in order,
// and tunnels every CONNECT after them to the requested host. It returns the proxy's URL and a
// count of the CONNECTs it got.
func newConnectProxy(t *testing.T, statuses ...int) (*url.URL, *atomic.Int32) {
	var connects atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodConnect {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		n := int(connects.Add(1))
		if n <= len(statuses) {
			w.WriteHeader(statuses[n-1])
			return
		}
		upstream, err := net.Dial("tcp", r.Host)
		if err != nil {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		defer upstream.Close()
		conn, _, err := w.(http.Hijacker).Hijack()
		if err != nil {
			return
		}
		defer conn.Close()
		if _, err := conn.Write([]byte("HTTP/1.1 200 Connection established\r\n\r\n")); err != nil {
			return
		}
		go func() {
			_, _ = io.Copy(upstream, conn)
			upstream.Close()
		}()
		_, _ = io.Copy(conn, upstream)
	}))
	t.Cleanup(srv.Close)
	u, err := url.Parse(srv.URL)
	require.NoError(t, err)
	return u, &connects
}

// newWorkspaceClientBehindProxy returns a workspace client for a TLS test workspace that serves
// the current user, which it reaches through the HTTP proxy at proxyURL.
func newWorkspaceClientBehindProxy(t *testing.T, proxyURL *url.URL) *databricks.WorkspaceClient {
	workspace := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"userName": "me@example.test"}`))
	}))
	t.Cleanup(workspace.Close)

	transport := httptransport.NewDefault(false)
	transport.TLSClientConfig = workspace.Client().Transport.(*http.Transport).TLSClientConfig.Clone()
	transport.Proxy = http.ProxyURL(proxyURL)
	reportProxyConnectStatus(transport)
	t.Cleanup(transport.CloseIdleConnections)

	w, err := databricks.NewWorkspaceClient((*databricks.Config)(&config.Config{
		Host:          workspace.URL,
		Token:         "test-token",
		HTTPTransport: transport,
		HostMetadataResolver: func(context.Context, string) (*config.HostMetadata, error) {
			return nil, nil
		},
	}))
	require.NoError(t, err)
	return w
}

// A local proxy whose upstream is unreachable answers CONNECT with 502 or 504 until the network
// is back. That is an outage like a failed dial, so the step is retried through the SDK.
func TestRetryWhileOfflineRetriesProxyOutageStatus(t *testing.T) {
	shortenOfflineBackoff(t)
	proxyURL, connects := newConnectProxy(t, http.StatusBadGateway, http.StatusGatewayTimeout)
	w := newWorkspaceClientBehindProxy(t, proxyURL)

	var user *iam.User
	err := RetryWhileOffline(t.Context(), time.Now().Add(time.Minute), func(ctx context.Context) error {
		var err error
		user, err = w.CurrentUser.Me(ctx, iam.MeRequest{})
		return err
	})
	require.NoError(t, err)
	assert.Equal(t, "me@example.test", user.UserName)
	assert.Equal(t, int32(3), connects.Load())
}

// A proxy that refuses the request (here, asking for credentials) will keep refusing it, so
// the step fails on the first attempt.
func TestRetryWhileOfflineFailsFastOnProxyRefusal(t *testing.T) {
	shortenOfflineBackoff(t)
	proxyURL, connects := newConnectProxy(t, http.StatusProxyAuthRequired)
	w := newWorkspaceClientBehindProxy(t, proxyURL)

	err := RetryWhileOffline(t.Context(), time.Now().Add(time.Minute), func(ctx context.Context) error {
		_, err := w.CurrentUser.Me(ctx, iam.MeRequest{})
		return err
	})
	proxyErr, ok := errors.AsType[*ProxyConnectError](err)
	require.True(t, ok, "got %v", err)
	assert.Equal(t, http.StatusProxyAuthRequired, proxyErr.StatusCode)
	assert.Equal(t, int32(1), connects.Load())
}

// The binary upload runs on its own HTTP/1.1 workspace client. A local proxy whose upstream is
// unreachable answers its CONNECTs with 502, 503 and 504 until the network is back, and the
// upload's workspace file lookup is retried through them like a failed dial.
func TestRetryWhileOfflineRetriesProxyOutageStatusDuringUpload(t *testing.T) {
	shortenOfflineBackoff(t)
	proxyURL, connects := newConnectProxy(t, http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout)

	workspace := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/2.0/workspace/get-status" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = w.Write([]byte(`{"path": "/Workspace/releases/databricks", "object_type": "FILE"}`))
	}))
	t.Cleanup(workspace.Close)

	// The upload client reads the proxy from the environment, which never proxies a loopback
	// host, so the test points its transport at the proxy once the client is built.
	uploadClient, err := newHTTP11WorkspaceClient(&config.Config{
		Host:               workspace.URL,
		Token:              "test-token",
		InsecureSkipVerify: true,
	})
	require.NoError(t, err)
	transport := uploadClient.Config.HTTPTransport.(*http.Transport)
	transport.CloseIdleConnections()
	transport.Proxy = http.ProxyURL(proxyURL)
	t.Cleanup(transport.CloseIdleConnections)

	workspaceFiler, err := filer.NewWorkspaceFilesClient(uploadClient, "/Workspace/releases")
	require.NoError(t, err)

	err = RetryWhileOffline(t.Context(), time.Now().Add(time.Minute), func(ctx context.Context) error {
		_, err := workspaceFiler.Stat(ctx, "databricks")
		return err
	})
	require.NoError(t, err)
	assert.Equal(t, int32(4), connects.Load())
}

// setWebsocketProxy makes the tunnel's websocket go through the HTTP proxy at proxyURL.
func setWebsocketProxy(t *testing.T, proxyURL *url.URL) {
	old := websocketProxy
	websocketProxy = http.ProxyURL(proxyURL)
	t.Cleanup(func() { websocketProxy = old })
}

// newWebsocketServer starts a server that accepts websockets and returns its ws:// URL.
func newWebsocketServer(t *testing.T) string {
	var upgrader websocket.Upgrader
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err == nil {
			conn.Close()
		}
	}))
	t.Cleanup(srv.Close)
	return "ws" + strings.TrimPrefix(srv.URL, "http")
}

// dialWebsocketTo returns a tunnel dial that dials the websocket at wsURL.
func dialWebsocketTo(wsURL string) func(context.Context, proxy.DialRequest) (*websocket.Conn, error) {
	return func(ctx context.Context, _ proxy.DialRequest) (*websocket.Conn, error) {
		conn, resp, err := dialWebsocket(ctx, wsURL, nil)
		if resp != nil {
			resp.Body.Close()
		}
		return conn, err
	}
}

// The initial websocket dial through a local proxy whose upstream is unreachable gets 502 from
// the proxy until the network is back, and is retried like a failed dial.
func TestRetryInitialDialWhileOfflineRetriesProxyOutageStatus(t *testing.T) {
	shortenOfflineBackoff(t)
	proxyURL, connects := newConnectProxy(t, http.StatusBadGateway, http.StatusServiceUnavailable)
	setWebsocketProxy(t, proxyURL)
	wsURL := newWebsocketServer(t)

	dial := retryInitialDialWhileOffline(time.Now().Add(time.Minute), dialWebsocketTo(wsURL))
	conn, err := dial(t.Context(), proxy.DialRequest{ConnID: "c"})
	require.NoError(t, err)
	conn.Close()
	assert.Equal(t, int32(3), connects.Load())
}

// A proxy that refuses the websocket's CONNECT is reported with its status and not retried.
func TestDialWebsocketReportsProxyRefusal(t *testing.T) {
	shortenOfflineBackoff(t)
	proxyURL, connects := newConnectProxy(t, http.StatusProxyAuthRequired)
	setWebsocketProxy(t, proxyURL)
	wsURL := newWebsocketServer(t)

	dial := retryInitialDialWhileOffline(time.Now().Add(time.Minute), dialWebsocketTo(wsURL))
	_, err := dial(t.Context(), proxy.DialRequest{ConnID: "c"})
	proxyErr, ok := errors.AsType[*ProxyConnectError](err)
	require.True(t, ok, "got %v", err)
	assert.Equal(t, http.StatusProxyAuthRequired, proxyErr.StatusCode)
	assert.Equal(t, int32(1), connects.Load())
}

// The SDK ignores skip_verify for a transport set on the config, so the proxy-mode transport
// reads it from the config when it is first used, after the config is resolved.
func TestNewProxyModeTransport(t *testing.T) {
	cfg := &config.Config{}
	rt := NewProxyModeTransport(cfg)
	cfg.InsecureSkipVerify = true

	transport := rt.(proxyModeTransport).transport()
	require.NotNil(t, transport.TLSClientConfig)
	assert.True(t, transport.TLSClientConfig.InsecureSkipVerify)
	assert.NotNil(t, transport.OnProxyConnectResponse)
	assert.Same(t, transport, rt.(proxyModeTransport).transport())
}

// The workspace client of a ProxyCommand child lives for the whole session, so its transport
// needs the HTTP/2 health check to drop a connection that died while the network was down.
func TestNewProxyModeTransportHasHTTP2HealthCheck(t *testing.T) {
	rt := NewProxyModeTransport(&config.Config{})

	transport := rt.(proxyModeTransport).transport()
	require.NotNil(t, transport.HTTP2)
	assert.Positive(t, transport.HTTP2.SendPingTimeout)
	assert.Positive(t, transport.HTTP2.PingTimeout)
	assert.NotSame(t, httptransport.HealthChecked(false), transport)
	assert.Nil(t, httptransport.HealthChecked(false).OnProxyConnectResponse)
}

// failFirstCapabilitiesProbe fails the first capabilities request as if the network were down
// and passes every other request to the default transport.
type failFirstCapabilitiesProbe struct {
	failed atomic.Bool
}

func (f *failFirstCapabilitiesProbe) RoundTrip(req *http.Request) (*http.Response, error) {
	if strings.HasSuffix(req.URL.Path, "/capabilities") && f.failed.CompareAndSwap(false, true) {
		return nil, offlineDialError()
	}
	return http.DefaultTransport.RoundTrip(req)
}

// A capabilities probe that never reached the server is retried: giving up on it would run the
// whole session without resume, and the next network drop would end it.
func TestRunProxyModeRetriesOfflineCapabilitiesProbe(t *testing.T) {
	shortenOfflineBackoff(t)

	var dialedResumable atomic.Bool
	mux := http.NewServeMux()
	mux.HandleFunc("GET /driver-proxy-api/o/123/cluster-123/7772/capabilities", func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprintf(w, `{"resume_version": %d}`, proxy.ResumeProtocolVersion)
	})
	// The websocket dial: record whether it offered resume, then refuse it so Run ends.
	mux.HandleFunc("GET /driver-proxy-api/o/123/cluster-123/7772/ssh", func(w http.ResponseWriter, r *http.Request) {
		dialedResumable.Store(r.URL.Query().Has(proxy.ResumeVersionParameter))
		w.WriteHeader(http.StatusNotFound)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	m := newProxyModeTestClient(t, srv)
	probe := &failFirstCapabilitiesProbe{}
	// The probe sends its request with the config's transport.
	m.WorkspaceClient.Config.HTTPTransport = probe
	expectProxyModeStartup(m)

	opts := proxyModeTestOptions(t)
	opts.StartupDeadline = time.Now().Add(time.Minute)
	err := Run(cmdio.MockDiscard(t.Context()), m.WorkspaceClient, opts)
	assert.ErrorIs(t, err, proxy.ErrConnectFailed)
	assert.True(t, probe.failed.Load())
	assert.True(t, dialedResumable.Load(), "the session was started without resume")
}
