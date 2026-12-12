package testserver_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"sync"
	"testing"

	"github.com/databricks/cli/libs/testserver"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A Files API route, which filesapi registers, is served like any other: a
// fault rule fails it, and the request log and the response callback see it.
func TestFilesAPIRouteGoesThroughServe(t *testing.T) {
	server := testserver.New(t)
	testserver.AddDefaultHandlers(server)

	var mu sync.Mutex
	var requests []string
	var statuses []int
	server.RequestCallback = func(req *testserver.Request) {
		mu.Lock()
		defer mu.Unlock()
		requests = append(requests, req.Method+" "+req.URL.Path)
	}
	server.ResponseCallback = func(req *testserver.Request, resp *testserver.EncodedResponse) {
		mu.Lock()
		defer mu.Unlock()
		statuses = append(statuses, resp.StatusCode)
	}

	send := func(method, path string, body []byte) (int, []byte) {
		req, err := http.NewRequest(method, server.URL+path, bytes.NewReader(body))
		require.NoError(t, err)
		req.Header.Set("Authorization", "Bearer dbapi-files-route")
		resp, err := http.DefaultClient.Do(req)
		require.NoError(t, err)
		defer resp.Body.Close()
		data, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		return resp.StatusCode, data
	}

	fault, err := json.Marshal(map[string]any{
		"pattern":     "GET /api/2.0/fs/endpoints",
		"status_code": http.StatusServiceUnavailable,
		"body":        `{"error_code": "TEMPORARILY_UNAVAILABLE", "message": "injected"}`,
		"times":       1,
	})
	require.NoError(t, err)
	status, _ := send("POST", "/__testserver/fault", fault)
	require.Equal(t, http.StatusOK, status)

	status, body := send("GET", "/api/2.0/fs/endpoints", nil)
	assert.Equal(t, http.StatusServiceUnavailable, status)
	assert.JSONEq(t, `{"error_code": "TEMPORARILY_UNAVAILABLE", "message": "injected"}`, string(body))

	// The fault fired once; the route answers the next request.
	status, body = send("GET", "/api/2.0/fs/endpoints", nil)
	assert.Equal(t, http.StatusOK, status)
	assert.Contains(t, string(body), `"IO_OFFLOAD"`)

	mu.Lock()
	defer mu.Unlock()
	assert.Equal(t, []string{
		"POST /__testserver/fault",
		"GET /api/2.0/fs/endpoints",
		"GET /api/2.0/fs/endpoints",
	}, requests)
	assert.Equal(t, []int{http.StatusOK, http.StatusServiceUnavailable, http.StatusOK}, statuses)
}
