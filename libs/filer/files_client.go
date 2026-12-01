package filer

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"path"
	"slices"
	"sync"
	"syscall"
	"time"

	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/sdkgo"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/config"
	"github.com/databricks/sdk-go/core/apierr"
	"github.com/databricks/sdk-go/core/apiretry"
	"github.com/databricks/sdk-go/core/ops"
	files "github.com/databricks/sdk-go/files/v2"
	"github.com/databricks/sdk-go/options/call"
	"golang.org/x/sync/errgroup"
)

// cloudResponseHeaderTimeout bounds the wait for a cloud storage response header
// on a large-file part transfer. It matches the files/v2 engine's own default.
const cloudResponseHeaderTimeout = 60 * time.Second

// httpStatus returns the HTTP status code of err if it is (or wraps) an
// [apierr.APIError], and -1 otherwise. The filer keys its error mapping off the
// HTTP status rather than the SDK's canonical codes.Code: the Files API reports
// "path already exists" as 409 Conflict, which the SDK maps to codes.Aborted
// (not codes.AlreadyExists), so matching on the code would miss it.
func httpStatus(err error) int {
	if aerr, ok := errors.AsType[*apierr.APIError](err); ok {
		return aerr.HTTPStatusCode()
	}
	return -1
}

// filesRetryStatusCodes are the HTTP statuses on which Files API calls are
// retried; the same set files/v2 retries for its own upload control-plane calls.
// Throttled cloud storage comes back as 429 RESOURCE_EXHAUSTED (e.g. "AWS S3 is
// throttling requests; try again later."), which asks the caller to retry.
// files/v2 retries nothing unless the caller passes a retrier, so the filer
// supplies one to keep the retries the databricks-sdk-go client used to do.
var filesRetryStatusCodes = []int{
	http.StatusRequestTimeout,     // 408
	http.StatusTooManyRequests,    // 429
	http.StatusBadGateway,         // 502
	http.StatusServiceUnavailable, // 503
	http.StatusGatewayTimeout,     // 504
}

// filesReadRetryStatusCodes add 500 to filesRetryStatusCodes for read-only
// calls (metadata, download, list): a retry cannot apply anything twice there,
// so a transient server error is worth retrying too. Writes and deletes are not
// retried on 500 because the failed attempt may have been applied.
var filesReadRetryStatusCodes = append(slices.Clone(filesRetryStatusCodes), http.StatusInternalServerError)

// filesMaxServerErrorRetries bounds the retries on 500 within one call, so a
// 500 that does not clear (e.g. on one broken path) still fails in seconds.
const filesMaxServerErrorRetries = 3

// filesMaxRetries bounds the retries of one call. Non-streaming files/v2 calls
// also have a 5 minute SDK timeout, but the single-shot upload retried by the
// filer itself does not.
const filesMaxRetries = 10

// filesRetryBackoff is the default delay policy between retries.
var filesRetryBackoff = ops.BackoffPolicy{Initial: time.Second, Maximum: 10 * time.Second}

// cappedRetrier stops retrying after filesMaxRetries retries.
type cappedRetrier struct {
	ops.Retrier
	retries int
}

func (r *cappedRetrier) IsRetriable(err error) (time.Duration, bool) {
	if r.retries >= filesMaxRetries {
		return 0, false
	}
	r.retries++
	return r.Retrier.IsRetriable(err)
}

// readRetrier is a cappedRetrier that also stops after
// filesMaxServerErrorRetries retries on 500.
type readRetrier struct {
	cappedRetrier
	serverErrors int
}

func (r *readRetrier) IsRetriable(err error) (time.Duration, bool) {
	if httpStatus(err) == http.StatusInternalServerError {
		if r.serverErrors >= filesMaxServerErrorRetries {
			return 0, false
		}
		r.serverErrors++
	}
	return r.cappedRetrier.IsRetriable(err)
}

