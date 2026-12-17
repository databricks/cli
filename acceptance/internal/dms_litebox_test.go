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

func TestIsLiteboxPathRoutesReposButNotSnapshots(t *testing.T) {
	for path, want := range map[string]bool{
		"/api/2.0/repos":                    false,
		"/api/2.0/repos/123":                true,
		"/api/2.0/repos/snapshots/rootpath": false,
		"/api/2.0/repos/snapshots":          false,
		"/api/2.0/reposx":                   false,
	} {
		assert.Equal(t, want, isLiteboxPath(path), path)
	}
}

type liteboxGitInfo struct {
	ID     int64  `json:"id"`
	Branch string `json:"branch"`
}

func liteboxTestGitInfo(t *testing.T, url string) *liteboxGitInfo {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, url, nil)
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer test-token")
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	var status struct {
		GitInfo *liteboxGitInfo `json:"git_info"`
	}
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&status))
	return status.GitInfo
}

// testserver holds a Git folder's files, so it keeps a copy of each Litebox Git folder under
// Litebox's ID, with Litebox's Git metadata, until Litebox deletes it.
func TestRouteLiteboxMirrorsGitFoldersInTestserver(t *testing.T) {
	server := testserver.New(t)
	testserver.AddDefaultHandlers(server)
	// Litebox reports the path without /Workspace and answers an update with an empty body,
	// as the Repos API does.
	branch := "main"
	deleteStatus := http.StatusInternalServerError
	var methods []string
	routeLitebox(server, func(req testserver.Request) any {
		methods = append(methods, req.Method+" "+req.URL.Path)
		switch req.Method {
		case http.MethodPatch:
			branch = "feature"
			return testserver.Response{StatusCode: http.StatusOK, Body: []byte(`{}`)}
		case http.MethodDelete:
			return testserver.Response{StatusCode: deleteStatus, Body: []byte(`{}`)}
		}
		return testserver.Response{StatusCode: http.StatusOK, Body: []byte(`{"id":77,"path":"/Repos/u/r","branch":"` + branch + `"}`)}
	})

	create := `{"url":"https://github.com/databricks/r","provider":"gitHub","path":"/Workspace/Repos/u/r"}`
	require.Equal(t, http.StatusOK, liteboxTestRequest(t, http.MethodPost, server.URL+"/api/2.0/repos", create))
	require.Equal(t, http.StatusOK, liteboxTestRequest(t, http.MethodPost, server.URL+"/api/2.0/workspace/mkdirs", `{"path":"/Workspace/Repos/u/r/x"}`))
	require.Equal(t, http.StatusOK, liteboxTestRequest(t, http.MethodPost, server.URL+"/api/2.0/workspace-files/import-file/Workspace/Repos/u/r/x/f.py?overwrite=true", "content"))
	exportURL := server.URL + "/api/2.0/workspace/export?path=/Workspace/Repos/u/r/x/f.py"
	require.Equal(t, http.StatusOK, liteboxTestRequest(t, http.MethodGet, exportURL, ""))
	getStatusURL := server.URL + "/api/2.0/workspace/get-status?return_git_info=true&path=/Workspace/Repos/u/r/x/f.py"
	gitInfo := liteboxTestGitInfo(t, getStatusURL)
	require.NotNil(t, gitInfo, "testserver reports the Git folder of a file in it, under the caller's spelling of its path")
	assert.Equal(t, int64(77), gitInfo.ID, "under Litebox's ID, which GET /repos/{id} resolves")
	assert.Equal(t, "main", gitInfo.Branch)

	require.Equal(t, http.StatusOK, liteboxTestRequest(t, http.MethodPatch, server.URL+"/api/2.0/repos/77", `{"branch":"feature"}`))
	gitInfo = liteboxTestGitInfo(t, getStatusURL)
	require.NotNil(t, gitInfo)
	assert.Equal(t, "feature", gitInfo.Branch, "an update refreshes the copy")

	require.Equal(t, http.StatusInternalServerError, liteboxTestRequest(t, http.MethodDelete, server.URL+"/api/2.0/repos/77", ""))
	assert.Equal(t, http.StatusOK, liteboxTestRequest(t, http.MethodGet, exportURL, ""), "a failed delete keeps testserver's copy")
	deleteStatus = http.StatusOK
	require.Equal(t, http.StatusOK, liteboxTestRequest(t, http.MethodDelete, server.URL+"/api/2.0/repos/77", ""))
	assert.Equal(t, http.StatusNotFound, liteboxTestRequest(t, http.MethodGet, exportURL, ""), "the delete clears testserver's copy")
	assert.Equal(t, []string{
		"POST /api/2.0/repos",
		"POST /api/2.0/workspace/mkdirs",
		"PATCH /api/2.0/repos/77",
		"GET /api/2.0/repos/77",
		"DELETE /api/2.0/repos/77",
		"DELETE /api/2.0/repos/77",
	}, methods)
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
