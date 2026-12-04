package filer

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/service/files"
)

// Type that implements fs.DirEntry for DBFS.
type dbfsDirEntry struct {
	dbfsFileInfo
}

func (entry dbfsDirEntry) Type() fs.FileMode {
	return entry.Mode()
}

func (entry dbfsDirEntry) Info() (fs.FileInfo, error) {
	return entry.dbfsFileInfo, nil
}

// Type that implements fs.FileInfo for DBFS.
type dbfsFileInfo struct {
	fi files.FileInfo
}

func (info dbfsFileInfo) Name() string {
	return path.Base(info.fi.Path)
}

func (info dbfsFileInfo) Size() int64 {
	return info.fi.FileSize
}

func (info dbfsFileInfo) Mode() fs.FileMode {
	mode := fs.ModePerm
	if info.fi.IsDir {
		mode |= fs.ModeDir
	}
	return mode
}

func (info dbfsFileInfo) ModTime() time.Time {
	return time.UnixMilli(info.fi.ModificationTime)
}

func (info dbfsFileInfo) IsDir() bool {
	return info.fi.IsDir
}

func (info dbfsFileInfo) Sys() any {
	return info.fi
}

// DbfsClient implements the [Filer] interface for the DBFS backend.
type DbfsClient struct {
	workspaceClient *databricks.WorkspaceClient

	// File operations will be relative to this path.
	root WorkspaceRootPath
}

func NewDbfsClient(w *databricks.WorkspaceClient, root string) (Filer, error) {
	return &DbfsClient{
		workspaceClient: w,

		root: NewWorkspaceRootPath(root),
	}, nil
}

func (w *DbfsClient) Write(ctx context.Context, name string, reader io.Reader, mode ...WriteMode) error {
	absPath, err := w.root.Join(name)
	if err != nil {
		return err
	}

	fileMode := files.FileModeWrite
	if slices.Contains(mode, OverwriteIfExists) {
		fileMode |= files.FileModeOverwrite
	}

	// Issue info call before write because it automatically creates parent directories.
	//
	// For discussion: we could decide this is actually convenient, remove the call below,
	// and apply the same semantics for the WSFS filer.
	//
	if !slices.Contains(mode, CreateParentDirectories) {
		_, err = w.workspaceClient.Dbfs.GetStatusByPath(ctx, path.Dir(absPath))
		if err != nil {
			aerr, ok := errors.AsType[*apierr.APIError](err)
			if !ok {
				return err
			}

			// This API returns a 404 if the file doesn't exist.
			if aerr.StatusCode == http.StatusNotFound {
				if aerr.ErrorCode == "RESOURCE_DOES_NOT_EXIST" {
					return noSuchDirectoryError{path.Dir(absPath)}
				}
			}

			return err
		}
	}

	src := newDbfsUploadSource(reader)
	err = w.upload(ctx, absPath, fileMode, src)
	// The first attempt's mismatch, kept if the restart fails for another reason: the file at the
	// path is then still the too-long one.
	firstMismatch, _ := errors.AsType[dbfsSizeMismatchError](err)
	if isDbfsUploadRestartable(err) && src.rewind() {
		// The backend forgot the stream handle mid-upload, or a retried add-block
		// appended its block twice, so the file is wrong. Restart the whole
		// create/add-block/close sequence once. The first create succeeded, so
		// whatever is at the path now is this upload's own file; overwrite it even
		// if the caller did not ask to overwrite an existing file. A file another
		// writer created at the same path in between is replaced too.
		log.Debugf(ctx, "dbfs write to %s failed, restarting the upload: %s", absPath, err)
		err = w.upload(ctx, absPath, fileMode|files.FileModeOverwrite, src)
	}

	if err == nil {
		return nil
	}
	mismatch, isMismatch := errors.AsType[dbfsSizeMismatchError](err)
	if !isMismatch && firstMismatch.tooLong() {
		// The restart failed before it could replace the too-long file.
		err = fmt.Errorf("%w; restarting the upload failed: %w", firstMismatch, err)
		mismatch = firstMismatch
	}
	// Remove a file that is too long, so that a rerun without overwrite does not skip it as
	// already existing. A file that is too short isn't the doubled block this guards against,
	// so it is reported but left alone.
	if mismatch.tooLong() {
		if derr := w.workspaceClient.Dbfs.Delete(ctx, files.Delete{Path: absPath}); derr != nil {
			return fmt.Errorf("%w; removing the file failed: %w", err, derr)
		}
		return fmt.Errorf("%w; removed the file", err)
	}
	return err
}

