package filer

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sync/atomic"
	"time"

	"github.com/databricks/cli/libs/env"
	"github.com/databricks/sdk-go/core/apierr"
	"github.com/databricks/sdk-go/core/apiretry"
	"github.com/databricks/sdk-go/core/ops"
	files "github.com/databricks/sdk-go/files/v2"
)

// downloadEngineEnvVar turns on the files/v2 download engine, which fs cp uses
// to download a UC Volume file to a local path. Unless it is set to true, fs cp
// reads the file with a single GET to the workspace.
const downloadEngineEnvVar = "DATABRICKS_FILES_DOWNLOAD_ENGINE"

// DownloadEngineEnabled reports whether fs cp downloads a UC Volume file to a
// local path through the download engine ([LocalDownloader]). It is off unless
// DATABRICKS_FILES_DOWNLOAD_ENGINE is set to true.
//
// Reads through [Filer.Read] (fs cat, remote-to-remote copies, a bundle's
// state and lock files) keep the single GET: the engine tries every endpoint
// before it reports a missing file, which added a median 0.65 s per probe in
// a running process and 2.2 s in a fresh CLI process, and a streamed read
// gains nothing from parallel ranges (kartik-test, 2026-12-03).
func DownloadEngineEnabled(ctx context.Context) bool {
	enabled, _ := env.GetBool(ctx, downloadEngineEnvVar)
	return enabled
}

// newFilePerm is the mode, before the umask, that LocalClient.Write gives a new
// file.
const newFilePerm fs.FileMode = 0o644

// linkFile is os.Link, replaced in tests by a filesystem without hard links.
var linkFile = os.Link

// LocalPath returns the path on the local filesystem of the file at name.
func (w *LocalClient) LocalPath(name string) (string, error) {
	return w.root.Join(name)
}

// LocalDownloader is a [Filer] that can download a file straight to a local
// path, which lets it resume a broken connection and fetch a large file in
// parallel ranges. [FilesClient] implements it.
type LocalDownloader interface {
	// DownloadTo downloads the file at name, of size bytes as the caller
	// already knows it (-1 if not known), to localPath. Without
	// [OverwriteIfExists] it fails with an error matching fs.ErrExist if
	// localPath exists, before downloading anything.
	DownloadTo(ctx context.Context, name, localPath string, size int64, mode ...WriteMode) error
}

// downloadMaxRetries caps the retries of retryBeforeFirstByte.
const downloadMaxRetries = 2

// retryBeforeFirstByte runs fn again, with the client for its presigned
// requests, after an API error with status 408, 429 or 5xx, while no presigned
// request has been sent and untouched reports that nothing was written.
//
// This retry exists only because files/v2 doesn't retry the HEAD it sends
// before a parallel download: a throttled or failed HEAD fails the download at
// once. It goes away once the CLI moves to a files/v2 that retries that HEAD.
// Every later request is the engine's to retry; once a request has reached
// storage, the download is not sent again.
func (w *FilesClient) retryBeforeFirstByte(ctx context.Context, untouched func() bool, fn func(transfer *http.Client) error) error {
	var presigned atomic.Bool
	transfer := *w.downloadPool()
	transfer.Transport = sawRequest{base: transfer.Transport, seen: &presigned}
	return ops.Execute(ctx, func(context.Context) error { return fn(&transfer) }, ops.WithRetrier(func() ops.Retrier {
		return &downloadRetrier{
			canceled:  func() bool { return ctx.Err() != nil },
			backoff:   w.retryBackoff,
			untouched: func() bool { return !presigned.Load() && untouched() },
		}
	}))
}

// sawRequest is a RoundTripper that records that a request was sent.
type sawRequest struct {
	base http.RoundTripper
	seen *atomic.Bool
}

func (s sawRequest) RoundTrip(r *http.Request) (*http.Response, error) {
	s.seen.Store(true)
	base := s.base
	if base == nil {
		base = http.DefaultTransport
	}
	return base.RoundTrip(r)
}

type downloadRetrier struct {
	// canceled reports whether the download's context ended, so that a canceled
	// download isn't retried.
	canceled func() bool
	backoff  ops.BackoffPolicy
	// untouched reports that no request reached storage and nothing was
	// written.
	untouched func() bool
	retries   int
}