// deleteRetrier is a cappedRetrier that records whether it retried an attempt
// that may have been applied. A 429 or a refused connection means the backend
// did not act; after any other retried error (a 5xx or 408 from a gateway, a
// reset connection) the delete may have gone through, and its retry then gets
// 404 for a path that is gone as asked. This matches libs/retry, which forgives
// a 404 after any of its own retries; it does not retry 429 or refused
// connections.
type deleteRetrier struct {
	*cappedRetrier
	retriedAppliedAttempt bool
}

func (r *deleteRetrier) IsRetriable(err error) (time.Duration, bool) {
	delay, ok := r.cappedRetrier.IsRetriable(err)
	notApplied := httpStatus(err) == http.StatusTooManyRequests || errors.Is(err, syscall.ECONNREFUSED)
	if ok && !notApplied {
		r.retriedAppliedAttempt = true
	}
	return delay, ok
}

// As of 19th Feb 2024, the Files API backend has a rate limit of 10 concurrent
// requests and 100 QPS. We limit the number of concurrent requests to 5 to
// avoid hitting the rate limit.
const maxFilesRequestsInFlight = 5

// Type that implements fs.FileInfo for the Files API.
// This is required for the filer.Stat() method.
type filesApiFileInfo struct {
	absPath      string
	isDir        bool
	fileSize     int64
	lastModified int64
}

func (info filesApiFileInfo) Name() string {
	return path.Base(info.absPath)
}

func (info filesApiFileInfo) Size() int64 {
	return info.fileSize
}

func (info filesApiFileInfo) Mode() fs.FileMode {
	mode := fs.ModePerm
	if info.isDir {
		mode |= fs.ModeDir
	}
	return mode
}

func (info filesApiFileInfo) ModTime() time.Time {
	return time.UnixMilli(info.lastModified)
}

func (info filesApiFileInfo) IsDir() bool {
	return info.isDir
}

func (info filesApiFileInfo) Sys() any {
	return nil
}

// Type that implements fs.DirEntry for the Files API.
// This is required for the filer.ReadDir() method.
type filesApiDirEntry struct {
	i filesApiFileInfo
}

func (e filesApiDirEntry) Name() string {
	return e.i.Name()
}

func (e filesApiDirEntry) IsDir() bool {
	return e.i.IsDir()
}

func (e filesApiDirEntry) Type() fs.FileMode {
	return e.i.Mode()
}

func (e filesApiDirEntry) Info() (fs.FileInfo, error) {
	return e.i, nil
}

// uploadConcurrency bounds the concurrent part uploads of a large-file
// (multipart) write. Parts go to cloud storage rather than the rate-limited
// Files API, so this can fan out wider than the file-level copy parallelism.
const uploadConcurrency = 64

// multipartUploadEnvVar is the kill switch for the files/v2 upload engine, which
// is on by default for Volumes writes: set to a false value, Write sends a
// single-shot PUT (via the files/v2 UploadFile endpoint) to the workspace host
// instead. Users on networks that admit only the workspace host rely on it, so
// it must not be removed or renamed without a deprecation. The name predates
// the default: it turned the engine on while it was experimental.
const multipartUploadEnvVar = "DATABRICKS_EXPERIMENTAL_MULTIPART_UPLOAD"

// MultipartUploadEnabled reports whether files written to UC Volumes go through
// the files/v2 upload engine: unless DATABRICKS_EXPERIMENTAL_MULTIPART_UPLOAD is
// set to a value that isn't true. The engine asks the workspace which hosts to
// use for every file and splits large ones into parts; turned off, every file
// goes in a single-shot PUT to the workspace host. Both paths use the files/v2
// client. A set value is read as it was while the engine
// was off by default, so an empty or unparsable value still turns it off.
func MultipartUploadEnabled(ctx context.Context) bool {
	enabled, set := env.GetBool(ctx, multipartUploadEnvVar)
	return enabled || !set
}

// uploadProgressKey is the context key for an optional large-file upload
// progress callback.
type uploadProgressKey struct{}

// WithUploadProgress returns a context carrying a progress callback for
// large-file (multipart) uploads. FilesClient.Write forwards it to the upload
// engine; it has no effect on writes that do not go through the engine (small
// files, non-seekable streams, non-Volumes targets, or when multipart upload is
// disabled).
func WithUploadProgress(ctx context.Context, fn files.ProgressFunc) context.Context {
	return context.WithValue(ctx, uploadProgressKey{}, fn)
}