// isDbfsUploadRestartable reports whether a failed upload left a file that a
// restart from the beginning of the source can fix.
func isDbfsUploadRestartable(err error) bool {
	mismatch, _ := errors.AsType[dbfsSizeMismatchError](err)
	return mismatch.tooLong() || isDbfsStreamLost(err)
}

// upload writes the content of src to absPath with one DBFS stream (create, add-block, close).
func (w *DbfsClient) upload(ctx context.Context, absPath string, fileMode files.FileMode, src io.Reader) error {
	handle, err := w.workspaceClient.Dbfs.Open(ctx, absPath, fileMode)
	if err != nil {
		aerr, ok := errors.AsType[*apierr.APIError](err)
		if !ok {
			return err
		}

		// This API returns a 400 if the file already exists.
		if aerr.StatusCode == http.StatusBadRequest {
			if aerr.ErrorCode == "RESOURCE_ALREADY_EXISTS" {
				return fileAlreadyExistsError{absPath}
			}
		}

		return err
	}

	n, err := io.Copy(handle, src)
	cerr := handle.Close()
	if err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}

	// An empty upload sends no add-block, so there is nothing to check.
	if n == 0 {
		return nil
	}

	// add-block appends to the stream and has no offset, so when the SDK retries
	// one that the backend already applied (after a connection reset, a timeout
	// or a 503), the block is written twice. Compare the size to catch that.
	info, err := w.statUploaded(ctx, absPath)
	if err != nil {
		return fmt.Errorf("dbfs upload to %s finished, but checking its size failed: %w", absPath, err)
	}
	if info.FileSize != n {
		return dbfsSizeMismatchError{path: absPath, expected: n, actual: info.FileSize}
	}
	return nil
}

// dbfsSizeMismatchError means that an uploaded file does not have the size of
// the content written to it.
type dbfsSizeMismatchError struct {
	path     string
	expected int64
	actual   int64
}

// tooLong reports whether the file is longer than what was written, as when an add-block was
// applied twice.
func (e dbfsSizeMismatchError) tooLong() bool {
	return e.actual > e.expected
}

// dbfsStatRetries is how many times statUploaded repeats a get-status answered with 500 or 504,
// which the SDK does not retry. The filer can't use libs/retry, which imports it.
const dbfsStatRetries = 2

// statUploaded returns the status of the file an upload just wrote. A failed size check fails a
// copy whose file may well be right, so it is retried like the other DBFS reads behind fs.
func (w *DbfsClient) statUploaded(ctx context.Context, absPath string) (*files.FileInfo, error) {
	for attempt := 0; ; attempt++ {
		info, err := w.workspaceClient.Dbfs.GetStatusByPath(ctx, absPath)
		aerr, ok := errors.AsType[*apierr.APIError](err)
		if err == nil || attempt >= dbfsStatRetries || !ok || (aerr.StatusCode != http.StatusInternalServerError && aerr.StatusCode != http.StatusGatewayTimeout) {
			return info, err
		}
		log.Debugf(ctx, "dbfs get-status of %s failed, retrying: %s", absPath, err)
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(dbfsStatPause(ctx)):
		}
	}
}

// dbfsStatPause is the pause between statUploaded's attempts: 1s, or the override that
// libs/retry reads too, so that tests don't wait.
func dbfsStatPause(ctx context.Context) time.Duration {
	if ms, err := strconv.Atoi(env.Get(ctx, "DATABRICKS_BUNDLE_RETRY_INTERVAL_MS")); err == nil {
		return time.Duration(ms) * time.Millisecond
	}
	return time.Second
}

