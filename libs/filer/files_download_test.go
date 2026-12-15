package filer

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/databricks/cli/libs/testserver"
	"github.com/databricks/sdk-go/core/apierr"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The engine is off unless DATABRICKS_FILES_DOWNLOAD_ENGINE is set to true, so
// fs cp downloads as on main.
func TestDownloadEngineEnabled(t *testing.T) {
	for _, tc := range []struct {
		value string
		set   bool
		want  bool
	}{
		{want: false},
		{value: "true", set: true, want: true},
		{value: "false", set: true, want: false},
		{value: "0", set: true, want: false},
	} {
		if tc.set {
			t.Setenv(downloadEngineEnvVar, tc.value)
		} else {
			t.Setenv(downloadEngineEnvVar, "")
			os.Unsetenv(downloadEngineEnvVar) //nolint:usetesting // t.Setenv cannot unset
		}
		assert.Equal(t, tc.want, DownloadEngineEnabled(t.Context()), "%q (set: %v)", tc.value, tc.set)
	}
}

// newDownloadServerFiler returns a FilesClient on a fake workspace holding the
// volume, and the fake server.
func newDownloadServerFiler(t *testing.T) (*FilesClient, *testserver.Server) {
	server := testserver.New(t)
	testserver.AddDefaultHandlers(server)
	f := newFilesClientWithFastRetries(t, server)
	require.NoError(t, f.Mkdir(t.Context(), ""))
	return f, server
}

// newDownloadFiler returns a FilesClient on a fake workspace holding the
// volume, and the paths of the requests the client sends.
func newDownloadFiler(t *testing.T) (*FilesClient, func() []string) {
	server := testserver.New(t)
	testserver.AddDefaultHandlers(server)
	var mu sync.Mutex
	var requests []string
	server.RequestCallback = func(req *testserver.Request) {
		mu.Lock()
		defer mu.Unlock()
		path := req.URL.Path
		if strings.HasPrefix(path, "/testserver/presigned-download/") {
			path = "<presigned GET>"
		}
		requests = append(requests, req.Method+" "+path)
	}
	f := newFilesClientWithFastRetries(t, server)
	require.NoError(t, f.Mkdir(t.Context(), ""))
	return f, func() []string {
		mu.Lock()
		defer mu.Unlock()
		r := requests
		requests = nil
		return r
	}
}

// newFileMode is the mode LocalClient.Write gives a new file under the
// process umask.
func newFileMode(t *testing.T) fs.FileMode {
	dir := t.TempDir()
	local, err := NewLocalClient(dir)
	require.NoError(t, err)
	require.NoError(t, local.Write(t.Context(), "f", strings.NewReader("")))
	info, err := os.Stat(filepath.Join(dir, "f"))
	require.NoError(t, err)
	return info.Mode().Perm()
}

func TestFilesClientDownloadToNewFile(t *testing.T) {
	f, _ := newDownloadFiler(t)
	require.NoError(t, f.Write(t.Context(), "hello", strings.NewReader("abc")))
	dir := t.TempDir()
	local := filepath.Join(dir, "hello")

	require.NoError(t, f.DownloadTo(t.Context(), "hello", local))
	data, err := os.ReadFile(local)
	require.NoError(t, err)
	assert.Equal(t, "abc", string(data))
	info, err := os.Stat(local)
	require.NoError(t, err)
	assert.Equal(t, newFileMode(t), info.Mode().Perm(), "a new file gets the mode LocalClient.Write gives it")
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	assert.Len(t, entries, 1, "no temp file is left behind")
}

