package internal

import (
	"encoding/json"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/databricks/cli/libs/testserver"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func liteboxTestRequest(t *testing.T, method, url, body string) int {
	t.Helper()
	req, err := http.NewRequest(method, url, strings.NewReader(body))
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer test-token")
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	return resp.StatusCode
}

// Litebox holds only the folders, so it would accept a non-recursive delete of a folder whose
// files live in testserver. The route must answer it from testserver without reaching Litebox.
func TestRouteLiteboxNonRecursiveDeleteOfNonEmptyFolder(t *testing.T) {
	server := testserver.New(t)
	testserver.AddDefaultHandlers(server)
	// The handler runs on the server's goroutine.
	var forwarded atomic.Int32
	routeLitebox(server, func(req testserver.Request) any {
		forwarded.Add(1)
		return testserver.Response{StatusCode: http.StatusOK, Body: map[string]string{}}
	})

	require.Equal(t, http.StatusOK, liteboxTestRequest(t, http.MethodPost, server.URL+"/api/2.0/workspace/mkdirs", `{"path":"/dir"}`))
	require.Equal(t, http.StatusOK, liteboxTestRequest(t, http.MethodPost, server.URL+"/api/2.0/workspace-files/import-file/dir/file.py?overwrite=true", "content"))
	require.Equal(t, int32(1), forwarded.Load(), "mkdirs reaches Litebox")

	// The real API cleans the path, so an unclean spelling of the folder is refused too.
	for _, path := range []string{"/dir", "/dir/", "//dir"} {
		deleteBody, err := json.Marshal(map[string]any{"path": path, "recursive": false})
		require.NoError(t, err)
		assert.Equal(t, http.StatusBadRequest, liteboxTestRequest(t, http.MethodPost, server.URL+"/api/2.0/workspace/delete", string(deleteBody)), path)
		assert.Equal(t, int32(1), forwarded.Load(), "the delete of %s does not reach Litebox", path)
	}

	// testserver doesn't hold a relative path, so Litebox answers it.
	relativeBody, err := json.Marshal(map[string]any{"path": "dir", "recursive": false})
	require.NoError(t, err)
	liteboxTestRequest(t, http.MethodPost, server.URL+"/api/2.0/workspace/delete", string(relativeBody))
	assert.Equal(t, int32(2), forwarded.Load(), "the delete of a relative path reaches Litebox")
	assert.Equal(t, http.StatusOK, liteboxTestRequest(t, http.MethodGet, server.URL+"/api/2.0/workspace/get-status?path=/dir/file.py", ""))

	// A recursive delete of the same folder goes to Litebox and then clears testserver's files.
	exportURL := server.URL + "/api/2.0/workspace/export?path=/dir/file.py"
	require.Equal(t, http.StatusOK, liteboxTestRequest(t, http.MethodGet, exportURL, ""))
	recursiveBody, err := json.Marshal(map[string]any{"path": "/dir", "recursive": true})
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, liteboxTestRequest(t, http.MethodPost, server.URL+"/api/2.0/workspace/delete", string(recursiveBody)))
	assert.Equal(t, int32(3), forwarded.Load(), "the recursive delete reaches Litebox")
	assert.Equal(t, http.StatusNotFound, liteboxTestRequest(t, http.MethodGet, exportURL, ""), "the recursive delete clears testserver's files")
}

