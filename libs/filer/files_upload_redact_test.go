package filer

import (
	"bytes"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/testserver"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A part PUT that fails once another part has landed ends the upload with the
// part's error, which names the presigned URL: its signature must not show.
func TestFilesClientUploadErrorLeavesOutPresignedQuery(t *testing.T) {
	// Cloud storage: part 1 lands, the others get their connection reset after
	// part 1 has landed, so the upload can't move on to another endpoint.
	storage := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("part") == "1" {
			_, _ = io.Copy(io.Discard, r.Body)
			w.Header().Set("ETag", `"e1"`)
			return
		}
		_, _ = io.CopyN(io.Discard, r.Body, 1<<20)
		time.Sleep(500 * time.Millisecond)
		conn, _, err := w.(http.Hijacker).Hijack()
		if err != nil {
			return
		}
		_ = conn.(*net.TCPConn).SetLinger(0)
		_ = conn.Close()
	}))
	t.Cleanup(storage.Close)

	server := testserver.New(t)
	host := strings.TrimPrefix(server.URL, "http://")
	server.Handle("GET", "/api/2.0/fs/endpoints", func(testserver.Request) any {
		return testserver.Response{Body: map[string]any{"endpoints": []map[string]any{
			{"api": "IO_OFFLOAD", "scheme": "http", "hostname": host, "multipart_upload_supported": true},
		}}}
	})
	server.Handle("HEAD", "/api/2.0/fs/directories/{path...}", ok)
	server.Handle("HEAD", "/api/2.0/fs/files/{path...}", func(testserver.Request) any {
		return testserver.Response{StatusCode: http.StatusNotFound, Body: []byte{}}
	})
	server.Handle("POST", "/api/2.0/fs/files/{path...}", func(req testserver.Request) any {
		if req.URL.Query().Get("action") == "initiate-upload" {
			return testserver.Response{Body: map[string]any{"multipart_upload": map[string]string{"session_token": "s"}}}
		}
		return testserver.Response{Body: map[string]any{}}
	})
	// The workspace's single-shot PUT fails too, in case the upload walks on.
	server.Handle("PUT", "/api/2.0/fs/files/{path...}", func(testserver.Request) any {
		return testserver.Response{StatusCode: http.StatusInternalServerError, Body: map[string]string{"error_code": "INTERNAL_ERROR", "message": "single shot"}}
	})
	server.Handle("POST", "/api/2.0/fs/create-upload-part-urls", func(req testserver.Request) any {
		var body struct {
			Start int `json:"start_part_number"`
			Count int `json:"count"`
		}
		_ = json.Unmarshal(req.Body, &body)
		var urls []map[string]any
		for i := body.Start; i < body.Start+body.Count; i++ {
			urls = append(urls, map[string]any{"part_number": i, "url": storage.URL + "/part?part=" + strconv.Itoa(i) + "&X-Databricks-Signature=SECRET"})
		}
		return testserver.Response{Body: map[string]any{"upload_part_urls": urls}}
	})
	f := newFilesClientWithFastRetries(t, server)

	ctx := env.Set(t.Context(), multipartUploadEnvVar, "true")
	err := f.Write(ctx, "big.bin", bytes.NewReader(make([]byte, 60<<20)))
	require.Error(t, err)
	// The part's own error, so the case this test is about. files v0.10.0 and
	// later drop the query from it themselves; redactURLQuery covers older ones.
	assert.Contains(t, err.Error(), `Put "`+storage.URL+`/part`)
	assert.NotContains(t, err.Error(), "SECRET")
}