func TestFilesClientDownloadToExistingFile(t *testing.T) {
	f, requests := newDownloadFiler(t)
	require.NoError(t, f.Write(t.Context(), "hello", strings.NewReader("abc")))
	local := filepath.Join(t.TempDir(), "hello")
	require.NoError(t, os.WriteFile(local, []byte("old contents"), 0o600))
	requests()

	// Without OverwriteIfExists, before any request.
	err := f.DownloadTo(t.Context(), "hello", local)
	assert.ErrorIs(t, err, fs.ErrExist)
	assert.Empty(t, requests())

	// With it, replaced: the file keeps its mode.
	require.NoError(t, f.DownloadTo(t.Context(), "hello", local, OverwriteIfExists))
	data, err := os.ReadFile(local)
	require.NoError(t, err)
	assert.Equal(t, "abc", string(data))
	// Windows does not honor unix file modes.
	if runtime.GOOS != "windows" {
		info, err := os.Stat(local)
		require.NoError(t, err)
		assert.Equal(t, fs.FileMode(0o600), info.Mode().Perm())
	}
}

func TestFilesClientDownloadToMissingDirectory(t *testing.T) {
	f, _ := newDownloadFiler(t)
	require.NoError(t, f.Write(t.Context(), "hello", strings.NewReader("abc")))

	err := f.DownloadTo(t.Context(), "hello", filepath.Join(t.TempDir(), "a", "hello"))
	assert.ErrorAs(t, err, &noSuchDirectoryError{})
}

func TestFilesClientDownloadToKeepsFileCreatedMeanwhile(t *testing.T) {
	dir := t.TempDir()
	local := filepath.Join(dir, "hello")
	f, _ := newDownloadFiler(t)
	require.NoError(t, f.Write(t.Context(), "hello", strings.NewReader("abc")))
	// Another process creates the file while it downloads.
	interceptPresignedGETs(f, func(*http.Request) *http.Response {
		_ = os.WriteFile(local, []byte("theirs"), 0o644)
		return nil
	})

	err := f.DownloadTo(t.Context(), "hello", local)
	assert.ErrorIs(t, err, fs.ErrExist)
	data, err := os.ReadFile(local)
	require.NoError(t, err)
	assert.Equal(t, "theirs", string(data))
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	assert.Len(t, entries, 1, "no temp file is left behind")
}

// withoutHardLinks makes linkFile fail as on a filesystem without hard links,
// such as FAT or some network mounts.
func withoutHardLinks(t *testing.T) {
	t.Cleanup(func() { linkFile = os.Link })
	linkFile = func(oldname, newname string) error {
		return &os.LinkError{Op: "link", Old: oldname, New: newname, Err: errors.ErrUnsupported}
	}
}

func TestFilesClientDownloadToNewFileWithoutHardLinks(t *testing.T) {
	withoutHardLinks(t)
	f, _ := newDownloadFiler(t)
	require.NoError(t, f.Write(t.Context(), "hello", strings.NewReader("abc")))
	dir := t.TempDir()
	local := filepath.Join(dir, "hello")

	require.NoError(t, f.DownloadTo(t.Context(), "hello", local))
	data, err := os.ReadFile(local)
	require.NoError(t, err)
	assert.Equal(t, "abc", string(data))
	info, err := os.Stat(local)
	require.NoError(t, err)
	assert.Equal(t, newFileMode(t), info.Mode().Perm())
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	assert.Len(t, entries, 1, "no temp file is left behind")
}

// Without hard links, the temp file is renamed into place, which replaces a
// file another process created meanwhile only with OverwriteIfExists.
func TestFilesClientDownloadToWithoutHardLinksKeepsFileCreatedMeanwhile(t *testing.T) {
	for _, tc := range []struct {
		name string
		mode []WriteMode
		want string
	}{
		{
			name: "without OverwriteIfExists",
			want: "theirs",
		},
		{
			name: "with OverwriteIfExists",
			mode: []WriteMode{OverwriteIfExists},
			want: "abc",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			withoutHardLinks(t)
			dir := t.TempDir()
			local := filepath.Join(dir, "hello")
			f, _ := newDownloadFiler(t)
			require.NoError(t, f.Write(t.Context(), "hello", strings.NewReader("abc")))
			interceptPresignedGETs(f, func(*http.Request) *http.Response {
				_ = os.WriteFile(local, []byte("theirs"), 0o644)
				return nil
			})

			err := f.DownloadTo(t.Context(), "hello", local, tc.mode...)
			if tc.mode == nil {
				assert.ErrorIs(t, err, fs.ErrExist)
			} else {
				require.NoError(t, err)
			}
			data, err := os.ReadFile(local)
			require.NoError(t, err)
			assert.Equal(t, tc.want, string(data))
			entries, err := os.ReadDir(dir)
			require.NoError(t, err)
			assert.Len(t, entries, 1, "no temp file is left behind")
		})
	}
}

