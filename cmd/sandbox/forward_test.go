package sandbox

import (
	"bufio"
	"context"
	"crypto/x509"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/databricks/cli/internal/testutil"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/httptransport"
	"github.com/databricks/databricks-sdk-go/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const testSandboxID = "happy-panda-1234"

func TestParseForwards(t *testing.T) {
	forwards, err := parseForwards([]string{"8080:10080", "0:10081"})
	require.NoError(t, err)
	assert.Equal(t, []forwardSpec{{localPort: 8080, remotePort: 10080}, {localPort: 0, remotePort: 10081}}, forwards)
}

func TestParseForwardsAcceptsRemotePortsBelow10000(t *testing.T) {
	for _, port := range []int{1, 80, 3000, 8080, 9999} {
		t.Run(strconv.Itoa(port), func(t *testing.T) {
			forwards, err := parseForwards([]string{"8080:" + strconv.Itoa(port)})
			require.NoError(t, err)
			assert.Equal(t, []forwardSpec{{localPort: 8080, remotePort: port}}, forwards)
		})
	}
}

func TestParseForwardsRejectsMalformedSpecs(t *testing.T) {
	for _, spec := range []string{"8080", "8080:", ":10080", "a:10080", "8080:b", "-1:10080", "65536:10080", "8080:10080:1"} {
		t.Run(spec, func(t *testing.T) {
			_, err := parseForwards([]string{spec})
			assert.EqualError(t, err, `invalid -L "`+spec+`": expected LOCAL:REMOTE ports, e.g. 8080:10080`)
		})
	}
}

func TestParseForwardsRejectsRemotePortsOutsideRange(t *testing.T) {
	for _, spec := range []string{"8080:0", "8080:65536"} {
		t.Run(spec, func(t *testing.T) {
			_, err := parseForwards([]string{spec})
			assert.EqualError(t, err, `invalid -L "`+spec+`": remote port must be between 1 and 65535`)
		})
	}
}

func TestIsAmbiguousPath(t *testing.T) {
	tests := []struct {
		path string
		want bool
	}{
		{"/", false},
		{"/hello/a%20b", false},
		{"/files/%E2%9C%93", false},
		{"/a.b/.c/d..", false},
		{"/...", false},
		{"/../api/2.0/clusters/list", true},
		{"/a/./b", true},
		{"/a/..", true},
		{"/%2e%2e/api", true},
		{"/%2E/api", true},
		{"/a/..%5c..%5capi", true},
		{"/a%2F..%2Fapi", true},
		{"/hello/a%2Fb", true},
		{"/a/..;/b", true},
		{"/a/.;v=1/b", true},
		{"/a/..%3B/b", true},
		{"/a;v=1/b", true},
		{"/a/%252e%252e/b", true},
		{"/a/%zz/b", true},
		{"/a/..%00/b", true},
		{"/a/..%3F/b", true},
		{"/a/..%23/b", true},
	}
	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			assert.Equal(t, tt.want, isAmbiguousPath(tt.path))
		})
	}
}

// fakeAuth stands in for the SDK's config.Authenticate.
func fakeAuth(r *http.Request) error {
	r.Header.Set("Authorization", "Bearer cli-token")
	return nil
}

// startForward serves a forward handler for remote port 10080 in front of upstream.
func startForward(t *testing.T, upstream *httptest.Server, authenticate func(*http.Request) error) *httptest.Server {
	workspace, err := url.Parse(upstream.URL)
	require.NoError(t, err)
	target := forwardTarget{
		workspace:    workspace,
		sandboxID:    testSandboxID,
		authenticate: authenticate,
		headers:      map[string]string{"X-Databricks-Workspace-Id": "123"},
		transport:    http.DefaultTransport,
	}
	forward := httptest.NewServer(newForwardHandler(target, 10080, slog.Default()))
	t.Cleanup(forward.Close)
	return forward
}