func (r *downloadRetrier) IsRetriable(err error) (time.Duration, bool) {
	aerr, ok := errors.AsType[*apierr.APIError](err)
	if r.canceled() || r.retries >= downloadMaxRetries || !ok {
		return 0, false
	}
	status := aerr.HTTPStatusCode()
	if status != http.StatusRequestTimeout && status != http.StatusTooManyRequests && (status < 500 || status > 599) {
		return 0, false
	}
	if !r.untouched() {
		return 0, false
	}
	r.retries++
	// A Retry-After from the server lengthens the wait, as apiretry does for
	// readRetrier.
	return max(r.backoff.Delay(), apiretry.RetryDurationHint(err)), true
}

// DownloadTo downloads the file at name to localPath through the download
// engine. Where it can, the file is written to a temp file next to localPath
// (".download-" and a random suffix) and moved into place once complete, so a
// failed or interrupted download leaves localPath as it was: missing, or the
// old file. A process killed meanwhile leaves the temp file behind. The files
// written in place, listed below, can be left with partial contents.
//
// A new file gets the mode LocalClient.Write gives it, and a file created at
// localPath during the download is not replaced: the download then fails with
// an error matching fs.ErrExist. An existing file, with OverwriteIfExists,
// keeps its mode, and a symlink keeps pointing at its target, which is
// replaced; other links to the old file keep the old contents, and its owner
// and extended attributes are not carried over. A file the process can't
// write fails, as LocalClient.Write does. A file in a directory where no temp
// file can be created, a pipe, a device and a symlink that points nowhere are
// written in place, as LocalClient.Write does.
//
// A file rewritten in the same second as the HEAD that started its download
// isn't detected as changed: files/v2 guards ranges and resumes only with
// If-Unmodified-Since, which has one-second resolution. The fix is in the Go
// SDK.
func (w *FilesClient) DownloadTo(ctx context.Context, name, localPath string, size int64, mode ...WriteMode) error {
	absPath, err := w.root.Join(name)
	if err != nil {
		return err
	}
	parallel := parallelDownload(size)
	// Lstat, so that a symlink counts as existing, as for LocalClient.Write's
	// O_EXCL.
	_, err = os.Lstat(localPath)
	switch {
	case err == nil && !slices.Contains(mode, OverwriteIfExists):
		return fileAlreadyExistsError{path: localPath}
	case err == nil:
		err = w.downloadOver(ctx, absPath, localPath, parallel)
	case errors.Is(err, fs.ErrNotExist):
		err = w.downloadToNew(ctx, absPath, localPath, slices.Contains(mode, OverwriteIfExists), parallel)
	}
	if err != nil {
		return w.readError(ctx, name, absPath, err)
	}
	return nil
}

// downloadToNew downloads absPath to a temp file and links it at localPath,
// which fails if a file appeared there meanwhile, as an O_EXCL open would.
// Where hard links aren't supported, the temp file is renamed instead: with
// overwrite, over whatever is at localPath; without it, over a file claimed at
// localPath with O_EXCL first, so that a file that appeared meanwhile isn't
// replaced.
func (w *FilesClient) downloadToNew(ctx context.Context, absPath, localPath string, overwrite, parallel bool) error {
	temp, err := createDownloadTemp(localPath, 0)
	if errors.Is(err, fs.ErrNotExist) {
		return noSuchDirectoryError{path: localPath}
	}
	if err != nil {
		return err
	}
	defer os.Remove(temp)
	if err := w.downloadToTemp(ctx, absPath, temp, parallel); err != nil {
		return err
	}
	err = linkFile(temp, localPath)
	if errors.Is(err, fs.ErrExist) {
		return fileAlreadyExistsError{path: localPath}
	}
	if err == nil {
		return nil
	}
	if overwrite {
		return os.Rename(temp, localPath)
	}
	if err := claimNewFile(localPath); err != nil {
		return err
	}
	if err := os.Rename(temp, localPath); err != nil {
		// Leave localPath missing, as it was.
		_ = os.Remove(localPath)
		return err
	}
	return nil
}

// claimNewFile creates an empty file at localPath, failing as LocalClient.Write
// does if one is there.
func claimNewFile(localPath string) error {
	f, err := os.OpenFile(localPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, newFilePerm)
	if errors.Is(err, fs.ErrExist) {
		return fileAlreadyExistsError{path: localPath}
	}
	if err != nil {
		return err
	}
	return f.Close()
}