func uploadProgressFromContext(ctx context.Context) files.ProgressFunc {
	fn, _ := ctx.Value(uploadProgressKey{}).(files.ProgressFunc)
	return fn
}

// FilesClient implements the [Filer] interface for the Files API backend.
type FilesClient struct {
	client *files.Client

	// File operations will be relative to this path.
	root WorkspaceRootPath

	// Large files are uploaded with the multipart engine. The limiter and transfer
	// client are shared across every Write on this filer, so concurrent uploads
	// (e.g. fs cp -r) draw from one bounded budget and one connection pool.
	limiter        files.Limiter
	transferClient *http.Client

	// retryBackoff is copied into a fresh retrier for every call.
	retryBackoff ops.BackoffPolicy

	// downloadPool returns the HTTP client for the presigned GETs of
	// DownloadTo, shared by all the client's downloads and created on first
	// use (see connectionPool).
	downloadPool func() *http.Client
}

func (w *FilesClient) newCappedRetrier() *cappedRetrier {
	return &cappedRetrier{Retrier: apiretry.NewRetrier(w.retryBackoff, apiretry.RetrierConfig{StatusCodes: filesRetryStatusCodes})}
}

func (w *FilesClient) newRetrier() ops.Retrier {
	return w.newCappedRetrier()
}

func (w *FilesClient) newReadRetrier() ops.Retrier {
	inner := apiretry.NewRetrier(w.retryBackoff, apiretry.RetrierConfig{StatusCodes: filesReadRetryStatusCodes})
	return &readRetrier{Retrier: inner}
}

// retry is the call option that retries a files/v2 call on throttling.
func (w *FilesClient) retry() call.Option {
	return call.WithRetrier(w.newRetrier)
}

// deleteRetry is retry for deletes. The returned retrier tells whether an
// attempt that may have been applied was retried.
func (w *FilesClient) deleteRetry() (call.Option, *deleteRetrier) {
	r := &deleteRetrier{cappedRetrier: w.newCappedRetrier()}
	return call.WithRetrier(func() ops.Retrier { return r }), r
}

// readRetry is retry for read-only calls, which are also retried on 500.
func (w *FilesClient) readRetry() call.Option {
	return call.WithRetrier(w.newReadRetrier)
}

// filesAPIError describes a Files API error that carries no message. The files/v2
// error text is "databricks-api error: " plus the message from the JSON body, so
// an error with no body (every failed HEAD) or a non-JSON one (e.g. from a proxy)
// would otherwise print as "databricks-api error: " with no status or path.
type filesAPIError struct {
	op      string
	absPath string
	err     *apierr.APIError
}

func (e filesAPIError) Error() string {
	status := e.err.HTTPStatusCode()
	msg := fmt.Sprintf("%s %s: Files API returned HTTP %d", e.op, e.absPath, status)
	// Non-standard codes such as 520 have no status text.
	if text := http.StatusText(status); text != "" {
		msg += " " + text
	}
	// A JSON body can carry an error_code without a message.
	var body struct {
		ErrorCode string `json:"error_code"`
	}
	if json.Unmarshal(e.err.HTTPBody(), &body) == nil && body.ErrorCode != "" {
		msg += " (" + body.ErrorCode + ")"
	}
	return msg
}

func (e filesAPIError) Unwrap() error {
	return e.err
}

// describeFilesError returns err, or a [filesAPIError] for it if err is a
// files/v2 HTTP error without a message.
func describeFilesError(err error, op, absPath string) error {
	// Only a bare error: a wrapped one already has context from its wrapper.
	aerr, ok := err.(*apierr.APIError) //nolint:errorlint // must not match wrapped errors
	if !ok || aerr.Message() != "" || aerr.HTTPStatusCode() < 0 {
		return err
	}
	return filesAPIError{op: op, absPath: absPath, err: aerr}
}