// rawRequest sends request verbatim, so paths reach the handler without
// client-side cleaning, and returns the response status. The reader and conn
// stay usable after a 101, whose response has no body.
func rawRequest(t *testing.T, addr, request string) (int, *bufio.Reader, net.Conn) {
	conn, err := net.Dial("tcp", addr)
	require.NoError(t, err)
	t.Cleanup(func() { conn.Close() })
	_, err = io.WriteString(conn, request)
	require.NoError(t, err)
	reader := bufio.NewReader(conn)
	resp, err := http.ReadResponse(reader, nil)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())
	return resp.StatusCode, reader, conn
}

func TestForwardHandlerRewritesRequest(t *testing.T) {
	var got *http.Request
	var gotBody string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		got, gotBody = r, string(body)
		w.Header().Set("Set-Cookie", "app=1")
		w.WriteHeader(http.StatusCreated)
		_, _ = io.WriteString(w, "from app")
	}))
	defer upstream.Close()
	forward := startForward(t, upstream, fakeAuth)

	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, forward.URL+"/hello/a%20b?x=1", strings.NewReader("payload"))
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer local-secret")
	req.Header.Set("Cookie", "sid=abc")
	req.Header.Set("X-Databricks-Org-Id", "999")
	req.Header.Set("X-Databricks-Workspace-Id", "999")
	req.Header.Set("S2S-Principal-Context", "local")
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)

	assert.Equal(t, http.StatusCreated, resp.StatusCode)
	assert.Equal(t, "app=1", resp.Header.Get("Set-Cookie"))
	assert.Equal(t, "from app", string(body))

	require.NotNil(t, got)
	assert.Equal(t, http.MethodPost, got.Method)
	assert.Equal(t, "/sandbox-proxy/sandboxes/"+testSandboxID+"/ports/10080/hello/a%20b", got.URL.EscapedPath())
	assert.Equal(t, "x=1", got.URL.RawQuery)
	assert.Equal(t, strings.TrimPrefix(upstream.URL, "http://"), got.Host)
	assert.Equal(t, "Bearer cli-token", got.Header.Get("Authorization"))
	assert.Equal(t, "123", got.Header.Get("X-Databricks-Workspace-Id"))
	assert.Empty(t, got.Header.Get("X-Databricks-Org-Id"))
	assert.Empty(t, got.Header.Get("S2S-Principal-Context"))
	assert.Equal(t, "sid=abc", got.Header.Get("Cookie"))
	assert.Empty(t, got.Header.Get("X-Forwarded-For"))
	assert.Equal(t, "payload", gotBody)
}

func TestForwardHandlerRejectsAmbiguousPaths(t *testing.T) {
	var calls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
	}))
	defer upstream.Close()
	forward := startForward(t, upstream, fakeAuth)
	addr := strings.TrimPrefix(forward.URL, "http://")

	for _, path := range []string{"/../../api/2.0/clusters/list", "/%2e%2e/api/2.0/clusters/list", "/a/..%5c..%5capi", "/..;/..;/api/2.0/clusters/list", "/..%3b/api/2.0/clusters/list"} {
		t.Run(path, func(t *testing.T) {
			status, _, _ := rawRequest(t, addr, "GET "+path+" HTTP/1.1\r\nHost: "+addr+"\r\nConnection: close\r\n\r\n")
			assert.Equal(t, http.StatusBadRequest, status)
		})
	}
	assert.Zero(t, calls.Load())
}

func TestForwardHandlerRejectsForeignHost(t *testing.T) {
	var calls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
	}))
	defer upstream.Close()
	forward := startForward(t, upstream, fakeAuth)
	addr := strings.TrimPrefix(forward.URL, "http://")

	status, _, _ := rawRequest(t, addr, "GET / HTTP/1.1\r\nHost: rebound.example:8080\r\nConnection: close\r\n\r\n")
	assert.Equal(t, http.StatusForbidden, status)
	assert.Zero(t, calls.Load())
}