// The temp file is created with the mode the downloaded file gets, so it is
// never more permissive than that, and the umask doesn't narrow it.
func TestCreateDownloadTempMode(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows does not honor unix file modes")
	}
	for _, tc := range []struct {
		name string
		perm fs.FileMode
		want fs.FileMode
	}{
		{
			name: "a new file",
			want: newFileMode(t),
		},
		{
			name: "an existing file that only its owner can read",
			perm: 0o600,
			want: 0o600,
		},
		{
			name: "an existing file anyone can write",
			perm: 0o666,
			want: 0o666,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			temp, err := createDownloadTemp(filepath.Join(t.TempDir(), "f"), tc.perm)
			require.NoError(t, err)
			info, err := os.Stat(temp)
			require.NoError(t, err)
			assert.Equal(t, tc.want, info.Mode().Perm())
		})
	}
}

func TestFilesClientDownloadToOverDanglingSymlinkWritesThrough(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("creating symlinks needs a privilege on Windows")
	}
	f, _ := newDownloadFiler(t)
	require.NoError(t, f.Write(t.Context(), "hello", strings.NewReader("abc")))
	dir := t.TempDir()
	target := filepath.Join(dir, "target")
	link := filepath.Join(dir, "link")
	require.NoError(t, os.Symlink(target, link))

	require.NoError(t, f.DownloadTo(t.Context(), "hello", link, OverwriteIfExists))
	data, err := os.ReadFile(target)
	require.NoError(t, err)
	assert.Equal(t, "abc", string(data))
}

func TestFilesClientDownloadToOverFileInReadOnlyDirectoryWritesInPlace(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs a user that can't write a 0555 directory")
	}
	f, _ := newDownloadFiler(t)
	require.NoError(t, f.Write(t.Context(), "hello", strings.NewReader("abc")))
	dir := t.TempDir()
	local := filepath.Join(dir, "hello")
	require.NoError(t, os.WriteFile(local, []byte("old contents"), 0o644))
	require.NoError(t, os.Chmod(dir, 0o555))
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })

	require.NoError(t, f.DownloadTo(t.Context(), "hello", local, OverwriteIfExists))
	data, err := os.ReadFile(local)
	require.NoError(t, err)
	assert.Equal(t, "abc", string(data))
}

func TestFilesClientDownloadToOfMissingFileLeavesNothing(t *testing.T) {
	f, _ := newDownloadFiler(t)
	dir := t.TempDir()

	err := f.DownloadTo(t.Context(), "missing", filepath.Join(dir, "missing"))
	assert.ErrorAs(t, err, &fileDoesNotExistError{})
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	assert.Empty(t, entries)
}

func TestFilesClientDownloadToRetries500(t *testing.T) {
	f, server := newDownloadServerFiler(t)
	require.NoError(t, f.Write(t.Context(), "hello", strings.NewReader("abc")))
	// Both endpoints fail twice, then the presigned GET succeeds. Before the
	// first byte, a 500 walks on to the next endpoint; the last one's 500 is
	// retried.
	var failed atomic.Int32
	server.ResponseCallback = func(req *testserver.Request, resp *testserver.EncodedResponse) {
		if req.Method == http.MethodGet && resp.StatusCode == http.StatusInternalServerError {
			failed.Add(1)
		}
	}
	setFault(t, server, "storage", "GET /testserver/presigned-download/**", http.StatusInternalServerError, 2)
	setFault(t, server, "workspace", "GET /api/2.0/fs/files/**", http.StatusInternalServerError, 2)
	local := filepath.Join(t.TempDir(), "hello")

	require.NoError(t, f.DownloadTo(t.Context(), "hello", local))
	data, err := os.ReadFile(local)
	require.NoError(t, err)
	assert.Equal(t, "abc", string(data))
	assert.Equal(t, int32(4), failed.Load(), "both endpoints failed twice before the download succeeded")
}

