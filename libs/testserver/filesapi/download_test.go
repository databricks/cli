package filesapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/databricks/sdk-go/auth"
	files "github.com/databricks/sdk-go/files/v2"
	"github.com/databricks/sdk-go/options/client"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const downloadDir = "/Volumes/c/s/v"

// newDownloadClient starts a fake server with a volume directory.
func newDownloadClient(t *testing.T) multipartClient {
	c := newMultipartClient(t)
	status, _, out := c.do("PUT", c.url+"/api/2.0/fs/directories"+downloadDir, nil)
	require.Equal(t, http.StatusOK, status, string(out))
	return c
}

func (c multipartClient) put(path string, data []byte) {
	status, _, out := c.do("PUT", c.url+"/api/2.0/fs/files"+path+"?overwrite=true", data)
	require.Equal(c.t, http.StatusOK, status, string(out))
}

// downloadURL mints a presigned download URL for path.
func (c multipartClient) downloadURL(path string) string {
	status, _, out := c.do("POST", c.url+"/api/2.0/fs/create-download-url?path="+url.QueryEscape(path)+"&expire_time="+url.QueryEscape(time.Now().Add(time.Hour).UTC().Format(time.RFC3339)), nil)
	require.Equal(c.t, http.StatusOK, status, string(out))
	var resp struct {
		URL string `json:"url"`
	}
	require.NoError(c.t, json.Unmarshal(out, &resp))
	return resp.URL
}

func errorCode(t *testing.T, body []byte) string {
	var resp struct {
		ErrorCode string `json:"error_code"`
	}
	require.NoError(t, json.Unmarshal(body, &resp), string(body))
	return resp.ErrorCode
}

func TestFilesDownloadRangesAndPreconditions(t *testing.T) {
	c := newDownloadClient(t)
	path := downloadDir + "/a b.txt"
	c.put(path, []byte("0123456789"))

	// The presigned URL carries no credentials, like the workspace's own path.
	for name, get := range map[string]func(http.Header) (int, http.Header, []byte){
		"presigned": func(h http.Header) (int, http.Header, []byte) { return c.send("GET", c.downloadURL(path), h, nil) },
		"workspace": func(h http.Header) (int, http.Header, []byte) {
			h.Set("Authorization", "Bearer testtoken")
			return c.send("GET", c.url+"/api/2.0/fs/files"+strings.ReplaceAll(path, " ", "%20"), h, nil)
		},
	} {
		t.Run(name, func(t *testing.T) {
			status, header, body := get(http.Header{})
			require.Equal(t, http.StatusOK, status, string(body))
			assert.Equal(t, "0123456789", string(body))
			lastModified := header.Get("Last-Modified")
			assert.NotEmpty(t, lastModified)
			assert.Equal(t, "bytes", header.Get("Accept-Ranges"))

			status, header, body = get(http.Header{"Range": {"bytes=2-4"}, "If-Unmodified-Since": {lastModified}})
			require.Equal(t, http.StatusPartialContent, status, string(body))
			assert.Equal(t, "234", string(body))
			assert.Equal(t, "bytes 2-4/10", header.Get("Content-Range"))

			status, _, body = get(http.Header{"Range": {"bytes=7-"}})
			require.Equal(t, http.StatusPartialContent, status, string(body))
			assert.Equal(t, "789", string(body))

			status, _, body = get(http.Header{"Range": {"bytes=-2"}})
			require.Equal(t, http.StatusPartialContent, status, string(body))
			assert.Equal(t, "89", string(body))

			// A range the fake doesn't parse is ignored, as HTTP allows.
			status, _, body = get(http.Header{"Range": {"bytes=0-1,4-5"}})
			require.Equal(t, http.StatusOK, status, string(body))
			assert.Equal(t, "0123456789", string(body))

			status, _, body = get(http.Header{"Range": {"bytes=0-99"}, "If-Unmodified-Since": {"Mon, 01 Jan 2024 00:00:00 GMT"}})
			assert.Equal(t, http.StatusPreconditionFailed, status)
			assert.Equal(t, "BAD_REQUEST", errorCode(t, body))

			status, _, body = get(http.Header{"Range": {"bytes=10-"}})
			if name == "presigned" {
				// As a real presigned URL does.
				assert.Equal(t, http.StatusInternalServerError, status)
			} else {
				assert.Equal(t, http.StatusRequestedRangeNotSatisfiable, status)
				assert.Equal(t, "BAD_REQUEST", errorCode(t, body))
			}
		})
	}
}

