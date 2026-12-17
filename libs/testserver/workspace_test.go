package testserver_test

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/databricks/cli/libs/testserver"
	"github.com/databricks/databricks-sdk-go/service/workspace"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func importFile(t *testing.T, baseURL, path, body string) int {
	t.Helper()
	req, _ := http.NewRequest(http.MethodPost, baseURL+"/api/2.0/workspace-files/import-file/"+strings.TrimPrefix(path, "/")+"?overwrite=true", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer test-token")
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	return resp.StatusCode
}

func mkdirs(t *testing.T, baseURL, path string) {
	t.Helper()
	req, _ := http.NewRequest(http.MethodPost, baseURL+"/api/2.0/workspace/mkdirs", strings.NewReader(`{"path":"`+path+`"}`))
	req.Header.Set("Authorization", "Bearer test-token")
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, 200, resp.StatusCode)
}

func workspaceDelete(t *testing.T, baseURL, path string, recursive bool) int {
	t.Helper()
	body, err := json.Marshal(map[string]any{"path": path, "recursive": recursive})
	require.NoError(t, err)
	req, _ := http.NewRequest(http.MethodPost, baseURL+"/api/2.0/workspace/delete", strings.NewReader(string(body)))
	req.Header.Set("Authorization", "Bearer test-token")
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	return resp.StatusCode
}

func getStatus(t *testing.T, baseURL, path string) int {
	t.Helper()
	req, _ := http.NewRequest(http.MethodGet, baseURL+"/api/2.0/workspace/get-status?path="+path, nil)
	req.Header.Set("Authorization", "Bearer test-token")
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	return resp.StatusCode
}

// The real import API returns a 404 when the parent directory does not exist; it
// does not create it. Callers get "mkdir -p" semantics only by calling mkdirs first.
func TestWorkspaceImportRejectsMissingParent(t *testing.T) {
	server := testserver.New(t)
	testserver.AddDefaultHandlers(server)

	assert.Equal(t, 404, importFile(t, server.URL, "/test-dir/file.py", "content"))

	mkdirs(t, server.URL, "/test-dir")
	assert.Equal(t, 200, importFile(t, server.URL, "/test-dir/file.py", "content"))
}

// A non-recursive delete only removes a directory that is truly empty, which is what
// lets a caller clean up a parent directory without touching one still in use.
func TestWorkspaceDeleteNonRecursiveRequiresEmptyDirectory(t *testing.T) {
	server := testserver.New(t)
	testserver.AddDefaultHandlers(server)

	// A subdirectory keeps the parent.
	mkdirs(t, server.URL, "/a/b/c")
	assert.Equal(t, 400, workspaceDelete(t, server.URL, "/a/b", false))
	assert.Equal(t, 200, getStatus(t, server.URL, "/a/b"))

	// So does a file.
	mkdirs(t, server.URL, "/f/dir")
	require.Equal(t, 200, importFile(t, server.URL, "/f/dir/file.py", "content"))
	assert.Equal(t, 400, workspaceDelete(t, server.URL, "/f/dir", false))
	assert.Equal(t, 200, getStatus(t, server.URL, "/f/dir"))

	// Emptied out, both go.
	assert.Equal(t, 200, workspaceDelete(t, server.URL, "/a/b/c", false))
	assert.Equal(t, 200, workspaceDelete(t, server.URL, "/a/b", false))
	assert.Equal(t, 404, getStatus(t, server.URL, "/a/b"))
}

// format=AUTO matches the extension case-insensitively, so ".R" — the
// conventional spelling for R sources — is detected as a notebook just like
// ".r". Notebooks are stored with the extension stripped.
func TestWorkspaceImportDetectsNotebookExtensionCaseInsensitively(t *testing.T) {
	server := testserver.New(t)
	testserver.AddDefaultHandlers(server)

	mkdirs(t, server.URL, "/test-dir")

	for _, name := range []string{"lower.r", "upper.R"} {
		require.Equal(t, 200, importFile(t, server.URL, "/test-dir/"+name, "# Databricks notebook source\n"), name)
	}

	// Both land at the extension-stripped path, which only happens for notebooks.
	assert.Equal(t, 200, getStatus(t, server.URL, "/test-dir/lower"))
	assert.Equal(t, 200, getStatus(t, server.URL, "/test-dir/upper"))
}

// import-file turns a valid Jupyter notebook into a notebook without the .ipynb
// extension. Its object info reports PYTHON whatever the metadata says, as the
// real API does. Other files keep their name.
func TestWorkspaceImportFileJupyter(t *testing.T) {
	server := testserver.New(t)
	testserver.AddDefaultHandlers(server)

	mkdirs(t, server.URL, "/test-dir")

	const kernelOnly = `{"cells":[],"metadata":{"language_info":{"name":"python"}},"nbformat":4,"nbformat_minor":2}`
	const databricksSQL = `{"cells":[],"metadata":{"application/vnd.databricks.v1+notebook":{"language":"sql"},"language_info":{"name":"python"}},"nbformat":4,"nbformat_minor":2}`
	files := map[string]string{
		"kernel.ipynb":     kernelOnly,
		"sql.ipynb":        databricksSQL,
		"broken.ipynb":     `{"cells": [`,
		"d.designer.ipynb": kernelOnly,
		"q.lwquery.ipynb":  kernelOnly,
	}
	for name, body := range files {
		require.Equal(t, 200, importFile(t, server.URL, "/test-dir/"+name, body), name)
	}

	kernel := getStatusBody(t, server.URL, "/test-dir/kernel", false)
	assert.Equal(t, "NOTEBOOK", kernel["object_type"])
	assert.Equal(t, "PYTHON", kernel["language"])

	sql := getStatusBody(t, server.URL, "/test-dir/sql", false)
	assert.Equal(t, "NOTEBOOK", sql["object_type"])
	assert.Equal(t, "PYTHON", sql["language"])

	for _, name := range []string{"broken.ipynb", "d.designer.ipynb", "q.lwquery.ipynb"} {
		assert.Equal(t, "FILE", getStatusBody(t, server.URL, "/test-dir/"+name, false)["object_type"], name)
	}
	assert.Equal(t, 404, getStatus(t, server.URL, "/test-dir/broken"))
}

// The Files API stores a notebook as uploaded, so it reads back at its own path.
func TestFilesUploadKeepsNotebookAsFile(t *testing.T) {
	server := testserver.New(t)
	testserver.AddDefaultHandlers(server)

	const nb = `{"cells":[],"metadata":{"language_info":{"name":"python"}},"nbformat":4,"nbformat_minor":2}`
	url := server.URL + "/api/2.0/fs/files/Volumes/main/default/vol/n.ipynb"
	do := func(method, body string) (int, string) {
		req, _ := http.NewRequest(method, url, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer test-token")
		resp, err := http.DefaultClient.Do(req)
		require.NoError(t, err)
		defer resp.Body.Close()
		out, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		return resp.StatusCode, string(out)
	}

	req, _ := http.NewRequest(http.MethodPut, server.URL+"/api/2.0/fs/directories/Volumes/main/default/vol", nil)
	req.Header.Set("Authorization", "Bearer test-token")
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	resp.Body.Close()
	require.Equal(t, 200, resp.StatusCode)

	status, _ := do(http.MethodPut, nb)
	require.Equal(t, 200, status)
	status, _ = do(http.MethodHead, "")
	assert.Equal(t, 200, status)
	status, body := do(http.MethodGet, "")
	assert.Equal(t, 200, status)
	assert.Equal(t, nb, body)
}

// mkdirs creates all intermediate directories, matching "mkdir -p".
func TestWorkspaceMkdirsRecursive(t *testing.T) {
	server := testserver.New(t)
	testserver.AddDefaultHandlers(server)

	mkdirs(t, server.URL, "/a/b/c")

	for _, dir := range []string{"/a", "/a/b", "/a/b/c"} {
		assert.Equal(t, 200, getStatus(t, server.URL, dir), dir)
	}
}

func createRepo(t *testing.T, baseURL, path string) {
	t.Helper()
	body := `{"url":"https://github.com/databricks/cli","provider":"gitHub","path":"` + path + `"}`
	req, _ := http.NewRequest(http.MethodPost, baseURL+"/api/2.0/repos", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer test-token")
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, 200, resp.StatusCode)
}

func getStatusBody(t *testing.T, baseURL, path string, returnGitInfo bool) map[string]any {
	t.Helper()
	url := baseURL + "/api/2.0/workspace/get-status?path=" + path
	if returnGitInfo {
		url += "&return_git_info=true"
	}
	req, _ := http.NewRequest(http.MethodGet, url, nil)
	req.Header.Set("Authorization", "Bearer test-token")
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, 200, resp.StatusCode)

	var out map[string]any
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&out))
	return out
}

// How a Git folder is described on the wire: the object type, directory_info and
// the presence of git_info. The acceptance tests read the resolved metadata
// rather than the response, so these fields are only pinned here.