func NewFilesClient(ctx context.Context, w *databricks.WorkspaceClient, root string) (Filer, error) {
	c, err := newFilesAPIClient(ctx, w.Config)
	if err != nil {
		return nil, err
	}

	return &FilesClient{
		client: c,

		root: NewWorkspaceRootPath(root),

		limiter:        files.NewLimiter(uploadConcurrency),
		transferClient: newTransferClient(uploadConcurrency),
		retryBackoff:   filesRetryBackoff,
		downloadPool:   sync.OnceValue(func() *http.Client { return newDownloadPool(downloadConnections) }),
	}, nil
}

// newTransferClient returns an HTTP client for the cloud-leg part transfers of a
// large-file upload, sized for n concurrent transfers so idle connections are
// reused rather than re-dialed (Go's default of 2 per host would force
// re-dialing). It attaches no Databricks credentials (presigned URLs are
// self-authenticating) and sets no whole-request timeout, which would abort a
// legitimately long transfer; the upload is bounded by its context instead.
// files/v2 builds an equivalent client internally when one is not supplied; this
// filer supplies a shared one so all writes on it draw from a single pool.
func newTransferClient(n int) *http.Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.ResponseHeaderTimeout = cloudResponseHeaderTimeout
	transport.MaxIdleConnsPerHost = n
	transport.MaxIdleConns = max(transport.MaxIdleConns, n)
	return &http.Client{Transport: transport}
}

// newFilesAPIClient builds the files/v2 client from the CLI's already resolved
// config, reusing its auth instead of re-reading a profile. cfg is passed by
// pointer because config.Config embeds a sync.Mutex and must not be copied.
// It takes only sdkgo.ConfigOptions because the filer retries its calls itself
// and relies on the files/v2 call timeouts.
func newFilesAPIClient(ctx context.Context, cfg *config.Config) (*files.Client, error) {
	return files.NewClient(ctx, sdkgo.ConfigOptions(cfg)...)
}

func (w *FilesClient) Write(ctx context.Context, name string, reader io.Reader, mode ...WriteMode) error {
	absPath, err := w.root.Join(name)
	if err != nil {
		return err
	}

	// Check that target path exists if CreateParentDirectories mode is not set
	if !slices.Contains(mode, CreateParentDirectories) {
		dir := path.Dir(absPath)
		_, err := w.client.GetDirectoryMetadata(ctx, files.GetDirectoryMetadataRequest{DirectoryPath: &dir}, w.readRetry())
		if err != nil {
			// This API returns a 404 if the directory doesn't exist.
			if httpStatus(err) == http.StatusNotFound {
				return noSuchDirectoryError{dir}
			}
			return describeFilesError(err, "stat", dir)
		}
	}

	overwrite := slices.Contains(mode, OverwriteIfExists)

	// Unless multipart upload is turned off, seekable uploads go through the
	// files/v2 upload engine, which sends small files in a single PUT and splits
	// large ones into parts. Non-seekable streams and the turned-off case use the
	// single-shot UploadFile endpoint below: the former to avoid buffering the
	// whole stream in memory (uploadFile buffers only small ones, to retry them),
	// the latter to keep a plain PUT available as a fallback. The engine
	// recovers an io.ReaderAt for concurrent positioned reads when the source
	// provides one (a local file).
	if engineReader, ok := uploadEngineReader(ctx, reader); ok {
		opts := []files.UploadOption{
			files.WithOverwrite(overwrite),
			files.WithLimiter(w.limiter),
			files.WithTransferClient(w.transferClient),
		}
		// A caller (fs cp) can attach a progress callback via the context to
		// render an upload bar; it is absent for other writers (e.g. bundle).
		if fn := uploadProgressFromContext(ctx); fn != nil {
			opts = append(opts, files.WithProgress(fn))
		}
		_, uerr := w.client.Upload(ctx, absPath, engineReader, opts...)
		return describeFilesError(mapUploadError(uerr, absPath), "write", absPath)
	}

	err = w.uploadFile(ctx, absPath, reader, overwrite)
	if err == nil {
		return nil
	}

	// This API returns 409 if a file already exists at the path.
	if httpStatus(err) == http.StatusConflict {
		return fileAlreadyExistsError{absPath}
	}
	return describeFilesError(err, "write", absPath)
}