func TestDownloadRetrier(t *testing.T) {
	serverError := func(status int) error {
		return apierr.FromHTTPError(status, nil, []byte(`{"error_code":"X","message":"boom"}`))
	}
	transport := &url.Error{Op: "Get", URL: "https://storage.example.com/f", Err: io.ErrUnexpectedEOF}
	for _, tc := range []struct {
		name    string
		err     error
		retries int
	}{
		{
			name:    "500, as reads before the engine",
			err:     serverError(http.StatusInternalServerError),
			retries: 3,
		},
		{
			name:    "502",
			err:     serverError(http.StatusBadGateway),
			retries: 2,
		},
		{
			name:    "429, which the engine retries itself",
			err:     serverError(http.StatusTooManyRequests),
			retries: 0,
		},
		{
			name:    "408, which the engine retries itself",
			err:     serverError(http.StatusRequestTimeout),
			retries: 0,
		},
		{
			name:    "501",
			err:     serverError(http.StatusNotImplemented),
			retries: 0,
		},
		{
			name:    "no answer",
			err:     transport,
			retries: 2,
		},
		{
			name:    "body broke off",
			err:     fmt.Errorf("range: %w", io.ErrUnexpectedEOF),
			retries: 2,
		},
		{
			name:    "404",
			err:     serverError(http.StatusNotFound),
			retries: 0,
		},
		{
			name:    "403",
			err:     serverError(http.StatusForbidden),
			retries: 0,
		},
		{
			name:    "canceled",
			err:     &url.Error{Op: "Get", URL: "https://x", Err: context.Canceled},
			retries: 0,
		},
		{
			name:    "local error",
			err:     errors.New("disk full"),
			retries: 0,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := &downloadRetrier{canceled: func() bool { return false }, untouched: func() bool { return true }}
			n := 0
			for ; n < 10; n++ {
				if _, ok := r.IsRetriable(tc.err); !ok {
					break
				}
			}
			assert.Equal(t, tc.retries, n)
		})
	}

	t.Run("waits at least as long as Retry-After", func(t *testing.T) {
		err := apierr.FromHTTPError(http.StatusServiceUnavailable, http.Header{"Retry-After": {"7"}}, []byte(`{"error_code":"X","message":"boom"}`))
		r := &downloadRetrier{canceled: func() bool { return false }, untouched: func() bool { return true }}
		d, ok := r.IsRetriable(err)
		require.True(t, ok)
		assert.Equal(t, 7*time.Second, d)
	})
	t.Run("not once the destination changed", func(t *testing.T) {
		r := &downloadRetrier{canceled: func() bool { return false }, untouched: func() bool { return false }}
		_, ok := r.IsRetriable(transport)
		assert.False(t, ok)
	})
	t.Run("not once the download is canceled", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		r := &downloadRetrier{canceled: func() bool { return ctx.Err() != nil }, untouched: func() bool { return true }}
		_, ok := r.IsRetriable(transport)
		assert.False(t, ok)
	})
}