// A standard Git folder keeps the REPO object type and reports the full metadata,
// and only when it is asked for.
func TestWorkspaceGetStatusGitInfoForRepo(t *testing.T) {
	server := testserver.New(t)
	testserver.AddDefaultHandlers(server)

	createRepo(t, server.URL, "/Repos/me/myrepo")

	assert.NotContains(t, getStatusBody(t, server.URL, "/Repos/me/myrepo", false), "git_info")

	body := getStatusBody(t, server.URL, "/Repos/me/myrepo", true)
	assert.Equal(t, "REPO", body["object_type"])
	assert.NotContains(t, body, "directory_info")

	gitInfo, ok := body["git_info"].(map[string]any)
	require.True(t, ok, "expected git_info in %v", body)
	assert.Equal(t, "main", gitInfo["branch"])
	assert.NotEmpty(t, gitInfo["head_commit_id"])
	assert.Equal(t, "https://github.com/databricks/cli", gitInfo["url"])
}

// A Git folder with Git CLI access is a DIRECTORY that marks itself through
// directory_info, and reports only the id and path.
func TestWorkspaceGetStatusGitInfoForGitCliFolder(t *testing.T) {
	server := testserver.New(t)
	testserver.AddDefaultHandlers(server)

	createRepo(t, server.URL, "/Workspace/Users/me/gitfolder")
	body := getStatusBody(t, server.URL, "/Workspace/Users/me/gitfolder", true)

	assert.Equal(t, "DIRECTORY", body["object_type"])
	dirInfo, ok := body["directory_info"].(map[string]any)
	require.True(t, ok, "expected directory_info in %v", body)
	assert.Equal(t, true, dirInfo["is_git_folder"])

	gitInfo, ok := body["git_info"].(map[string]any)
	require.True(t, ok, "expected git_info in %v", body)
	assert.Equal(t, "/Users/me/gitfolder", gitInfo["path"])
	assert.NotEmpty(t, gitInfo["id"])
	assert.NotContains(t, gitInfo, "branch")
	assert.NotContains(t, gitInfo, "head_commit_id")
	assert.NotContains(t, gitInfo, "url")
}

// The real API serves a Git folder under either /Workspace spelling, whichever one created it,
// so a folder made inside it under the other spelling still reports the repo's git_info.
func TestWorkspaceGetStatusGitInfoUnderOtherWorkspaceSpelling(t *testing.T) {
	for _, tc := range []struct {
		name       string
		createPath string
		lookupPath string
		deletePath string
	}{
		{
			name:       "created with prefix",
			createPath: "/Workspace/Repos/me/repo",
			lookupPath: "/Repos/me/repo",
			deletePath: "/Repos/me/repo",
		},
		{
			name:       "created without prefix",
			createPath: "/Repos/me/repo",
			lookupPath: "/Workspace/Repos/me/repo",
			deletePath: "/Workspace/Repos/me/repo",
		},
		{
			name:       "created with prefix, deleted through it",
			createPath: "/Workspace/Repos/me/repo",
			lookupPath: "/Repos/me/repo",
			deletePath: "/Workspace/Repos/me/repo",
		},
		{
			name:       "created without prefix, deleted through it",
			createPath: "/Repos/me/repo",
			lookupPath: "/Workspace/Repos/me/repo",
			deletePath: "/Repos/me/repo",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := testserver.New(t)
			testserver.AddDefaultHandlers(server)

			createRepo(t, server.URL, tc.createPath)
			repoID := getStatusBody(t, server.URL, tc.createPath, false)["object_id"]
			require.NotNil(t, repoID)
			mkdirs(t, server.URL, tc.lookupPath+"/sub")

			// The root is still the repo, not the directory mkdirs seeded there.
			root := getStatusBody(t, server.URL, tc.lookupPath, true)
			assert.Equal(t, "REPO", root["object_type"])
			assert.Equal(t, repoID, root["object_id"])
			rootGitInfo, ok := root["git_info"].(map[string]any)
			require.True(t, ok, "expected git_info in %v", root)
			assert.Equal(t, repoID, rootGitInfo["id"])
			assert.Equal(t, "/Repos/me/repo", rootGitInfo["path"])

			body := getStatusBody(t, server.URL, tc.lookupPath+"/sub", true)
			assert.Equal(t, "DIRECTORY", body["object_type"])
			gitInfo, ok := body["git_info"].(map[string]any)
			require.True(t, ok, "expected git_info in %v", body)
			assert.Equal(t, repoID, gitInfo["id"])
			assert.Equal(t, "/Repos/me/repo", gitInfo["path"])
			assert.Equal(t, "main", gitInfo["branch"])
			assert.Equal(t, "https://github.com/databricks/cli", gitInfo["url"])

			// A sibling that only shares the name as a prefix is outside the Git folder.
			mkdirs(t, server.URL, tc.lookupPath+"2")
			assert.NotContains(t, getStatusBody(t, server.URL, tc.lookupPath+"2", true), "git_info")

			// A recursive delete under either spelling takes the repo and what was made in it.
			assert.Equal(t, 200, workspaceDelete(t, server.URL, tc.deletePath, true))
			assert.Equal(t, 404, getStatus(t, server.URL, tc.lookupPath+"/sub"))
			assert.Equal(t, 404, getStatus(t, server.URL, tc.lookupPath))
			assert.Equal(t, 404, getStatus(t, server.URL, tc.createPath))
		})
	}
}

// /Workspace/Workspace has no other spelling: the /Workspace mount is not inside a Git folder there.
func TestWorkspaceGitFolderAtWorkspaceWorkspace(t *testing.T) {
	server := testserver.New(t)
	testserver.AddDefaultHandlers(server)

	createRepo(t, server.URL, "/Workspace/Workspace")
	mkdirs(t, server.URL, "/Workspace/Users/me")
	assert.NotContains(t, getStatusBody(t, server.URL, "/Workspace/Users/me", true), "git_info")

	// Nor is a path under it another spelling of one under /Workspace.
	createRepo(t, server.URL, "/Workspace/Repos/me/repo")
	assert.Equal(t, 404, getStatus(t, server.URL, "/Workspace/Workspace/Repos/me/repo"))
}

func TestDirectoryExistsUnderEitherSpelling(t *testing.T) {
	fake := testserver.NewFakeWorkspace("http://test", "dbapi123")
	fake.WorkspaceMkdirs(workspace.Mkdirs{Path: "/Workspace/Repos/me/repo"})
	fake.WorkspaceMkdirs(workspace.Mkdirs{Path: "/Repos/me/other"})

	assert.True(t, fake.DirectoryExistsUnderEitherSpelling("/Repos/me/repo"))
	assert.True(t, fake.DirectoryExistsUnderEitherSpelling("/Workspace/Repos/me/other"))
	assert.True(t, fake.DirectoryExistsUnderEitherSpelling("/Workspace/Repos/me/repo"))
	assert.False(t, fake.DirectoryExistsUnderEitherSpelling("/Repos/me/missing"))
	// /Workspace/Workspace/... is not another spelling of /Workspace/..., as RepoExists also holds.
	assert.False(t, fake.DirectoryExistsUnderEitherSpelling("/Workspace/Workspace/Repos/me/repo"))
}