// Lakeview creates dashboards in testserver only, so their get-status, under either spelling of
// the path, must be answered there, while other missing paths still reach Litebox.
func TestRouteLiteboxGetStatusOfDashboard(t *testing.T) {
	server := testserver.New(t)
	testserver.AddDefaultHandlers(server)
	// The handler runs on the server's goroutine.
	var forwarded atomic.Int32
	routeLitebox(server, func(req testserver.Request) any {
		forwarded.Add(1)
		if req.URL.Path == "/api/2.0/workspace/mkdirs" {
			return testserver.Response{StatusCode: http.StatusOK, Body: map[string]string{}}
		}
		return testserver.Response{StatusCode: http.StatusNotFound, Body: map[string]string{}}
	})

	require.Equal(t, http.StatusOK, liteboxTestRequest(t, http.MethodPost, server.URL+"/api/2.0/workspace/mkdirs", `{"path":"/Workspace/Users/me/dir"}`))
	require.Equal(t, http.StatusOK, liteboxTestRequest(t, http.MethodPost, server.URL+"/api/2.0/lakeview/dashboards", `{"display_name":"dash","parent_path":"/Workspace/Users/me/dir","serialized_dashboard":"{}"}`))
	require.Equal(t, int32(1), forwarded.Load(), "mkdirs reaches Litebox")

	for _, path := range []string{"/Users/me/dir/dash.lvdash.json", "/Workspace/Users/me/dir/dash.lvdash.json"} {
		assert.Equal(t, http.StatusOK, liteboxTestRequest(t, http.MethodGet, server.URL+"/api/2.0/workspace/get-status?path="+path, ""), path)
		assert.Equal(t, int32(1), forwarded.Load(), "the get-status of %s does not reach Litebox", path)
	}

	// testserver refuses a relative path and holds no other.lvdash.json, so Litebox answers both.
	for i, path := range []string{"Users/me/dir/dash.lvdash.json", "/Users/me/dir/other.lvdash.json"} {
		liteboxTestRequest(t, http.MethodGet, server.URL+"/api/2.0/workspace/get-status?path="+path, "")
		assert.Equal(t, int32(2+i), forwarded.Load(), "the get-status of %s reaches Litebox", path)
	}
}

// Litebox never saw the dashboard, so a delete by its Lakeview path must be answered by testserver.
func TestRouteLiteboxDeleteOfDashboard(t *testing.T) {
	server := testserver.New(t)
	testserver.AddDefaultHandlers(server)
	// The handler runs on the server's goroutine.
	var forwarded atomic.Int32
	routeLitebox(server, func(req testserver.Request) any {
		forwarded.Add(1)
		if req.URL.Path == "/api/2.0/workspace/mkdirs" {
			return testserver.Response{StatusCode: http.StatusOK, Body: map[string]string{}}
		}
		return testserver.Response{StatusCode: http.StatusNotFound, Body: map[string]string{}}
	})

	require.Equal(t, http.StatusOK, liteboxTestRequest(t, http.MethodPost, server.URL+"/api/2.0/workspace/mkdirs", `{"path":"/Workspace/Users/me/dir"}`))
	require.Equal(t, http.StatusOK, liteboxTestRequest(t, http.MethodPost, server.URL+"/api/2.0/lakeview/dashboards", `{"display_name":"dash","parent_path":"/Workspace/Users/me/dir","serialized_dashboard":"{}"}`))
	require.Equal(t, int32(1), forwarded.Load(), "mkdirs reaches Litebox")

	const lakeviewPath = "/Users/me/dir/dash.lvdash.json"
	getStatusURL := server.URL + "/api/2.0/workspace/get-status?path=" + lakeviewPath
	require.Equal(t, http.StatusOK, liteboxTestRequest(t, http.MethodGet, getStatusURL, ""))
	require.Equal(t, int32(1), forwarded.Load(), "the get-status does not reach Litebox")

	assert.Equal(t, http.StatusOK, liteboxTestRequest(t, http.MethodPost, server.URL+"/api/2.0/workspace/delete", `{"path":"`+lakeviewPath+`"}`))
	assert.Equal(t, int32(1), forwarded.Load(), "the delete does not reach Litebox")

	// testserver no longer holds the dashboard under either spelling, so Litebox answers both.
	assert.Equal(t, http.StatusNotFound, liteboxTestRequest(t, http.MethodGet, getStatusURL, ""))
	assert.Equal(t, http.StatusNotFound, liteboxTestRequest(t, http.MethodGet, server.URL+"/api/2.0/workspace/get-status?path=/Workspace"+lakeviewPath, ""))
	assert.Equal(t, int32(3), forwarded.Load(), "the get-status after the delete reaches Litebox")
}
