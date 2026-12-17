package internal

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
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

// liteboxCreateRepo creates a Git folder at path through the repos API, which testserver alone
// serves, and returns its id.
func liteboxCreateRepo(t *testing.T, serverURL, path string) int64 {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, serverURL+"/api/2.0/repos",
		strings.NewReader(`{"url":"https://github.com/databricks/cli","provider":"gitHub","path":"`+path+`"}`))
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer test-token")
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	var repo struct {
		ID int64 `json:"id"`
	}
	err = json.NewDecoder(resp.Body).Decode(&repo)
	resp.Body.Close()
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	require.NotZero(t, repo.ID)
	return repo.ID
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

// The repos API is served by testserver only, so Litebox never saw the Git folder: its get-status
// and recursive delete, of the clean path as well as of an unclean spelling, must be answered by
// testserver.
func TestRouteLiteboxGetStatusAndDeleteOfRepo(t *testing.T) {
	server := testserver.New(t)
	testserver.AddDefaultHandlers(server)
	// The handler runs on the server's goroutine.
	var forwarded atomic.Int32
	var liteboxDeleteStatus atomic.Int32
	liteboxDeleteStatus.Store(http.StatusNotFound)
	var liteboxDeleteBody atomic.Value
	routeLitebox(server, func(req testserver.Request) any {
		forwarded.Add(1)
		switch req.URL.Path {
		case "/api/2.0/workspace/mkdirs":
			return testserver.Response{StatusCode: http.StatusOK, Body: map[string]string{}}
		case "/api/2.0/workspace/delete":
			liteboxDeleteBody.Store(string(req.Body))
			return testserver.Response{StatusCode: int(liteboxDeleteStatus.Load()), Body: map[string]string{}}
		}
		return testserver.Response{StatusCode: http.StatusNotFound, Body: map[string]string{}}
	})

	createRepo := func(path string) string {
		return fmt.Sprintf("%s/api/2.0/repos/%d", server.URL, liteboxCreateRepo(t, server.URL, path))
	}
	repoURL := createRepo("/Repos/me/repo")
	require.Equal(t, int32(0), forwarded.Load(), "the repos API does not reach Litebox")

	for _, path := range []string{"/Repos/me/repo", "//Repos/me/repo/"} {
		assert.Equal(t, http.StatusOK, liteboxTestRequest(t, http.MethodGet, server.URL+"/api/2.0/workspace/get-status?path="+path, ""), path)
		assert.Equal(t, int32(0), forwarded.Load(), "the get-status of %s does not reach Litebox", path)
	}

	assert.Equal(t, http.StatusOK, liteboxTestRequest(t, http.MethodPost, server.URL+"/api/2.0/workspace/delete", `{"path":"//Repos/me/repo","recursive":true}`))
	assert.Equal(t, int32(0), forwarded.Load(), "the delete does not reach Litebox")
	assert.Equal(t, http.StatusNotFound, liteboxTestRequest(t, http.MethodGet, repoURL, ""), "the delete removes the repo")

	// testserver no longer holds the repo, so Litebox answers its get-status.
	assert.Equal(t, http.StatusNotFound, liteboxTestRequest(t, http.MethodGet, server.URL+"/api/2.0/workspace/get-status?path=/Repos/me/repo", ""))
	assert.Equal(t, int32(1), forwarded.Load(), "the get-status after the delete reaches Litebox")

	// mkdirs at or inside a Git folder reaches Litebox too, so the recursive delete clears it
	// there first, and a Litebox failure leaves the repo in place.
	for _, mkdirsPath := range []string{"/Repos/me/other", "/Repos/me/other/sub"} {
		otherURL := createRepo("/Repos/me/other")
		require.Equal(t, http.StatusOK, liteboxTestRequest(t, http.MethodPost, server.URL+"/api/2.0/workspace/mkdirs", `{"path":"`+mkdirsPath+`"}`))
		before := forwarded.Load()

		liteboxDeleteStatus.Store(http.StatusBadGateway)
		assert.Equal(t, http.StatusBadGateway, liteboxTestRequest(t, http.MethodPost, server.URL+"/api/2.0/workspace/delete", `{"path":"/Repos/me/other","recursive":true}`), mkdirsPath)
		assert.Equal(t, http.StatusOK, liteboxTestRequest(t, http.MethodGet, otherURL, ""), "a failed Litebox delete keeps the repo after mkdirs of %s", mkdirsPath)

		liteboxDeleteStatus.Store(http.StatusOK)
		assert.Equal(t, http.StatusOK, liteboxTestRequest(t, http.MethodPost, server.URL+"/api/2.0/workspace/delete", `{"path":"/Repos/me/other","recursive":true}`), mkdirsPath)
		assert.Equal(t, before+2, forwarded.Load(), "both deletes reach Litebox after mkdirs of %s", mkdirsPath)
		assert.Equal(t, http.StatusNotFound, liteboxTestRequest(t, http.MethodGet, otherURL, ""), "the delete removes the repo after mkdirs of %s", mkdirsPath)
	}

	// A delete reaches Litebox when mkdirs and the delete name the Git folder under different
	// /Workspace spellings, whichever of them the repo was created with. It goes under the
	// requested spelling, which the real API resolves to the same folder.
	for _, tc := range []struct {
		mkdirsPath string
		deletePath string
	}{
		{
			mkdirsPath: "/Repos/me/other/sub",
			deletePath: "/Workspace/Repos/me/other",
		},
		{
			mkdirsPath: "/Workspace/Repos/me/other/sub",
			deletePath: "/Repos/me/other",
		},
	} {
		otherURL := createRepo("/Repos/me/other")
		require.Equal(t, http.StatusOK, liteboxTestRequest(t, http.MethodPost, server.URL+"/api/2.0/workspace/mkdirs", `{"path":"`+tc.mkdirsPath+`"}`))
		before := forwarded.Load()
		assert.Equal(t, http.StatusOK, liteboxTestRequest(t, http.MethodPost, server.URL+"/api/2.0/workspace/delete", `{"path":"`+tc.deletePath+`","recursive":true}`))
		assert.Equal(t, before+1, forwarded.Load(), "the delete of %s after mkdirs of %s reaches Litebox", tc.deletePath, tc.mkdirsPath)
		assert.JSONEq(t, `{"path":"`+tc.deletePath+`","recursive":true}`, liteboxDeleteBody.Load().(string), "the delete Litebox gets")
		assert.Equal(t, http.StatusNotFound, liteboxTestRequest(t, http.MethodGet, otherURL, ""), "the delete of %s removes the repo", tc.deletePath)
	}

	// A recursive delete of a folder above a Git folder goes to Litebox, which holds that folder
	// from its mkdirs, and then clears the repo from testserver.
	require.Equal(t, http.StatusOK, liteboxTestRequest(t, http.MethodPost, server.URL+"/api/2.0/workspace/mkdirs", `{"path":"/Repos/me"}`))
	nestedURL := createRepo("/Repos/me/nested")
	before := forwarded.Load()
	assert.Equal(t, http.StatusOK, liteboxTestRequest(t, http.MethodPost, server.URL+"/api/2.0/workspace/delete", `{"path":"/Repos/me","recursive":true}`))
	assert.Equal(t, before+1, forwarded.Load(), "the delete of the parent reaches Litebox")
	assert.Equal(t, http.StatusNotFound, liteboxTestRequest(t, http.MethodGet, nestedURL, ""), "the delete of the parent removes the repo")

	// testserver stores the /Workspace spelling apart, so a mkdirs under the other spelling of
	// the Git folder also makes the recursive delete ask Litebox.
	for _, tc := range []struct {
		repoPath   string
		mkdirsPath string
	}{
		{
			repoPath:   "/Users/me/git",
			mkdirsPath: "/Workspace/Users/me/git/sub",
		},
		{
			repoPath:   "/Workspace/Users/me/git",
			mkdirsPath: "/Users/me/git/sub",
		},
	} {
		gitURL := createRepo(tc.repoPath)
		require.Equal(t, http.StatusOK, liteboxTestRequest(t, http.MethodPost, server.URL+"/api/2.0/workspace/mkdirs", `{"path":"`+tc.mkdirsPath+`"}`))
		before := forwarded.Load()
		assert.Equal(t, http.StatusOK, liteboxTestRequest(t, http.MethodPost, server.URL+"/api/2.0/workspace/delete", `{"path":"`+tc.repoPath+`","recursive":true}`), tc.repoPath)
		assert.Equal(t, before+1, forwarded.Load(), "the delete of %s reaches Litebox after mkdirs of %s", tc.repoPath, tc.mkdirsPath)
		assert.Equal(t, http.StatusNotFound, liteboxTestRequest(t, http.MethodGet, gitURL, ""), "the delete removes the repo at %s", tc.repoPath)
	}
}