func TestForwardHandlerRejectsCrossSiteRequests(t *testing.T) {
	var calls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
	}))
	defer upstream.Close()
	forward := startForward(t, upstream, fakeAuth)
	addr := strings.TrimPrefix(forward.URL, "http://")

	for name, headers := range map[string]string{
		"foreign origin":       "Origin: https://attacker.example\r\n",
		"null origin":          "Origin: null\r\n",
		"cross-site fetch":     "Sec-Fetch-Site: cross-site\r\n",
		"cross-site websocket": "Origin: https://attacker.example\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n",
		"cross-site iframe":    "Sec-Fetch-Site: cross-site\r\nSec-Fetch-Mode: navigate\r\nSec-Fetch-Dest: iframe\r\n",
	} {
		t.Run(name, func(t *testing.T) {
			status, _, _ := rawRequest(t, addr, "GET / HTTP/1.1\r\nHost: "+addr+"\r\n"+headers+"Connection: close\r\n\r\n")
			assert.Equal(t, http.StatusForbidden, status)
		})
	}
	assert.Zero(t, calls.Load())
}

func TestForwardHandlerAllowsLocalOrigins(t *testing.T) {
	var calls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
	}))
	defer upstream.Close()
	forward := startForward(t, upstream, fakeAuth)
	addr := strings.TrimPrefix(forward.URL, "http://")

	for _, headers := range []string{
		"Origin: http://localhost:3000\r\nSec-Fetch-Site: same-site\r\n",
		"Origin: http://" + addr + "\r\nSec-Fetch-Site: same-origin\r\n",
		// Browsers treat localhost and 127.0.0.1 as different sites.
		"Origin: http://localhost:5173\r\nSec-Fetch-Site: cross-site\r\n",
		"Sec-Fetch-Site: none\r\n",
	} {
		status, _, _ := rawRequest(t, addr, "POST / HTTP/1.1\r\nHost: "+addr+"\r\n"+headers+"Content-Length: 0\r\nConnection: close\r\n\r\n")
		assert.Equal(t, http.StatusOK, status, headers)
	}
	assert.Equal(t, int32(4), calls.Load())
}

func TestForwardHandlerAllowsCrossSiteNavigations(t *testing.T) {
	var calls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
	}))
	defer upstream.Close()
	forward := startForward(t, upstream, fakeAuth)
	addr := strings.TrimPrefix(forward.URL, "http://")

	navigation := "Sec-Fetch-Site: cross-site\r\nSec-Fetch-Mode: navigate\r\nSec-Fetch-Dest: document\r\n"
	status, _, _ := rawRequest(t, addr, "GET / HTTP/1.1\r\nHost: "+addr+"\r\n"+navigation+"Connection: close\r\n\r\n")
	assert.Equal(t, http.StatusOK, status, "a link or sign-in redirect from another site")

	// Only GET and HEAD navigations: a form post from another site is refused.
	status, _, _ = rawRequest(t, addr, "POST / HTTP/1.1\r\nHost: "+addr+"\r\n"+navigation+"Content-Length: 0\r\nConnection: close\r\n\r\n")
	assert.Equal(t, http.StatusForbidden, status)
	assert.Equal(t, int32(1), calls.Load())
}

func TestIsLoopbackHost(t *testing.T) {
	tests := []struct {
		host string
		want bool
	}{
		{"127.0.0.1:8080", true},
		{"localhost:8080", true},
		{"LOCALHOST:8080", true},
		{"[::1]:8080", true},
		{"localhost", true},
		{"rebound.example:8080", false},
		{"10.0.0.1:8080", false},
		{"", false},
	}
	for _, tt := range tests {
		t.Run(tt.host, func(t *testing.T) {
			assert.Equal(t, tt.want, isLoopbackHost(tt.host))
		})
	}
}