// doRequest sends body to the test server and returns the status and response body.
func doRequest(t *testing.T, method, url, body string) (int, string) {
	t.Helper()
	req, _ := http.NewRequest(method, url, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer test-token")
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	out, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return resp.StatusCode, string(out)
}

func workspaceImport(t *testing.T, baseURL string, request map[string]any) (int, string) {
	t.Helper()
	request["content"] = base64.StdEncoding.EncodeToString([]byte(request["content"].(string)))
	body, err := json.Marshal(request)
	require.NoError(t, err)
	return doRequest(t, http.MethodPost, baseURL+"/api/2.0/workspace/import", string(body))
}

// workspaceExport returns the decoded content of GET /workspace/export, or the error body.
func workspaceExport(t *testing.T, baseURL, path, format string) (int, string) {
	t.Helper()
	status, body := doRequest(t, http.MethodGet, baseURL+"/api/2.0/workspace/export?path="+path+"&format="+format, "")
	if status != 200 {
		return status, body
	}
	var resp struct {
		Content string `json:"content"`
	}
	require.NoError(t, json.Unmarshal([]byte(body), &resp))
	content, err := base64.StdEncoding.DecodeString(resp.Content)
	require.NoError(t, err)
	return status, string(content)
}

// The real export converts a notebook to the requested format, whatever format
// it was imported in. The SOURCE text and the cell sources are what the real
// API returned on AWS for these notebooks.
func TestWorkspaceExportConvertsNotebookFormat(t *testing.T) {
	server := testserver.New(t)
	testserver.AddDefaultHandlers(server)
	mkdirs(t, server.URL, "/d")

	const source = "# Databricks notebook source\nprint(1)\nprint(11)\n\n# COMMAND ----------\n\nprint(2)\n"
	status, _ := workspaceImport(t, server.URL, map[string]any{"path": "/d/src", "content": source, "format": "SOURCE", "language": "PYTHON"})
	require.Equal(t, 200, status)

	status, body := workspaceExport(t, server.URL, "/d/src", "SOURCE")
	require.Equal(t, 200, status)
	assert.Equal(t, source, body)

	status, body = workspaceExport(t, server.URL, "/d/src", "JUPYTER")
	require.Equal(t, 200, status)
	var nb struct {
		Cells []struct {
			CellType string   `json:"cell_type"`
			Source   []string `json:"source"`
		} `json:"cells"`
		Metadata struct {
			LanguageInfo struct {
				Name string `json:"name"`
			} `json:"language_info"`
		} `json:"metadata"`
	}
	require.NoError(t, json.Unmarshal([]byte(body), &nb))
	require.Len(t, nb.Cells, 2)
	assert.Equal(t, []string{"print(1)\n", "print(11)"}, nb.Cells[0].Source)
	assert.Equal(t, []string{"print(2)"}, nb.Cells[1].Source)
	assert.Equal(t, "code", nb.Cells[1].CellType)
	assert.Equal(t, "python", nb.Metadata.LanguageInfo.Name)

	// A notebook with only the header exports as a notebook without cells.
	status, _ = workspaceImport(t, server.URL, map[string]any{"path": "/d/empty", "content": "# Databricks notebook source\n", "format": "SOURCE", "language": "PYTHON"})
	require.Equal(t, 200, status)
	status, body = workspaceExport(t, server.URL, "/d/empty", "JUPYTER")
	require.Equal(t, 200, status)
	assert.Contains(t, body, `"cells": []`)

	const ipynb = `{"cells":[{"cell_type":"code","execution_count":null,"metadata":{},"outputs":[],"source":["print(1)\n","print(11)"]},{"cell_type":"markdown","metadata":{},"source":["# hi"]},{"cell_type":"code","execution_count":null,"metadata":{},"outputs":[],"source":["print(2)"]}],"metadata":{"language_info":{"name":"python"}},"nbformat":4,"nbformat_minor":2}`
	status, _ = workspaceImport(t, server.URL, map[string]any{"path": "/d/nb", "content": ipynb, "format": "JUPYTER"})
	require.Equal(t, 200, status)

	for _, format := range []string{"SOURCE", ""} {
		status, body = workspaceExport(t, server.URL, "/d/nb", format)
		require.Equal(t, 200, status)
		assert.Equal(t, "# Databricks notebook source\nprint(1)\nprint(11)\n\n# COMMAND ----------\n\n# MAGIC %md\n# MAGIC # hi\n\n# COMMAND ----------\n\nprint(2)", body, format)
	}

	// JUPYTER export keeps the cells and reports the language in lower case.
	status, body = workspaceExport(t, server.URL, "/d/nb", "JUPYTER")
	require.Equal(t, 200, status)
	nb.Cells = nil
	require.NoError(t, json.Unmarshal([]byte(body), &nb))
	require.Len(t, nb.Cells, 3)
	assert.Equal(t, "markdown", nb.Cells[1].CellType)
	assert.Equal(t, []string{"# hi"}, nb.Cells[1].Source)
	assert.Equal(t, "python", nb.Metadata.LanguageInfo.Name)
}

// Magic cells survive a SOURCE -> JUPYTER -> SOURCE round trip, and the
// converters accept string cell sources, CRLF line endings and a missing language.
func TestWorkspaceExportNotebookCellShapes(t *testing.T) {
	server := testserver.New(t)
	testserver.AddDefaultHandlers(server)
	mkdirs(t, server.URL, "/d")

	const source = "# Databricks notebook source\r\nprint(1)\r\n\r\n# COMMAND ----------\r\n\r\n# MAGIC %md\r\n# MAGIC # hi\r\n\r\n# COMMAND ----------\r\n\r\n# MAGIC %sql\r\n# MAGIC SELECT 1"
	status, _ := workspaceImport(t, server.URL, map[string]any{"path": "/d/src", "content": source, "format": "SOURCE", "language": "PYTHON"})
	require.Equal(t, 200, status)
	status, ipynb := workspaceExport(t, server.URL, "/d/src", "JUPYTER")
	require.Equal(t, 200, status)
	var nb struct {
		Cells []struct {
			CellType string   `json:"cell_type"`
			Source   []string `json:"source"`
		} `json:"cells"`
	}
	require.NoError(t, json.Unmarshal([]byte(ipynb), &nb))
	require.Len(t, nb.Cells, 3)
	assert.Equal(t, "code", nb.Cells[0].CellType)
	assert.Equal(t, []string{"print(1)"}, nb.Cells[0].Source)
	assert.Equal(t, "markdown", nb.Cells[1].CellType)
	assert.Equal(t, []string{"# hi"}, nb.Cells[1].Source)
	assert.Equal(t, "code", nb.Cells[2].CellType)
	assert.Equal(t, []string{"%sql\n", "SELECT 1"}, nb.Cells[2].Source)

	status, _ = workspaceImport(t, server.URL, map[string]any{"path": "/d/round", "content": ipynb, "format": "JUPYTER"})
	require.Equal(t, 200, status)
	_, body := workspaceExport(t, server.URL, "/d/round", "SOURCE")
	assert.Equal(t, "# Databricks notebook source\nprint(1)\n\n# COMMAND ----------\n\n# MAGIC %md\n# MAGIC # hi\n\n# COMMAND ----------\n\n# MAGIC %sql\n# MAGIC SELECT 1", body)

	// A string cell source and no language metadata: the real API stores it as Python.
	const stringSource = `{"cells":[{"cell_type":"code","execution_count":null,"metadata":{},"outputs":[],"source":"print(1)\nprint(2)"}],"metadata":{},"nbformat":4,"nbformat_minor":2}`
	status, _ = workspaceImport(t, server.URL, map[string]any{"path": "/d/str", "content": stringSource, "format": "JUPYTER"})
	require.Equal(t, 200, status)
	_, body = workspaceExport(t, server.URL, "/d/str", "SOURCE")
	assert.Equal(t, "# Databricks notebook source\nprint(1)\nprint(2)", body)
	assert.Equal(t, "PYTHON", getStatusBody(t, server.URL, "/d/str", false)["language"])

	// Only the first line is the header; MAGIC must be a word; HTML characters stay as they are.
	const plain = "x = 1\n# Databricks notebook source\n\n# COMMAND ----------\n\n# MAGICAL = 1 < 2"
	status, _ = workspaceImport(t, server.URL, map[string]any{"path": "/d/plain", "content": plain, "format": "SOURCE", "language": "PYTHON"})
	require.Equal(t, 200, status)
	_, body = workspaceExport(t, server.URL, "/d/plain", "SOURCE")
	assert.Equal(t, "# Databricks notebook source\n"+plain, body)
	_, body = workspaceExport(t, server.URL, "/d/plain", "JUPYTER")
	assert.Contains(t, body, `"x = 1\n"`)
	assert.Contains(t, body, `"# MAGICAL = 1 < 2"`)

	// An empty markdown line is the bare MAGIC prefix (recorded on AWS).
	const markdown = `{"cells":[{"cell_type":"markdown","metadata":{},"source":["# hi\n","\n","more"]}],"metadata":{"language_info":{"name":"python"}},"nbformat":4,"nbformat_minor":2}`
	status, _ = workspaceImport(t, server.URL, map[string]any{"path": "/d/md", "content": markdown, "format": "JUPYTER"})
	require.Equal(t, 200, status)
	_, body = workspaceExport(t, server.URL, "/d/md", "SOURCE")
	assert.Equal(t, "# Databricks notebook source\n# MAGIC %md\n# MAGIC # hi\n# MAGIC\n# MAGIC more", body)

	// HTML, DBC and R_MARKDOWN exports of a notebook are not modeled.
	for _, format := range []string{"HTML", "DBC", "R_MARKDOWN"} {
		status, _ = workspaceExport(t, server.URL, "/d/md", format)
		assert.Equal(t, 500, status, format)
	}

	// A body that is not a Jupyter notebook is not stored by a JUPYTER import.
	status, _ = workspaceImport(t, server.URL, map[string]any{"path": "/d/bad", "content": "hello", "format": "JUPYTER"})
	assert.Equal(t, 500, status)
	assert.Equal(t, 404, getStatus(t, server.URL, "/d/bad"))
}

// The real export adds the header line to a source notebook imported without one.
func TestWorkspaceExportAddsNotebookHeader(t *testing.T) {
	server := testserver.New(t)
	testserver.AddDefaultHandlers(server)
	mkdirs(t, server.URL, "/d")

	for language, header := range map[string]string{"PYTHON": "# ", "SQL": "-- ", "SCALA": "// ", "R": "# "} {
		path := "/d/" + language
		status, _ := workspaceImport(t, server.URL, map[string]any{"path": path, "content": "x = 1", "format": "SOURCE", "language": language})
		require.Equal(t, 200, status)
		_, body := workspaceExport(t, server.URL, path, "SOURCE")
		assert.Equal(t, header+"Databricks notebook source\nx = 1", body, language)
	}
}

func TestWorkspaceExportFileAsJupyterFails(t *testing.T) {
	server := testserver.New(t)
	testserver.AddDefaultHandlers(server)
	mkdirs(t, server.URL, "/d")
	require.Equal(t, 200, importFile(t, server.URL, "/d/plain.txt", "abc"))

	status, body := workspaceExport(t, server.URL, "/d/plain.txt", "JUPYTER")
	assert.Equal(t, 400, status)
	assert.Contains(t, body, "Exporting a FILE asset at /d/plain.txt in JUPYTER format is not supported.")

	status, body = workspaceExport(t, server.URL, "/d/plain.txt", "SOURCE")
	assert.Equal(t, 200, status)
	assert.Equal(t, "abc", body)
}

// Without a language, format=SOURCE (the default) means a zip archive of notebooks.
func TestWorkspaceImportSourceWithoutLanguageExpectsZip(t *testing.T) {
	server := testserver.New(t)
	testserver.AddDefaultHandlers(server)
	mkdirs(t, server.URL, "/d")

	var emptyZip bytes.Buffer
	require.NoError(t, zip.NewWriter(&emptyZip).Close())
	for _, content := range []string{"// Databricks notebook source\nprintln(1)", emptyZip.String()} {
		for _, format := range []string{"SOURCE", ""} {
			status, body := workspaceImport(t, server.URL, map[string]any{"path": "/d/nb", "content": content, "format": format})
			assert.Equal(t, 400, status, format)
			assert.Contains(t, body, "The zip archive contains no items.", format)
		}
	}
	assert.Equal(t, 404, getStatus(t, server.URL, "/d/nb"))

	// Extracting an archive of notebooks is not modeled, so the test server says so.
	var archive bytes.Buffer
	zw := zip.NewWriter(&archive)
	w, err := zw.Create("a.py")
	require.NoError(t, err)
	_, err = w.Write([]byte("# Databricks notebook source\nprint(1)"))
	require.NoError(t, err)
	require.NoError(t, zw.Close())
	status, _ := workspaceImport(t, server.URL, map[string]any{"path": "/d/nb", "content": archive.String()})
	assert.Equal(t, 500, status)
	assert.Equal(t, 404, getStatus(t, server.URL, "/d/nb"))
}

// The real workspace always has a root directory to list.
func TestWorkspaceListRoot(t *testing.T) {
	server := testserver.New(t)
	testserver.AddDefaultHandlers(server)

	status, body := doRequest(t, http.MethodGet, server.URL+"/api/2.0/workspace/list?path=/", "")
	assert.Equal(t, 200, status)
	assert.Contains(t, body, `"path": "/Users"`)
}

// A notebook import without overwrite keeps an existing notebook at its path.
func TestWorkspaceImportNotebookKeepsExistingNotebook(t *testing.T) {
	server := testserver.New(t)
	testserver.AddDefaultHandlers(server)
	mkdirs(t, server.URL, "/d")

	const old = "# Databricks notebook source\nprint(0)"
	status, _ := workspaceImport(t, server.URL, map[string]any{"path": "/d/x.py", "content": old, "format": "AUTO"})
	require.Equal(t, 200, status)

	status, body := doRequest(t, http.MethodPost, server.URL+"/api/2.0/workspace-files/import-file/d/x.py?overwrite=false", "# Databricks notebook source\nprint(1)")
	assert.Equal(t, 400, status)
	assert.Contains(t, body, "Request failed for POST /d/x.py: RESOURCE_ALREADY_EXISTS: /d/x already exists. Please pass overwrite=true to overwrite it.")

	// The messages /workspace/import returned on AWS for AUTO and SOURCE.
	status, body = workspaceImport(t, server.URL, map[string]any{"path": "/d/x.py", "content": "# Databricks notebook source\nprint(2)", "format": "AUTO"})
	assert.Equal(t, 400, status)
	assert.Contains(t, body, "RESOURCE_ALREADY_EXISTS")
	assert.Contains(t, body, "/d/x already exists. Please pass overwrite=true to overwrite it.")
	status, body = workspaceImport(t, server.URL, map[string]any{"path": "/d/x", "content": "print(2)", "format": "SOURCE", "language": "PYTHON"})
	assert.Equal(t, 400, status)
	assert.Contains(t, body, "/d/x already exists. Please pass overwrite=true to overwrite it.")

	_, body = workspaceExport(t, server.URL, "/d/x", "SOURCE")
	assert.Equal(t, old, body)

	status, _ = doRequest(t, http.MethodPost, server.URL+"/api/2.0/workspace-files/import-file/d/x.py?overwrite=true", "# Databricks notebook source\nprint(3)")
	assert.Equal(t, 200, status)
	_, body = workspaceExport(t, server.URL, "/d/x", "SOURCE")
	assert.Equal(t, "# Databricks notebook source\nprint(3)", body)
}

// A notebook upload whose source name is a file fails with the name taken, also
// without overwrite, on both import endpoints; the file is kept. These are the
// messages the real API returned on AWS.
func TestWorkspaceImportNotebookOverFileNameTaken(t *testing.T) {
	server := testserver.New(t)
	testserver.AddDefaultHandlers(server)
	mkdirs(t, server.URL, "/d")

	const notebookSource = "# Databricks notebook source\nprint(1)"
	status, body := doRequest(t, http.MethodPost, server.URL+"/api/2.0/workspace-files/import-file/d/x.py?overwrite=false", "print(0)")
	require.Equal(t, 200, status, body)

	for _, overwrite := range []string{"false", "true"} {
		status, body = doRequest(t, http.MethodPost, server.URL+"/api/2.0/workspace-files/import-file/d/x.py?overwrite="+overwrite, notebookSource)
		assert.Equal(t, 400, status)
		assert.Contains(t, body, "Request failed for POST /d/x.py: RESOURCE_ALREADY_EXISTS: Node named 'x.py' already exists")

		status, body = workspaceImport(t, server.URL, map[string]any{"path": "/d/x.py", "content": notebookSource, "format": "AUTO", "overwrite": overwrite == "true"})
		assert.Equal(t, 400, status)
		assert.Contains(t, body, "Node named 'x.py' already exists")
	}

	_, body = workspaceExport(t, server.URL, "/d/x.py", "SOURCE")
	assert.Equal(t, "print(0)", body)
	assert.Equal(t, 404, getStatus(t, server.URL, "/d/x"))

	// Any other occupied upload path, here a different extension case, is still a 409.
	status, body = doRequest(t, http.MethodPost, server.URL+"/api/2.0/workspace-files/import-file/d/y.PY?overwrite=false", "print(0)")
	require.Equal(t, 200, status, body)
	status, _ = doRequest(t, http.MethodPost, server.URL+"/api/2.0/workspace-files/import-file/d/y.PY?overwrite=false", notebookSource)
	assert.Equal(t, 409, status)
	assert.Equal(t, 404, getStatus(t, server.URL, "/d/y"))
}

// A Jupyter notebook's object info reports PYTHON, while its export uses the
// content language: language_info.name, else the Databricks metadata language,
// else Python. These pairs are what the real API returned on AWS for both
// /workspace/import with format=JUPYTER and import-file.
func TestWorkspaceJupyterNotebookLanguage(t *testing.T) {
	server := testserver.New(t)
	testserver.AddDefaultHandlers(server)
	mkdirs(t, server.URL, "/d")

	cases := []struct {
		name, metadata, header, jupyterName string
	}{
		{"kr", `"language_info":{"name":"R"}`, "# ", "r"},
		{"kscala", `"language_info":{"name":"scala"}`, "// ", "scala"},
		{"ksql", `"language_info":{"name":"sql"}`, "-- ", "sql"},
		{"kpy", `"language_info":{"name":"python"}`, "# ", "python"},
		{"dbsql", `"application/vnd.databricks.v1+notebook":{"language":"sql"},"language_info":{"name":"python"}`, "# ", "python"},
		{"dbscala", `"application/vnd.databricks.v1+notebook":{"language":"scala"}`, "// ", "scala"},
	}
	for _, tc := range cases {
		body := `{"cells":[{"cell_type":"code","execution_count":null,"metadata":{},"outputs":[],"source":["x"]}],"metadata":{` + tc.metadata + `},"nbformat":4,"nbformat_minor":2}`
		for _, route := range []string{"import", "import-file"} {
			path := "/d/" + route + "-" + tc.name
			if route == "import" {
				status, _ := workspaceImport(t, server.URL, map[string]any{"path": path, "content": body, "format": "JUPYTER"})
				require.Equal(t, 200, status, path)
			} else {
				require.Equal(t, 200, importFile(t, server.URL, path+".ipynb", body), path)
			}

			info := getStatusBody(t, server.URL, path, false)
			assert.Equal(t, "NOTEBOOK", info["object_type"], path)
			assert.Equal(t, "PYTHON", info["language"], path)

			_, source := workspaceExport(t, server.URL, path, "SOURCE")
			assert.Equal(t, tc.header+"Databricks notebook source\nx", source, path)

			_, ipynb := workspaceExport(t, server.URL, path, "JUPYTER")
			var nb struct {
				Metadata struct {
					LanguageInfo struct {
						Name string `json:"name"`
					} `json:"language_info"`
					Databricks struct {
						Language string `json:"language"`
					} `json:"application/vnd.databricks.v1+notebook"`
				} `json:"metadata"`
			}
			require.NoError(t, json.Unmarshal([]byte(ipynb), &nb), path)
			assert.Equal(t, tc.jupyterName, nb.Metadata.LanguageInfo.Name, path)
			assert.Equal(t, tc.jupyterName, nb.Metadata.Databricks.Language, path)
		}
	}
}

func TestWorkspaceDeleteMissingPathIsNotFound(t *testing.T) {
	server := testserver.New(t)
	testserver.AddDefaultHandlers(server)

	mkdirs(t, server.URL, "/a")
	code, body := doRequest(t, http.MethodPost, server.URL+"/api/2.0/workspace/delete", `{"path":"/a/missing"}`)
	assert.Equal(t, 404, code)
	assert.Contains(t, body, `"error_code": "RESOURCE_DOES_NOT_EXIST"`)
	assert.Equal(t, 404, workspaceDelete(t, server.URL, "/a/missing", true))

	// Duplicate slashes are collapsed, as in get-status.
	assert.Equal(t, 200, workspaceDelete(t, server.URL, "//a", false))
	assert.Equal(t, 404, getStatus(t, server.URL, "/a"))
}

func TestWorkspaceDeleteRecursiveKeepsSiblingsWithSamePrefix(t *testing.T) {
	server := testserver.New(t)
	testserver.AddDefaultHandlers(server)

	mkdirs(t, server.URL, "/d/dir/sub")
	mkdirs(t, server.URL, "/d/dir2")
	require.Equal(t, 200, importFile(t, server.URL, "/d/dir.txt", "content"))

	assert.Equal(t, 200, workspaceDelete(t, server.URL, "/d/dir", true))
	assert.Equal(t, 404, getStatus(t, server.URL, "/d/dir"))
	assert.Equal(t, 404, getStatus(t, server.URL, "/d/dir/sub"))
	assert.Equal(t, 200, getStatus(t, server.URL, "/d/dir2"))
	assert.Equal(t, 200, getStatus(t, server.URL, "/d/dir.txt"))
}

// Listing a file returns the file itself; the workspace filer tells a file from a
// directory by that.
func TestWorkspaceListFileReturnsTheFile(t *testing.T) {
	server := testserver.New(t)
	testserver.AddDefaultHandlers(server)

	mkdirs(t, server.URL, "/d")
	require.Equal(t, 200, importFile(t, server.URL, "/d/file.txt", "content"))

	code, body := doRequest(t, http.MethodGet, server.URL+"/api/2.0/workspace/list?path=/d/file.txt", "")
	require.Equal(t, 200, code)
	var resp struct {
		Objects []map[string]any `json:"objects"`
	}
	require.NoError(t, json.Unmarshal([]byte(body), &resp))
	require.Len(t, resp.Objects, 1)
	assert.Equal(t, "/d/file.txt", resp.Objects[0]["path"])
	assert.Equal(t, "FILE", resp.Objects[0]["object_type"])
}

func createVolume(t *testing.T, baseURL, name string) string {
	t.Helper()
	code, body := doRequest(t, http.MethodPost, baseURL+"/api/2.1/unity-catalog/volumes",
		`{"catalog_name":"main","schema_name":"default","name":"`+name+`","volume_type":"MANAGED"}`)
	require.Equal(t, 200, code, body)
	return "/Volumes/main/default/" + name
}

func TestWorkspaceObjectsHaveTimestamps(t *testing.T) {
	server := testserver.New(t)
	testserver.AddDefaultHandlers(server)

	mkdirs(t, server.URL, "/d")
	require.Equal(t, 200, importFile(t, server.URL, "/d/file.txt", "first"))
	first := getStatusBody(t, server.URL, "/d/file.txt", false)
	assert.Positive(t, first["created_at"])
	assert.Equal(t, first["created_at"], first["modified_at"])

	// Overwrite keeps created_at and moves modified_at.
	require.Equal(t, 200, importFile(t, server.URL, "/d/file.txt", "second"))
	second := getStatusBody(t, server.URL, "/d/file.txt", false)
	assert.Equal(t, first["created_at"], second["created_at"])
	assert.Greater(t, second["modified_at"], first["modified_at"])

	// Notebooks too, and the listing reports the same fields.
	require.Equal(t, 200, importFile(t, server.URL, "/d/nb.py", "# Databricks notebook source\nprint(1)"))
	code, body := doRequest(t, http.MethodGet, server.URL+"/api/2.0/workspace/list?path=/d", "")
	require.Equal(t, 200, code)
	var list struct {
		Objects []map[string]any `json:"objects"`
	}
	require.NoError(t, json.Unmarshal([]byte(body), &list))
	require.Len(t, list.Objects, 2)
	for _, object := range list.Objects {
		assert.Positive(t, object["modified_at"], object["path"])
		assert.Positive(t, object["created_at"], object["path"])
	}
}

func TestFilesListDirectoryReportsLastModified(t *testing.T) {
	server := testserver.New(t)
	testserver.AddDefaultHandlers(server)
	volume := createVolume(t, server.URL, "vol")

	code, _ := doRequest(t, http.MethodPut, server.URL+"/api/2.0/fs/files"+volume+"/file.txt", "content")
	require.Equal(t, 200, code)
	code, body := doRequest(t, http.MethodGet, server.URL+"/api/2.0/fs/directories"+volume, "")
	require.Equal(t, 200, code)
	var resp struct {
		Contents []map[string]any `json:"contents"`
	}
	require.NoError(t, json.Unmarshal([]byte(body), &resp))
	require.Len(t, resp.Contents, 1)
	assert.Positive(t, resp.Contents[0]["last_modified"])
}

// get-status reports repos_export_format for notebooks only when asked with
// return_export_info=true: JUPYTER for a notebook imported from .ipynb, SOURCE otherwise.
func TestWorkspaceGetStatusExportFormat(t *testing.T) {
	server := testserver.New(t)
	testserver.AddDefaultHandlers(server)

	mkdirs(t, server.URL, "/d")
	jupyter := `{"cells": [], "metadata": {"language_info": {"name": "python"}}, "nbformat": 4, "nbformat_minor": 2}`
	require.Equal(t, 200, importFile(t, server.URL, "/d/jupyter.ipynb", jupyter))
	require.Equal(t, 200, importFile(t, server.URL, "/d/source.py", "# Databricks notebook source\nprint(1)"))
	require.Equal(t, 200, importFile(t, server.URL, "/d/file.txt", "content"))

	exportFormat := func(path string, returnExportInfo bool) any {
		url := server.URL + "/api/2.0/workspace/get-status?path=" + path
		if returnExportInfo {
			url += "&return_export_info=true"
		}
		code, body := doRequest(t, http.MethodGet, url, "")
		require.Equal(t, 200, code)
		var info map[string]any
		require.NoError(t, json.Unmarshal([]byte(body), &info))
		return info["repos_export_format"]
	}
	assert.Equal(t, "JUPYTER", exportFormat("/d/jupyter", true))
	assert.Equal(t, "SOURCE", exportFormat("/d/source", true))
	assert.Nil(t, exportFormat("/d/file.txt", true))
	assert.Nil(t, exportFormat("/d", true))
	assert.Nil(t, exportFormat("/d/jupyter", false))
}

// In a UC Volume, a Files API upload creates the missing parent directories; in a
// volume that doesn't exist it fails.
func TestFilesUploadCreatesParentsInVolume(t *testing.T) {
	server := testserver.New(t)
	testserver.AddDefaultHandlers(server)
	volume := createVolume(t, server.URL, "vol")

	code, _ := doRequest(t, http.MethodPut, server.URL+"/api/2.0/fs/files"+volume+"/a/b/file.txt", "content")
	require.Equal(t, 200, code)
	code, _ = doRequest(t, http.MethodHead, server.URL+"/api/2.0/fs/directories"+volume+"/a/b", "")
	assert.Equal(t, 200, code)
	code, body := doRequest(t, http.MethodGet, server.URL+"/api/2.0/fs/files"+volume+"/a/b/file.txt", "")
	assert.Equal(t, 200, code)
	assert.Equal(t, "content", body)

	code, _ = doRequest(t, http.MethodPut, server.URL+"/api/2.0/fs/files/Volumes/main/default/typo/a/file.txt", "content")
	assert.Equal(t, 404, code)

	// Nor below a file: the upload fails and the file stays a file.
	code, _ = doRequest(t, http.MethodPut, server.URL+"/api/2.0/fs/files"+volume+"/f.txt", "file")
	require.Equal(t, 200, code)
	code, _ = doRequest(t, http.MethodPut, server.URL+"/api/2.0/fs/files"+volume+"/f.txt/sub/file.txt", "content")
	assert.Equal(t, 404, code)
	// So does creating a directory below it.
	code, _ = doRequest(t, http.MethodPut, server.URL+"/api/2.0/fs/directories"+volume+"/f.txt/sub", "")
	assert.Equal(t, 409, code)
	code, _ = doRequest(t, http.MethodHead, server.URL+"/api/2.0/fs/directories"+volume+"/f.txt/sub", "")
	assert.Equal(t, 404, code)
	code, body = doRequest(t, http.MethodGet, server.URL+"/api/2.0/fs/files"+volume+"/f.txt", "")
	assert.Equal(t, 200, code)
	assert.Equal(t, "file", body)

	// Nor in a volume deleted through UC.
	code, _ = doRequest(t, http.MethodDelete, server.URL+"/api/2.1/unity-catalog/volumes/main.default.vol", "")
	require.Equal(t, 200, code)
	code, _ = doRequest(t, http.MethodPut, server.URL+"/api/2.0/fs/files"+volume+"/new/file.txt", "content")
	assert.Equal(t, 404, code)
	code, _ = doRequest(t, http.MethodHead, server.URL+"/api/2.0/fs/directories/Volumes/main/default/typo", "")
	assert.Equal(t, 404, code)
}

// Every route stores and looks up a path by its clean spelling, so an object written
// with duplicate slashes is found, exported and deleted by either spelling. The paths
// go in request bodies and query strings: in a URL path the mux would redirect them.
func TestWorkspacePathsAreCleaned(t *testing.T) {
	server := testserver.New(t)
	testserver.AddDefaultHandlers(server)

	mkdirs(t, server.URL, "/a//b")
	assert.Equal(t, 200, getStatus(t, server.URL, "/a/b"))

	status, body := workspaceImport(t, server.URL, map[string]any{"path": "/a//b//f.txt", "content": "file", "format": "AUTO"})
	require.Equal(t, 200, status, body)
	status, body = workspaceImport(t, server.URL, map[string]any{"path": "/a//b//nb", "content": "print(1)", "format": "SOURCE", "language": "PYTHON"})
	require.Equal(t, 200, status, body)
	assert.Equal(t, 200, getStatus(t, server.URL, "/a/b/f.txt"))
	assert.Equal(t, 200, getStatus(t, server.URL, "/a/b/nb"))

	status, content := workspaceExport(t, server.URL, "//a/b/f.txt", "AUTO")
	assert.Equal(t, 200, status)
	assert.Equal(t, "file", content)
	status, content = workspaceExport(t, server.URL, "/a/b//nb", "SOURCE")
	assert.Equal(t, 200, status)
	assert.Contains(t, content, "print(1)")

	// A relative path, which the real API rejects, matches nothing.
	assert.Equal(t, 404, workspaceDelete(t, server.URL, "a/b/f.txt", false))
	assert.Equal(t, 200, getStatus(t, server.URL, "/a/b/f.txt"))

	assert.Equal(t, 200, workspaceDelete(t, server.URL, "/a//b//f.txt", false))
	assert.Equal(t, 200, workspaceDelete(t, server.URL, "/a/b//nb", false))
	assert.Equal(t, 200, workspaceDelete(t, server.URL, "/a//b", false))
	assert.Equal(t, 404, getStatus(t, server.URL, "/a/b"))
}

// A notebook in a Git folder reports both git_info and repos_export_format when both are asked for.
func TestWorkspaceGetStatusGitAndExportInfo(t *testing.T) {
	server := testserver.New(t)
	testserver.AddDefaultHandlers(server)

	createRepo(t, server.URL, "/Repos/me/myrepo")
	mkdirs(t, server.URL, "/Repos/me/myrepo")
	require.Equal(t, 200, importFile(t, server.URL, "/Repos/me/myrepo/nb.py", "# Databricks notebook source\nprint(1)"))

	code, body := doRequest(t, http.MethodGet, server.URL+"/api/2.0/workspace/get-status?path=/Repos/me/myrepo/nb&return_git_info=true&return_export_info=true", "")
	require.Equal(t, 200, code)
	var info map[string]any
	require.NoError(t, json.Unmarshal([]byte(body), &info))
	assert.Equal(t, "SOURCE", info["repos_export_format"])
	assert.Contains(t, info, "git_info")
}

// The real API keeps the format a notebook was imported in, whatever its bytes look like:
// an ipynb document imported with format=SOURCE is a source notebook that holds that JSON
// text (recorded on AWS).
func TestWorkspaceImportKeepsNotebookFormat(t *testing.T) {
	server := testserver.New(t)
	testserver.AddDefaultHandlers(server)
	mkdirs(t, server.URL, "/d")

	const ipynb = `{"cells":[{"cell_type":"code","execution_count":null,"metadata":{},"outputs":[],"source":["print(1)"]}],"metadata":{"language_info":{"name":"python"}},"nbformat":4,"nbformat_minor":5}`
	status, _ := workspaceImport(t, server.URL, map[string]any{"path": "/d/src", "content": ipynb, "format": "SOURCE", "language": "PYTHON"})
	require.Equal(t, 200, status)
	status, _ = workspaceImport(t, server.URL, map[string]any{"path": "/d/jup", "content": ipynb, "format": "JUPYTER"})
	require.Equal(t, 200, status)

	exportInfo := func(path string) map[string]any {
		code, body := doRequest(t, http.MethodGet, server.URL+"/api/2.0/workspace/get-status?path="+path+"&return_export_info=true", "")
		require.Equal(t, 200, code)
		var info map[string]any
		require.NoError(t, json.Unmarshal([]byte(body), &info))
		return info
	}
	assert.Equal(t, "SOURCE", exportInfo("/d/src")["repos_export_format"])
	assert.Equal(t, "JUPYTER", exportInfo("/d/jup")["repos_export_format"])

	_, body := workspaceExport(t, server.URL, "/d/src", "SOURCE")
	assert.Equal(t, "# Databricks notebook source\n"+ipynb, body)
	_, body = workspaceExport(t, server.URL, "/d/src", "JUPYTER")
	var nb struct {
		Cells []struct {
			Source []string `json:"source"`
		} `json:"cells"`
	}
	require.NoError(t, json.Unmarshal([]byte(body), &nb))
	require.Len(t, nb.Cells, 1)
	assert.Equal(t, []string{ipynb}, nb.Cells[0].Source)

	_, body = workspaceExport(t, server.URL, "/d/jup", "SOURCE")
	assert.Equal(t, "# Databricks notebook source\nprint(1)", body)
}

// A Jupyter notebook whose cell the fake can't convert fails the SOURCE export instead of
// returning the stored JSON as if it were source.
func TestWorkspaceExportUnconvertibleCellFails(t *testing.T) {
	server := testserver.New(t)
	testserver.AddDefaultHandlers(server)
	mkdirs(t, server.URL, "/d")

	const ipynb = `{"cells":[{"cell_type":"code","metadata":{},"outputs":[],"source":5}],"metadata":{"language_info":{"name":"python"}},"nbformat":4,"nbformat_minor":5}`
	status, _ := workspaceImport(t, server.URL, map[string]any{"path": "/d/bad", "content": ipynb, "format": "JUPYTER"})
	require.Equal(t, 200, status)

	status, body := workspaceExport(t, server.URL, "/d/bad", "SOURCE")
	assert.Equal(t, 500, status)
	assert.Contains(t, body, "can't convert the cells")
}

// The real API resolves a dashboard's /Users/... path (what Lakeview returns) to its
// /Workspace/Users/... object, so a delete by either spelling removes it (recorded on AWS).
func TestWorkspaceDeleteDashboardByUsersPath(t *testing.T) {
	server := testserver.New(t)
	testserver.AddDefaultHandlers(server)
	mkdirs(t, server.URL, "/Workspace/Users/me")

	code, body := doRequest(t, http.MethodPost, server.URL+"/api/2.0/lakeview/dashboards",
		`{"display_name":"dash","parent_path":"/Workspace/Users/me","serialized_dashboard":"{}"}`)
	require.Equal(t, 200, code, body)
	const alias = "/Users/me/dash.lvdash.json"
	require.Equal(t, 200, getStatus(t, server.URL, alias))

	assert.Equal(t, 200, workspaceDelete(t, server.URL, alias, false))
	assert.Equal(t, 404, getStatus(t, server.URL, alias))
	assert.Equal(t, 404, getStatus(t, server.URL, "/Workspace"+alias))
	assert.Equal(t, 404, workspaceDelete(t, server.URL, alias, false))
}

// An object at the /Users/... path itself wins over a dashboard at its /Workspace spelling,
// for delete as for get-status.
func TestWorkspaceDeleteExactPathBeforeDashboardAlias(t *testing.T) {
	server := testserver.New(t)
	testserver.AddDefaultHandlers(server)
	mkdirs(t, server.URL, "/Workspace/Users/me")
	mkdirs(t, server.URL, "/Users/me")

	code, body := doRequest(t, http.MethodPost, server.URL+"/api/2.0/lakeview/dashboards",
		`{"display_name":"dash","parent_path":"/Workspace/Users/me","serialized_dashboard":"{}"}`)
	require.Equal(t, 200, code, body)
	require.Equal(t, 200, importFile(t, server.URL, "/Users/me/dash.lvdash.json", "{}"))

	assert.Equal(t, 200, workspaceDelete(t, server.URL, "/Users/me/dash.lvdash.json", false))
	assert.Equal(t, "DASHBOARD", getStatusBody(t, server.URL, "/Workspace/Users/me/dash.lvdash.json", false)["object_type"])

	// So does a directory there, for a non-recursive delete as for a recursive one.
	for _, recursive := range []bool{false, true} {
		mkdirs(t, server.URL, "/Users/me/dash.lvdash.json")
		assert.Equal(t, 200, workspaceDelete(t, server.URL, "/Users/me/dash.lvdash.json", recursive))
		assert.Equal(t, "DASHBOARD", getStatusBody(t, server.URL, "/Workspace/Users/me/dash.lvdash.json", false)["object_type"], "recursive=%v", recursive)
	}
}

// A workspace delete of a dashboard's path, or a recursive one of its folder, deletes the
// dashboard and its publication on the real API instead of trashing it, while a dashboard in a
// sibling folder stays.
func TestWorkspaceDeleteOfDashboardDeletesIt(t *testing.T) {
	for _, tc := range []struct {
		name       string
		deletePath string
		recursive  bool
	}{
		{
			name:       "dashboard path",
			deletePath: "/Users/me/dir/dash.lvdash.json",
		},
		{
			name:       "folder",
			deletePath: "/Workspace/Users/me/dir",
			recursive:  true,
		},
		{
			name:       "folder by the path Lakeview returns",
			deletePath: "/Users/me/dir",
			recursive:  true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := testserver.New(t)
			testserver.AddDefaultHandlers(server)
			mkdirs(t, server.URL, "/Workspace/Users/me/dir")
			mkdirs(t, server.URL, "/Workspace/Users/me/dir2")
			// The fake keeps the two spellings of a folder apart, so the delete needs one here.
			mkdirs(t, server.URL, "/Users/me/dir")

			createPublished := func(parentPath string) string {
				code, body := doRequest(t, http.MethodPost, server.URL+"/api/2.0/lakeview/dashboards",
					`{"display_name":"dash","parent_path":"`+parentPath+`","serialized_dashboard":"{}"}`)
				require.Equal(t, 200, code, body)
				var dashboard struct {
					DashboardID string `json:"dashboard_id"`
				}
				require.NoError(t, json.Unmarshal([]byte(body), &dashboard))
				require.NotEmpty(t, dashboard.DashboardID)
				code, body = doRequest(t, http.MethodPost, server.URL+"/api/2.0/lakeview/dashboards/"+dashboard.DashboardID+"/published", `{}`)
				require.Equal(t, 200, code, body)
				return server.URL + "/api/2.0/lakeview/dashboards/" + dashboard.DashboardID
			}
			deleted := createPublished("/Workspace/Users/me/dir")
			sibling := createPublished("/Workspace/Users/me/dir2")

			require.Equal(t, 200, workspaceDelete(t, server.URL, tc.deletePath, tc.recursive))

			code, body := doRequest(t, http.MethodGet, deleted, "")
			assert.Equal(t, 404, code, body)
			code, body = doRequest(t, http.MethodGet, deleted+"/published", "")
			assert.Equal(t, 404, code, body)
			code, body = doRequest(t, http.MethodDelete, deleted, "")
			assert.Equal(t, 404, code, body)
			assert.Equal(t, 404, getStatus(t, server.URL, "/Workspace/Users/me/dir/dash.lvdash.json"))

			code, body = doRequest(t, http.MethodGet, sibling, "")
			require.Equal(t, 200, code, body)
			var siblingState struct {
				LifecycleState string `json:"lifecycle_state"`
			}
			require.NoError(t, json.Unmarshal([]byte(body), &siblingState))
			assert.Equal(t, "ACTIVE", siblingState.LifecycleState)
			code, body = doRequest(t, http.MethodGet, sibling+"/published", "")
			assert.Equal(t, 200, code, body)
		})
	}
}

