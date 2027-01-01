package filer

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/databricks/cli/libs/retry"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/sdk-go/core/ops"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const readTestLastModified = "Thu, 31 Dec 2026 10:00:00 GMT"

// readAnswer is how the fake file server answers one GET of the file.
type readAnswer struct {
	// cut sends the first cutAfter bytes of the answer and then closes the
	// connection, which the client reads as "unexpected EOF".
	cut      bool
	cutAfter int
	// status, if set, answers with this status and no body.
	status int
	// ignoreRange answers with the whole file, as a server without range support.
	ignoreRange bool
	// noLastModified leaves out the Last-Modified header.
	noLastModified bool
	// lastModified, if set, replaces the file's Last-Modified, as for a file
	// rewritten by a server that ignores If-Unmodified-Since.
	lastModified string
	// arrived, if set, is closed when the GET arrives, and the answer then waits
	// for release to be closed.
	arrived chan struct{}
	release chan struct{}
}

// readGet is a GET the fake file server got.
type readGet struct {
	rng               string
	ifUnmodifiedSince string
}

// newReadServer serves data as the file at any path, answering the GETs in
// order with answers, and the ones after them in full.
func newReadServer(t *testing.T, data string, answers ...readAnswer) (*FilesClient, func() []readGet) {
	var mu sync.Mutex
	var gets []readGet
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || !strings.HasPrefix(r.URL.Path, "/api/2.0/fs/files/") {
			http.NotFound(w, r)
			return
		}
		mu.Lock()
		gets = append(gets, readGet{rng: r.Header.Get("Range"), ifUnmodifiedSince: r.Header.Get("If-Unmodified-Since")})
		var a readAnswer
		if len(gets) <= len(answers) {
			a = answers[len(gets)-1]
		}
		mu.Unlock()

		if a.arrived != nil {
			close(a.arrived)
			<-a.release
		}
		if a.status != 0 {
			w.WriteHeader(a.status)
			return
		}
		body, status := data, http.StatusOK
		var start int
		if _, err := fmt.Sscanf(r.Header.Get("Range"), "bytes=%d-", &start); err == nil && !a.ignoreRange {
			body, status = data[start:], http.StatusPartialContent
			w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, len(data)-1, len(data)))
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Length", strconv.Itoa(len(body)))
		if !a.noLastModified {
			w.Header().Set("Last-Modified", cmp.Or(a.lastModified, readTestLastModified))
		}
		w.WriteHeader(status)
		if a.cut {
			_, _ = io.WriteString(w, body[:a.cutAfter])
			w.(http.Flusher).Flush()
			conn, _, err := w.(http.Hijacker).Hijack()
			if err == nil {
				_ = conn.Close()
			}
			return
		}
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(server.Close)

	client, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "testtoken"})
	require.NoError(t, err)
	f, err := NewFilesClient(t.Context(), client, "/Volumes/main/schema/vol")
	require.NoError(t, err)
	fc := f.(*FilesClient)
	fc.retryBackoff = ops.BackoffPolicy{Initial: time.Millisecond, Maximum: time.Millisecond}
	return fc, func() []readGet {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(gets)
	}
}

// readAllOf reads the file to its end, and once more after an error, which
// must be the same.
func readAllOf(t *testing.T, f *FilesClient) (string, error) {
	t.Helper()
	r, err := f.Read(t.Context(), "file")
	require.NoError(t, err)
	defer r.Close()
	data, err := io.ReadAll(r)
	if err != nil {
		n, again := r.Read(make([]byte, 1))
		assert.Zero(t, n)
		assert.Equal(t, err, again, "a read after a failed one fails the same way")
	}
	return string(data), err
}

// failingReader fails every read with err.
type failingReader struct{ err error }

func (e failingReader) Read([]byte) (int, error) { return 0, e.err }

// breakBody makes the body of r break with err after n more bytes, in the same
// Read as the last of them if together.
func breakBody(r io.ReadCloser, n int64, err error, together bool) {
	b := r.(*resumingBody)
	reader := io.MultiReader(io.LimitReader(b.body, n), failingReader{err})
	if together {
		reader = &bytesThenError{r: io.LimitReader(b.body, n), err: err}
	}
	b.body = struct {
		io.Reader
		io.Closer
	}{reader, b.body}
}

// bytesThenError returns the last bytes of r in the same Read as err.
type bytesThenError struct {
	r   io.Reader
	err error
}

func (b *bytesThenError) Read(p []byte) (int, error) {
	n, err := io.ReadFull(b.r, p)
	if err == io.EOF || err == io.ErrUnexpectedEOF {
		return n, b.err
	}
	return n, err
}

var errStreamReset = errors.New("stream error: stream ID 1; INTERNAL_ERROR; received from peer")

