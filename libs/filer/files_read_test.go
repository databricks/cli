package filer

import (
	"cmp"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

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

func readAllOf(t *testing.T, f *FilesClient) (string, error) {
	t.Helper()
	r, err := f.Read(t.Context(), "file")
	require.NoError(t, err)
	defer r.Close()
	data, err := io.ReadAll(r)
	return string(data), err
}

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
	b := r.(*resumingBody)
	reset := errors.New("stream error: stream ID 1; INTERNAL_ERROR; received from peer")
	b.body = struct {
		io.Reader
		io.Closer
	}{io.MultiReader(io.LimitReader(b.body, 7), errorBody{reset}), b.body}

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
			wantErr: "unexpected EOF; the file changed before the read could resume",
			wantGet: 2,
		},
		{
			name: "the server ignores Range",
			answers: []readAnswer{
				{cut: true, cutAfter: 7},
				{ignoreRange: true},
			},
			wantErr: "unexpected EOF; resuming the read at byte 7 did not return the remaining 13 bytes",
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
			wantErr: "unexpected EOF; the file changed before the read could resume",
			wantGet: 2,
		},
		{
			name: "the resume fails",
			answers: []readAnswer{
				{cut: true, cutAfter: 7},
				{status: http.StatusForbidden},
			},
			wantErr: "unexpected EOF; resuming the read failed: read /Volumes/main/schema/vol/file: Files API returned HTTP 403 Forbidden",
			wantGet: 2,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, gets := newReadServer(t, data, tc.answers...)

			got, err := readAllOf(t, f)
			assert.EqualError(t, err, tc.wantErr)
			assert.Equal(t, data[:7], got, "no byte is read twice or from another version")
			assert.Len(t, gets(), tc.wantGet)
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
