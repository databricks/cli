package filesapi_test

// The files/v2 transfer engine, through its real client over HTTP, against the
// fake: the rows of the Files API test matrix that the CLI's acceptance tests
// can't reach yet, because the CLI downloads with one GET, and checks on what
// the engine sends to each host.

import (
	"bytes"
	"encoding/json"
	"io"
	"math/rand/v2"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/databricks/cli/libs/testserver"
	"github.com/databricks/cli/libs/testserver/filesapi"
	files "github.com/databricks/sdk-go/files/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// engineFixture is a fake server, a volume directory in its workspace, and the
// files/v2 client of that workspace.
type engineFixture struct {
	t  *testing.T
	c  multipartClient
	fc *files.Client

	mu       sync.Mutex
	requests []engineRequest
}

// engineRequest is a request the fake answered.
type engineRequest struct {
	method, path string
	status       int
	// rangeHeader is the request's Range header.
	rangeHeader string
	// credentials reports whether the request carried an Authorization header.
	credentials bool
}

func (r engineRequest) presigned() bool {
	return strings.HasPrefix(r.path, "/testserver/presigned-")
}

func newEngineFixture(t *testing.T) *engineFixture {
	server := testserver.New(t)
	testserver.AddDefaultHandlers(server)
	f := &engineFixture{t: t, c: multipartClient{t: t, url: server.URL}}
	server.ResponseCallback = func(req *testserver.Request, resp *testserver.EncodedResponse) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.requests = append(f.requests, engineRequest{
			method:      req.Method,
			path:        req.URL.Path,
			status:      resp.StatusCode,
			rangeHeader: req.Headers.Get("Range"),
			credentials: req.Headers.Get("Authorization") != "",
		})
	}
	status, _, out := f.c.do("PUT", f.c.url+"/api/2.0/fs/directories"+downloadDir, nil)
	require.Equal(t, http.StatusOK, status, string(out))
	f.fc = newFilesClient(t, f.c)
	return f
}

// fault sets a fault rule for the workspace, on the named host or, if host is
// empty, on every host.
func (f *engineFixture) fault(host, pattern string, status, times int) {
	body, err := json.Marshal(map[string]any{
		"pattern":     pattern,
		"status_code": status,
		"body":        `{"error_code": "INJECTED", "message": "Fault injected by test."}`,
		"times":       times,
		"host":        host,
	})
	require.NoError(f.t, err)
	code, _, out := f.c.do("POST", f.c.url+"/__testserver/fault", body)
	require.Equal(f.t, http.StatusOK, code, string(out))
}

// endpoints sets the endpoints GET /api/2.0/fs/endpoints lists, in order.
func (f *engineFixture) endpoints(names ...string) {
	body, err := json.Marshal(map[string]any{"endpoints": names})
	require.NoError(f.t, err)
	code, _, out := f.c.do("POST", f.c.url+"/__testserver/files/endpoints", body)
	require.Equal(f.t, http.StatusOK, code, string(out))
}

// take returns the requests the fake answered since the last take, leaving
// out the test's own setup requests.
func (f *engineFixture) take() []engineRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []engineRequest
	for _, r := range f.requests {
		if strings.HasPrefix(r.path, "/__testserver/") || r.path == "/.well-known/databricks-config" {
			continue
		}
		out = append(out, r)
	}
	f.requests = nil
	return out
}

// put writes data to downloadDir/name, through the workspace's Files API.
func (f *engineFixture) put(name string, data []byte) {
	f.c.put(downloadDir+"/"+name, data)
	f.take()
}

// download reads downloadDir/name with Download, as fs cat does.
func (f *engineFixture) download(name string) ([]byte, error) {
	resp, err := f.fc.Download(f.t.Context(), downloadDir+"/"+name)
	if err != nil {
		return nil, err
	}
	defer resp.Contents.Close()
	return io.ReadAll(resp.Contents)
}

// downloadTo downloads downloadDir/name to a local file in parallel ranges, as
// fs cp does, and returns its contents.
func (f *engineFixture) downloadTo(name string) []byte {
	local := filepath.Join(f.t.TempDir(), name)
	_, err := f.fc.DownloadTo(f.t.Context(), downloadDir+"/"+name, local, files.WithDownloadParallel(true))
	require.NoError(f.t, err)
	data, err := os.ReadFile(local)
	require.NoError(f.t, err)
	return data
}