func TestFilesClientReadResumesCutBody(t *testing.T) {
	const data = "0123456789abcdefghij"
	f, gets := newReadServer(t, data,
		readAnswer{cut: true, cutAfter: 7},
		readAnswer{cut: true, cutAfter: 5},
	)

	got, err := readAllOf(t, f)
	require.NoError(t, err)
	assert.Equal(t, data, got)
	assert.Equal(t, []readGet{
		{},
		{rng: "bytes=7-", ifUnmodifiedSince: readTestLastModified},
		{rng: "bytes=12-", ifUnmodifiedSince: readTestLastModified},
	}, gets())
}

// The error a Volume download got on Windows CI: the server reset the HTTP/2
// stream mid-body.
func TestFilesClientReadResumesResetStream(t *testing.T) {
	const data = "0123456789abcdefghij"
	f, gets := newReadServer(t, data)

	r, err := f.Read(t.Context(), "file")
	require.NoError(t, err)
	defer r.Close()
	breakBody(r, 7, errStreamReset, false)

	got, err := io.ReadAll(r)
	require.NoError(t, err)
	assert.Equal(t, data, string(got))
	assert.Equal(t, []readGet{
		{},
		{rng: "bytes=7-", ifUnmodifiedSince: readTestLastModified},
	}, gets())
}

func TestFilesClientReadDoesNotResume(t *testing.T) {
	const data = "0123456789abcdefghij"
	for _, tc := range []struct {
		name    string
		answers []readAnswer
		wantErr string
		wantGet int
	}{
		{
			name: "the file changed",
			answers: []readAnswer{
				{cut: true, cutAfter: 7},
				{status: http.StatusPreconditionFailed},
			},
			wantErr: "the file changed before the read could resume: unexpected EOF",
			wantGet: 2,
		},
		{
			name: "the server ignores Range",
			answers: []readAnswer{
				{cut: true, cutAfter: 7},
				{ignoreRange: true},
			},
			wantErr: "resuming the read at byte 7 did not return the remaining 13 bytes: unexpected EOF",
			wantGet: 2,
		},
		{
			name: "without Last-Modified",
			answers: []readAnswer{
				{cut: true, cutAfter: 7, noLastModified: true},
			},
			wantErr: "unexpected EOF",
			wantGet: 1,
		},
		{
			name: "every resume breaks before a byte",
			answers: []readAnswer{
				{cut: true, cutAfter: 7},
				{cut: true},
				{cut: true},
				{cut: true},
				{cut: true},
			},
			wantErr: "unexpected EOF",
			wantGet: 1 + readMaxResumesWithoutProgress,
		},
		{
			name: "the file changed and the server ignores If-Unmodified-Since",
			answers: []readAnswer{
				{cut: true, cutAfter: 7},
				{lastModified: "Thu, 31 Dec 2026 10:00:01 GMT"},
			},
			wantErr: "the file changed before the read could resume: unexpected EOF",
			wantGet: 2,
		},
		{
			name: "the resume fails",
			answers: []readAnswer{
				{cut: true, cutAfter: 7},
				{status: http.StatusForbidden},
			},
			wantErr: "resuming the read failed (read /Volumes/main/schema/vol/file: Files API returned HTTP 403 Forbidden): unexpected EOF",
			wantGet: 2,
		},
		{
			name: "the resume fails with a status its caller maps",
			answers: []readAnswer{
				{cut: true, cutAfter: 7},
				{status: http.StatusConflict},
			},
			wantErr: "resuming the read failed (read /Volumes/main/schema/vol/file: Files API returned HTTP 409 Conflict): unexpected EOF",
			wantGet: 2,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, gets := newReadServer(t, data, tc.answers...)

			got, err := readAllOf(t, f)
			assert.EqualError(t, err, tc.wantErr)
			assert.Equal(t, data[:7], got, "no byte is read twice or from another version")
			assert.Len(t, gets(), tc.wantGet, "a read after a failed one sends nothing")
			// The resume's status is not the file's: a 409 would make a copy take
			// the file for an existing one and skip it.
			assert.Equal(t, -1, httpStatus(err))
			assert.NotErrorIs(t, err, fs.ErrExist)
			// A caller that retries a whole read on a cut body still does.
			assert.True(t, retry.IsTransientRead(t.Context(), err))
		})
	}
}

func TestFilesClientReadStopsResumingAConnectionThatKeepsBreaking(t *testing.T) {
	const data = "0123456789abcdefghij"
	var answers []readAnswer
	for range readMaxResumes + 1 {
		answers = append(answers, readAnswer{cut: true, cutAfter: 1})
	}
	f, gets := newReadServer(t, data, answers...)

	got, err := readAllOf(t, f)
	assert.EqualError(t, err, "unexpected EOF")
	assert.Equal(t, data[:readMaxResumes+1], got)
	assert.Len(t, gets(), readMaxResumes+1)
}