// A throttled download is not sent again by the filer: the engine retries
// throttling itself, and a retry of the whole download would multiply that.
func TestFilesClientDownloadToDoesNotRetryThrottling(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the engine sends no HEAD before a sequential download")
	}
	f, server := newDownloadServerFiler(t)
	require.NoError(t, f.Write(t.Context(), "hello", strings.NewReader("abc")))
	var heads atomic.Int32
	server.RequestCallback = func(req *testserver.Request) {
		if req.Method == http.MethodHead && strings.HasPrefix(req.URL.Path, "/api/2.0/fs/files/") {
			heads.Add(1)
		}
	}
	// The engine doesn't retry the HEAD it sends before a parallel download.
	setFault(t, server, "workspace", "HEAD /api/2.0/fs/files/**", http.StatusTooManyRequests, 100)

	err := f.DownloadTo(t.Context(), "hello", filepath.Join(t.TempDir(), "hello"))
	assert.Equal(t, http.StatusTooManyRequests, httpStatus(err), "%v", err)
	assert.Equal(t, int32(1), heads.Load())
}

// resetFirst resets the connection of the first n requests, then answers with
// body, as a file of the fake workspace.
func resetFirst(n int32, body string) (http.HandlerFunc, *atomic.Int32) {
	var calls atomic.Int32
	return func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) <= n {
			conn, _, err := w.(http.Hijacker).Hijack()
			if err != nil {
				return
			}
			_ = conn.(*net.TCPConn).SetLinger(0)
			_ = conn.Close()
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Length", strconv.Itoa(len(body)))
		_, _ = io.WriteString(w, body)
	}, &calls
}

func TestFilesClientDownloadToRetriesWhenNoByteArrived(t *testing.T) {
	// With presigned URLs the only endpoint, the engine sends a GET that gets no
	// answer 3 times before it gives up: each DownloadTo attempt is 3 calls.
	for _, tc := range []struct {
		name   string
		resets int32
		calls  int32
		ok     bool
	}{
		{
			name:   "the engine retries on its own",
			resets: 2,
			calls:  3,
			ok:     true,
		},
		{
			name:   "one retry of the download",
			resets: 5,
			calls:  6,
			ok:     true,
		},
		{
			name:   "two retries, then it fails",
			resets: 9,
			calls:  9,
			ok:     false,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, server := newDownloadServerFiler(t)
			testserverPost(t, server, "/__testserver/files/endpoints", `{"endpoints": ["IO_OFFLOAD"]}`)
			require.NoError(t, f.Write(t.Context(), "hello", strings.NewReader("abc")))
			presigned, calls := resetFirst(tc.resets, "abc")
			sendPresignedGETsTo(t, f, presigned)
			dir := t.TempDir()
			local := filepath.Join(dir, "hello")

			err := f.DownloadTo(t.Context(), "hello", local)
			assert.Equal(t, tc.calls, calls.Load())
			if !tc.ok {
				require.Error(t, err)
				entries, err := os.ReadDir(dir)
				require.NoError(t, err)
				assert.Empty(t, entries, "no temp file is left behind")
				return
			}
			require.NoError(t, err)
			data, err := os.ReadFile(local)
			require.NoError(t, err)
			assert.Equal(t, "abc", string(data))
		})
	}
}

func TestFilesClientDownloadToOverExistingFileKeepsItOnFailure(t *testing.T) {
	f, server := newDownloadServerFiler(t)
	require.NoError(t, f.Write(t.Context(), "hello", strings.NewReader("abc")))
	// Both endpoints refuse every GET.
	setFault(t, server, "storage", "GET /testserver/presigned-download/**", http.StatusForbidden, 100)
	setFault(t, server, "workspace", "GET /api/2.0/fs/files/**", http.StatusForbidden, 100)
	dir := t.TempDir()
	local := filepath.Join(dir, "hello")
	require.NoError(t, os.WriteFile(local, []byte("old contents"), 0o644))

	require.Error(t, f.DownloadTo(t.Context(), "hello", local, OverwriteIfExists))
	data, err := os.ReadFile(local)
	require.NoError(t, err)
	assert.Equal(t, "old contents", string(data))
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	assert.Len(t, entries, 1, "no temp file is left behind")
}

