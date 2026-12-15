package filer

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"time"

	"github.com/databricks/cli/libs/env"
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
	// DownloadTo downloads the file at name to localPath. Without
	// [OverwriteIfExists] it fails with an error matching fs.ErrExist if
	// localPath exists, before downloading anything.
	DownloadTo(ctx context.Context, name, localPath string, mode ...WriteMode) error
}

// downloadMaxRetries caps the retries of a download that failed before any
// byte reached its destination, on a transport error or a 502, 503 or 504. A
// 500 gets filesMaxServerErrorRetries, as reads had before the engine (see
// readRetrier).
const downloadMaxRetries = 2

// retryBeforeFirstByte runs fn again after a transport error or a status in
// filesReadRetryStatusCodes other than throttling (408, 429), while untouched
// reports that the failed attempt wrote nothing. The engine resumes a download
// once bytes have arrived, but it gives up on a resume that fails before a
// byte, doesn't retry a 500, and doesn't retry the HEAD it sends before a
// parallel download. This is the only retry loop outside the engine.
//
// Throttling isn't retried here: the engine retries it itself, for up to 5
// minutes on the last endpoint, and sending the whole download again would
// multiply that load on a throttled service. So a 408 or 429 on the HEAD
// before a parallel download isn't retried at all.
func (w *FilesClient) retryBeforeFirstByte(ctx context.Context, untouched func() bool, fn func() error) error {
	return ops.Execute(ctx, func(context.Context) error { return fn() }, ops.WithRetrier(func() ops.Retrier {
		return &downloadRetrier{
			canceled:  func() bool { return ctx.Err() != nil },
			backoff:   w.retryBackoff,
			untouched: untouched,
		}
	}))
}

type downloadRetrier struct {
	// canceled reports whether the download's context ended, so that a canceled
	// download isn't retried.
	canceled  func() bool
	backoff   ops.BackoffPolicy
	untouched func() bool
	retries   int
}

func (r *downloadRetrier) IsRetriable(err error) (time.Duration, bool) {
	limit := downloadMaxRetries
	switch status := httpStatus(err); {
	case r.canceled():
		return 0, false
	case status == http.StatusTooManyRequests || status == http.StatusRequestTimeout:
		return 0, false
	case status == http.StatusInternalServerError:
		limit = filesMaxServerErrorRetries
	case slices.Contains(filesReadRetryStatusCodes, status):
	case status < 0 && isTransportError(err):
	default:
		return 0, false
	}
	if r.retries >= limit || !r.untouched() {
		return 0, false
	}
	r.retries++
	// A Retry-After from the server lengthens the wait, as apiretry does for
	// readRetrier.
	return max(r.backoff.Delay(), apiretry.RetryDurationHint(err)), true
}

// isTransportError reports whether err is a request that got no answer, or
// whose body broke off.
func isTransportError(err error) bool {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	_, isURLError := errors.AsType[*url.Error](err)
	return isURLError || errors.Is(err, io.ErrUnexpectedEOF)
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
func (w *FilesClient) DownloadTo(ctx context.Context, name, localPath string, mode ...WriteMode) error {
	absPath, err := w.root.Join(name)
	if err != nil {
		return err
	}
	// Lstat, so that a symlink counts as existing, as for LocalClient.Write's
	// O_EXCL.
	_, err = os.Lstat(localPath)
	switch {
	case err == nil && !slices.Contains(mode, OverwriteIfExists):
		return fileAlreadyExistsError{path: localPath}
	case err == nil:
		err = w.downloadOver(ctx, absPath, localPath)
	case errors.Is(err, fs.ErrNotExist):
		err = w.downloadToNew(ctx, absPath, localPath, slices.Contains(mode, OverwriteIfExists))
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
func (w *FilesClient) downloadToNew(ctx context.Context, absPath, localPath string, overwrite bool) error {
	temp, err := createDownloadTemp(localPath, 0)
	if errors.Is(err, fs.ErrNotExist) {
		return noSuchDirectoryError{path: localPath}
	}
	if err != nil {
		return err
	}
	defer os.Remove(temp)
	if err := w.downloadToTemp(ctx, absPath, temp); err != nil {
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
func (w *FilesClient) downloadOver(ctx context.Context, absPath, localPath string) error {
	// A symlink is followed, so that it keeps pointing at the replaced file. One
	// that points nowhere is written through, as LocalClient.Write does.
	target, err := filepath.EvalSymlinks(localPath)
	if err != nil {
		return w.downloadInPlace(ctx, absPath, localPath)
	}
	info, err := os.Stat(target)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return w.downloadInPlace(ctx, absPath, localPath)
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
		return w.downloadInPlace(ctx, absPath, localPath)
	}
	if err != nil {
		return err
	}
	defer os.Remove(temp)
	if err := w.downloadToTemp(ctx, absPath, temp); err != nil {
		return err
	}
	// On Windows, the rename replaces an existing file too (MoveFileEx with
	// MOVEFILE_REPLACE_EXISTING), unless another process has it open.
	return os.Rename(temp, target)
}

// downloadToTemp downloads absPath into the empty temp file. A failure is
// retried only while the temp file is still empty.
func (w *FilesClient) downloadToTemp(ctx context.Context, absPath, temp string) error {
	untouched := func() bool {
		info, err := os.Stat(temp)
		return err == nil && info.Size() == 0
	}
	// The temp file exists, so the engine writes it in place.
	return w.retryBeforeFirstByte(ctx, untouched, func() error {
		_, err := w.client.DownloadTo(ctx, absPath, temp, w.downloadOptions()...)
		return err
	})
}

// downloadInPlace downloads absPath into localPath, a file that can't be
// replaced, or a symlink that points nowhere, without a temp file. The
// download is retried only while a symlink still points nowhere: a pipe or a
// device can't tell whether bytes were written.
func (w *FilesClient) downloadInPlace(ctx context.Context, absPath, localPath string) error {
	untouched := func() bool {
		_, err := os.Stat(localPath)
		return errors.Is(err, fs.ErrNotExist)
	}
	return w.retryBeforeFirstByte(ctx, untouched, func() error {
		_, err := w.client.DownloadTo(ctx, absPath, localPath, w.downloadOptions()...)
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

// downloadOptions downloads a large file in parallel ranges, except on
// Windows, where the engine downloads sequentially anyway and logs a warning
// for every file asked to do otherwise, and sends presigned GETs through the
// client's connection pool.
func (w *FilesClient) downloadOptions() []files.DownloadOption {
	return []files.DownloadOption{
		files.WithDownloadParallel(runtime.GOOS != "windows"),
		files.WithDownloadTransferClient(w.downloadPool()),
	}
}
