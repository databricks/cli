// Package retryfiler wraps a filer so that its calls retry on transient errors. It is separate
// from libs/retry so that libs/filer can use libs/retry without an import cycle.
package retryfiler

import (
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"slices"

	"github.com/databricks/cli/libs/filer"
	"github.com/databricks/cli/libs/retry"
)

// retryingFiler retries calls that fail with a transient server error and are safe to repeat.
type retryingFiler struct {
	filer.Filer

	// skipWrites passes Write through unchanged.
	skipWrites bool
}

// New wraps f so that Write, Read, ReadDir, Stat and Delete retry on transient errors.
// Only writes with [filer.OverwriteIfExists] are retried: they are idempotent, whereas repeating
// a write that does not overwrite could fail on the file its own earlier attempt created.
// A retried Delete treats a missing file as success, since the earlier attempt may have removed it.
// Mkdir is passed through.
func New(f filer.Filer) filer.Filer {
	return &retryingFiler{Filer: f}
}

// NewExceptWrites is like [New] but passes Write through without retrying.
// It suits callers that stream arbitrarily large bodies to Write: retrying those would mean
// buffering each non-seekable body in memory to replay it.
func NewExceptWrites(f filer.Filer) filer.Filer {
	return &retryingFiler{Filer: f, skipWrites: true}
}

// Unwrap returns the wrapped filer.
func (r *retryingFiler) Unwrap() filer.Filer {
	return r.Filer
}

func (r *retryingFiler) Write(ctx context.Context, path string, reader io.Reader, mode ...filer.WriteMode) error {
	if r.skipWrites || !slices.Contains(mode, filer.OverwriteIfExists) {
		return r.Filer.Write(ctx, path, reader, mode...)
	}

	// Every attempt needs the full contents, so rewind the reader or buffer it.
	rewind := func() (io.Reader, error) { return reader, nil }
	if seeker, ok := reader.(io.ReadSeeker); ok {
		start, err := seeker.Seek(0, io.SeekCurrent)
		if err != nil {
			return err
		}
		rewind = func() (io.Reader, error) {
			_, err := seeker.Seek(start, io.SeekStart)
			return reader, err
		}
	} else {
		body, err := io.ReadAll(reader)
		if err != nil {
			return err
		}
		rewind = func() (io.Reader, error) { return bytes.NewReader(body), nil }
	}

	// An overwrite is idempotent, so it can also retry the transport errors that retry.IsTransientRead covers.
	// The write takes With's context, so that the transport leaves the retries of its requests, such
	// as the mkdirs it may send, to With; a read of the write that fails the attempt, which
	// With repeats.
	_, err := retry.With(ctx, retry.IsTransientRead, func(ctx context.Context) (struct{}, error) {
		attempt, err := rewind()
		if err != nil {
			return struct{}{}, err
		}
		return struct{}{}, r.Filer.Write(ctx, path, attempt, mode...)
	})
	return err
}

func (r *retryingFiler) Read(ctx context.Context, path string) (io.ReadCloser, error) {
	return retry.With(ctx, retry.IsTransientRead, func(ctx context.Context) (io.ReadCloser, error) {
		return r.Filer.Read(ctx, path)
	})
}

func (r *retryingFiler) ReadDir(ctx context.Context, path string) ([]fs.DirEntry, error) {
	return retry.With(ctx, retry.IsTransientRead, func(ctx context.Context) ([]fs.DirEntry, error) {
		return r.Filer.ReadDir(ctx, path)
	})
}

func (r *retryingFiler) Stat(ctx context.Context, path string) (fs.FileInfo, error) {
	return retry.With(ctx, retry.IsTransientRead, func(ctx context.Context) (fs.FileInfo, error) {
		return r.Filer.Stat(ctx, path)
	})
}

func (r *retryingFiler) Delete(ctx context.Context, path string, mode ...filer.DeleteMode) error {
	return retry.Delete(ctx, isNotExist, func(ctx context.Context) error {
		return r.Filer.Delete(ctx, path, mode...)
	})
}

func isNotExist(err error) bool {
	return errors.Is(err, fs.ErrNotExist)
}
