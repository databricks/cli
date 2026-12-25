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
	// The abort closed it.
	status, out = c.action("/hello.txt", "action=abort-upload&upload_type=multipart&session_token="+token, nil)
	assert.Equal(t, http.StatusNotFound, status, string(out))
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

// partURLs asks for the URL of part 1 of the session token, naming the file as
// bodyPath, and returns it.
func (c multipartClient) partURLs(bodyPath, token string) string {
	req, _ := json.Marshal(map[string]any{"path": bodyPath, "session_token": token, "start_part_number": 1, "count": 1})
	status, _, out := c.do("POST", c.url+"/api/2.0/fs/create-upload-part-urls", req)
	require.Equal(c.t, http.StatusOK, status, string(out))
	var urls struct {
		UploadPartURLs []struct {
			URL string `json:"url"`
		} `json:"upload_part_urls"`
	}
	require.NoError(c.t, json.Unmarshal(out, &urls))
	require.Len(c.t, urls.UploadPartURLs, 1)
	return urls.UploadPartURLs[0].URL
}

// createVolume creates managed volume main.default.<name>, with its schema, and returns its path.
func (c multipartClient) createVolume(name string) string {
	status, _, out := c.do("POST", c.url+"/api/2.1/unity-catalog/schemas", []byte(`{"catalog_name":"main","name":"default"}`))
	require.Equal(c.t, http.StatusOK, status, string(out))
	status, _, out = c.do("POST", c.url+"/api/2.1/unity-catalog/volumes", []byte(`{"catalog_name":"main","schema_name":"default","name":"`+name+`","volume_type":"MANAGED"}`))
	require.Equal(c.t, http.StatusOK, status, string(out))
	return "/Volumes/main/default/" + name
}

// A complete into a UC Volume creates the missing parent directories, as a
// single PUT does.
func TestMultipartUploadCreatesVolumeParents(t *testing.T) {
	c := newMultipartClient(t)
	volume := c.createVolume("vol")
	token, etag := c.upload(volume+"/new/dir/f", []byte("data"))

	status, out := c.action(volume+"/new/dir/f", "action=complete-upload&session_token="+token, completeBody(etag))
	require.Equal(t, http.StatusOK, status, string(out))
	for _, dir := range []string{volume + "/new", volume + "/new/dir"} {
		status, _, _ = c.do("HEAD", c.url+"/api/2.0/fs/directories"+dir, nil)
		assert.Equal(t, http.StatusOK, status, dir)
	}
	_, _, out = c.do("GET", c.url+"/api/2.0/fs/files"+volume+"/new/dir/f", nil)
	assert.Equal(t, "data", string(out))
}

// The path in a create-upload-part-urls body is cleaned like every other Files
// path, so an unclean spelling names the session's file.
func TestMultipartUploadPartURLsOfUncleanPath(t *testing.T) {
	c := newMultipartClient(t)
	status, _, out := c.do("PUT", c.url+"/api/2.0/fs/directories/a", nil)
	require.Equal(t, http.StatusOK, status, string(out))
	status, out = c.action("/a/f", "action=initiate-upload&overwrite=false", nil)
	require.Equal(t, http.StatusOK, status, string(out))
	var initiated struct {
		MultipartUpload struct {
			SessionToken string `json:"session_token"`
		} `json:"multipart_upload"`
	}
	require.NoError(t, json.Unmarshal(out, &initiated))
	token := initiated.MultipartUpload.SessionToken

	partURL := c.partURLs("/a//./f", token)
	status, header, out := c.send("PUT", partURL, http.Header{}, []byte("data"))
	require.Equal(t, http.StatusOK, status, string(out))
	status, out = c.action("/a/f", "action=complete-upload&session_token="+token, completeBody(header.Get("ETag")))
	require.Equal(t, http.StatusOK, status, string(out))
	_, _, out = c.do("GET", c.url+"/api/2.0/fs/files/a/f", nil)
	assert.Equal(t, "data", string(out))
}

// A multipart upload into a missing Volume gets the same answer as a single PUT,
// and creates nothing:
//   - a deleted Volume, at its root's own path or inside it: the Volume's 404.
//     The schema directory stays after the delete (a mkdir in the Volume created
//     it), so without the Volume check a complete at the root's path would store
//     a file there;
//   - a Volume never created: the Volume's 404;
//   - a Volume root made with a Files API mkdir but not registered in UC: the
//     missing parent's 404, since only a registered Volume gets its parents
//     created.
func TestMultipartUploadIntoMissingVolume(t *testing.T) {
	c := newMultipartClient(t)
	deleted := c.createVolume("vol")
	status, _, out := c.do("PUT", c.url+"/api/2.0/fs/directories"+deleted+"/d", nil)
	require.Equal(t, http.StatusOK, status, string(out))
	status, _, out = c.do("DELETE", c.url+"/api/2.1/unity-catalog/volumes/main.default.vol", nil)
	require.Equal(t, http.StatusOK, status, string(out))
	unregistered := "/Volumes/main/default/raw"
	status, _, out = c.do("PUT", c.url+"/api/2.0/fs/directories"+unregistered, nil)
	require.Equal(t, http.StatusOK, status, string(out))

	for _, path := range []string{
		deleted,
		deleted + "/d/f",
		"/Volumes/main/default/never/new/f",
		unregistered + "/new/f",
	} {
		putStatus, _, putBody := c.do("PUT", c.url+"/api/2.0/fs/files"+path, []byte("data"))
		assert.Equal(t, http.StatusNotFound, putStatus, path)

		token, etag := c.upload(path, []byte("data"))
		status, out := c.action(path, "action=complete-upload&session_token="+token, completeBody(etag))
		assert.Equal(t, putStatus, status, path)
		assert.JSONEq(t, string(putBody), string(out), path)
	}
	status, _, _ = c.do("HEAD", c.url+"/api/2.0/fs/files"+deleted, nil)
	assert.Equal(t, http.StatusNotFound, status, "nothing is stored at the Volume's root path")
	for _, dir := range []string{"/Volumes/main/default/never", "/Volumes/main/default/never/new", unregistered + "/new"} {
		status, _, _ = c.do("HEAD", c.url+"/api/2.0/fs/directories"+dir, nil)
		assert.Equal(t, http.StatusNotFound, status, dir)
	}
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