func TestFilesClientReadBreaks(t *testing.T) {
	const data = "0123456789abcdefghij"
	for _, tc := range []struct {
		name     string
		after    int64
		together bool
		wantGets int
	}{
		{
			name:     "after the last byte",
			after:    int64(len(data)),
			wantGets: 1,
		},
		{
			name:     "after the last byte, in the same read",
			after:    int64(len(data)),
			together: true,
			wantGets: 1,
		},
		{
			name:     "mid-body, in the same read as the bytes",
			after:    7,
			together: true,
			wantGets: 2,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, gets := newReadServer(t, data)
			r, err := f.Read(t.Context(), "file")
			require.NoError(t, err)
			defer r.Close()
			breakBody(r, tc.after, errStreamReset, tc.together)

			got, err := io.ReadAll(r)
			require.NoError(t, err)
			assert.Equal(t, data, string(got))
			assert.Len(t, gets(), tc.wantGets)
		})
	}
}

func TestFilesClientReadCanceledKeepsTheBreakError(t *testing.T) {
	const data = "0123456789abcdefghij"
	f, gets := newReadServer(t, data)
	ctx, cancel := context.WithCancel(t.Context())
	r, err := f.Read(ctx, "file")
	require.NoError(t, err)
	defer r.Close()
	breakBody(r, 7, errStreamReset, false)
	cancel()

	got, err := io.ReadAll(r)
	assert.Equal(t, errStreamReset, err)
	assert.Equal(t, data[:7], string(got))
	assert.Len(t, gets(), 1, "no resume is sent")
}

// A streamed copy can close the source while its read resumes, when the upload
// ends early: the resumed body is closed and not read.
func TestFilesClientReadClosedDuringResume(t *testing.T) {
	const data = "0123456789abcdefghij"
	arrived, release := make(chan struct{}), make(chan struct{})
	f, gets := newReadServer(t, data,
		readAnswer{cut: true, cutAfter: 7},
		readAnswer{arrived: arrived, release: release},
	)
	r, err := f.Read(t.Context(), "file")
	require.NoError(t, err)

	type result struct {
		got string
		err error
	}
	done := make(chan result)
	go func() {
		got, err := io.ReadAll(r)
		done <- result{string(got), err}
	}()
	<-arrived
	require.NoError(t, r.Close())
	close(release)

	res := <-done
	assert.EqualError(t, res.err, "unexpected EOF")
	assert.Equal(t, data[:7], res.got)
	assert.Len(t, gets(), 2)
	assert.True(t, r.(*resumingBody).isClosed())
}

// A connection that the HTTP/2 health check drops is matched by the end of the
// error message, so a failed resume keeps it there.
func TestFilesClientReadFailedResumeKeepsALostConnectionTransient(t *testing.T) {
	const data = "0123456789abcdefghij"
	f, gets := newReadServer(t, data, readAnswer{}, readAnswer{status: http.StatusForbidden})
	r, err := f.Read(t.Context(), "file")
	require.NoError(t, err)
	defer r.Close()
	lost := fmt.Errorf("response body: %w", errors.New("http2: client connection lost"))
	require.True(t, retry.IsTransientRead(t.Context(), lost))
	breakBody(r, 7, lost, false)

	_, err = io.ReadAll(r)
	assert.EqualError(t, err, "resuming the read failed (read /Volumes/main/schema/vol/file: Files API returned HTTP 403 Forbidden): response body: http2: client connection lost")
	assert.ErrorIs(t, err, lost)
	assert.True(t, retry.IsTransientRead(t.Context(), err))
	assert.Len(t, gets(), 2)
}

// closeThenFail closes the body, as another goroutine would, and then reports
// that the connection broke.
type closeThenFail struct {
	r   io.Closer
	err error
}

func (c closeThenFail) Read([]byte) (int, error) {
	_ = c.r.Close()
	return 0, c.err
}

// A Close that lands before the read reports its break sends no resume.
func TestFilesClientReadClosedBeforeTheBreak(t *testing.T) {
	const data = "0123456789abcdefghij"
	f, gets := newReadServer(t, data)
	r, err := f.Read(t.Context(), "file")
	require.NoError(t, err)
	b := r.(*resumingBody)
	b.body = struct {
		io.Reader
		io.Closer
	}{io.MultiReader(io.LimitReader(b.body, 7), closeThenFail{r, errStreamReset}), b.body}

	got, err := io.ReadAll(r)
	assert.Equal(t, errStreamReset, err)
	assert.Equal(t, data[:7], string(got))
	assert.Len(t, gets(), 1, "no resume is sent")
}