// filesReplayBufferSize is the largest non-seekable upload that is buffered in
// memory so it can be retried. fs cp between remote paths (Volumes or DBFS to
// Volumes) streams the source download into the upload, so without the buffer
// a single 503 fails the copy. Larger streams get one attempt.
//
// 8 MiB is not an API limit; it caps memory. With fs cp's default concurrency
// of 8, at most 64 MiB is buffered at once, and most files copied with fs cp
// (code, notebooks, configs) are well below it. A variable so tests can lower it.
var filesReplayBufferSize = 8 * 1024 * 1024 // 8 MiB

// filesReplayReadSize is the size of the reads replayable makes from the
// source. It matches the DBFS read limit: /api/2.0/dbfs/read returns at most
// 1 MiB per call, and the SDK's DBFS read handle makes one call per Read.
const filesReplayReadSize = 1024 * 1024 // 1 MiB

// replayable returns a reader that can be rewound to start before each upload
// attempt. A non-seekable reader (including a pipe, which is an *os.File whose
// Seek fails) is read into memory if it is at most filesReplayBufferSize bytes;
// otherwise stream holds the bytes read so far followed by the
// rest of reader, to be sent once.
func replayable(reader io.Reader) (rs io.ReadSeeker, start int64, stream io.Reader, err error) {
	if s, ok := reader.(io.ReadSeeker); ok {
		if start, err := s.Seek(0, io.SeekCurrent); err == nil {
			return s, start, nil, nil
		}
	}
	// io.ReadAll asks for small, growing chunks; reading through
	// filesReplayReadSize keeps a DBFS source to one API call per MiB.
	br := bufio.NewReaderSize(reader, filesReplayReadSize)
	head, err := io.ReadAll(io.LimitReader(br, int64(filesReplayBufferSize)+1))
	if err != nil {
		return nil, 0, nil, fmt.Errorf("reading upload body: %w", err)
	}
	if len(head) > filesReplayBufferSize {
		return nil, 0, io.MultiReader(bytes.NewReader(head), br), nil
	}
	return bytes.NewReader(head), 0, nil, nil
}

// uploadFile sends reader in a single PUT. files/v2 rejects a retrier on this
// call because it cannot replay a streamed body, so the filer retries it here
// with a reader from replayable, rewound to its starting offset each attempt.
func (w *FilesClient) uploadFile(ctx context.Context, absPath string, reader io.Reader, overwrite bool) error {
	seeker, start, stream, err := replayable(reader)
	if err != nil {
		return err
	}
	if stream != nil {
		return w.putFile(ctx, absPath, io.NopCloser(stream), overwrite)
	}
	return ops.Execute(ctx, func(ctx context.Context) error {
		if _, err := seeker.Seek(start, io.SeekStart); err != nil {
			return err
		}
		body := &attemptBody{r: seeker}
		err := w.putFile(ctx, absPath, body, overwrite)
		body.Close()
		return err
	}, ops.WithRetrier(w.newRetrier))
}

func (w *FilesClient) putFile(ctx context.Context, absPath string, body io.ReadCloser, overwrite bool) error {
	_, err := w.client.UploadFile(ctx, files.UploadFileRequest{
		FilePath:  &absPath,
		Contents:  body,
		Overwrite: &overwrite,
	})
	return err
}

// attemptBody is the request body of one upload attempt. net/http may still be
// sending the body after the response has arrived; Close waits for an in-flight
// Read and stops further ones, so the next attempt can safely rewind the reader.
type attemptBody struct {
	mu     sync.Mutex
	r      io.Reader
	closed bool
}

func (b *attemptBody) Read(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return 0, io.ErrClosedPipe
	}
	return b.r.Read(p)
}

func (b *attemptBody) Close() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.closed = true
	return nil
}