// A repo at the /Users/... path wins over a dashboard at its /Workspace spelling, for delete as
// for get-status.
func TestWorkspaceRepoAtPathBeforeDashboardAlias(t *testing.T) {
	server := testserver.New(t)
	testserver.AddDefaultHandlers(server)
	mkdirs(t, server.URL, "/Workspace/Users/me")

	code, body := doRequest(t, http.MethodPost, server.URL+"/api/2.0/lakeview/dashboards",
		`{"display_name":"dash","parent_path":"/Workspace/Users/me","serialized_dashboard":"{}"}`)
	require.Equal(t, 200, code, body)
	var dashboard struct {
		DashboardID string `json:"dashboard_id"`
	}
	require.NoError(t, json.Unmarshal([]byte(body), &dashboard))
	require.NotEmpty(t, dashboard.DashboardID)
	const alias = "/Users/me/dash.lvdash.json"
	require.Equal(t, dashboard.DashboardID, getStatusBody(t, server.URL, alias, false)["resource_id"])
	createRepo(t, server.URL, alias)

	repoID := getStatusBody(t, server.URL, alias, false)["object_id"]
	require.NotNil(t, repoID)

	// A non-recursive delete is refused for the repo instead of removing the dashboard.
	assert.Equal(t, 400, workspaceDelete(t, server.URL, alias, false))
	assert.Equal(t, repoID, getStatusBody(t, server.URL, alias, false)["object_id"])
	assert.Equal(t, "DASHBOARD", getStatusBody(t, server.URL, "/Workspace"+alias, false)["object_type"])
	// The dashboard is not inside the repo that its other spelling names.
	assert.NotContains(t, getStatusBody(t, server.URL, "/Workspace"+alias, true), "git_info")

	// A recursive delete removes the repo and leaves the dashboard, which the alias reaches again.
	assert.Equal(t, 200, workspaceDelete(t, server.URL, alias, true))
	code, _ = doRequest(t, http.MethodGet, fmt.Sprintf("%s/api/2.0/repos/%.0f", server.URL, repoID), "")
	assert.Equal(t, 404, code)
	assert.Equal(t, dashboard.DashboardID, getStatusBody(t, server.URL, alias, false)["resource_id"])
}