// count returns how many of requests match method and path, and pass keep if
// it is set.
func count(requests []engineRequest, method, pathPrefix string, keep func(engineRequest) bool) int {
	n := 0
	for _, r := range requests {
		if r.method == method && strings.HasPrefix(r.path, pathPrefix) && (keep == nil || keep(r)) {
			n++
		}
	}
	return n
}

func status(code int) func(engineRequest) bool {
	return func(r engineRequest) bool { return r.status == code }
}

// largeFile is over the 50 MiB at which the engine downloads in parallel
// ranges and uploads in parts.
func largeFile() []byte {
	return bytes.Repeat([]byte("0123456789abcdef"), (60<<20)/16+3)
}

// distinctLargeFile is a file as large as largeFile with no repeating pattern,
// different for each seed, so a download that serves another file, or a range
// from the wrong offset, doesn't compare equal.
func distinctLargeFile(seed byte) []byte {
	data := make([]byte, (60<<20)+48)
	_, _ = rand.NewChaCha8([32]byte{seed}).Read(data)
	return data
}

// No request to the storage host carries credentials, and every one to the
// workspace does.
func assertCredentials(t *testing.T, requests []engineRequest) {
	t.Helper()
	for _, r := range requests {
		if r.presigned() {
			assert.False(t, r.credentials, "%s %s to storage carries credentials", r.method, r.path)
		} else {
			assert.True(t, r.credentials, "%s %s to the workspace carries no credentials", r.method, r.path)
		}
	}
}

// Each endpoint on its own serves a whole file, as fs cat reads it, and
// parallel ranges, as fs cp downloads it. Each row's file has bytes of its own,
// so a range served from the wrong offset doesn't compare equal.
func TestEngineDownloadFromEachEndpoint(t *testing.T) {
	for i, tc := range []struct {
		endpoint string
		// path is where the engine reads the file.
		path string
	}{
		{
			endpoint: "IO_OFFLOAD",
			path:     "/testserver/presigned-download/",
		},
		{
			endpoint: "FILES_API_3.0",
			path:     "/api/3.0/fs/files/",
		},
		{
			endpoint: "FILES_API_2.0",
			path:     "/api/2.0/fs/files/",
		},
	} {
		t.Run(tc.endpoint, func(t *testing.T) {
			f := newEngineFixture(t)
			f.endpoints(tc.endpoint)
			data := distinctLargeFile(byte(i))
			f.put("big", data)

			got, err := f.download("big")
			require.NoError(t, err)
			assert.True(t, bytes.Equal(data, got))
			requests := f.take()
			assert.Equal(t, 1, count(requests, "GET", tc.path, status(http.StatusOK)), "%v", requests)
			assertCredentials(t, requests)

			assert.True(t, bytes.Equal(data, f.downloadTo("big")))
			requests = f.take()
			if runtime.GOOS == "windows" {
				// files/v2 downloads in one GET on Windows, even when asked for
				// parallel ranges.
				assert.Equal(t, 1, count(requests, "GET", tc.path, status(http.StatusOK)), "%v", requests)
			} else {
				assert.Equal(t, 7, count(requests, "GET", tc.path, status(http.StatusPartialContent)), "60 MiB in 10 MiB ranges: %v", requests)
			}
			assertCredentials(t, requests)
		})
	}
}

// An endpoint that fails before sending any bytes makes the engine walk on to
// the next: presigned URLs, then Files API 2.0.
func TestEngineDownloadWalksOnFromFailedEndpoint(t *testing.T) {
	f := newEngineFixture(t)
	f.put("f", []byte("hello"))
	f.fault(filesapi.StorageHost, "GET /testserver/presigned-download/**", http.StatusServiceUnavailable, 100)

	got, err := f.download("f")
	require.NoError(t, err)
	assert.Equal(t, "hello", string(got))
	requests := f.take()
	assert.Positive(t, count(requests, "GET", "/testserver/presigned-download/", status(http.StatusServiceUnavailable)), "%v", requests)
	assert.Equal(t, 1, count(requests, "GET", "/api/2.0/fs/files/", status(http.StatusOK)), "%v", requests)
	assertCredentials(t, requests)
}