// isSeekable reports whether r can be seeked, without moving it: a no-op
// Seek(0, io.SeekCurrent) returns the current offset for a working seeker and
// errors for a broken one. Probing this way (rather than seeking to the end and
// back) guarantees the reader keeps its position, so a false result never leaves
// it parked at EOF for the single-shot fallback, which reads from the current
// offset and would otherwise upload a truncated object. The engine sizes the
// stream itself once it takes over.
// uploadEngineReader returns the reader to hand the upload engine for reader, or
// false if the write takes the single-shot path. The engine sends a seekable
// reader from its start, while Write sends from the reader's current offset, so
// a reader that is not at its start is given as a section from that offset;
// one without random access then takes the single-shot path.
func uploadEngineReader(ctx context.Context, reader io.Reader) (io.Reader, bool) {
	if !MultipartUploadEnabled(ctx) {
		return nil, false
	}
	s, ok := reader.(io.ReadSeeker)
	if !ok {
		return nil, false
	}
	start, err := s.Seek(0, io.SeekCurrent)
	if err != nil {
		return nil, false
	}
	if start == 0 {
		return reader, true
	}
	ra, ok := reader.(io.ReaderAt)
	if !ok {
		return nil, false
	}
	end, err := s.Seek(0, io.SeekEnd)
	if err != nil {
		return nil, false
	}
	if _, err := s.Seek(start, io.SeekStart); err != nil {
		return nil, false
	}
	return io.NewSectionReader(ra, start, end-start), true
}

func isSeekable(r io.Reader) bool {
	s, ok := r.(io.Seeker)
	if !ok {
		return false
	}
	_, err := s.Seek(0, io.SeekCurrent)
	return err == nil
}

// mapUploadError translates the upload engine's already-exists sentinel into the
// filer's error so skip-if-exists logic (which checks fs.ErrExist) keeps working.
// A nil error passes through unchanged.
func mapUploadError(err error, absPath string) error {
	if errors.Is(err, files.ErrAlreadyExists) {
		return fileAlreadyExistsError{absPath}
	}
	return err
}

func (w *FilesClient) Read(ctx context.Context, name string) (io.ReadCloser, error) {
	absPath, err := w.root.Join(name)
	if err != nil {
		return nil, err
	}

	resp, err := w.client.DownloadFile(ctx, files.DownloadFileRequest{FilePath: &absPath}, w.readRetry())

	// Return early on success.
	if err == nil {
		return resp.Contents, nil
	}
	return nil, w.readError(ctx, name, absPath, err)
}

// readError describes the failure to read the file at name.
func (w *FilesClient) readError(ctx context.Context, name, absPath string, err error) error {
	err = redactURLQuery(err)
	// This API returns a 404 if the specified path does not exist.
	if httpStatus(err) == http.StatusNotFound {
		// Check if the path is a directory. If so, return not a file error.
		if _, err := w.statDir(ctx, name); err == nil {
			return notAFile{absPath}
		}

		// No file or directory exists at the specified path. Return no such file error.
		return fileDoesNotExistError{absPath}
	}

	return describeFilesError(err, "read", absPath)
}

func (w *FilesClient) deleteFile(ctx context.Context, name string) error {
	absPath, err := w.root.Join(name)
	if err != nil {
		return err
	}

	// Illegal to delete the root path.
	if absPath == w.root.rootPath {
		return cannotDeleteRootError{}
	}

	retryOpt, retrier := w.deleteRetry()
	_, err = w.client.DeleteFile(ctx, files.DeleteFileRequest{FilePath: &absPath}, retryOpt)

	// Return early on success.
	if err == nil {
		return nil
	}

	// This files delete API returns a 404 if the specified path does not exist.
	if httpStatus(err) == http.StatusNotFound {
		// After retrying a possibly applied attempt, the 404 means that attempt
		// deleted the file.
		if retrier.retriedAppliedAttempt {
			log.Debugf(ctx, "%s not found after a retried delete, treating it as deleted", absPath)
			return nil
		}
		return fileDoesNotExistError{absPath}
	}

	return describeFilesError(err, "delete", absPath)
}