// A repo created without a path has no clone paths to remove on delete.
func TestReposDeleteWithoutPathKeepsWorkspace(t *testing.T) {
	server := testserver.New(t)
	testserver.AddDefaultHandlers(server)
	mkdirs(t, server.URL, "/d")

	code, body := doRequest(t, http.MethodPost, server.URL+"/api/2.0/repos", `{"url":"https://github.com/databricks/cli","provider":"gitHub"}`)
	require.Equal(t, 200, code, body)
	var repo struct {
		ID int64 `json:"id"`
	}
	require.NoError(t, json.Unmarshal([]byte(body), &repo))
	code, _ = doRequest(t, http.MethodDelete, fmt.Sprintf("%s/api/2.0/repos/%d", server.URL, repo.ID), "")
	require.Equal(t, 200, code)
	assert.Equal(t, 200, getStatus(t, server.URL, "/d"))
}

// A repo created without a path is not at the empty path, so a recursive delete of it doesn't
// treat it as the root of every path.
func TestWorkspaceDeleteOfEmptyPathKeepsWorkspace(t *testing.T) {
	server := testserver.New(t)
	testserver.AddDefaultHandlers(server)
	mkdirs(t, server.URL, "/d")

	code, body := doRequest(t, http.MethodPost, server.URL+"/api/2.0/repos", `{"url":"https://github.com/databricks/cli","provider":"gitHub"}`)
	require.Equal(t, 200, code, body)

	assert.Equal(t, 404, workspaceDelete(t, server.URL, "", true))
	assert.Equal(t, 200, getStatus(t, server.URL, "/d"))
}