func (e dbfsSizeMismatchError) Error() string {
	return fmt.Sprintf("dbfs upload to %s wrote %d bytes, but the file has %d bytes", e.path, e.expected, e.actual)
}

// isDbfsStreamLost reports whether err says that the DBFS backend no longer knows
// the stream handle of an upload. It happens transiently in CI on every cloud,
// for files of a few bytes, a few seconds after the handle was created.
func isDbfsStreamLost(err error) bool {
	aerr, ok := errors.AsType[*apierr.APIError](err)
	return ok && aerr.ErrorCode == "RESOURCE_DOES_NOT_EXIST" && strings.HasPrefix(aerr.Message, "No such stream with handle")
}

// dbfsReplayBufferSize is the largest non-seekable source that a DBFS upload
// keeps in memory so it can restart, after losing its stream handle or writing
// a file of the wrong size (a retried add-block applied twice). It caps
// memory, it is not an API limit. An upload that has read more than this from a
// non-seekable source is not restarted.
// A variable so tests can lower it.
var dbfsReplayBufferSize = 8 * 1024 * 1024 // 8 MiB

// dbfsUploadSource reads an upload's source and can rewind it to the start once.
// A seekable source is rewound with Seek. A non-seekable one (a remote file
// download, or a pipe, which is an *os.File whose Seek fails) is copied into a
// buffer while it is read, up to dbfsReplayBufferSize bytes.
type dbfsUploadSource struct {
	r io.Reader

	seeker io.Seeker
	start  int64

	buf      bytes.Buffer
	overflow bool
	replay   io.Reader
}

func newDbfsUploadSource(r io.Reader) *dbfsUploadSource {
	src := &dbfsUploadSource{r: r}
	if s, ok := r.(io.Seeker); ok {
		if start, err := s.Seek(0, io.SeekCurrent); err == nil {
			src.seeker = s
			src.start = start
		}
	}
	return src
}

func (s *dbfsUploadSource) Read(p []byte) (int, error) {
	if s.replay != nil {
		return s.replay.Read(p)
	}
	n, err := s.r.Read(p)
	if s.seeker == nil && !s.overflow {
		if s.buf.Len()+n > dbfsReplayBufferSize {
			s.overflow = true
			s.buf = bytes.Buffer{}
		} else {
			s.buf.Write(p[:n])
		}
	}
	return n, err
}

// rewind makes the next Read start from the beginning of the source again.
// It returns false if that is not possible. It works only once.
func (s *dbfsUploadSource) rewind() bool {
	if s.replay != nil {
		return false
	}
	if s.seeker != nil {
		if _, err := s.seeker.Seek(s.start, io.SeekStart); err != nil {
			return false
		}
		s.replay = s.r
		return true
	}
	if s.overflow {
		return false
	}
	s.replay = io.MultiReader(bytes.NewReader(s.buf.Bytes()), s.r)
	return true
}

func (w *DbfsClient) Read(ctx context.Context, name string) (io.ReadCloser, error) {
	absPath, err := w.root.Join(name)
	if err != nil {
		return nil, err
	}

	handle, err := w.workspaceClient.Dbfs.Open(ctx, absPath, files.FileModeRead)
	if err != nil {
		// Return error if file is a directory
		if strings.Contains(err.Error(), "cannot open directory for reading") {
			return nil, notAFile{absPath}
		}

		aerr, ok := errors.AsType[*apierr.APIError](err)
		if !ok {
			return nil, err
		}

		// This API returns a 404 if the file doesn't exist.
		if aerr.StatusCode == http.StatusNotFound {
			if aerr.ErrorCode == "RESOURCE_DOES_NOT_EXIST" {
				return nil, fileDoesNotExistError{absPath}
			}
		}

		return nil, err
	}

	// A DBFS handle open for reading does not need to be closed.
	return io.NopCloser(handle), nil
}

