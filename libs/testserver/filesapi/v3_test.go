package filesapi_test

import (
	"encoding/json"
	"net/http"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// These tests call the Files API 3.0 host over HTTP directly, without the SDK,
// so that they can send what the SDK doesn't, such as a request without
// credentials or a bad part_number. engine_test.go drives the host through the
// SDK.

// newFiles3Client returns a client of a workspace that lists Files API 3.0,
// which the fake doesn't by default, with the file downloadDir/f, and the URL
// of the 3.0 host.
func newFiles3Client(t *testing.T) (multipartClient, string) {
	c := newStorageClient(t)
	status, _, out := c.do("POST", c.url+"/__testserver/files/endpoints", []byte(`{"endpoints": ["FILES_API_3.0"]}`))
	require.Equal(t, http.StatusOK, status, string(out))

	status, _, out = c.do("GET", c.url+"/api/2.0/fs/endpoints", nil)
	require.Equal(t, http.StatusOK, status, string(out))
	var resp struct {
		Endpoints []struct {
			API        string `json:"api"`
			APIVersion string `json:"api_version"`
			Scheme     string `json:"scheme"`
			Hostname   string `json:"hostname"`
		} `json:"endpoints"`
	}
	require.NoError(t, json.Unmarshal(out, &resp))
	require.Len(t, resp.Endpoints, 1, string(out))
	e := resp.Endpoints[0]
	require.Equal(t, "FILES_API", e.API)
	require.Equal(t, "3.0", e.APIVersion)
	files3 := e.Scheme + "://" + e.Hostname
	require.NotEqual(t, c.url, files3, "Files API 3.0 is on a host of its own")
	return c, files3
}

// files3Initiate opens a multipart upload of path on the 3.0 host and returns
// its upload_id.
func files3Initiate(t *testing.T, c multipartClient, url string) string {
	status, _, out := c.do("POST", url+"?action=initiate-upload", nil)
	require.Equal(t, http.StatusOK, status, string(out))
	var initiated struct {
		UploadID string `json:"upload_id"`
	}
	require.NoError(t, json.Unmarshal(out, &initiated))
	require.NotEmpty(t, initiated.UploadID)
	return initiated.UploadID
}

// The 3.0 host serves only /api/3.0/fs/files, and only with credentials.
func TestFiles3ServesOnlyFilesAPIWithCredentials(t *testing.T) {
	c, files3 := newFiles3Client(t)

	status, _, body := c.do("GET", files3+"/api/3.0/fs/files"+downloadDir+"/f", nil)
	assert.Equal(t, http.StatusOK, status)
	assert.Equal(t, "hello", string(body))

	for _, path := range []string{"/api/2.0/fs/files" + downloadDir + "/f", "/api/3.0/fs/directories" + downloadDir, "/api/2.0/fs/endpoints"} {
		status, _, body = c.do("GET", files3+path, nil)
		assert.Equal(t, http.StatusNotFound, status, path)
		assert.Equal(t, "ENDPOINT_NOT_FOUND", errorCode(t, body), path)
	}

	for _, method := range []string{"GET", "HEAD", "PUT", "POST"} {
		status, _, _ = c.send(method, files3+"/api/3.0/fs/files"+downloadDir+"/f?action=initiate-upload", http.Header{}, nil)
		assert.Equal(t, http.StatusUnauthorized, status, method)
	}
	status, _, body = c.send("GET", files3+"/api/3.0/fs/files"+downloadDir+"/f", http.Header{}, nil)
	assert.Equal(t, http.StatusUnauthorized, status)
	assert.Equal(t, "UNAUTHENTICATED", errorCode(t, body))
}

// A single-shot PUT writes the file, refuses an existing one without
// overwrite, and replaces it with overwrite=true.
func TestFiles3SingleShotUpload(t *testing.T) {
	c, files3 := newFiles3Client(t)
	url := files3 + "/api/3.0/fs/files" + downloadDir + "/single"

	status, _, out := c.do("PUT", url+"?overwrite=false", []byte("one"))
	require.Equal(t, http.StatusOK, status, string(out))
	status, _, out = c.do("PUT", url+"?overwrite=false", []byte("two"))
	assert.Equal(t, http.StatusConflict, status)
	assert.Equal(t, "ALREADY_EXISTS", errorCode(t, out))
	status, _, out = c.do("PUT", url+"?overwrite=true", []byte("two"))
	require.Equal(t, http.StatusOK, status, string(out))

	_, _, out = c.do("GET", c.url+"/api/2.0/fs/files"+downloadDir+"/single", nil)
	assert.Equal(t, "two", string(out), "the file reads back through Files API 2.0")
}

// A multipart upload names its session by upload_id, sends its parts to the
// file's own path with part_number, and commits them with complete-upload.
func TestFiles3MultipartUpload(t *testing.T) {
	c, files3 := newFiles3Client(t)
	url := files3 + "/api/3.0/fs/files" + downloadDir + "/multi"
	uploadID := files3Initiate(t, c, url)

	status, _, _ := c.do("PUT", files3+"/api/3.0/fs/files"+downloadDir+"/other?upload_id="+uploadID+"&part_number=1", []byte("x"))
	assert.Equal(t, http.StatusNotFound, status, "the session is another file's")

	part1 := make([]byte, 5<<20)
	status, header1, out := c.do("PUT", url+"?upload_id="+uploadID+"&part_number=1", part1)
	require.Equal(t, http.StatusOK, status, string(out))
	status, header2, out := c.do("PUT", url+"?upload_id="+uploadID+"&part_number=2", []byte("tail"))
	require.Equal(t, http.StatusOK, status, string(out))
	require.NotEmpty(t, header1.Get("ETag"))

	complete, err := json.Marshal(map[string]any{"parts": []map[string]any{
		{"part_number": 1, "etag": header1.Get("ETag")},
		{"part_number": 2, "etag": header2.Get("ETag")},
	}})
	require.NoError(t, err)
	status, _, out = c.do("POST", url+"?action=complete-upload&upload_id="+uploadID, complete)
	require.Equal(t, http.StatusOK, status, string(out))

	_, _, out = c.do("GET", c.url+"/api/2.0/fs/files"+downloadDir+"/multi", nil)
	assert.Equal(t, slices.Concat(part1, []byte("tail")), out)

	status, _, _ = c.do("POST", url+"?action=complete-upload&upload_id="+uploadID, complete)
	assert.Equal(t, http.StatusNotFound, status, "a completed session is gone")
}

// abort-upload drops the session and writes nothing.
func TestFiles3AbortUpload(t *testing.T) {
	c, files3 := newFiles3Client(t)
	url := files3 + "/api/3.0/fs/files" + downloadDir + "/aborted"
	uploadID := files3Initiate(t, c, url)

	status, _, out := c.do("PUT", url+"?upload_id="+uploadID+"&part_number=1", []byte("x"))
	require.Equal(t, http.StatusOK, status, string(out))
	status, _, out = c.do("POST", url+"?action=abort-upload&upload_id="+uploadID, nil)
	require.Equal(t, http.StatusOK, status, string(out))

	status, _, _ = c.do("PUT", url+"?upload_id="+uploadID+"&part_number=2", []byte("x"))
	assert.Equal(t, http.StatusNotFound, status, "an aborted session is gone")
	status, _, _ = c.do("HEAD", url, nil)
	assert.Equal(t, http.StatusNotFound, status, "nothing was written")
}

// GET and HEAD answer as Files API 2.0 does: a Range gets a 206, and a stale
// If-Unmodified-Since a 412.
func TestFiles3Download(t *testing.T) {
	c, files3 := newFiles3Client(t)
	url := files3 + "/api/3.0/fs/files" + downloadDir + "/f"

	status, header, _ := c.do("HEAD", url, nil)
	require.Equal(t, http.StatusOK, status)
	assert.Equal(t, "5", header.Get("Content-Length"))
	lastModified := header.Get("Last-Modified")
	require.NotEmpty(t, lastModified)

	status, header, body := c.send("GET", url, http.Header{
		"Authorization":       {"Bearer testtoken"},
		"Range":               {"bytes=1-3"},
		"If-Unmodified-Since": {lastModified},
	}, nil)
	assert.Equal(t, http.StatusPartialContent, status)
	assert.Equal(t, "bytes 1-3/5", header.Get("Content-Range"))
	assert.Equal(t, "ell", string(body))

	c.put(downloadDir+"/f", []byte("changed"))
	status, _, _ = c.send("GET", url, http.Header{
		"Authorization":       {"Bearer testtoken"},
		"Range":               {"bytes=1-"},
		"If-Unmodified-Since": {lastModified},
	}, nil)
	assert.Equal(t, http.StatusPreconditionFailed, status, "the file changed since")

	status, _, body = c.do("GET", files3+"/api/3.0/fs/files"+downloadDir+"/missing", nil)
	assert.Equal(t, http.StatusNotFound, status)
	assert.Equal(t, "NOT_FOUND", errorCode(t, body))
}

// A 3.0 upload_id is not a 2.0 session_token, and the reverse: a client that
// mixes the two protocols' sessions fails, as on a workspace.
func TestFiles3SessionsAreNotFiles2Sessions(t *testing.T) {
	c, files3 := newFiles3Client(t)
	path := downloadDir + "/mixed"
	uploadID := files3Initiate(t, c, files3+"/api/3.0/fs/files"+path)

	status, out := c.action(path, "action=complete-upload&session_token="+uploadID, []byte(`{"parts": []}`))
	assert.Equal(t, http.StatusNotFound, status, "a 3.0 session on the 2.0 route: %s", out)
	status, out = c.action(path, "action=abort-upload&session_token="+uploadID, nil)
	assert.Equal(t, http.StatusNotFound, status, "a 3.0 session on the 2.0 route: %s", out)

	status, out = c.action(path, "action=initiate-upload&overwrite=false", nil)
	require.Equal(t, http.StatusOK, status, string(out))
	var initiated struct {
		MultipartUpload struct {
			SessionToken string `json:"session_token"`
		} `json:"multipart_upload"`
	}
	require.NoError(t, json.Unmarshal(out, &initiated))
	status, _, out = c.do("PUT", files3+"/api/3.0/fs/files"+path+"?upload_id="+initiated.MultipartUpload.SessionToken+"&part_number=1", []byte("x"))
	assert.Equal(t, http.StatusNotFound, status, "a 2.0 session on the 3.0 route: %s", out)
	assert.Equal(t, "NOT_FOUND", errorCode(t, out))
}

// A part with no valid part_number is refused with a Files API error.
func TestFiles3PartNumber(t *testing.T) {
	c, files3 := newFiles3Client(t)
	url := files3 + "/api/3.0/fs/files" + downloadDir + "/parts"
	uploadID := files3Initiate(t, c, url)

	for _, n := range []string{"", "0", "x", "10001"} {
		status, _, out := c.do("PUT", url+"?upload_id="+uploadID+"&part_number="+n, []byte("x"))
		assert.Equal(t, http.StatusBadRequest, status, "part_number=%q", n)
		assert.Equal(t, "INVALID_PARAMETER_VALUE", errorCode(t, out), "part_number=%q", n)
	}
}