// In production's order, a download walks on from presigned URLs to Files API
// 3.0 when presigned URLs fail before sending any bytes.
func TestEngineDownloadWalksOnFromPresignedToFiles3(t *testing.T) {
	f := newEngineFixture(t)
	f.endpoints("IO_OFFLOAD", "FILES_API_3.0", "FILES_API_2.0")
	f.put("f", []byte("hello"))
	f.fault(filesapi.StorageHost, "GET /testserver/presigned-download/**", http.StatusServiceUnavailable, 100)

	got, err := f.download("f")
	require.NoError(t, err)
	assert.Equal(t, "hello", string(got))
	requests := f.take()
	assert.Positive(t, count(requests, "GET", "/testserver/presigned-download/", status(http.StatusServiceUnavailable)), "%v", requests)
	assert.Equal(t, 1, count(requests, "GET", "/api/3.0/fs/files/", status(http.StatusOK)), "%v", requests)
	assert.Zero(t, count(requests, "GET", "/api/2.0/fs/files/", nil), "%v", requests)
	assertCredentials(t, requests)
}

// A download walks the whole list, Files API 3.0 then presigned URLs then
// Files API 2.0, while each endpoint fails before sending any bytes.
func TestEngineDownloadWalksOnFromFiles3ThroughPresignedTo2(t *testing.T) {
	f := newEngineFixture(t)
	f.endpoints("FILES_API_3.0", "IO_OFFLOAD", "FILES_API_2.0")
	f.put("f", []byte("hello"))
	f.fault(filesapi.Files3Host, "GET /api/3.0/fs/files/**", http.StatusServiceUnavailable, 100)
	f.fault(filesapi.StorageHost, "GET /testserver/presigned-download/**", http.StatusServiceUnavailable, 100)

	got, err := f.download("f")
	require.NoError(t, err)
	assert.Equal(t, "hello", string(got))
	requests := f.take()
	assert.Positive(t, count(requests, "GET", "/api/3.0/fs/files/", status(http.StatusServiceUnavailable)), "%v", requests)
	assert.Positive(t, count(requests, "GET", "/testserver/presigned-download/", status(http.StatusServiceUnavailable)), "%v", requests)
	assert.Equal(t, 1, count(requests, "GET", "/api/2.0/fs/files/", status(http.StatusOK)), "%v", requests)
	assertCredentials(t, requests)
}

// Files API 3.0 takes an upload in one request and in parts, with the
// workspace's credentials: its parts go to the file's own path under an
// upload_id, not to presigned URLs.
func TestEngineUploadToFiles3(t *testing.T) {
	f := newEngineFixture(t)
	f.endpoints("FILES_API_3.0")

	_, err := f.fc.Upload(t.Context(), downloadDir+"/small", bytes.NewReader([]byte("hello")))
	require.NoError(t, err)
	requests := f.take()
	assert.Equal(t, 1, count(requests, "PUT", "/api/3.0/fs/files/", status(http.StatusOK)), "%v", requests)
	assertCredentials(t, requests)

	data := distinctLargeFile(3)
	_, err = f.fc.Upload(t.Context(), downloadDir+"/big", bytes.NewReader(data))
	require.NoError(t, err)
	requests = f.take()
	assert.Equal(t, 2, count(requests, "POST", "/api/3.0/fs/files/", status(http.StatusOK)), "initiate-upload and complete-upload: %v", requests)
	assert.Positive(t, count(requests, "PUT", "/api/3.0/fs/files/", status(http.StatusOK)), "%v", requests)
	assert.Zero(t, count(requests, "PUT", "/testserver/presigned-upload/", nil), "%v", requests)
	assertCredentials(t, requests)

	got, err := f.download("big")
	require.NoError(t, err)
	assert.True(t, bytes.Equal(data, got))
}

// An upload walks on from Files API 3.0 when it can't start there.
func TestEngineUploadWalksOnFromFiles3(t *testing.T) {
	f := newEngineFixture(t)
	f.endpoints("FILES_API_3.0", "IO_OFFLOAD", "FILES_API_2.0")
	f.fault(filesapi.Files3Host, "POST /api/3.0/fs/files/**", http.StatusForbidden, 1)
	data := distinctLargeFile(3)

	_, err := f.fc.Upload(t.Context(), downloadDir+"/big", bytes.NewReader(data))
	require.NoError(t, err)
	requests := f.take()
	assert.Equal(t, 1, count(requests, "POST", "/api/3.0/fs/files/", status(http.StatusForbidden)), "%v", requests)
	assert.Zero(t, count(requests, "PUT", "/api/3.0/fs/files/", nil), "no part went to 3.0: %v", requests)
	assert.Positive(t, count(requests, "PUT", "/testserver/presigned-upload/", status(http.StatusOK)), "the upload moved on to presigned URLs: %v", requests)
	assertCredentials(t, requests)

	got, err := f.download("big")
	require.NoError(t, err)
	assert.True(t, bytes.Equal(data, got))
}