// A GET carries the length of its body, as storage does, also for a file
// large enough that the server would otherwise send it chunked.
func TestFilesDownloadSendsContentLength(t *testing.T) {
	c := newDownloadClient(t)
	path := downloadDir + "/large"
	c.put(path, bytes.Repeat([]byte("0123456789"), 10000))

	for name, get := range map[string]func(http.Header) (int, http.Header, []byte){
		"presigned": func(h http.Header) (int, http.Header, []byte) { return c.send("GET", c.downloadURL(path), h, nil) },
		"workspace": func(h http.Header) (int, http.Header, []byte) {
			h.Set("Authorization", "Bearer testtoken")
			return c.send("GET", c.url+"/api/2.0/fs/files"+path, h, nil)
		},
	} {
		t.Run(name, func(t *testing.T) {
			status, header, body := get(http.Header{})
			require.Equal(t, http.StatusOK, status, string(body))
			assert.Equal(t, "100000", header.Get("Content-Length"))
			assert.Len(t, body, 100000)

			status, header, body = get(http.Header{"Range": {"bytes=10-50009"}})
			require.Equal(t, http.StatusPartialContent, status, string(body))
			assert.Equal(t, "50000", header.Get("Content-Length"))
			assert.Len(t, body, 50000)
		})
	}
}

// A download URL minted for an unclean path, as the SDK passes the caller's
// path through as given, reads the file at the cleaned path.
func TestFilesDownloadURLOfUncleanPath(t *testing.T) {
	c := newDownloadClient(t)
	c.put(downloadDir+"/f", []byte("data"))

	for _, path := range []string{downloadDir + "//f", downloadDir + "/./f"} {
		status, _, body := c.send("GET", c.downloadURL(path), http.Header{}, nil)
		require.Equal(t, http.StatusOK, status, path+": "+string(body))
		assert.Equal(t, "data", string(body))
	}
}

func TestFilesDownloadOfChangedFileFailsPrecondition(t *testing.T) {
	c := newDownloadClient(t)
	path := downloadDir + "/f"
	c.put(path, []byte("old"))
	u := c.downloadURL(path)
	_, header, _ := c.send("GET", u, http.Header{}, nil)
	lastModified := header.Get("Last-Modified")

	// Rewritten in the same second of real time, the file still gets a new
	// Last-Modified.
	c.put(path, []byte("new"))
	status, _, body := c.send("GET", u, http.Header{"Range": {"bytes=0-"}, "If-Unmodified-Since": {lastModified}}, nil)
	assert.Equal(t, http.StatusPreconditionFailed, status, string(body))

	// Like a real one, the URL isn't pinned to a version of the file.
	status, _, body = c.send("GET", u, http.Header{}, nil)
	require.Equal(t, http.StatusOK, status)
	assert.Equal(t, "new", string(body))
}

func TestFilesDownloadOfMissingFile(t *testing.T) {
	c := newDownloadClient(t)
	// The URL is minted without checking that the file exists.
	status, _, body := c.send("GET", c.downloadURL(downloadDir+"/missing"), http.Header{}, nil)
	assert.Equal(t, http.StatusNotFound, status)
	assert.Equal(t, "NOT_FOUND", errorCode(t, body))

	status, _, _ = c.do("HEAD", c.url+"/api/2.0/fs/files"+downloadDir+"/missing", nil)
	assert.Equal(t, http.StatusNotFound, status)
}

func TestFilesHeadReportsLengthAndModified(t *testing.T) {
	c := newDownloadClient(t)
	c.put(downloadDir+"/f", []byte("12345"))
	status, header, _ := c.do("HEAD", c.url+"/api/2.0/fs/files"+downloadDir+"/f", nil)
	require.Equal(t, http.StatusOK, status)
	assert.Equal(t, "5", header.Get("Content-Length"))
	assert.Equal(t, "Thu, 01 Jan 2026 00:00:01 GMT", header.Get("Last-Modified"))
}