func (w *FilesClient) deleteDirectory(ctx context.Context, name string) error {
	absPath, err := w.root.Join(name)
	if err != nil {
		return err
	}

	// Illegal to delete the root path.
	if absPath == w.root.rootPath {
		return cannotDeleteRootError{}
	}

	retryOpt, retrier := w.deleteRetry()
	_, err = w.client.DeleteDirectory(ctx, files.DeleteDirectoryRequest{DirectoryPath: &absPath}, retryOpt)

	// Return early on success.
	if err == nil {
		return nil
	}

	// The directory delete API returns a 400 if the directory is not empty. That
	// status is generic, so confirm the specific reason before mapping it.
	if aerr, ok := errors.AsType[*apierr.APIError](err); ok && aerr.HTTPStatusCode() == http.StatusBadRequest {
		if info := aerr.Details().ErrorInfo; info != nil && info.Reason == "FILES_API_DIRECTORY_IS_NOT_EMPTY" {
			return directoryNotEmptyError{absPath}
		}
		return describeFilesError(err, "delete", absPath)
	}

	// On GCS-backed storage a directory created implicitly is just a key prefix
	// with no standalone object, so it disappears when its last child is
	// deleted. The delete API then returns 404 for that already-vanished
	// directory; treat it as a not-found error so recursive delete can consider
	// its goal satisfied.
	if httpStatus(err) == http.StatusNotFound {
		// After retrying a possibly applied attempt, the 404 means that attempt
		// deleted the directory.
		if retrier.retriedAppliedAttempt {
			log.Debugf(ctx, "%s not found after a retried delete, treating it as deleted", absPath)
			return nil
		}
		return noSuchDirectoryError{absPath}
	}
	return describeFilesError(err, "delete", absPath)
}