// Without the endpoints API, the engine uses its own list: presigned URLs,
// then Files API 2.0.
func TestEngineDownloadWithoutEndpointsAPI(t *testing.T) {
	f := newEngineFixture(t)
	f.put("f", []byte("hello"))
	f.fault("", "GET /api/2.0/fs/endpoints", http.StatusNotFound, 1)

	got, err := f.download("f")
	require.NoError(t, err)
	assert.Equal(t, "hello", string(got))
	requests := f.take()
	assert.Equal(t, 1, count(requests, "GET", "/api/2.0/fs/endpoints", status(http.StatusNotFound)), "%v", requests)
	assert.Equal(t, 1, count(requests, "GET", "/testserver/presigned-download/", status(http.StatusOK)), "%v", requests)
	assertCredentials(t, requests)
}

// A presigned URL that has expired is minted again: the fake's expired answer
// is one the engine recognizes.
func TestEngineDownloadMintsExpiredURLAgain(t *testing.T) {
	f := newEngineFixture(t)
	f.put("f", []byte("hello"))
	code, _, out := f.c.do("POST", f.c.url+"/__testserver/files/expire-urls", []byte(`{"count": 1}`))
	require.Equal(t, http.StatusOK, code, string(out))

	got, err := f.download("f")
	require.NoError(t, err)
	assert.Equal(t, "hello", string(got))
	requests := f.take()
	assert.Equal(t, 2, count(requests, "POST", "/api/2.0/fs/create-download-url", status(http.StatusOK)), "%v", requests)
	assert.Equal(t, 1, count(requests, "GET", "/testserver/presigned-download/", status(http.StatusForbidden)), "%v", requests)
	assert.Equal(t, 1, count(requests, "GET", "/testserver/presigned-download/", status(http.StatusOK)), "%v", requests)
	assert.Zero(t, count(requests, "GET", "/api/2.0/fs/files/", nil), "the engine stays on presigned URLs: %v", requests)
}

// A stream that ends early is resumed where it broke, with a Range.
func TestEngineDownloadResumesBrokenStream(t *testing.T) {
	f := newEngineFixture(t)
	data := bytes.Repeat([]byte{'a'}, 1<<20)
	f.put("f", data)

	transport := &breakAfterFirstChunk{changed: func() {}}
	local := filepath.Join(t.TempDir(), "f")
	_, err := f.fc.DownloadTo(t.Context(), downloadDir+"/f", local, files.WithDownloadTransferClient(&http.Client{Transport: transport}))
	require.NoError(t, err)
	got, err := os.ReadFile(local)
	require.NoError(t, err)
	assert.True(t, bytes.Equal(data, got))
	assert.Equal(t, []int{http.StatusOK, http.StatusPartialContent}, transport.statuses)

	requests := f.take()
	var ranges []string
	for _, r := range requests {
		if r.presigned() {
			ranges = append(ranges, r.rangeHeader)
		}
	}
	assert.Equal(t, []string{"", "bytes=1024-"}, ranges, "the resume asks for the rest of the file")
}

// Several large files downloaded at once all arrive whole, as fs cp -r of a
// directory of large files downloads them (SC-251943).
func TestEngineDownloadsManyFilesAtOnce(t *testing.T) {
	f := newEngineFixture(t)
	names := []string{"f1", "f2", "f3"}
	data := make([][]byte, len(names))
	for i, name := range names {
		data[i] = distinctLargeFile(byte(i))
		f.put(name, data[i])
	}

	var wg sync.WaitGroup
	got := make([][]byte, len(names))
	for i, name := range names {
		wg.Go(func() { got[i] = f.downloadTo(name) })
	}
	wg.Wait()
	for i := range names {
		assert.True(t, bytes.Equal(data[i], got[i]), names[i])
	}
	assertCredentials(t, f.take())
}

// An upload in parts sends no credentials to storage.
func TestEngineUploadSendsNoCredentialsToStorage(t *testing.T) {
	f := newEngineFixture(t)
	data := largeFile()

	_, err := f.fc.Upload(t.Context(), downloadDir+"/big", bytes.NewReader(data))
	require.NoError(t, err)
	requests := f.take()
	assert.Positive(t, count(requests, "PUT", "/testserver/presigned-upload/", status(http.StatusOK)), "%v", requests)
	assertCredentials(t, requests)

	got, err := f.download("big")
	require.NoError(t, err)
	assert.True(t, bytes.Equal(data, got))
}