func TestFilesDownloadURLOfUnknownWorkspace(t *testing.T) {
	c := newDownloadClient(t)
	// A real URL, with a key that names no workspace.
	unknown := strings.Replace(c.downloadURL(downloadDir+"/f"), "/w1/", "/w99/", 1)
	status, _, _ := c.send("GET", unknown, http.Header{}, nil)
	assert.Equal(t, http.StatusForbidden, status)
}

// newFilesClient returns a files/v2 client of the fake server's workspace.
func newFilesClient(t *testing.T, c multipartClient) *files.Client {
	t.Setenv("DATABRICKS_EXPERIMENTAL_FILES_EXT_ENABLE_ENDPOINTS_API", "true")
	fc, err := files.NewClient(t.Context(), client.WithHost(c.url), client.WithCredentials(auth.NewTokenCredentials("pat", auth.TokenProviderFn(func(context.Context) (*auth.Token, error) { return &auth.Token{Value: "testtoken"}, nil }))), client.WithoutConfigFile(), client.WithoutEnv())
	require.NoError(t, err)
	return fc
}

// The download engine reads a file through the fake: whole, and in parallel
// ranges to a local file.
func TestFilesDownloadThroughEngine(t *testing.T) {
	c := newDownloadClient(t)
	fc := newFilesClient(t, c)
	data := bytes.Repeat([]byte("0123456789abcdef"), (60<<20)/16+3)
	c.put(downloadDir+"/big", data)

	resp, err := fc.Download(t.Context(), downloadDir+"/big")
	require.NoError(t, err)
	got, err := io.ReadAll(resp.Contents)
	require.NoError(t, err)
	require.NoError(t, resp.Contents.Close())
	assert.True(t, bytes.Equal(data, got))

	local := filepath.Join(t.TempDir(), "big")
	_, err = fc.DownloadTo(t.Context(), downloadDir+"/big", local, files.WithDownloadParallel(true))
	require.NoError(t, err)
	got, err = os.ReadFile(local)
	require.NoError(t, err)
	assert.True(t, bytes.Equal(data, got))
}

// breakAfterFirstChunk lets a presigned GET's body break after its first
// chunk, once, after running changed.
type breakAfterFirstChunk struct {
	changed  func()
	broken   atomic.Bool
	statuses []int
}

func (b *breakAfterFirstChunk) RoundTrip(r *http.Request) (*http.Response, error) {
	resp, err := http.DefaultTransport.RoundTrip(r)
	if err == nil {
		b.statuses = append(b.statuses, resp.StatusCode)
	}
	if err != nil || b.broken.Swap(true) {
		return resp, err
	}
	resp.Body = &brokenBody{body: resp.Body, changed: b.changed}
	return resp, nil
}

type brokenBody struct {
	body    io.ReadCloser
	changed func()
	read    bool
}

func (b *brokenBody) Read(p []byte) (int, error) {
	if b.read {
		b.changed()
		return 0, io.ErrUnexpectedEOF
	}
	b.read = true
	return b.body.Read(p[:min(len(p), 1024)])
}

func (b *brokenBody) Close() error { return b.body.Close() }

// A file that changes while it is downloaded fails the download when it
// resumes, rather than splicing two versions, and leaves no local file.
func TestFilesDownloadOfFileChangedMidDownload(t *testing.T) {
	c := newDownloadClient(t)
	fc := newFilesClient(t, c)
	c.put(downloadDir+"/f", bytes.Repeat([]byte{'a'}, 1<<20))

	transport := &breakAfterFirstChunk{changed: func() { c.put(downloadDir+"/f", bytes.Repeat([]byte{'b'}, 1<<20)) }}
	local := filepath.Join(t.TempDir(), "f")
	_, err := fc.DownloadTo(t.Context(), downloadDir+"/f", local, files.WithDownloadTransferClient(&http.Client{Transport: transport}))
	// The resume is refused with a 412. The engine then reports the break it
	// was resuming from, not the 412.
	require.ErrorIs(t, err, io.ErrUnexpectedEOF)
	assert.Equal(t, []int{http.StatusOK, http.StatusPreconditionFailed}, transport.statuses)
	_, statErr := os.Stat(local)
	assert.ErrorIs(t, statErr, os.ErrNotExist, "the local file must not exist")
	entries, err := os.ReadDir(filepath.Dir(local))
	require.NoError(t, err)
	assert.Empty(t, entries, "no temp file is left behind")
}