func TestForwardHandlerRelaysUpgrade(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Upgrade") != "websocket" {
			http.Error(w, "expected an upgrade", http.StatusBadRequest)
			return
		}
		conn, buf, err := http.NewResponseController(w).Hijack()
		if err != nil {
			return
		}
		defer conn.Close()
		_, _ = buf.WriteString("HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n\r\n")
		_ = buf.Flush()
		_, _ = io.Copy(conn, buf)
	}))
	defer upstream.Close()
	forward := startForward(t, upstream, fakeAuth)
	addr := strings.TrimPrefix(forward.URL, "http://")

	status, reader, conn := rawRequest(t, addr, "GET /ws HTTP/1.1\r\nHost: "+addr+"\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n\r\n")
	require.Equal(t, http.StatusSwitchingProtocols, status)

	_, err := io.WriteString(conn, "ping")
	require.NoError(t, err)
	echo := make([]byte, 4)
	_, err = io.ReadFull(reader, echo)
	require.NoError(t, err)
	assert.Equal(t, "ping", string(echo))
}

// startTLSForward serves a forward handler whose transport comes from
// newForwardTransport, so the workspace's HTTP/2 negotiation is exercised.
// Certificate verification stays on, as for a real workspace, so the test
// gets the same TLS config and ALPN protocols that users do.
func startTLSForward(t *testing.T, upstream *httptest.Server) *httptest.Server {
	// Skip the well-known config fetch: it would fail certificate verification
	// against the test server, and the SDK may retry it for minutes.
	noMetadata := func(context.Context, string) (*config.HostMetadata, error) { return nil, nil }
	cfg := &config.Config{Host: upstream.URL, AuthType: "pat", Token: "test-token", HostMetadataResolver: noMetadata}
	// As for the root workspace client, which wraps the transport even when it sets none.
	httptransport.RetryReads(cfg)
	transport, err := newForwardTransport(cfg)
	require.NoError(t, err)
	tlsConfig := transport.(*http.Transport).TLSClientConfig
	tlsConfig.RootCAs = x509.NewCertPool()
	tlsConfig.RootCAs.AddCert(upstream.Certificate())
	workspace, err := url.Parse(upstream.URL)
	require.NoError(t, err)
	target := forwardTarget{workspace: workspace, sandboxID: testSandboxID, authenticate: fakeAuth, transport: transport}
	forward := httptest.NewServer(newForwardHandler(target, 10080, slog.Default()))
	t.Cleanup(forward.Close)
	return forward
}

// holdBurst holds each of its requests upstream until all of them are in
// flight, so none can finish first and free its connection for the next.
type holdBurst struct {
	arrived atomic.Int32
	all     chan struct{}
}

// Once one request has warmed the pool, HTTP/2 sends the rest over that same
// TCP connection, which caps parallel downloads at one connection's throughput.
// A second burst checks that the first burst's connections stay idle for reuse.
func TestForwardUsesSeparateUpstreamConnections(t *testing.T) {
	const parallel = 4
	var conns atomic.Int32
	var current atomic.Pointer[holdBurst]

	upstream := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/warm") {
			return
		}
		burst := current.Load()
		if burst.arrived.Add(1) == parallel {
			close(burst.all)
		}
		select {
		case <-burst.all:
		case <-r.Context().Done():
		}
	}))
	upstream.EnableHTTP2 = true
	upstream.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		if state == http.StateNew {
			conns.Add(1)
		}
	}
	upstream.StartTLS()
	defer upstream.Close()
	forward := startTLSForward(t, upstream)

	warm, err := http.Get(forward.URL + "/warm")
	require.NoError(t, err)
	require.NoError(t, warm.Body.Close())
	require.Equal(t, http.StatusOK, warm.StatusCode)

	runBurst := func() {
		current.Store(&holdBurst{all: make(chan struct{})})
		var wg sync.WaitGroup
		for range parallel {
			wg.Go(func() {
				ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
				defer cancel()
				req, err := http.NewRequestWithContext(ctx, http.MethodGet, forward.URL+"/", nil)
				if err != nil {
					t.Error(err)
					return
				}
				resp, err := http.DefaultClient.Do(req)
				if err != nil {
					t.Error(err)
					return
				}
				_, _ = io.Copy(io.Discard, resp.Body)
				_ = resp.Body.Close()
				assert.Equal(t, http.StatusOK, resp.StatusCode)
			})
		}
		wg.Wait()
	}

	runBurst()
	opened := conns.Load()
	assert.GreaterOrEqual(t, opened, int32(parallel), "concurrent forwarded requests shared one upstream connection")

	runBurst()
	assert.Equal(t, opened, conns.Load(), "a second burst redialed connections the first left idle")
}

