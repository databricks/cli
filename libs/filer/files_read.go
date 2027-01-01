package filer

import (
	"context"
	"fmt"
	"io"
	"net/http"

	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/retry"
	files "github.com/databricks/sdk-go/files/v2"
)

// readMaxResumesWithoutProgress caps the resumes of a read in a row that get
// no byte further, so that a file the server keeps cutting off at the same
// byte fails instead of looping.
const readMaxResumesWithoutProgress = 3

// resumingBody is the body of a file that [FilesClient.Read] streams to its
// caller. When the connection breaks mid-body (an HTTP/2 stream reset, a
// connection cut early), it asks for the rest of the file with a Range GET
// guarded by If-Unmodified-Since, as the files/v2 download engine does for
// DownloadTo. The transport can't repeat such a read itself: it buffers only
// small bodies, and this one may be read slowly by a pipe (fs cat).
//
// Like the engine, it doesn't notice a file rewritten within the same second
// as its first GET: If-Unmodified-Since has one-second resolution.
type resumingBody struct {
	ctx     context.Context
	client  *FilesClient
	absPath string

	// lastModified and size are those of the file the first GET returned. A read
	// without either isn't resumed.
	lastModified string
	size         int64

	body   io.ReadCloser
	offset int64
	// stalled counts the resumes since a read last returned bytes.
	stalled int
}

func newResumingBody(ctx context.Context, client *FilesClient, absPath string, resp *files.DownloadFileResponse) *resumingBody {
	b := &resumingBody{
		ctx:     ctx,
		client:  client,
		absPath: absPath,
		size:    -1,
		body:    resp.Contents,
	}
	if resp.LastModified != nil {
		b.lastModified = *resp.LastModified
	}
	if resp.ContentLength != nil {
		b.size = *resp.ContentLength
	}
	return b
}

func (b *resumingBody) Read(p []byte) (int, error) {
	n, err := b.body.Read(p)
	b.offset += int64(n)
	if n > 0 {
		b.stalled = 0
	}
	if err == nil || err == io.EOF || !retry.IsTransientRead(b.ctx, err) {
		return n, err
	}
	// The connection broke after the last byte, before the stream ended.
	if b.offset == b.size {
		return n, io.EOF
	}
	if rerr := b.resume(err); rerr != nil {
		b.body = errorBody{rerr}
		return n, rerr
	}
	return n, nil
}

// resume replaces the broken body with the rest of the file from the current
// offset. It returns breakErr, with the reason, when it can't.
func (b *resumingBody) resume(breakErr error) error {
	_ = b.body.Close()
	if b.lastModified == "" || b.size < 0 || b.stalled >= readMaxResumesWithoutProgress || b.ctx.Err() != nil {
		return breakErr
	}
	b.stalled++
	log.Debugf(b.ctx, "resuming the read of %s at byte %d of %d after: %v", b.absPath, b.offset, b.size, breakErr)

	rng := fmt.Sprintf("bytes=%d-", b.offset)
	resp, err := b.client.client.DownloadFile(b.ctx, files.DownloadFileRequest{
		FilePath:          &b.absPath,
		Range:             &rng,
		IfUnmodifiedSince: &b.lastModified,
	}, b.client.readRetry())
	if httpStatus(err) == http.StatusPreconditionFailed {
		return fmt.Errorf("%w; the file changed before the read could resume", breakErr)
	}
	if err != nil {
		return fmt.Errorf("%w; resuming the read failed: %w", breakErr, err)
	}
	// A server that ignores Range answers with the whole file, which must not
	// be appended to the part already read.
	if want := b.size - b.offset; resp.ContentLength == nil || *resp.ContentLength != want {
		_ = resp.Contents.Close()
		return fmt.Errorf("%w; resuming the read at byte %d did not return the remaining %d bytes", breakErr, b.offset, want)
	}
	b.body = resp.Contents
	return nil
}

func (b *resumingBody) Close() error {
	return b.body.Close()
}

// errorBody replaces the body of a read whose resume failed, so that later
// reads fail the same way.
type errorBody struct{ err error }

func (e errorBody) Read([]byte) (int, error) { return 0, e.err }
func (e errorBody) Close() error             { return nil }
