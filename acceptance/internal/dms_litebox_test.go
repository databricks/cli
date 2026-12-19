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

func TestToLiteboxCase(t *testing.T) {
	caseHome := liteboxCaseHome("token")
	tests := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "home itself",
			in:   "/Users/tester@databricks.com",
			want: caseHome,
		},
		{
			name: "path under the home in a JSON body",
			in:   `{"path":"/Workspace/Users/tester@databricks.com/.bundle/x","parent":"/Users/tester@databricks.com"}`,
			want: `{"path":"/Workspace` + caseHome + `/.bundle/x","parent":"` + caseHome + `"}`,
		},
		{
			name: "doubled slashes",
			in:   `{"path":"//Workspace/Users/tester@databricks.com/x","p":"//Users/tester@databricks.com"}`,
			want: `{"path":"//Workspace` + caseHome + `/x","p":"/` + caseHome + `"}`,
		},
		{
			name: "doubled slash inside another path",
			in:   "/Shared//Users/tester@databricks.com/x",
			want: "/Shared//Users/tester@databricks.com/x",
		},
		{
			name: "home nested in a path under the home",
			in:   `/Users/tester@databricks.com/Users/tester@databricks.com/x,"/Workspace/Users/tester@databricks.com/Workspace//Users/tester@databricks.com"`,
			want: caseHome + `/Users/tester@databricks.com/x,"/Workspace` + caseHome + `/Workspace//Users/tester@databricks.com"`,
		},
		{
			name: "longer user name",
			in:   "/Users/tester@databricks.com.other/x",
			want: "/Users/tester@databricks.com.other/x",
		},
		{
			name: "home inside another path",
			in:   `{"a":"/Shared/archive/Users/tester@databricks.com/x","b":"file:///Users/tester@databricks.com/repo"}`,
			want: `{"a":"/Shared/archive/Users/tester@databricks.com/x","b":"file:///Users/tester@databricks.com/repo"}`,
		},
		{
			name: "folder named like the home",
			in:   "/Users/tester@databricks.com (archive)/x",
			want: "/Users/tester@databricks.com (archive)/x",
		},
		{
			name: "no home",
			in:   "/Shared/x",
			want: "/Shared/x",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, toLiteboxCase(tt.in, caseHome))
		})
	}
}

// Litebox holds no file contents, so testserver must refuse a non-recursive
// delete of a folder that still holds files, before Litebox is asked and without
// dropping the folder.
func TestRouteLiteboxKeepsFolderWithFiles(t *testing.T) {
	server := testserver.New(t)
	testserver.AddDefaultHandlers(server)
	var deletes int
	routeLitebox(server, func(r testserver.Request) any {
		if r.URL.Path == "/api/2.0/workspace/delete" {
			deletes++
		}
		return testserver.Response{StatusCode: http.StatusOK, Body: map[string]any{}}
	})
	post := func(path, body string) int {
		req, err := http.NewRequest(http.MethodPost, server.URL+path, strings.NewReader(body))
		require.NoError(t, err)
		req.Header.Set("Authorization", "Bearer test-token")
		resp, err := http.DefaultClient.Do(req)
		require.NoError(t, err)
		defer resp.Body.Close()
		return resp.StatusCode
	}

	require.Equal(t, http.StatusOK, post("/api/2.0/workspace/mkdirs", `{"path":"/d"}`))
	require.Equal(t, http.StatusOK, post("/api/2.0/workspace-files/import-file/d/a.py?overwrite=true", "a"))

	assert.Equal(t, http.StatusBadRequest, post("/api/2.0/workspace/delete", `{"path":"/d","recursive":false}`))
	assert.Equal(t, 0, deletes)
	assert.Equal(t, http.StatusOK, post("/api/2.0/workspace-files/import-file/d/b.py?overwrite=true", "b"))

	assert.Equal(t, http.StatusOK, post("/api/2.0/workspace/delete", `{"path":"/d","recursive":true}`))
	assert.Equal(t, 1, deletes)
}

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

// A delete of the home or an ancestor would remove every case's folder, so it
// reaches neither Litebox nor testserver.
func TestRouteLiteboxRefusesDeleteOfHome(t *testing.T) {
	server := testserver.New(t)
	testserver.AddDefaultHandlers(server)
	var deletes []string
	routeLitebox(server, func(r testserver.Request) any {
		if r.URL.Path == "/api/2.0/workspace/delete" {
			deletes = append(deletes, string(r.Body))
		}
		return testserver.Response{StatusCode: http.StatusOK, Body: map[string]any{}}
	})
	deleteStatus := func(p string) int {
		body := `{"path":"` + p + `","recursive":true}`
		req, err := http.NewRequest(http.MethodPost, server.URL+"/api/2.0/workspace/delete", strings.NewReader(body))
		require.NoError(t, err)
		req.Header.Set("Authorization", "Bearer test-token")
		resp, err := http.DefaultClient.Do(req)
		require.NoError(t, err)
		defer resp.Body.Close()
		return resp.StatusCode
	}

	for _, p := range []string{
		"/Users/tester@databricks.com",
		"/Users/tester@databricks.com/",
		"/Workspace/Users/tester@databricks.com",
		"//Workspace//Users/tester@databricks.com",
		"/Users/tester@databricks.com/.cli-cases/..",
		"/Users",
		"/Workspace/Users",
		"/Workspace",
		"/",
	} {
		assert.Equal(t, http.StatusForbidden, deleteStatus(p), p)
	}
	assert.Empty(t, deletes)

	for _, p := range []string{
		"/Users/tester@databricks.com/x",
		"/Users/tester@databricks.com.other",
	} {
		assert.Equal(t, http.StatusOK, deleteStatus(p), p)
	}
	assert.Len(t, deletes, 2)
}
