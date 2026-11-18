package testserver_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"sync"
	"testing"

	"github.com/databricks/cli/libs/testserver"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const hostsTestToken = "dbapi-hosts-test"

func sendTo(t *testing.T, method, url string, body []byte) (int, string) {
	req, err := http.NewRequest(method, url, bytes.NewReader(body))
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer "+hostsTestToken)
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return resp.StatusCode, string(data)
}

func setFault(t *testing.T, server *testserver.Server, rule map[string]any) {
	body, err := json.Marshal(rule)
	require.NoError(t, err)
	status, _ := sendTo(t, "POST", server.URL+"/__testserver/fault", body)
	require.Equal(t, http.StatusOK, status)
}

// A named host serves its own routes against the same fake workspaces, and its
// requests go through serve like the workspace's.
func TestServerNamedHost(t *testing.T) {
	server := testserver.New(t)
	testserver.AddDefaultHandlers(server)

	var mu sync.Mutex
	var requests []string
	server.RequestCallback = func(req *testserver.Request) {
		mu.Lock()
		defer mu.Unlock()
		requests = append(requests, req.Method+" "+req.URL.Path)
	}

	other := server.AddHost("other", func(testserver.Request) any {
		return testserver.Response{StatusCode: http.StatusNotFound, Body: "no such route"}
	})
	require.NotEqual(t, server.URL, other)
	assert.Equal(t, other, server.AddHost("other", nil), "adding a host twice returns the first")

	server.HandleOn("other", "GET", "/dir-exists", func(req testserver.Request) any {
		return strconv.FormatBool(req.Workspace.DirectoryExists("/a"))
	})

	status, _ := sendTo(t, "PUT", server.URL+"/api/2.0/fs/directories/a", nil)
	require.Equal(t, http.StatusOK, status)

	status, body := sendTo(t, "GET", other+"/dir-exists", nil)
	assert.Equal(t, http.StatusOK, status)
	assert.Equal(t, "true", body, "the host sees the workspace's state")

	status, body = sendTo(t, "GET", other+"/missing", nil)
	assert.Equal(t, http.StatusNotFound, status)
	assert.Equal(t, "no such route", body)

	mu.Lock()
	defer mu.Unlock()
	assert.Equal(t, []string{
		"PUT /api/2.0/fs/directories/a",
		"GET /dir-exists",
		"GET /missing",
	}, requests, "the request log sees every host's requests")
}

// A fault rule that names a host fires only on that host; one that names none
// fires on every host.
func TestServerFaultOnHost(t *testing.T) {
	server := testserver.New(t)
	other := server.AddHost("other", nil)
	ok := func(testserver.Request) any { return "ok" }
	server.Handle("GET", "/x", ok)
	server.HandleOn("other", "GET", "/x", ok)

	setFault(t, server, map[string]any{"pattern": "GET /x", "status_code": 503, "body": "other", "times": 1, "host": "other"})

	status, _ := sendTo(t, "GET", server.URL+"/x", nil)
	assert.Equal(t, http.StatusOK, status, "the rule names the other host")
	status, body := sendTo(t, "GET", other+"/x", nil)
	assert.Equal(t, http.StatusServiceUnavailable, status)
	assert.Equal(t, "other", body)

	setFault(t, server, map[string]any{"pattern": "GET /x", "status_code": 504, "body": "any", "times": 2})

	status, _ = sendTo(t, "GET", server.URL+"/x", nil)
	assert.Equal(t, http.StatusGatewayTimeout, status)
	status, _ = sendTo(t, "GET", other+"/x", nil)
	assert.Equal(t, http.StatusGatewayTimeout, status)

	setFault(t, server, map[string]any{"pattern": "GET /x", "status_code": 502, "body": "workspace", "times": 1, "host": testserver.WorkspaceHost})

	status, _ = sendTo(t, "GET", other+"/x", nil)
	assert.Equal(t, http.StatusOK, status)
	status, _ = sendTo(t, "GET", server.URL+"/x", nil)
	assert.Equal(t, http.StatusBadGateway, status)
}

// A fault rule for a host the server doesn't have is refused, so a mistyped
// host fails the test instead of a rule that never fires.
func TestServerFaultOnUnknownHost(t *testing.T) {
	server := testserver.New(t)
	server.AddHost("other", nil)
	body, err := json.Marshal(map[string]any{"pattern": "GET /x", "status_code": 503, "times": 1, "host": "Other"})
	require.NoError(t, err)
	status, out := sendTo(t, "POST", server.URL+"/__testserver/fault", body)
	assert.Equal(t, http.StatusBadRequest, status)
	assert.Contains(t, out, "unknown host Other")
}

// A rule replaces the one for the same pattern, whichever host each names, as
// rules did before they could name one.
func TestServerFaultReplacesRuleForSamePattern(t *testing.T) {
	server := testserver.New(t)
	other := server.AddHost("other", nil)
	server.HandleOn("other", "GET", "/x", func(testserver.Request) any { return "ok" })

	setFault(t, server, map[string]any{"pattern": "GET /x", "status_code": 403, "body": "any", "times": 100})
	setFault(t, server, map[string]any{"pattern": "GET /x", "status_code": 503, "body": "other", "times": 1, "host": "other"})

	status, _ := sendTo(t, "GET", other+"/x", nil)
	assert.Equal(t, http.StatusServiceUnavailable, status)
	status, _ = sendTo(t, "GET", other+"/x", nil)
	assert.Equal(t, http.StatusOK, status, "the first rule was replaced")
}

// A rule can name a host and add response headers at once: the headers come
// with the fault on that host only.
func TestServerFaultOnHostWithHeaders(t *testing.T) {
	server := testserver.New(t)
	other := server.AddHost("other", nil)
	ok := func(testserver.Request) any { return "ok" }
	server.Handle("PUT", "/x", ok)
	server.HandleOn("other", "PUT", "/x", ok)

	setFault(t, server, map[string]any{
		"pattern":     "PUT /x",
		"status_code": 503,
		"body":        "other",
		"times":       1,
		"host":        "other",
		"headers":     map[string]string{"Retry-After": "2"},
	})

	put := func(url string) (int, http.Header) {
		req, err := http.NewRequest(http.MethodPut, url, nil)
		require.NoError(t, err)
		req.Header.Set("Authorization", "Bearer "+hostsTestToken)
		resp, err := http.DefaultClient.Do(req)
		require.NoError(t, err)
		resp.Body.Close()
		return resp.StatusCode, resp.Header
	}

	status, header := put(server.URL + "/x")
	assert.Equal(t, http.StatusOK, status, "the rule names the other host")
	assert.Empty(t, header.Get("Retry-After"))

	status, header = put(other + "/x")
	assert.Equal(t, http.StatusServiceUnavailable, status)
	assert.Equal(t, "2", header.Get("Retry-After"))
}