func TestFilesClientDownloadToOverSymlinkReplacesItsTarget(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("creating symlinks needs a privilege on Windows")
	}
	f, _ := newDownloadFiler(t)
	require.NoError(t, f.Write(t.Context(), "hello", strings.NewReader("abc")))
	dir := t.TempDir()
	target := filepath.Join(dir, "target")
	link := filepath.Join(dir, "link")
	require.NoError(t, os.WriteFile(target, []byte("old contents"), 0o600))
	require.NoError(t, os.Symlink(target, link))

	require.NoError(t, f.DownloadTo(t.Context(), "hello", link, OverwriteIfExists))
	info, err := os.Lstat(link)
	require.NoError(t, err)
	assert.NotZero(t, info.Mode()&fs.ModeSymlink, "the link is still a link")
	data, err := os.ReadFile(target)
	require.NoError(t, err)
	assert.Equal(t, "abc", string(data))
	info, err = os.Stat(target)
	require.NoError(t, err)
	assert.Equal(t, fs.FileMode(0o600), info.Mode().Perm())
}

func TestFilesClientDownloadToOverReadOnlyFileFails(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs a user that can't write a 0444 file")
	}
	f, requests := newDownloadFiler(t)
	require.NoError(t, f.Write(t.Context(), "hello", strings.NewReader("abc")))
	local := filepath.Join(t.TempDir(), "hello")
	require.NoError(t, os.WriteFile(local, []byte("old contents"), 0o444))
	requests()

	err := f.DownloadTo(t.Context(), "hello", local, OverwriteIfExists)
	assert.ErrorIs(t, err, fs.ErrPermission)
	assert.Empty(t, requests(), "nothing is downloaded")
	data, err := os.ReadFile(local)
	require.NoError(t, err)
	assert.Equal(t, "old contents", string(data))
}

// newParallelDownloadFiler returns a FilesClient whose presigned GETs go
// through intercept, and a 60 MiB file at "big", which the engine downloads in
// ranges.
func newParallelDownloadFiler(t *testing.T, intercept func(*http.Request) *http.Response) (*FilesClient, []byte) {
	f, server := newDownloadServerFiler(t)
	// With presigned URLs the only endpoint, a failed range can't move on to
	// another.
	testserverPost(t, server, "/__testserver/files/endpoints", `{"endpoints": ["IO_OFFLOAD"]}`)
	data := bytes.Repeat([]byte("0123456789abcdef"), (60<<20)/16)
	require.NoError(t, f.Write(t.Context(), "big", bytes.NewReader(data)))
	interceptPresignedGETs(f, intercept)
	return f, data
}

// interceptPresignedGETs sends f's presigned GETs, which go to the storage
// host, through intercept first: a response it returns answers the request,
// and nil sends the request on.
func interceptPresignedGETs(f *FilesClient, intercept func(*http.Request) *http.Response) {
	client := &http.Client{Transport: interceptor{base: f.downloadPool().Transport, intercept: intercept}}
	f.downloadPool = func() *http.Client { return client }
}

type interceptor struct {
	base      http.RoundTripper
	intercept func(*http.Request) *http.Response
}

func (i interceptor) RoundTrip(r *http.Request) (*http.Response, error) {
	if resp := i.intercept(r); resp != nil {
		return resp, nil
	}
	return i.base.RoundTrip(r)
}

// redirector sends every request to target, on a copy: a RoundTripper doesn't
// change its caller's request.
type redirector struct {
	base   http.RoundTripper
	target *url.URL
}

func (d redirector) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.URL.Scheme = d.target.Scheme
	r.URL.Host = d.target.Host
	r.Host = d.target.Host
	return d.base.RoundTrip(r)
}

// bareServerError is a bare 500 to r.
func bareServerError(r *http.Request) *http.Response {
	return &http.Response{
		StatusCode: http.StatusInternalServerError,
		Header:     http.Header{},
		Body:       io.NopCloser(strings.NewReader("")),
		Request:    r,
	}
}

// setFault answers the next times requests that match pattern on the server's
// host with status, for the files client's token.
func setFault(t *testing.T, server *testserver.Server, host, pattern string, status, times int) {
	testserverPost(t, server, "/__testserver/fault", fmt.Sprintf(`{"host": %q, "pattern": %q, "status_code": %d, "times": %d}`, host, pattern, status, times))
}

