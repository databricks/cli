package filesapi_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/databricks/cli/libs/testserver"
	"github.com/databricks/cli/libs/testserver/filesapi"
	"github.com/databricks/databricks-sdk-go/service/catalog"
	"github.com/databricks/databricks-sdk-go/service/workspace"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// multipartClient sends Files API requests to a fake server as one workspace.
type multipartClient struct {
	t   *testing.T
	url string
}

func newMultipartClient(t *testing.T) multipartClient {
	server := testserver.New(t)
	testserver.AddDefaultHandlers(server)
	return multipartClient{t: t, url: server.URL}
}

func (c multipartClient) do(method, url string, body []byte) (int, http.Header, []byte) {
	return c.send(method, url, http.Header{"Authorization": {"Bearer testtoken"}}, body)
}

func (c multipartClient) send(method, url string, header http.Header, body []byte) (int, http.Header, []byte) {
	req, err := http.NewRequestWithContext(c.t.Context(), method, url, bytes.NewReader(body))
	require.NoError(c.t, err)
	req.Header = header
	resp, err := http.DefaultClient.Do(req)
	require.NoError(c.t, err)
	defer resp.Body.Close()
	out, err := io.ReadAll(resp.Body)
	require.NoError(c.t, err)
	return resp.StatusCode, resp.Header, out
}

func (c multipartClient) action(path, query string, body []byte) (int, []byte) {
	status, _, out := c.do("POST", c.url+"/api/2.0/fs/files"+path+"?"+query, body)
	return status, out
}

// upload opens a session for path and sends one part, returning the session
// token and the part's ETag.
// partURL opens an upload of path and mints the URL of its first part.
func (c multipartClient) partURL(path string) (string, string) {
	status, out := c.action(path, "action=initiate-upload&overwrite=false", nil)
	require.Equal(c.t, http.StatusOK, status, string(out))
	var initiated struct {
		MultipartUpload struct {
			SessionToken string `json:"session_token"`
		} `json:"multipart_upload"`
	}
	require.NoError(c.t, json.Unmarshal(out, &initiated))
	token := initiated.MultipartUpload.SessionToken

	req, _ := json.Marshal(map[string]any{"path": path, "session_token": token, "start_part_number": 1, "count": 1})
	status, _, out = c.do("POST", c.url+"/api/2.0/fs/create-upload-part-urls", req)
	require.Equal(c.t, http.StatusOK, status, string(out))
	var urls struct {
		UploadPartURLs []struct {
			URL string `json:"url"`
		} `json:"upload_part_urls"`
	}
	require.NoError(c.t, json.Unmarshal(out, &urls))
	require.Len(c.t, urls.UploadPartURLs, 1)
	return token, urls.UploadPartURLs[0].URL
}

// upload opens an upload of path and sends part as its first part.
func (c multipartClient) upload(path string, part []byte) (string, string) {
	token, partURL := c.partURL(path)
	// As with a presigned URL, the part is sent without credentials.
	status, respHeader, out := c.send("PUT", partURL, http.Header{}, part)
	require.Equal(c.t, http.StatusOK, status, string(out))
	return token, respHeader.Get("ETag")
}

func completeBody(etag string) []byte {
	b, _ := json.Marshal(map[string]any{"parts": []map[string]any{{"part_number": 1, "etag": etag}}})
	return b
}

func TestMultipartUploadRejectsUnknownParts(t *testing.T) {
	c := newMultipartClient(t)
	token, _ := c.upload("/hello.txt", []byte("hello"))

	status, out := c.action("/hello.txt", "action=complete-upload&upload_type=multipart&session_token="+token, completeBody(`"wrong"`))
	assert.Equal(t, http.StatusBadRequest, status, string(out))
	status, _ = c.action("/other.txt", "action=complete-upload&upload_type=multipart&session_token="+token, completeBody(`"wrong"`))
	assert.Equal(t, http.StatusNotFound, status)
}

func TestMultipartUploadOntoExistingFile(t *testing.T) {
	c := newMultipartClient(t)
	status, _, _ := c.do("PUT", c.url+"/api/2.0/fs/files/hello.txt", []byte("existing"))
	require.Equal(t, http.StatusOK, status)
	token, etag := c.upload("/hello.txt", []byte("hello"))

	status, out := c.action("/hello.txt", "action=complete-upload&upload_type=multipart&session_token="+token, completeBody(etag))
	assert.Equal(t, http.StatusConflict, status, string(out))

	// The session stays open, so the caller can abort it.
	status, out = c.action("/hello.txt", "action=abort-upload&upload_type=multipart&session_token="+token, nil)
	assert.Equal(t, http.StatusOK, status, string(out))
	_, _, out = c.do("GET", c.url+"/api/2.0/fs/files/hello.txt", nil)
	assert.Equal(t, "existing", string(out))
}

func TestMultipartUploadRejectsUnknownPartURL(t *testing.T) {
	c := newMultipartClient(t)
	// A real part URL, with a key that names no workspace.
	_, partURL := c.partURL("/hello.txt")
	unknown := strings.Replace(partURL, "/w1/", "/w9/", 1)
	status, _, _ := c.send("PUT", unknown, http.Header{}, []byte("hello"))
	assert.Equal(t, http.StatusForbidden, status)
}

// An upload path that leaves its volume creates nothing outside it. It is called on the
// fake directly: in a URL the mux would clean the ".." away before the handler.
func TestFilesUploadOutsideVolumeCreatesNothing(t *testing.T) {
	w := testserver.NewFakeWorkspace("http://localhost", "token")
	w.Volumes["main.default.vol"] = catalog.VolumeInfo{CatalogName: "main", SchemaName: "default", Name: "vol"}
	w.WorkspaceMkdirs(workspace.Mkdirs{Path: "/Volumes/main/default/vol"})

	resp := filesapi.FilesUpload(w, "/Volumes/main/default/vol/../other/dir/file.txt", []byte("content"), false)
	assert.Equal(t, 404, resp.StatusCode)
	assert.False(t, w.DirectoryExists("/Volumes/main/default/other"))
	assert.False(t, w.DirectoryExists("/Volumes/main/default/other/dir"))
}
