package ssh

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestMain clears the proxy settings of the environment, so that the requests of these tests
// are not sent through a proxy: [offlineTokenEndpoint] must fail its lookup. net/http reads the
// settings once per process, so a test cannot clear them for itself.
func TestMain(m *testing.M) {
	for _, name := range []string{"HTTP_PROXY", "http_proxy", "HTTPS_PROXY", "https_proxy", "NO_PROXY", "no_proxy"} {
		os.Unsetenv(name)
	}
	m.Run()
}

// offlineTokenEndpoint is where the token refresh goes while the test's network is down. Its
// lookup fails, so the request never leaves the machine, as when the laptop has no network.
const offlineTokenEndpoint = "http://offline.example.test/oidc/v1/token"

// u2mWorkspace is a workspace whose profile authenticates with U2M (auth_type databricks-cli) and
// whose cached token has expired, so that MustWorkspaceClient refreshes the token in-process.
type u2mWorkspace struct {
	// discoveries counts the requests for the OAuth endpoints, one per MustWorkspaceClient attempt.
	discoveries atomic.Int32
	// tokenRequests counts the token refreshes that reached the workspace.
	tokenRequests atomic.Int32
}

// newU2MWorkspace starts the workspace and points the profile "u2m" at it. The first offline
// discoveries of the OAuth endpoints send the token refresh to [offlineTokenEndpoint]; the later
// ones send it to the workspace, which answers it with token.
func newU2MWorkspace(t *testing.T, offline int32, token http.HandlerFunc) *u2mWorkspace {
	ws := &u2mWorkspace{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/oidc/.well-known/oauth-authorization-server":
			tokenEndpoint := "http://" + r.Host + "/oidc/v1/token"
			if ws.discoveries.Add(1) <= offline {
				tokenEndpoint = offlineTokenEndpoint
			}
			fmt.Fprintf(w, `{"authorization_endpoint":"http://%s/oidc/v1/authorize","token_endpoint":%q}`, r.Host, tokenEndpoint)
		case "/oidc/v1/token":
			ws.tokenRequests.Add(1)
			token(w, r)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(server.Close)

	writeU2MProfile(t, server.URL, "")
	return ws
}

// writeU2MProfile points the profile "u2m" at host, with the profile lines extra, and caches an
// expired token for it, so that MustWorkspaceClient refreshes the token in-process.
func writeU2MProfile(t *testing.T, host, extra string) {
	// Isolate the auth-relevant environment directly, as the U2M tests in cmd/root do: the
	// os.Clearenv in testutil.CleanupEnvironment makes httptest fail to bind on Windows.
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("DATABRICKS_AUTH_STORAGE", "plaintext")
	t.Setenv("DATABRICKS_CACHE_DIR", t.TempDir())
	t.Setenv("DATABRICKS_HOST", "")
	t.Setenv("DATABRICKS_TOKEN", "")
	t.Setenv("DATABRICKS_CONFIG_PROFILE", "u2m")

	configFile := filepath.Join(home, ".databrickscfg")
	require.NoError(t, os.WriteFile(configFile,
		[]byte("[u2m]\nhost = "+host+"\nworkspace_id = 123\nauth_type = databricks-cli\n"+extra), 0o600))
	t.Setenv("DATABRICKS_CONFIG_FILE", configFile)
	require.NoError(t, os.MkdirAll(filepath.Join(home, ".databricks"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(home, ".databricks", "token-cache.json"),
		[]byte(`{"version":1,"tokens":{"u2m":{"access_token":"expired","token_type":"Bearer","refresh_token":"rt","expiry":"2020-01-01T00:00:00Z"}}}`), 0o600))
}

func refreshedToken(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	fmt.Fprint(w, `{"access_token":"refreshed","token_type":"Bearer","refresh_token":"rt2","expires_in":3600}`)
}

// shortenProxyStartupRetryBudget makes the ProxyCommand's startup give up after budget.
func shortenProxyStartupRetryBudget(t *testing.T, budget time.Duration) {
	old := proxyStartupRetryBudget
	proxyStartupRetryBudget = budget
	t.Cleanup(func() { proxyStartupRetryBudget = old })
}

// newProxyConnectCommand returns `ssh connect --proxy`, ready for its PreRunE to run.
func newProxyConnectCommand(t *testing.T) *cobra.Command {
	cmd := newConnectCommand()
	cmd.SetContext(cmdio.MockDiscard(t.Context()))
	require.NoError(t, cmd.ParseFlags([]string{"--proxy", "--name", "my-conn"}))
	return cmd
}

// A ProxyCommand child started while the network is down must wait for the token refresh to
// go through instead of exiting on it. U2M auth refreshes the token in-process, so the failed
// lookup keeps its type and reads as offline.
func TestConnectProxyModeRetriesU2MTokenRefreshWhileOffline(t *testing.T) {
	ws := newU2MWorkspace(t, 1, refreshedToken)

	cmd := newProxyConnectCommand(t)
	require.NoError(t, cmd.PreRunE(cmd, nil))
	assert.Equal(t, int32(2), ws.discoveries.Load(), "the offline attempt must be retried once")
	assert.Equal(t, int32(1), ws.tokenRequests.Load())

	// RunE gets the context PreRunE leaves on the command and runs past the startup deadline,
	// so that context must not expire with the retry's.
	ctx := cmd.Context()
	require.NoError(t, ctx.Err())
	_, hasDeadline := ctx.Deadline()
	assert.False(t, hasDeadline)

	w := cmdctx.WorkspaceClient(ctx)
	require.NotNil(t, w)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, w.Config.Host, nil)
	require.NoError(t, err)
	require.NoError(t, w.Config.Authenticate(req))
	assert.Equal(t, "Bearer refreshed", req.Header.Get("Authorization"))
}

// A retry that hangs, e.g. on an endpoint discovery the network drops in the middle of, must end
// at the startup deadline: the IDE kills a ProxyCommand that is still starting after its own
// handshake timeout, and the process should exit with its own error before that. The request
// itself must end too, and not only the wait for it.
func TestConnectProxyModeRetryEndsAtStartupDeadline(t *testing.T) {
	var discoveries atomic.Int32
	discoveryCanceled := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/oidc/.well-known/oauth-authorization-server":
			if discoveries.Add(1) > 1 {
				<-r.Context().Done()
				close(discoveryCanceled)
				return
			}
			fmt.Fprintf(w, `{"authorization_endpoint":"http://%s/oidc/v1/authorize","token_endpoint":%q}`, r.Host, offlineTokenEndpoint)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(server.Close)
	writeU2MProfile(t, server.URL, "")
	// Longer than the first backoff, so the retry starts before the deadline.
	const budget = 2 * time.Second
	shortenProxyStartupRetryBudget(t, budget)

	cmd := newProxyConnectCommand(t)
	start := time.Now()
	done := make(chan error, 1)
	go func() {
		done <- cmd.PreRunE(cmd, nil)
	}()

	select {
	case err := <-done:
		require.ErrorIs(t, err, context.DeadlineExceeded)
		assert.Less(t, time.Since(start), budget+2*time.Second)
	case <-time.After(budget + 10*time.Second):
		t.Fatal("the retried MustWorkspaceClient outlived the startup deadline")
	}
	assert.Equal(t, int32(2), discoveries.Load())

	// The server sees the client end the request shortly after it does.
	select {
	case <-discoveryCanceled:
	case <-time.After(5 * time.Second):
		t.Fatal("the endpoint discovery is still in flight after PreRunE returned")
	}
}

// A token refresh that a retry sent before the startup deadline is not ended at the deadline:
// the server may already have rotated the single-use refresh token, and the CLI must store the
// new one, or the user has to log in again.
func TestConnectProxyModeRetryKeepsRefreshSentBeforeStartupDeadline(t *testing.T) {
	// Longer than the first backoff, so the retry starts before the deadline.
	const budget = 2 * time.Second
	shortenProxyStartupRetryBudget(t, budget)
	ws := newU2MWorkspace(t, 1, func(w http.ResponseWriter, r *http.Request) {
		// The retry sends the refresh about a second in, so this answers it after the deadline.
		time.Sleep(budget)
		refreshedToken(w, r)
	})

	cmd := newProxyConnectCommand(t)
	start := time.Now()
	require.NoError(t, cmd.PreRunE(cmd, nil))
	assert.Greater(t, time.Since(start), budget, "the refresh must be answered after the deadline")
	assert.Equal(t, int32(2), ws.discoveries.Load())
	assert.Equal(t, int32(1), ws.tokenRequests.Load())

	cache, err := os.ReadFile(filepath.Join(os.Getenv("HOME"), ".databricks", "token-cache.json"))
	require.NoError(t, err)
	assert.Contains(t, string(cache), `"refresh_token": "rt2"`)
}

// behindProxyChildEnv marks the test binary that runs the body of
// TestConnectProxyModeRetriesU2MTokenRefreshBehindProxyOutage.
const behindProxyChildEnv = "DATABRICKS_TEST_SSH_U2M_BEHIND_PROXY_CHILD"

// A ProxyCommand child behind a local HTTPS proxy whose upstream is unreachable gets 502 for
// every CONNECT until the network is back, including those of the token refresh, which U2M
// auth sends with clients of its own. It must wait for the proxy to recover instead of
// exiting on the refresh.
func TestConnectProxyModeRetriesU2MTokenRefreshBehindProxyOutage(t *testing.T) {
	if os.Getenv(behindProxyChildEnv) == "" {
		// net/http reads the proxy settings from the environment once per process, so set
		// HTTPS_PROXY in a process of its own.
		cmd := exec.Command(os.Args[0], "-test.run=^TestConnectProxyModeRetriesU2MTokenRefreshBehindProxyOutage$", "-test.count=1")
		cmd.Env = append(os.Environ(), behindProxyChildEnv+"=1")
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, "%s", out)
		return
	}

	ws := &u2mWorkspace{}
	workspace := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/oidc/.well-known/oauth-authorization-server":
			ws.discoveries.Add(1)
			fmt.Fprintf(w, `{"authorization_endpoint":"https://%s/oidc/v1/authorize","token_endpoint":"https://%s/oidc/v1/token"}`, r.Host, r.Host)
		case "/oidc/v1/token":
			ws.tokenRequests.Add(1)
			refreshedToken(w, r)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(workspace.Close)

	// The proxy answers CONNECT with 502 until the network is back, and then tunnels it to the
	// workspace, whatever host it names: the workspace's name must not be a loopback address,
	// which net/http never sends through a proxy. The network is back once a CONNECT comes
	// recoveryGap after the last one that got 502. The first attempt of MustWorkspaceClient sends
	// its CONNECTs back to back, so they all get 502, however long the setup before it took.
	// RetryWhileOffline waits offlineRetryInitialBackoff (1s, longer than recoveryGap) before the
	// retry, so the retry's first CONNECT ends the outage.
	const recoveryGap = 900 * time.Millisecond
	var mu sync.Mutex
	var lastOutageConnect time.Time
	recovered := false
	var outageConnects atomic.Int32
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodConnect {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		mu.Lock()
		recovered = recovered || (!lastOutageConnect.IsZero() && time.Since(lastOutageConnect) >= recoveryGap)
		if !recovered {
			lastOutageConnect = time.Now()
		}
		inOutage := !recovered
		mu.Unlock()
		if inOutage {
			outageConnects.Add(1)
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		upstream, err := net.Dial("tcp", workspace.Listener.Addr().String())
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
	t.Cleanup(proxy.Close)
	t.Setenv("HTTPS_PROXY", proxy.URL)
	t.Setenv("https_proxy", proxy.URL)
	t.Setenv("NO_PROXY", "")
	t.Setenv("no_proxy", "")

	// skip_verify, because the workspace's certificate is not for the name the client asks for.
	writeU2MProfile(t, "https://ws.example.test", "skip_verify = true\n")

	cmd := newProxyConnectCommand(t)
	require.NoError(t, cmd.PreRunE(cmd, nil))
	assert.Positive(t, outageConnects.Load())
	assert.Equal(t, int32(1), ws.discoveries.Load(), "only the retry must reach the workspace")
	assert.Equal(t, int32(1), ws.tokenRequests.Load())

	w := cmdctx.WorkspaceClient(cmd.Context())
	require.NotNil(t, w)
	req, err := http.NewRequestWithContext(cmd.Context(), http.MethodGet, w.Config.Host, nil)
	require.NoError(t, err)
	require.NoError(t, w.Config.Authenticate(req))
	assert.Equal(t, "Bearer refreshed", req.Header.Get("Authorization"))
}