func TestForwardHandlerRelaysUpgradeOverTLS(t *testing.T) {
	upstream := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Upgrade") != "websocket" {
			http.Error(w, "expected an upgrade", http.StatusBadRequest)
			return
		}
		conn, buf, err := http.NewResponseController(w).Hijack()
		if err != nil {
			return
		}
		defer conn.Close()
		_, _ = buf.WriteString("HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n\r\n")
		_ = buf.Flush()
		_, _ = io.Copy(conn, buf)
	}))
	upstream.EnableHTTP2 = true
	upstream.StartTLS()
	defer upstream.Close()
	forward := startTLSForward(t, upstream)
	addr := strings.TrimPrefix(forward.URL, "http://")

	status, reader, conn := rawRequest(t, addr, "GET /ws HTTP/1.1\r\nHost: "+addr+"\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n\r\n")
	require.Equal(t, http.StatusSwitchingProtocols, status)

	_, err := io.WriteString(conn, "ping")
	require.NoError(t, err)
	echo := make([]byte, 4)
	_, err = io.ReadFull(reader, echo)
	require.NoError(t, err)
	assert.Equal(t, "ping", string(echo))
}

func TestForwardHandlerReportsAuthFailure(t *testing.T) {
	var calls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
	}))
	defer upstream.Close()
	forward := startForward(t, upstream, func(*http.Request) error { return errors.New("token expired") })

	resp, err := http.Get(forward.URL + "/")
	require.NoError(t, err)
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)

	assert.Equal(t, http.StatusBadGateway, resp.StatusCode)
	assert.Contains(t, string(body), "failed to authenticate with the workspace: token expired")
	assert.Zero(t, calls.Load())
}

func TestServeForwardsFailsWhenLocalPortInUse(t *testing.T) {
	taken, err := net.Listen("tcp", net.JoinHostPort(forwardBindHost, "0"))
	require.NoError(t, err)
	defer taken.Close()
	port := taken.Addr().(*net.TCPAddr).Port

	err = serveForwards(cmdio.MockDiscard(t.Context()), testTarget(), []forwardSpec{{localPort: 0, remotePort: 10080}, {localPort: port, remotePort: 10081}})
	assert.ErrorContains(t, err, "failed to listen on local port "+strconv.Itoa(port))
}

func TestServeForwardsStopsWhenContextIsDone(t *testing.T) {
	ctx, cancel := context.WithCancel(cmdio.MockDiscard(t.Context()))
	cancel()

	err := serveForwards(ctx, testTarget(), []forwardSpec{{localPort: 0, remotePort: 10080}})
	assert.NoError(t, err)
}

func testTarget() forwardTarget {
	return forwardTarget{
		workspace:    &url.URL{Scheme: "https", Host: "workspace.test"},
		sandboxID:    testSandboxID,
		authenticate: fakeAuth,
		transport:    http.DefaultTransport,
	}
}

// The CLI wraps the config's transport to rewrite 404s on retried API DELETEs; the forward
// proxies app traffic, whose responses must reach the browser unchanged.
func TestNewForwardTransportSkipsRetriedDeleteWrapper(t *testing.T) {
	testutil.CleanupEnvironment(t)
	server := httptest.NewServer(http.NotFoundHandler())
	defer server.Close()
	cfg := &config.Config{
		Host:          server.URL,
		Token:         "token",
		HTTPTransport: httptransport.RetriedDelete(nil, func() bool { return false }),
	}
	// The order MustWorkspaceClient wraps them in.
	httptransport.RetryReads(cfg)

	transport, err := newForwardTransport(cfg)
	require.NoError(t, err)
	assert.IsType(t, &http.Transport{}, transport)
}
