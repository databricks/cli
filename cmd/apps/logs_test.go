package apps

import (
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/databricks/cli/libs/httptransport"
	"github.com/databricks/databricks-sdk-go/config"
	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNewLogStreamDialerConfiguresProxyAndTLS(t *testing.T) {
	t.Run("clones HTTP transport when provided", func(t *testing.T) {
		proxyURL, err := url.Parse("http://localhost:8080")
		require.NoError(t, err)

		transport := &http.Transport{
			Proxy:           http.ProxyURL(proxyURL),
			TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12},
		}

		cfg := &config.Config{
			HTTPTransport: transport,
		}

		dialer := newLogStreamDialer(cfg)
		require.NotNil(t, dialer)

		req := &http.Request{URL: &url.URL{Scheme: "https", Host: "example.com"}}
		actualProxy, err := dialer.Proxy(req)
		require.NoError(t, err)
		assert.Equal(t, proxyURL.String(), actualProxy.String())

		require.NotNil(t, dialer.TLSClientConfig)
		assert.NotSame(t, transport.TLSClientConfig, dialer.TLSClientConfig, "TLS config should be cloned")
		assert.Equal(t, transport.TLSClientConfig.MinVersion, dialer.TLSClientConfig.MinVersion)
	})

	t.Run("clones HTTP transport beneath the retried DELETE wrapper", func(t *testing.T) {
		proxyURL, err := url.Parse("http://localhost:8080")
		require.NoError(t, err)

		cfg := &config.Config{
			HTTPTransport: httptransport.RetriedDelete(&http.Transport{Proxy: http.ProxyURL(proxyURL)}, nil),
		}

		dialer := newLogStreamDialer(cfg)
		req := &http.Request{URL: &url.URL{Scheme: "https", Host: "example.com"}}
		actualProxy, err := dialer.Proxy(req)
		require.NoError(t, err)
		assert.Equal(t, proxyURL.String(), actualProxy.String())
	})

	t.Run("clones HTTP transport beneath read retries and the retried DELETE wrapper", func(t *testing.T) {
		proxyURL, err := url.Parse("http://localhost:8080")
		require.NoError(t, err)

		// The order MustWorkspaceClient wraps them in.
		cfg := &config.Config{
			HTTPTransport: httptransport.RetriedDelete(&http.Transport{Proxy: http.ProxyURL(proxyURL)}, nil),
		}
		httptransport.RetryReads(cfg)

		dialer := newLogStreamDialer(cfg)
		req := &http.Request{URL: &url.URL{Scheme: "https", Host: "example.com"}}
		actualProxy, err := dialer.Proxy(req)
		require.NoError(t, err)
		require.NotNil(t, actualProxy)
		assert.Equal(t, proxyURL.String(), actualProxy.String())
	})

	t.Run("honors insecure skip verify when no transport is supplied", func(t *testing.T) {
		cfg := &config.Config{
			InsecureSkipVerify: true,
		}
		dialer := newLogStreamDialer(cfg)
		require.NotNil(t, dialer)
		require.NotNil(t, dialer.TLSClientConfig, "expected TLS config when insecure skip verify is set")
		assert.True(t, dialer.TLSClientConfig.InsecureSkipVerify)
	})
}

func TestBuildLogsURLConvertsSchemes(t *testing.T) {
	url, err := buildLogsURL("https://example.com/foo")
	require.NoError(t, err)
	assert.Equal(t, "wss://example.com/foo/logz/stream", url)

	url, err = buildLogsURL("http://example.com/foo")
	require.NoError(t, err)
	assert.Equal(t, "ws://example.com/foo/logz/stream", url)
}

func TestBuildLogsURLRejectsUnknownScheme(t *testing.T) {
	_, err := buildLogsURL("ftp://example.com/foo")
	require.Error(t, err)
}

func TestLogsMissingNameError(t *testing.T) {
	t.Chdir(t.TempDir())

	cmd := newLogsCommand()
	err := cmd.Args(cmd, nil)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "missing required argument: NAME")
	assert.Contains(t, err.Error(), "Usage: logs NAME")
}

func TestNormalizeOrigin(t *testing.T) {
	assert.Equal(t, "https://example.com", normalizeOrigin("https://example.com/foo"))
	assert.Equal(t, "http://example.com", normalizeOrigin("ws://example.com/foo"))
	assert.Equal(t, "https://example.com", normalizeOrigin("wss://example.com/foo"))
	assert.Empty(t, normalizeOrigin("://invalid"))
}

func TestBuildSourceFilter(t *testing.T) {
	filters, err := buildSourceFilter([]string{"app", "system", ""})
	require.NoError(t, err)
	assert.Equal(t, map[string]struct{}{"APP": {}, "SYSTEM": {}}, filters)

	filters, err = buildSourceFilter(nil)
	require.NoError(t, err)
	assert.Nil(t, filters)

	_, err = buildSourceFilter([]string{"foo"})
	require.Error(t, err)
}

// gorilla/websocket speaks only HTTP/1.1, so a TLS config cloned from a transport that offers h2
// must not offer it to a server that would pick it.
func TestNewLogStreamDialerConnectsToHTTP2Server(t *testing.T) {
	upgrader := websocket.Upgrader{}
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err == nil {
			conn.Close()
		}
	}))
	server.EnableHTTP2 = true
	server.StartTLS()
	t.Cleanup(server.Close)

	// The bundle client's transport: health-checked, under read retries.
	cfg := &config.Config{HTTPTransport: httptransport.HealthChecked(true)}
	httptransport.RetryReads(cfg)

	conn, resp, err := newLogStreamDialer(cfg).Dial("wss"+strings.TrimPrefix(server.URL, "https"), nil)
	require.NoError(t, err)
	resp.Body.Close()
	conn.Close()
}
