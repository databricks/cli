package testproxy

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/databricks/databricks-sdk-go/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// newEndpointsUpstream starts an upstream whose endpoints list names its own
// host, another host, and a field the proxy doesn't know.
func newEndpointsUpstream(t *testing.T) *config.Config {
	var self string
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+filesEndpointsPath, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"endpoints":[
			{"api":"IO_OFFLOAD","scheme":"https","hostname":"` + self + `","multipart_upload_supported":true},
			{"api":"FILES_API","api_version":"3.0","scheme":"https","hostname":"files.example.com","multipart_upload_supported":true},
			{"api":"FILES_API","api_version":"2.0","scheme":"https","hostname":"` + self + `","multipart_upload_supported":false}
		],"ttl_seconds":300}`))
	})
	upstream := httptest.NewServer(mux)
	t.Cleanup(upstream.Close)
	u, err := url.Parse(upstream.URL)
	require.NoError(t, err)
	self = u.Host
	return &config.Config{Host: upstream.URL, Token: "token"}
}

func TestProxyPointsFilesEndpointsAtItself(t *testing.T) {
	proxy := New(t, newEndpointsUpstream(t))

	resp, err := http.Get(proxy.URL + filesEndpointsPath)
	require.NoError(t, err)
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, resp.StatusCode)

	u, err := url.Parse(proxy.URL)
	require.NoError(t, err)
	var got map[string]any
	require.NoError(t, json.Unmarshal(body, &got))
	assert.Equal(t, map[string]any{
		"endpoints": []any{
			map[string]any{"api": "IO_OFFLOAD", "scheme": "http", "hostname": u.Host, "multipart_upload_supported": true},
			map[string]any{"api": "FILES_API", "api_version": "2.0", "scheme": "http", "hostname": u.Host, "multipart_upload_supported": false},
		},
		"ttl_seconds": float64(300),
	}, got)
}

func newRewriter(t *testing.T) *ProxyServer {
	upstream, err := url.Parse("https://workspace.example.com")
	require.NoError(t, err)
	origin, err := url.Parse("http://127.0.0.1:1")
	require.NoError(t, err)
	return &ProxyServer{upstreamOrigin: upstream, origin: origin}
}

func TestRewriteFilesEndpointsKeepsOtherBodies(t *testing.T) {
	s := newRewriter(t)
	for _, body := range []string{
		`not json`,
		`{"error_code":"NOT_FOUND"}`,
		`{"endpoints":"x"}`,
	} {
		assert.Equal(t, body, string(s.rewriteFilesEndpoints([]byte(body))), body)
	}
}

func TestRewriteFilesEndpointsMatchesHostsAsTheEngineDoes(t *testing.T) {
	s := newRewriter(t)
	got := s.rewriteFilesEndpoints([]byte(`{"endpoints":[
		"not an endpoint",
		{"api":"IO_OFFLOAD","scheme":"https","hostname":"Workspace.Example.com"},
		{"api":"FILES_API","api_version":"2.0","scheme":"https","hostname":"workspace.example.com:443"},
		{"api":"FILES_API","api_version":"2.0","scheme":"https","hostname":"workspace.example.com:8443"}
	]}`))
	assert.JSONEq(t, `{"endpoints":[
		{"api":"IO_OFFLOAD","scheme":"http","hostname":"127.0.0.1:1"},
		{"api":"FILES_API","api_version":"2.0","scheme":"http","hostname":"127.0.0.1:1"}
	]}`, string(got))
}