// A Git folder root holds the clone: the real API refuses a non-recursive delete of one
// and removes the repo on a recursive one (recorded on AWS).
func TestWorkspaceDeleteRepoRoot(t *testing.T) {
	server := testserver.New(t)
	testserver.AddDefaultHandlers(server)

	mkdirs(t, server.URL, "/Repos/me")
	createRepo(t, server.URL, "/Repos/me/myrepo")
	createRepo(t, server.URL, "/Repos/me/myrepo2")
	repoID := getStatusBody(t, server.URL, "/Repos/me/myrepo", false)["object_id"]
	code, body := doRequest(t, http.MethodPost, server.URL+"/api/2.0/workspace/delete", `{"path":"/Repos/me/myrepo"}`)
	assert.Equal(t, 400, code)
	assert.Contains(t, body, `"DIRECTORY_NOT_EMPTY"`)
	assert.Equal(t, 200, getStatus(t, server.URL, "/Repos/me/myrepo"))
	// So is its parent, whose only child is the Git folder.
	assert.Equal(t, 400, workspaceDelete(t, server.URL, "/Repos/me", false))

	assert.Equal(t, 200, workspaceDelete(t, server.URL, "/Repos/me/myrepo", true))
	assert.Equal(t, 404, getStatus(t, server.URL, "/Repos/me/myrepo"))
	code, _ = doRequest(t, http.MethodGet, fmt.Sprintf("%s/api/2.0/repos/%.0f", server.URL, repoID), "")
	assert.Equal(t, 404, code)
	assert.Equal(t, 404, workspaceDelete(t, server.URL, "/Repos/me/myrepo", true))
	// A directory made at the old path is no longer inside a Git folder; the sibling still is.
	mkdirs(t, server.URL, "/Repos/me/myrepo/x")
	assert.NotContains(t, getStatusBody(t, server.URL, "/Repos/me/myrepo/x", true), "git_info")
	assert.Contains(t, getStatusBody(t, server.URL, "/Repos/me/myrepo2", true), "git_info")

	// Deleting a repo through the Repos API takes what was written into it along.
	mkdirs(t, server.URL, "/Repos/me/myrepo2/x")
	require.Equal(t, 200, importFile(t, server.URL, "/Repos/me/myrepo2/x/f.txt", "content"))
	repo2ID := getStatusBody(t, server.URL, "/Repos/me/myrepo2", false)["object_id"]
	code, _ = doRequest(t, http.MethodDelete, fmt.Sprintf("%s/api/2.0/repos/%.0f", server.URL, repo2ID), "")
	require.Equal(t, 200, code)
	assert.Equal(t, 404, getStatus(t, server.URL, "/Repos/me/myrepo2/x"))
	assert.Equal(t, 404, getStatus(t, server.URL, "/Repos/me/myrepo2/x/f.txt"))
}