// sendPresignedGETsTo sends f's presigned GETs to a server of their own that
// answers with handler, which can break the connection as cloud storage might.
func sendPresignedGETsTo(t *testing.T, f *FilesClient, handler http.HandlerFunc) {
	storage := httptest.NewServer(handler)
	t.Cleanup(storage.Close)
	target, err := url.Parse(storage.URL)
	require.NoError(t, err)
	f.downloadPool = func() *http.Client {
		return &http.Client{Transport: redirector{base: http.DefaultTransport, target: target}}
	}
}

// testserverPost posts body to one of the test server's own routes, as the
// files client's workspace.
func testserverPost(t *testing.T, server *testserver.Server, path, body string) {
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, server.URL+path, strings.NewReader(body))
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer testtoken")
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	out, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, resp.StatusCode, string(out))
}

// The engine sizes the temp file of a parallel download on its first write,
// not before: until then it is empty, so a failure before the first byte is
// retried on the parallel path too.
func TestFilesClientDownloadToRetriesParallelDownloadBeforeFirstByte(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("downloads are sequential on Windows")
	}
	var failed atomic.Int32
	f, data := newParallelDownloadFiler(t, func(r *http.Request) *http.Response {
		// The first range's first GET fails with a 500, which the engine
		// doesn't retry.
		if r.Header.Get("Range") == "bytes=0-10485759" && failed.Add(1) == 1 {
			return bareServerError(r)
		}
		return nil
	})
	local := filepath.Join(t.TempDir(), "big")

	require.NoError(t, f.DownloadTo(t.Context(), "big", local))
	got, err := os.ReadFile(local)
	require.NoError(t, err)
	assert.True(t, bytes.Equal(data, got))
	assert.Equal(t, int32(2), failed.Load(), "the first range was requested again")
}

// A range that fails with a 503 is sent again by the engine, and the rest of
// the download isn't started over. cmd/fs/cp/download can't show which range
// it was: that depends on the order the ranges arrive in.
func TestFilesClientDownloadToResendsRangeThatFailed(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("downloads are sequential on Windows")
	}
	var firstRange, lastRange atomic.Int32
	f, data := newParallelDownloadFiler(t, func(r *http.Request) *http.Response {
		switch r.Header.Get("Range") {
		case "bytes=0-10485759":
			firstRange.Add(1)
		case "bytes=52428800-62914559":
			if lastRange.Add(1) == 1 {
				resp := bareServerError(r)
				resp.StatusCode = http.StatusServiceUnavailable
				return resp
			}
		}
		return nil
	})
	local := filepath.Join(t.TempDir(), "big")

	require.NoError(t, f.DownloadTo(t.Context(), "big", local))
	got, err := os.ReadFile(local)
	require.NoError(t, err)
	assert.True(t, bytes.Equal(data, got))
	assert.Equal(t, int32(2), lastRange.Load(), "the failed range was sent again")
	assert.Equal(t, int32(1), firstRange.Load(), "the download was not started over")
}

// Once a range has written bytes, the temp file has its full size, and a
// failure of another range is not retried by downloading the file again.
func TestFilesClientDownloadToDoesNotRetryParallelDownloadAfterBytes(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("downloads are sequential on Windows")
	}
	var firstRange atomic.Int32
	f, _ := newParallelDownloadFiler(t, func(r *http.Request) *http.Response {
		switch r.Header.Get("Range") {
		case "bytes=0-10485759":
			firstRange.Add(1)
		case "bytes=52428800-62914559":
			// The last range always fails.
			return bareServerError(r)
		}
		return nil
	})
	dir := t.TempDir()

	require.Error(t, f.DownloadTo(t.Context(), "big", filepath.Join(dir, "big")))
	assert.Equal(t, int32(1), firstRange.Load(), "the download was not started over")
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	assert.Empty(t, entries, "no temp file is left behind")
}
