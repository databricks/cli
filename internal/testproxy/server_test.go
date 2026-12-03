package testproxy

import (
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/databricks/cli/internal/testserver"
	"github.com/databricks/cli/libs/httptransport"
	"github.com/databricks/databricks-sdk-go/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestProxyUsesHealthCheckedTransport(t *testing.T) {
	server := testserver.New(t)
	upstream := &config.Config{Host: server.URL, Token: "token"}
	New(t, upstream)
	assert.Same(t, httptransport.HealthChecked(false), upstream.HTTPTransport)
}

// newCountingUpstream starts an upstream whose /api/2.0/x handler counts its calls.
func newCountingUpstream(t *testing.T, handler http.HandlerFunc) (*config.Config, *atomic.Int32) {
	var calls atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc("/api/2.0/x", func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		handler(w, r)
	})
	upstream := httptest.NewServer(mux)
	t.Cleanup(upstream.Close)
	return &config.Config{Host: upstream.URL, Token: "token"}, &calls
}

// callThroughProxy sends a POST: net/http itself repeats an idempotent request that fails on a
// reused connection, as it does without the proxy, and that is not what these tests check.
func callThroughProxy(proxy *ProxyServer) (int, error) {
	client := &http.Client{Transport: &http.Transport{DisableKeepAlives: true}}
	resp, err := client.Post(proxy.URL+"/api/2.0/x", "application/json", strings.NewReader("{}"))
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	_, err = io.ReadAll(resp.Body)
	return resp.StatusCode, err
}

func TestProxyForwardsRetriableStatusWithoutRetrying(t *testing.T) {
	for _, status := range []int{http.StatusTooManyRequests, http.StatusServiceUnavailable, http.StatusGatewayTimeout} {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			upstream, calls := newCountingUpstream(t, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(status)
				_, _ = w.Write([]byte(`{"error_code": "TEMPORARILY_UNAVAILABLE", "message": "deadline exceeded"}`))
			})
			proxy := New(t, upstream)

			got, err := callThroughProxy(proxy)
			require.NoError(t, err)
			assert.Equal(t, status, got)
			assert.Equal(t, int32(1), calls.Load())
		})
	}
}

func TestProxyForwardsConnectionResetWithoutRetrying(t *testing.T) {
	upstream, calls := newCountingUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		conn, _, err := w.(http.Hijacker).Hijack()
		if !assert.NoError(t, err) {
			return
		}
		_ = conn.(*net.TCPConn).SetLinger(0)
		_ = conn.Close()
	})
	var noResponse atomic.Int32
	proxy := New(t, upstream)
	proxy.ResponseCallback = func(_ *testserver.Request, response *testserver.EncodedResponse) {
		if response.StatusCode == 0 {
			noResponse.Add(1)
		}
	}

	_, err := callThroughProxy(proxy)
	require.Error(t, err)
	assert.Equal(t, int32(1), calls.Load())
	assert.Equal(t, int32(1), noResponse.Load())
}

func TestProxyForwardsTruncatedBodyWithoutRetrying(t *testing.T) {
	upstream, calls := newCountingUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		// Read the request first: with it unread, the server resets the connection on close.
		_, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Content-Length", "100")
		_, _ = w.Write([]byte(`{"id":`))
	})
	proxy := New(t, upstream)

	_, err := callThroughProxy(proxy)
	require.ErrorIs(t, err, io.ErrUnexpectedEOF)
	assert.Equal(t, int32(1), calls.Load())
}

func TestProxyTruncatedBodyKeepsUpstreamStatus(t *testing.T) {
	upstream, calls := newCountingUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Content-Length", "100")
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(`{"error_code":`))
	})
	proxy := New(t, upstream)

	got, err := callThroughProxy(proxy)
	require.ErrorIs(t, err, io.ErrUnexpectedEOF)
	assert.Equal(t, http.StatusServiceUnavailable, got)
	assert.Equal(t, int32(1), calls.Load())
}