// A recursive delete of a directory takes the Git folders under it along: the path is no
// longer a Git folder and the repo is gone from the Repos API.
func TestWorkspaceDeleteRecursiveRemovesNestedRepo(t *testing.T) {
	server := testserver.New(t)
	testserver.AddDefaultHandlers(server)
	mkdirs(t, server.URL, "/Repos/me")
	createRepo(t, server.URL, "/Repos/me/myrepo")
	repoID := getStatusBody(t, server.URL, "/Repos/me/myrepo", false)["object_id"]
	mkdirs(t, server.URL, "/Repos/me/myrepo/x")
	require.Equal(t, 200, importFile(t, server.URL, "/Repos/me/myrepo/x/f.txt", "content"))

	assert.Equal(t, 200, workspaceDelete(t, server.URL, "/Repos/me", true))
	assert.Equal(t, 404, getStatus(t, server.URL, "/Repos/me/myrepo"))
	assert.Equal(t, 404, getStatus(t, server.URL, "/Repos/me/myrepo/x/f.txt"))
	code, _ := doRequest(t, http.MethodGet, fmt.Sprintf("%s/api/2.0/repos/%.0f", server.URL, repoID), "")
	assert.Equal(t, 404, code)
}

// A recursive delete of a parent folder takes a Git folder below it that was created under the
// other /Workspace spelling, since get-status finds the Git folder under both.
func TestWorkspaceDeleteRecursiveRemovesNestedRepoUnderOtherSpelling(t *testing.T) {
	for _, tc := range []struct {
		repo   string
		mkdir  string
		parent string
	}{
		{
			repo:   "/Repos/me/repo",
			mkdir:  "/Workspace/Repos/me/x",
			parent: "/Workspace/Repos/me",
		},
		{
			repo:   "/Workspace/Repos/me/repo",
			mkdir:  "/Repos/me/x",
			parent: "/Repos/me",
		},
	} {
		t.Run(tc.repo, func(t *testing.T) {
			server := testserver.New(t)
			testserver.AddDefaultHandlers(server)
			createRepo(t, server.URL, tc.repo)
			mkdirs(t, server.URL, tc.mkdir)

			assert.Equal(t, 200, workspaceDelete(t, server.URL, tc.parent, true))
			assert.Equal(t, 404, getStatus(t, server.URL, tc.parent))
			assert.Equal(t, 404, getStatus(t, server.URL, tc.parent+"/repo"))
			assert.Equal(t, 404, getStatus(t, server.URL, tc.repo))
		})
	}
}