func (w *DbfsClient) Delete(ctx context.Context, name string, mode ...DeleteMode) error {
	absPath, err := w.root.Join(name)
	if err != nil {
		return err
	}

	// Illegal to delete the root path.
	if absPath == w.root.rootPath {
		return cannotDeleteRootError{}
	}

	// Issue info call before delete because delete succeeds if the specified path doesn't exist.
	//
	// For discussion: we could decide this is actually convenient, remove the call below,
	// and apply the same semantics for the WSFS filer.
	//
	_, err = w.workspaceClient.Dbfs.GetStatusByPath(ctx, absPath)
	if err != nil {
		aerr, ok := errors.AsType[*apierr.APIError](err)
		if !ok {
			return err
		}

		// This API returns a 404 if the file doesn't exist.
		if aerr.StatusCode == http.StatusNotFound {
			if aerr.ErrorCode == "RESOURCE_DOES_NOT_EXIST" {
				return fileDoesNotExistError{absPath}
			}
		}

		return err
	}

	recursive := slices.Contains(mode, DeleteRecursively)

	err = w.workspaceClient.Dbfs.Delete(ctx, files.Delete{
		Path:      absPath,
		Recursive: recursive,
	})

	// Return early on success.
	if err == nil {
		return nil
	}

	// Special handling of this error only if it is an API error.
	aerr, ok := errors.AsType[*apierr.APIError](err)
	if !ok {
		return err
	}

	switch aerr.StatusCode {
	case http.StatusBadRequest:
		// Anecdotally, this error is returned when attempting to delete a non-empty directory.
		if aerr.ErrorCode == "IO_ERROR" {
			return directoryNotEmptyError{absPath}
		}

		// Since 17th december we are observing the backend return an error_code of BAD_REQUEST
		// instead of IO_ERROR. Doing direct comparison on the error string instead.
		if strings.Contains(aerr.Message, "Directory is not empty. Use recursive delete or remove contents first.") {
			return directoryNotEmptyError{absPath}
		}
	}

	return err
}

func (w *DbfsClient) ReadDir(ctx context.Context, name string) ([]fs.DirEntry, error) {
	absPath, err := w.root.Join(name)
	if err != nil {
		return nil, err
	}

	res, err := w.workspaceClient.Dbfs.ListByPath(ctx, absPath)
	if err != nil {
		aerr, ok := errors.AsType[*apierr.APIError](err)
		if !ok {
			return nil, err
		}

		// This API returns a 404 if the file doesn't exist.
		if aerr.StatusCode == http.StatusNotFound {
			if aerr.ErrorCode == "RESOURCE_DOES_NOT_EXIST" {
				return nil, noSuchDirectoryError{absPath}
			}
		}

		return nil, err
	}

	if len(res.Files) == 1 && res.Files[0].Path == absPath {
		return nil, notADirectory{absPath}
	}

	info := make([]fs.DirEntry, len(res.Files))
	for i, v := range res.Files {
		info[i] = dbfsDirEntry{fi: v}
	}

	// Sort by name for parity with os.ReadDir.
	slices.SortFunc(info, func(a, b fs.DirEntry) int { return cmp.Compare(a.Name(), b.Name()) })
	return info, nil
}

func (w *DbfsClient) Mkdir(ctx context.Context, name string) error {
	dirPath, err := w.root.Join(name)
	if err != nil {
		return err
	}

	return w.workspaceClient.Dbfs.MkdirsByPath(ctx, dirPath)
}

func (w *DbfsClient) Stat(ctx context.Context, name string) (fs.FileInfo, error) {
	absPath, err := w.root.Join(name)
	if err != nil {
		return nil, err
	}

	info, err := w.workspaceClient.Dbfs.GetStatusByPath(ctx, absPath)
	if err != nil {
		aerr, ok := errors.AsType[*apierr.APIError](err)
		if !ok {
			return nil, err
		}

		// This API returns a 404 if the file doesn't exist.
		if aerr.StatusCode == http.StatusNotFound {
			if aerr.ErrorCode == "RESOURCE_DOES_NOT_EXIST" {
				return nil, fileDoesNotExistError{absPath}
			}
		}

		return nil, err
	}

	return dbfsFileInfo{*info}, nil
}