// mkdirs puts a folder inside a Git folder in Litebox, which never saw the repo, so get-status of
// it with return_git_info=true must carry testserver's Git info on Litebox's object.
func TestRouteLiteboxGetStatusGitInfoInsideRepo(t *testing.T) {
	server := testserver.New(t)
	testserver.AddDefaultHandlers(server)
	// The handler runs on the server's goroutine.
	var forwarded atomic.Int32
	routeLitebox(server, func(req testserver.Request) any {
		forwarded.Add(1)
		switch req.URL.Path {
		case "/api/2.0/workspace/mkdirs":
			return testserver.Response{StatusCode: http.StatusOK, Body: map[string]string{}}
		case "/api/2.0/workspace/get-status":
			path := req.URL.Query().Get("path")
			switch path {
			case "/Repos/me/repo/missing":
				return testserver.Response{StatusCode: http.StatusNotFound, Body: map[string]string{}}
			case "/Repos/me/repo/null":
				return testserver.Response{StatusCode: http.StatusOK, Body: []byte("null")}
			case "/Repos/me/repo/unread":
				return testserver.Response{StatusCode: http.StatusOK, Body: map[string]string{"path": path}}
			}
			body := []byte(`{"object_type":"DIRECTORY","path":"` + path + `","object_id":777}`)
			// Litebox's headers declare the length of its own body.
			return testserver.Response{
				StatusCode: http.StatusOK,
				Headers:    http.Header{"Content-Type": {"application/json"}, "Content-Length": {strconv.Itoa(len(body))}},
				Body:       body,
			}
		}
		return testserver.Response{StatusCode: http.StatusNotFound, Body: map[string]string{}}
	})

	repoID := liteboxCreateRepo(t, server.URL, "/Repos/me/repo")
	gitCliID := liteboxCreateRepo(t, server.URL, "/Users/me/gitcli")
	require.Equal(t, http.StatusOK, liteboxTestRequest(t, http.MethodPost, server.URL+"/api/2.0/workspace/mkdirs", `{"path":"/Repos/me/repo/sub"}`))
	require.Equal(t, http.StatusOK, liteboxTestRequest(t, http.MethodPost, server.URL+"/api/2.0/workspace/mkdirs", `{"path":"/Users/me/gitcli/sub"}`))
	require.Equal(t, http.StatusOK, liteboxTestRequest(t, http.MethodPost, server.URL+"/api/2.0/workspace/mkdirs", `{"path":"/Users/me/plain"}`))

	getStatus := func(query string) (int, map[string]any) {
		req, err := http.NewRequest(http.MethodGet, server.URL+"/api/2.0/workspace/get-status?"+query, nil)
		require.NoError(t, err)
		req.Header.Set("Authorization", "Bearer test-token")
		resp, err := http.DefaultClient.Do(req)
		require.NoError(t, err)
		defer resp.Body.Close()
		var body map[string]any
		require.NoError(t, json.NewDecoder(resp.Body).Decode(&body))
		return resp.StatusCode, body
	}

	before := forwarded.Load()
	status, body := getStatus("path=/Repos/me/repo/sub&return_git_info=true")
	assert.Equal(t, http.StatusOK, status)
	assert.Equal(t, before+1, forwarded.Load(), "the get-status reaches Litebox")
	gitInfo, _ := body["git_info"].(map[string]any)
	assert.NotEmpty(t, gitInfo["head_commit_id"])
	assert.Equal(t, map[string]any{
		"object_type": "DIRECTORY",
		"path":        "/Repos/me/repo/sub",
		"object_id":   float64(777),
		"git_info": map[string]any{
			"branch":         "main",
			"head_commit_id": gitInfo["head_commit_id"],
			"id":             float64(repoID),
			"path":           "/Repos/me/repo",
			"url":            "https://github.com/databricks/cli",
		},
	}, body)

	// A Git folder with Git CLI access marks the folder in directory_info and keeps no Git metadata.
	status, body = getStatus("path=/Users/me/gitcli/sub&return_git_info=true")
	assert.Equal(t, http.StatusOK, status)
	assert.Equal(t, map[string]any{
		"object_type":    "DIRECTORY",
		"path":           "/Users/me/gitcli/sub",
		"object_id":      float64(777),
		"directory_info": map[string]any{"is_git_folder": true},
		"git_info": map[string]any{
			"id":   float64(gitCliID),
			"path": "/Users/me/gitcli",
		},
	}, body)

	// Without return_git_info, or outside a Git folder, Litebox's answer passes through as is.
	for _, query := range []string{"path=/Repos/me/repo/sub", "path=/Users/me/plain&return_git_info=true"} {
		status, body := getStatus(query)
		assert.Equal(t, http.StatusOK, status, query)
		assert.NotContains(t, body, "git_info", query)
		assert.Equal(t, "777", fmt.Sprint(body["object_id"]), query)
	}

	// Litebox decides whether the object exists, even where testserver holds it.
	require.Equal(t, http.StatusOK, liteboxTestRequest(t, http.MethodPost, server.URL+"/api/2.0/workspace/mkdirs", `{"path":"/Repos/me/repo/missing"}`))
	status, _ = getStatus("path=/Repos/me/repo/missing&return_git_info=true")
	assert.Equal(t, http.StatusNotFound, status)

	// A Litebox answer that is no workspace object, or not the bytes the handler read, can't carry the
	// Git info, so the request fails rather than lose it.
	for _, path := range []string{"/Repos/me/repo/null", "/Repos/me/repo/unread"} {
		require.Equal(t, http.StatusOK, liteboxTestRequest(t, http.MethodPost, server.URL+"/api/2.0/workspace/mkdirs", `{"path":"`+path+`"}`))
		status, body = getStatus("path=" + path + "&return_git_info=true")
		assert.Equal(t, http.StatusBadGateway, status, path)
		assert.Equal(t, "LITEBOX_UNEXPECTED_RESPONSE", body["error_code"], path)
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