// Deleting a volume through UC takes its directories with it: the Files API answers every
// write below it, at the root or in a directory created before, with the volume's 404
// (recorded on AWS).
func TestFilesUploadUnderDeletedVolumeFails(t *testing.T) {
	server := testserver.New(t)
	testserver.AddDefaultHandlers(server)
	volume := createVolume(t, server.URL, "vol")

	code, _ := doRequest(t, http.MethodPut, server.URL+"/api/2.0/fs/files"+volume+"/a/b/file.txt", "content")
	require.Equal(t, 200, code)
	// A mkdir also creates the volume's ancestors, so /Volumes/main/default stays after the delete.
	code, _ = doRequest(t, http.MethodPut, server.URL+"/api/2.0/fs/directories"+volume+"/d", "")
	require.Equal(t, 200, code)
	code, _ = doRequest(t, http.MethodDelete, server.URL+"/api/2.1/unity-catalog/volumes/main.default.vol", "")
	require.Equal(t, 200, code)

	for _, request := range []struct {
		method string
		path   string
	}{
		{
			method: http.MethodPut,
			path:   "/api/2.0/fs/files" + volume + "/root.txt",
		},
		{
			method: http.MethodPut,
			path:   "/api/2.0/fs/files" + volume + "/a/b/other.txt",
		},
		{
			method: http.MethodPut,
			path:   "/api/2.0/fs/directories" + volume + "/a/c",
		},
	} {
		code, body := doRequest(t, request.method, server.URL+request.path, "content")
		assert.Equal(t, 404, code, request.path)
		assert.JSONEq(t, `{"error_code":"NOT_FOUND","message":"Volume 'main.default.vol' does not exist."}`, body, request.path)
	}
	for _, p := range []string{"/api/2.0/fs/directories" + volume, "/api/2.0/fs/directories" + volume + "/a/b"} {
		code, _ = doRequest(t, http.MethodHead, server.URL+p, "")
		assert.Equal(t, 404, code, p)
	}
	code, _ = doRequest(t, http.MethodGet, server.URL+"/api/2.0/fs/files"+volume+"/a/b/file.txt", "")
	assert.Equal(t, 404, code)

	// Nor a file at the volume root's own path.
	code, _ = doRequest(t, http.MethodPut, server.URL+"/api/2.0/fs/files"+volume, "content")
	assert.Equal(t, 404, code)
}

// A forced schema or catalog delete drops its volumes the same way.
func TestFilesUploadUnderCascadeDeletedVolumeFails(t *testing.T) {
	for _, deletePath := range []string{
		"/api/2.1/unity-catalog/schemas/cat.sch?force=true",
		"/api/2.1/unity-catalog/catalogs/cat?force=true",
	} {
		server := testserver.New(t)
		testserver.AddDefaultHandlers(server)
		createCatalogSchemaVolume(t, server.URL)
		const volume = "/Volumes/cat/sch/vol"
		code, _ := doRequest(t, http.MethodPut, server.URL+"/api/2.0/fs/files"+volume+"/a/file.txt", "content")
		require.Equal(t, 200, code)

		code, body := doRequest(t, http.MethodDelete, server.URL+deletePath, "")
		require.Equal(t, 200, code, body)
		code, _ = doRequest(t, http.MethodPut, server.URL+"/api/2.0/fs/files"+volume+"/a/other.txt", "content")
		assert.Equal(t, 404, code, deletePath)
	}
}

// A volume renamed itself, or through its schema or catalog, keeps its files, under the new
// path only.
func TestFilesFollowRenamedVolume(t *testing.T) {
	for _, tc := range []struct {
		name      string
		renameURL string
		newName   string
		newRoot   string
	}{
		{
			name:      "volume",
			newName:   "vol2",
			renameURL: "/api/2.1/unity-catalog/volumes/cat.sch.vol",
			newRoot:   "/Volumes/cat/sch/vol2",
		},
		{
			name:      "schema",
			newName:   "sch2",
			renameURL: "/api/2.1/unity-catalog/schemas/cat.sch",
			newRoot:   "/Volumes/cat/sch2/vol",
		},
		{
			name:      "catalog",
			newName:   "cat2",
			renameURL: "/api/2.1/unity-catalog/catalogs/cat",
			newRoot:   "/Volumes/cat2/sch/vol",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := testserver.New(t)
			testserver.AddDefaultHandlers(server)
			createCatalogSchemaVolume(t, server.URL)
			const oldRoot = "/Volumes/cat/sch/vol"
			code, _ := doRequest(t, http.MethodPut, server.URL+"/api/2.0/fs/files"+oldRoot+"/a/file.txt", "content")
			require.Equal(t, 200, code)

			code, body := doRequest(t, http.MethodPatch, server.URL+tc.renameURL, `{"new_name":"`+tc.newName+`"}`)
			require.Equal(t, 200, code, body)

			code, body = doRequest(t, http.MethodGet, server.URL+"/api/2.0/fs/files"+tc.newRoot+"/a/file.txt", "")
			assert.Equal(t, 200, code)
			assert.Equal(t, "content", body)
			code, _ = doRequest(t, http.MethodPut, server.URL+"/api/2.0/fs/directories"+tc.newRoot+"/a/sub", "")
			assert.Equal(t, 200, code)
			code, _ = doRequest(t, http.MethodGet, server.URL+"/api/2.0/fs/files"+oldRoot+"/a/file.txt", "")
			assert.Equal(t, 404, code)
			code, _ = doRequest(t, http.MethodPut, server.URL+"/api/2.0/fs/files"+oldRoot+"/b.txt", "content")
			assert.Equal(t, 404, code)
		})
	}
}

// createCatalogSchemaVolume creates managed volume cat.sch.vol, with its catalog and schema.
func createCatalogSchemaVolume(t *testing.T, baseURL string) {
	t.Helper()
	for _, create := range []struct {
		path string
		body string
	}{
		{
			path: "/api/2.1/unity-catalog/catalogs",
			body: `{"name":"cat"}`,
		},
		{
			path: "/api/2.1/unity-catalog/schemas",
			body: `{"catalog_name":"cat","name":"sch"}`,
		},
		{
			path: "/api/2.1/unity-catalog/volumes",
			body: `{"catalog_name":"cat","schema_name":"sch","name":"vol","volume_type":"MANAGED"}`,
		},
	} {
		code, body := doRequest(t, http.MethodPost, baseURL+create.path, create.body)
		require.Equal(t, 200, code, body)
	}
}