func (w *FilesClient) recursiveDelete(ctx context.Context, name string) error {
	filerFS := NewFS(ctx, w)
	var dirsToDelete []string
	var filesToDelete []string
	callback := func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}

		// Files API does not allowing deleting non-empty directories. We instead
		// collect the directories to delete and delete them once all the files have
		// been deleted.
		if d.IsDir() {
			dirsToDelete = append(dirsToDelete, path)
			return nil
		}

		filesToDelete = append(filesToDelete, path)
		return nil
	}

	// Walk the directory and accumulate the files and directories to delete.
	err := fs.WalkDir(filerFS, name, callback)
	if err != nil {
		return err
	}

	// Delete the files in parallel.
	group, groupCtx := errgroup.WithContext(ctx)
	group.SetLimit(maxFilesRequestsInFlight)

	for _, file := range filesToDelete {
		// Skip the file if the context has already been canceled.
		select {
		case <-groupCtx.Done():
			continue
		default:
			// Proceed.
		}

		group.Go(func() error {
			return w.deleteFile(groupCtx, file)
		})
	}

	// Wait for the files to be deleted and return the first non-nil error.
	err = group.Wait()
	if err != nil {
		return err
	}

	// Delete the directories in reverse order to ensure that the parent
	// directories are deleted after the children. This is possible because
	// fs.WalkDir walks the directories in lexicographical order.
	for _, dir := range slices.Backward(dirsToDelete) {
		err := w.deleteDirectory(ctx, dir)
		// A directory may have already vanished after its last child was
		// deleted (see deleteDirectory for the GCS implicit-directory quirk).
		// The delete's goal is already satisfied, so tolerate it.
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func (w *FilesClient) Delete(ctx context.Context, name string, mode ...DeleteMode) error {
	if slices.Contains(mode, DeleteRecursively) {
		return w.recursiveDelete(ctx, name)
	}

	// Issue a stat call to determine if the path is a file or directory.
	info, err := w.Stat(ctx, name)
	if err != nil {
		return err
	}

	// Issue the delete call for a directory
	if info.IsDir() {
		return w.deleteDirectory(ctx, name)
	}

	return w.deleteFile(ctx, name)
}

func (w *FilesClient) ReadDir(ctx context.Context, name string) ([]fs.DirEntry, error) {
	absPath, err := w.root.Join(name)
	if err != nil {
		return nil, err
	}

	var entries []fs.DirEntry
	for entry, err := range w.client.ListDirectoryContentsIter(ctx, files.ListDirectoryContentsRequest{
		DirectoryPath: &absPath,
	}, w.readRetry()) {
		if err != nil {
			// This API returns a 404 if the specified path does not exist.
			if httpStatus(err) == http.StatusNotFound {
				// Check if the path is a file. If so, return not a directory error.
				if _, ferr := w.statFile(ctx, name); ferr == nil {
					return nil, notADirectory{absPath}
				}

				// No file or directory exists at the specified path. Return no such directory error.
				return nil, noSuchDirectoryError{absPath}
			}
			return nil, describeFilesError(err, "list", absPath)
		}

		entries = append(entries, filesApiDirEntry{
			i: filesApiFileInfo{
				absPath:      value(entry.Path),
				isDir:        value(entry.IsDirectory),
				fileSize:     int64(value(entry.FileSize)),
				lastModified: int64(value(entry.LastModified)),
			},
		})
	}

	// Sort by name for parity with os.ReadDir.
	slices.SortFunc(entries, func(a, b fs.DirEntry) int { return cmp.Compare(a.Name(), b.Name()) })
	return entries, nil
}

func (w *FilesClient) Mkdir(ctx context.Context, name string) error {
	absPath, err := w.root.Join(name)
	if err != nil {
		return err
	}

	_, err = w.client.CreateDirectory(ctx, files.CreateDirectoryRequest{DirectoryPath: &absPath}, w.retry())

	// This API returns a 409 when a file already exists at the path (the create
	// is not idempotent over a file).
	if httpStatus(err) == http.StatusConflict {
		return fileAlreadyExistsError{absPath}
	}

	return describeFilesError(err, "mkdir", absPath)
}

// Get file metadata for a file using the Files API.
func (w *FilesClient) statFile(ctx context.Context, name string) (fs.FileInfo, error) {
	absPath, err := w.root.Join(name)
	if err != nil {
		return nil, err
	}

	resp, err := w.client.GetFileMetadata(ctx, files.GetFileMetadataRequest{FilePath: &absPath}, w.readRetry())

	// If the HEAD requests succeeds, the file exists.
	if err == nil {
		return filesApiFileInfo{
			absPath:  absPath,
			isDir:    false,
			fileSize: value(resp.ContentLength),
		}, nil
	}

	// This API returns a 404 if the specified path does not exist.
	if httpStatus(err) == http.StatusNotFound {
		return nil, fileDoesNotExistError{absPath}
	}

	return nil, describeFilesError(err, "stat", absPath)
}

// Get file metadata for a directory using the Files API.
func (w *FilesClient) statDir(ctx context.Context, name string) (fs.FileInfo, error) {
	absPath, err := w.root.Join(name)
	if err != nil {
		return nil, err
	}

	_, err = w.client.GetDirectoryMetadata(ctx, files.GetDirectoryMetadataRequest{DirectoryPath: &absPath}, w.readRetry())

	// If the HEAD requests succeeds, the directory exists.
	if err == nil {
		return filesApiFileInfo{absPath: absPath, isDir: true}, nil
	}

	// The directory metadata API returns a 404 if the specified path does not exist.
	if httpStatus(err) == http.StatusNotFound {
		return nil, noSuchDirectoryError{absPath}
	}

	return nil, describeFilesError(err, "stat", absPath)
}

func (w *FilesClient) Stat(ctx context.Context, name string) (fs.FileInfo, error) {
	// Assume that the path is a directory and issue a stat call.
	dirInfo, err := w.statDir(ctx, name)

	// If the file exists, return early.
	if err == nil {
		return dirInfo, nil
	}

	// Return early if the error is not a noSuchDirectoryError.
	if !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}

	// Since the path is not a directory, assume that it is a file and issue a stat call.
	return w.statFile(ctx, name)
}

// value returns *p, or the zero value of T when p is nil.
func value[T any](p *T) T {
	if p == nil {
		var zero T
		return zero
	}
	return *p
}
