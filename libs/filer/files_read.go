package filer

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"sync"

	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/retry"
	files "github.com/databricks/sdk-go/files/v2"
)

// readMaxResumesWithoutProgress caps the resumes of a read in a row that get
// no byte further, so that a file the server keeps cutting off at the same
// byte fails instead of looping.
const readMaxResumesWithoutProgress = 3

// readMaxResumes caps all the resumes of a read, so that a connection that
// keeps breaking after a few bytes fails instead of sending a GET per chunk.
const readMaxResumes = 10

// resumingBody is the body of a file that [FilesClient.Read] streams to its
// caller. When the connection breaks mid-body (an HTTP/2 stream reset, a
// connection cut early), it asks for the rest of the file with a Range GET
// guarded by If-Unmodified-Since, as the files/v2 download engine does for
// DownloadTo. Nothing else repeats a cut download: the SDK returns the body as
// it comes, and the transport retries only the JSON bodies it reads ahead.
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

	// mu guards body and closed: Close can come from another goroutine while a
	// Read resumes, as when a streamed copy's upload ends early.
	mu     sync.Mutex
	body   io.ReadCloser
	closed bool

	// err is the error of a resume that failed, which every later Read returns.
	err    error
	offset int64
	// stalled counts the resumes since a read last returned bytes.
	stalled int
	resumes int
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
	if b.err != nil {
		return 0, b.err
	}
	for {
		b.mu.Lock()
		body := b.body
		b.mu.Unlock()
		n, err := body.Read(p)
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
		_ = body.Close()
		if rerr := b.resume(err); rerr != nil {
			b.err = rerr
			return n, rerr
		}
		// Read from the new body rather than return no bytes and no error.
		if n > 0 {
			return n, nil
		}
	}
}

// resume replaces the broken body with the rest of the file from the current
// offset. It returns breakErr, with the reason in front, when it can't. Only
// breakErr is wrapped, and its message stays last: a caller must not take the
// resume's status for the file's (a 409 would read as an existing file), and a
// caller that retries a whole read on a cut body (retry.IsTransientRead, which
// matches a lost connection by the end of the message) still sees one.
func (b *resumingBody) resume(breakErr error) error {
	if b.lastModified == "" || b.size < 0 || b.stalled >= readMaxResumesWithoutProgress || b.resumes >= readMaxResumes || b.ctx.Err() != nil || b.isClosed() {
		return breakErr
	}
	b.stalled++
	b.resumes++
	log.Debugf(b.ctx, "resuming the read of %s at byte %d of %d after: %v", b.absPath, b.offset, b.size, breakErr)

	rng := fmt.Sprintf("bytes=%d-", b.offset)
	resp, err := b.client.client.DownloadFile(b.ctx, files.DownloadFileRequest{
		FilePath:          &b.absPath,
		Range:             &rng,
		IfUnmodifiedSince: &b.lastModified,
	}, b.client.readRetry())
	if httpStatus(err) == http.StatusPreconditionFailed {
		return fmt.Errorf("the file changed before the read could resume: %w", breakErr)
	}
	if err != nil {
		return fmt.Errorf("resuming the read failed (%s): %w", describeFilesError(err, "read", b.absPath).Error(), breakErr)
	}
	// A server that ignores Range answers with the whole file, and one that
	// ignores If-Unmodified-Since with another version of it: neither must be
	// appended to the part already read.
	want := b.size - b.offset
	if resp.ContentLength == nil || *resp.ContentLength != want {
		_ = resp.Contents.Close()
		return fmt.Errorf("resuming the read at byte %d did not return the remaining %d bytes: %w", b.offset, want, breakErr)
	}
	if resp.LastModified == nil || *resp.LastModified != b.lastModified {
		_ = resp.Contents.Close()
		return fmt.Errorf("the file changed before the read could resume: %w", breakErr)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		// Closed while the resume was on its way.
		_ = resp.Contents.Close()
		return breakErr
	}
	b.body = resp.Contents
	return nil
}

func (b *resumingBody) isClosed() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.closed
}

func (b *resumingBody) Close() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.closed = true
	return b.body.Close()
}