// downloadOver downloads absPath over the existing file at localPath: to a
// temp file renamed over it, or in place where that can't be done.
func (w *FilesClient) downloadOver(ctx context.Context, absPath, localPath string, parallel bool) error {
	// A symlink is followed, so that it keeps pointing at the replaced file. One
	// that points nowhere is written through, as LocalClient.Write does.
	target, err := filepath.EvalSymlinks(localPath)
	if err != nil {
		return w.downloadInPlace(ctx, absPath, localPath, parallel)
	}
	info, err := os.Stat(target)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return w.downloadInPlace(ctx, absPath, localPath, parallel)
	}
	// The rename needs only the directory to be writable: check the file is,
	// so that a read-only file fails as LocalClient.Write's O_TRUNC does.
	f, err := os.OpenFile(target, os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	temp, err := createDownloadTemp(target, info.Mode().Perm())
	if errors.Is(err, fs.ErrPermission) {
		// A writable file in a directory that isn't: in place, as today.
		return w.downloadInPlace(ctx, absPath, localPath, parallel)
	}
	if err != nil {
		return err
	}
	defer os.Remove(temp)
	if err := w.downloadToTemp(ctx, absPath, temp, parallel); err != nil {
		return err
	}
	// On Windows, the rename replaces an existing file too (MoveFileEx with
	// MOVEFILE_REPLACE_EXISTING), unless another process has it open.
	return os.Rename(temp, target)
}

// downloadToTemp downloads absPath into the empty temp file. A failure is
// retried only while the temp file is still empty.
func (w *FilesClient) downloadToTemp(ctx context.Context, absPath, temp string, parallel bool) error {
	untouched := func() bool {
		info, err := os.Stat(temp)
		return err == nil && info.Size() == 0
	}
	// The temp file exists, so the engine writes it in place.
	return w.retryBeforeFirstByte(ctx, untouched, func(transfer *http.Client) error {
		_, err := w.client.DownloadTo(ctx, absPath, temp, downloadOptions(transfer, parallel)...)
		return err
	})
}

// downloadInPlace downloads absPath into localPath, a file that can't be
// replaced, or a symlink that points nowhere, without a temp file. The
// download is retried only while a symlink still points nowhere: a pipe or a
// device can't tell whether bytes were written.
func (w *FilesClient) downloadInPlace(ctx context.Context, absPath, localPath string, parallel bool) error {
	untouched := func() bool {
		_, err := os.Stat(localPath)
		return errors.Is(err, fs.ErrNotExist)
	}
	return w.retryBeforeFirstByte(ctx, untouched, func(transfer *http.Client) error {
		_, err := w.client.DownloadTo(ctx, absPath, localPath, downloadOptions(transfer, parallel)...)
		return err
	})
}

// createDownloadTemp creates an empty temp file next to localPath, with perm,
// or else the mode (before the umask) LocalClient.Write gives a new file. The
// file is created with that mode, so it is never more permissive than the
// downloaded file will be: the umask can only narrow it, and a Chmod then
// undoes the umask for perm.
func createDownloadTemp(localPath string, perm fs.FileMode) (string, error) {
	dir := filepath.Dir(localPath)
	mode := perm
	if perm == 0 {
		mode = newFilePerm
	}
	for {
		var suffix [8]byte
		_, _ = rand.Read(suffix[:])
		temp := filepath.Join(dir, ".download-"+hex.EncodeToString(suffix[:]))
		f, err := os.OpenFile(temp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		if err := f.Close(); err != nil {
			_ = os.Remove(temp)
			return "", err
		}
		if perm != 0 {
			// Chmod, unlike the mode OpenFile takes, isn't subject to the umask, so
			// the file gets perm exactly.
			if err := os.Chmod(temp, perm); err != nil {
				_ = os.Remove(temp)
				return "", err
			}
		}
		return temp, nil
	}
}

// downloadParallelMinSize mirrors the size up to which files/v2 downloads a
// file sequentially even when asked for parallel ranges: the doc of
// files.WithDownloadParallel says "A file of at most 50 MiB ... downloaded
// sequentially". files/v2 doesn't export it.
const downloadParallelMinSize = 50 << 20

// parallelDownload reports whether a file of size bytes (-1 if not known) is
// downloaded in parallel ranges. Only a file over downloadParallelMinSize is:
// asked for ranges, files/v2 first sends a HEAD to size the file, which a
// smaller file doesn't need. A file of unknown size is, so that a large one
// still gets ranges. Never on Windows, where the engine downloads sequentially
// anyway and logs a warning for every file asked to do otherwise.
func parallelDownload(size int64) bool {
	return runtime.GOOS != "windows" && (size < 0 || size > downloadParallelMinSize)
}

// downloadOptions downloads in parallel ranges if parallel, and sends presigned
// GETs through transfer, which uses the client's connection pool.
func downloadOptions(transfer *http.Client, parallel bool) []files.DownloadOption {
	return []files.DownloadOption{
		files.WithDownloadParallel(parallel),
		files.WithDownloadTransferClient(transfer),
	}
}
