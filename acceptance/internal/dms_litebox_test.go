package internal

import (
	"bytes"
	"encoding/json"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/url"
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

// The CLI reads a snapshot back with get-status, which Litebox answers, so a snapshot create
// must reach Litebox. testserver records it only when Litebox created it.
func TestRouteLiteboxSnapshotCreate(t *testing.T) {
	server := testserver.New(t)
	testserver.AddDefaultHandlers(server)
	var liteboxStatus atomic.Int32
	var liteboxRoot atomic.Value
	liteboxRoot.Store("/Workspace/Users/" + testserver.SnapshotRootUUID + "/.snapshots/")
	// The handler runs on the server's goroutine, so it reports a bad request instead of failing t.
	routeLitebox(server, func(req testserver.Request) any {
		var relativePath []byte
		_, params, err := mime.ParseMediaType(req.Headers.Get("Content-Type"))
		if err == nil {
			var part *multipart.Part
			part, err = multipart.NewReader(bytes.NewReader(req.Body), params["boundary"]).NextPart()
			if err == nil {
				relativePath, err = io.ReadAll(part)
			}
		}
		if err != nil {
			return testserver.Response{StatusCode: http.StatusTeapot, Body: err.Error()}
		}
		body, err := json.Marshal(map[string]any{
			"snapshot": map[string]string{"path": liteboxRoot.Load().(string) + string(relativePath) + "/snapshot"},
		})
		if err != nil {
			return testserver.Response{StatusCode: http.StatusTeapot, Body: err.Error()}
		}
		return testserver.Response{StatusCode: int(liteboxStatus.Load()), Body: body}
	})

	createSnapshot := func(relativePath string) int {
		var body bytes.Buffer
		mw := multipart.NewWriter(&body)
		require.NoError(t, mw.WriteField("relative_path", relativePath))
		require.NoError(t, mw.Close())
		req, err := http.NewRequest(http.MethodPost, server.URL+"/api/2.0/snapshots", &body)
		require.NoError(t, err)
		req.Header.Set("Authorization", "Bearer test-token")
		req.Header.Set("Content-Type", mw.FormDataContentType())
		resp, err := http.DefaultClient.Do(req)
		require.NoError(t, err)
		defer resp.Body.Close()
		return resp.StatusCode
	}
	inspect := func(relativePath string) int {
		contentPath := "/Workspace/Users/" + testserver.SnapshotRootUUID + "/.snapshots/" + relativePath + "/snapshot"
		return liteboxTestRequest(t, http.MethodGet, server.URL+"/api/2.0/snapshots:inspect?snapshot_content_path="+url.QueryEscape(contentPath), "")
	}

	liteboxStatus.Store(http.StatusBadRequest)
	assert.Equal(t, http.StatusBadRequest, createSnapshot("refused"))
	assert.Equal(t, http.StatusNotFound, inspect("refused"), "testserver does not record a snapshot Litebox refused")

	liteboxStatus.Store(http.StatusOK)
	assert.Equal(t, http.StatusOK, createSnapshot("created"))
	assert.Equal(t, http.StatusOK, inspect("created"), "testserver records a snapshot Litebox created")
	assert.Equal(t, http.StatusBadRequest, createSnapshot("created"), "testserver's own refusal of a repeat create is kept")

	assert.Equal(t, http.StatusBadGateway, createSnapshot("../escaped"), "a relative_path that path.Clean changes is refused")
	assert.Equal(t, http.StatusNotFound, inspect("../escaped"))

	// Litebox answers with a folder other than the one testserver would record.
	for _, root := range []string{"/Workspace/Users/someone-else/.snapshots/", "/Workspace/Users/" + testserver.SnapshotRootUUID + "/.snapshots/nested/"} {
		liteboxRoot.Store(root)
		assert.Equal(t, http.StatusBadGateway, createSnapshot("elsewhere"), "Litebox and testserver must agree on the snapshot path under %s", root)
		assert.Equal(t, http.StatusNotFound, inspect("elsewhere"), "testserver does not record a snapshot at a path Litebox does not hold")
	}
}
