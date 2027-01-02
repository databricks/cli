package filer

import (
	"archive/zip"
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"mime/multipart"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/databricks/cli/libs/auth"
	"github.com/databricks/cli/libs/notebook"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/client"
	"github.com/databricks/databricks-sdk-go/marshal"
	"github.com/databricks/databricks-sdk-go/service/workspace"
)

// Type that implements fs.DirEntry for WSFS.
type wsfsDirEntry struct {
	wsfsFileInfo
}

func (entry wsfsDirEntry) Type() fs.FileMode {
	return entry.Mode()
}

func (entry wsfsDirEntry) Info() (fs.FileInfo, error) {
	return entry.wsfsFileInfo, nil
}

func wsfsDirEntriesFromObjectInfos(objects []workspace.ObjectInfo) []fs.DirEntry {
	info := make([]fs.DirEntry, len(objects))
	for i, v := range objects {
		info[i] = wsfsDirEntry{wsfsFileInfo{ObjectInfo: v}}
	}

	// Sort by name for parity with os.ReadDir.
	slices.SortFunc(info, func(a, b fs.DirEntry) int { return cmp.Compare(a.Name(), b.Name()) })
	return info
}

// Type that implements fs.FileInfo for WSFS.
type wsfsFileInfo struct { //nolint:recvcheck // value receivers for fs.FileInfo interface, pointer for JSON marshaling
	workspace.ObjectInfo

	// The export format of a notebook. This is not exposed by the SDK.
	ReposExportFormat workspace.ExportFormat `json:"repos_export_format,omitempty"`
}

func (info wsfsFileInfo) Name() string {
	return path.Base(info.Path)
}

func (info wsfsFileInfo) Size() int64 {
	return info.ObjectInfo.Size
}

func (info wsfsFileInfo) Mode() fs.FileMode {
	switch info.ObjectType {
	case workspace.ObjectTypeDirectory, workspace.ObjectTypeRepo:
		return fs.ModeDir
	default:
		return fs.ModePerm
	}
}

func (info wsfsFileInfo) ModTime() time.Time {
	return time.UnixMilli(info.ModifiedAt)
}

func (info wsfsFileInfo) IsDir() bool {
	return info.Mode() == fs.ModeDir
}

func (info wsfsFileInfo) Sys() any {
	return info.ObjectInfo
}

func (info wsfsFileInfo) WorkspaceObjectInfo() workspace.ObjectInfo {
	return info.ObjectInfo
}

// UnmarshalJSON is a custom unmarshaler for the wsfsFileInfo struct.
// It must be defined for this type because otherwise the implementation
// of the embedded ObjectInfo type will be used.
func (info *wsfsFileInfo) UnmarshalJSON(b []byte) error {
	return marshal.Unmarshal(b, info)
}

// MarshalJSON is a custom marshaler for the wsfsFileInfo struct.
// It must be defined for this type because otherwise the implementation
// of the embedded ObjectInfo type will be used.
func (info *wsfsFileInfo) MarshalJSON() ([]byte, error) {
	return marshal.Marshal(info)
}

// Interface for *client.DatabricksClient from the Databricks Go SDK. Abstracted
// as an interface to allow for mocking in tests.
type apiClient interface {
	Do(ctx context.Context, method, path string,
		headers map[string]string, queryString map[string]any, request, response any,
		visitors ...func(*http.Request) error) error
}

// WorkspaceFilesClient implements the files-in-workspace API.

// NOTE: This API is available for files under /Repos if a workspace has files-in-repos enabled.
// It can access any workspace path if files-in-workspace is enabled.
type WorkspaceFilesClient struct {
	workspaceClient *databricks.WorkspaceClient
	apiClient       apiClient

	// File operations will be relative to this path.
	root WorkspaceRootPath

	// Store a .zip as a file instead of extracting it (see [WithZipStoredAsFile]).
	zipStoredAsFile bool
}

// WorkspaceFilesClientOption configures a [WorkspaceFilesClient].
type WorkspaceFilesClientOption func(*WorkspaceFilesClient)

// WithZipStoredAsFile makes Write store a .zip as a file, byte for byte. Without it,
// the import-file endpoint extracts a .zip into its parent folder: the ssh client
// relies on that, and bundle sync keeps it (acceptance/bundle/sync/zip-extract).
// Libraries need the archive itself at the path a job names.
func WithZipStoredAsFile() WorkspaceFilesClientOption {
	return func(w *WorkspaceFilesClient) {
		w.zipStoredAsFile = true
	}
}

// workspaceIDHeaders returns the workspace routing header map for outbound
// API calls, or nil if the workspace client is unset. Wraps the shared
// auth.WorkspaceIDHeaders helper with a nil-safe workspaceClient guard
// since this filer struct can legitimately be constructed without one in
// some test setups.
func (w *WorkspaceFilesClient) workspaceIDHeaders() map[string]string {
	if w.workspaceClient == nil {
		return nil
	}
	return auth.WorkspaceIDHeaders(w.workspaceClient.Config)
}

func NewWorkspaceFilesClient(w *databricks.WorkspaceClient, root string, opts ...WorkspaceFilesClientOption) (Filer, error) {
	apiClient, err := client.New(w.Config)
	if err != nil {
		return nil, err
	}

	f := &WorkspaceFilesClient{
		workspaceClient: w,
		apiClient:       apiClient,

		root: NewWorkspaceRootPath(root),
	}
	for _, opt := range opts {
		opt(f)
	}
	return f, nil
}

func (w *WorkspaceFilesClient) Write(ctx context.Context, name string, reader io.Reader, mode ...WriteMode) error {
	// Buffer the file contents because we may need to retry below and we cannot read twice.
	body, err := io.ReadAll(reader)
	if err != nil {
		return err
	}
	return w.write(ctx, name, body, zipRetryNone, mode...)
}

// zipRetry records what write already did after a 404 for a .zip the workspace
// extracts, so that each step runs at most once.
type zipRetry int

const (
	zipRetryNone zipRetry = iota
	zipRetryParentCreated
	zipRetryFoldersCreated
)

func (w *WorkspaceFilesClient) write(ctx context.Context, name string, body []byte, retry zipRetry, mode ...WriteMode) error {
	absPath, err := w.root.Join(name)
	if err != nil {
		return err
	}

	// Remove leading "/" so we can use it in the URL.
	overwrite := slices.Contains(mode, OverwriteIfExists)
	urlPath := fmt.Sprintf(
		"/api/2.0/workspace-files/import-file/%s?overwrite=%t",
		url.PathEscape(strings.TrimLeft(absPath, "/")),
		overwrite,
	)

	err = w.upload(ctx, absPath, urlPath, body, overwrite)

	// Overwrite can't change a node's type. If a node of the other type holds the
	// path, delete it and upload again so the remote matches the local file.
	if err != nil && overwrite {
		deleted, derr := w.deleteNodeOfOtherType(ctx, absPath, err)
		if derr != nil {
			return derr
		}
		if deleted {
			err = w.upload(ctx, absPath, urlPath, body, overwrite)
		}
	}

	// Return early on success.
	if err == nil {
		return nil
	}

	// Special handling of this error only if it is an API error.
	aerr, ok := errors.AsType[*apierr.APIError](err)
	if !ok {
		return err
	}

	// This API returns a 404 if the parent directory does not exist.
	if aerr.StatusCode == http.StatusNotFound {
		if !w.zipStoredAsFile && isZipPath(absPath) {
			return w.zipNotFound(ctx, name, absPath, body, retry, mode)
		}

		if !slices.Contains(mode, CreateParentDirectories) {
			return noSuchDirectoryError{path.Dir(absPath)}
		}

		// Create parent directory.
		err = w.mkdirsForWrite(ctx, path.Dir(absPath), absPath)
		if err != nil {
			return err
		}

		// Retry without CreateParentDirectories mode flag.
		return w.write(ctx, name, body, retry, sliceWithout(mode, CreateParentDirectories)...)
	}

	// This API returns 409 if the file already exists, when the object type is file
	if aerr.StatusCode == http.StatusConflict {
		return fileAlreadyExistsError{absPath}
	}

	// This API returns 400 if the path of a notebook upload is taken. Both the
	// historical "Path (<path>) already exists." format and the newer
	// "RESOURCE_ALREADY_EXISTS: <path> already exists. ..." format end with the same
	// "already exists." marker; the JSON error_code is empty in both. The new format
	// might not have been rolled out to all workspaces yet, so we anchor on the shared
	// marker and return absPath rather than parsing the message.
	// It also returns 400 when a file or directory holds the notebook's name.
	// With overwrite, deleteNodeOfOtherType has declined to delete that node
	// (a directory), so keep the message that names it.
	if aerr.StatusCode == http.StatusBadRequest &&
		(strings.Contains(aerr.Message, "already exists.") ||
			(!overwrite && messageNames(fileHoldsNotebookName, aerr.Message, path.Base(absPath)))) {
		return fileAlreadyExistsError{absPath}
	}

	// This API also returns StatusForbidden when the parent directory is at its child-node limit.
	if aerr.StatusCode == http.StatusForbidden && aerr.ErrorCode == maxChildNodeSizeExceeded {
		return childNodeLimitError{absPath, aerr}
	}

	// This API returns StatusForbidden when you have read access but don't have write access to a file
	if aerr.StatusCode == http.StatusForbidden {
		return permissionError{absPath, aerr}
	}

	return err
}

// zipNotFound handles a 404 for a .zip that import-file extracts into its parent
// folder entry by entry. Besides a missing parent, the 404 can be for the folder
// of an entry that has no entry of its own in the archive (Python's zipfile,
// "zip -D"); the CLI then creates the folders of the archive's files and uploads
// once more. Entries extracted before the 404 stay written, so that upload needs
// overwrite; without it, and when it still fails, the error names the archive.
func (w *WorkspaceFilesClient) zipNotFound(ctx context.Context, name, absPath string, body []byte, retry zipRetry, mode []WriteMode) error {
	parent := path.Dir(absPath)
	switch retry {
	case zipRetryNone:
		createParent := slices.Contains(mode, CreateParentDirectories)
		// With overwrite, retrying in an existing parent is safe, so create the parent
		// and retry as for other files; mkdirs is a no-op when it exists. Without
		// overwrite, entries extracted before the 404 would conflict on a retry, so
		// only a missing parent allows one.
		if !createParent || !slices.Contains(mode, OverwriteIfExists) {
			_, err := w.workspaceClient.Workspace.GetStatusByPath(ctx, parent)
			if err == nil {
				// The 404 is for the folder of one of the archive's entries.
				break
			}
			if !errors.Is(err, apierr.ErrNotFound) {
				return err
			}
			if !createParent {
				return noSuchDirectoryError{parent}
			}
		}
		err := w.mkdirsForWrite(ctx, parent, absPath)
		if err != nil {
			return err
		}
		return w.write(ctx, name, body, zipRetryParentCreated, sliceWithout(mode, CreateParentDirectories)...)
	case zipRetryParentCreated:
		// The parent exists now, so the 404 is for the folder of one of the entries.
	case zipRetryFoldersCreated:
		return zipEntryFolderError{absPath}
	}

	folders := zipEntryFolders(body)
	if len(folders) == 0 || !slices.Contains(mode, OverwriteIfExists) {
		return zipEntryFolderError{absPath}
	}
	for _, dir := range folders {
		err := w.mkdirsForWrite(ctx, path.Join(parent, dir), absPath)
		if err != nil {
			return err
		}
	}
	return w.write(ctx, name, body, zipRetryFoldersCreated, sliceWithout(mode, CreateParentDirectories)...)
}

// isZipPath reports whether import-file extracts an upload to absPath. It matches
// the extension case-sensitively, as the endpoint does.
func isZipPath(absPath string) bool {
	return strings.HasSuffix(absPath, ".zip")
}

// mkdirsForWrite creates dir for the upload of absPath.
func (w *WorkspaceFilesClient) mkdirsForWrite(ctx context.Context, dir, absPath string) error {
	err := w.workspaceClient.Workspace.MkdirsByPath(ctx, dir)
	if err != nil {
		if mkdirErr, ok := errors.AsType[*apierr.APIError](err); ok && mkdirErr.StatusCode == http.StatusForbidden {
			if mkdirErr.ErrorCode == maxChildNodeSizeExceeded {
				return childNodeLimitError{absPath, mkdirErr}
			}
			return permissionError{absPath, mkdirErr}
		}
		return fmt.Errorf("unable to mkdir to write file %s: %w", absPath, err)
	}
	return nil
}

// zipEntryFolders returns the deepest folders, relative to the archive's own folder,
// that hold the files of the archive in body; mkdirs creates their parents. Entries
// the workspace skips (__MACOSX) and names that are absolute or leave the archive's
// folder are left out. It returns nil for a body that isn't a zip archive.
func zipEntryFolders(body []byte) []string {
	// With GODEBUG=zipinsecurepath=0 the reader is usable despite ErrInsecurePath;
	// the names it means are skipped below.
	zr, err := zip.NewReader(bytes.NewReader(body), int64(len(body)))
	if err != nil && !errors.Is(err, zip.ErrInsecurePath) {
		return nil
	}
	folders := map[string]bool{}
	ancestors := map[string]bool{}
	for _, f := range zr.File {
		name := path.Clean(f.Name)
		if f.FileInfo().IsDir() || strings.HasPrefix(f.Name, "__MACOSX") ||
			path.IsAbs(name) || name == ".." || strings.HasPrefix(name, "../") {
			continue
		}
		dir := path.Dir(name)
		if dir == "." {
			continue
		}
		folders[dir] = true
		for d := path.Dir(dir); d != "."; d = path.Dir(d) {
			ancestors[d] = true
		}
	}
	var leaves []string
	for dir := range folders {
		if !ancestors[dir] {
			leaves = append(leaves, dir)
		}
	}
	slices.Sort(leaves)
	return leaves
}

// upload sends body to absPath once. import-file extracts a .zip (see isZipPath),
// so with zipStoredAsFile such an archive goes through
// /workspace/import with format=RAW, which stores it as a file. Like import-file, it
// answers 404 when the parent folder is missing.
func (w *WorkspaceFilesClient) upload(ctx context.Context, absPath, urlPath string, body []byte, overwrite bool) error {
	if !w.zipStoredAsFile || !isZipPath(absPath) {
		return w.apiClient.Do(ctx, http.MethodPost, urlPath, w.workspaceIDHeaders(), nil, body, nil)
	}
	return w.importRaw(ctx, absPath, body, overwrite)
}

// importRaw sends the multipart form of /workspace/import with format=RAW. It doesn't
// use the SDK's Workspace.Upload, which sends any non-empty WorkspaceID as the routing
// header, including the CLI-only "none" sentinel that the bundle client keeps.
func (w *WorkspaceFilesClient) importRaw(ctx context.Context, absPath string, body []byte, overwrite bool) error {
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fields := [][2]string{{"path", absPath}, {"format", string(workspace.ImportFormatRaw)}}
	if overwrite {
		fields = append(fields, [2]string{"overwrite", "true"})
	}
	for _, f := range fields {
		if err := mw.WriteField(f[0], f[1]); err != nil {
			return err
		}
	}
	content, err := mw.CreateFormFile("content", path.Base(absPath))
	if err != nil {
		return err
	}
	if _, err := content.Write(body); err != nil {
		return err
	}
	if err := mw.Close(); err != nil {
		return err
	}

	headers := map[string]string{"Content-Type": mw.FormDataContentType()}
	maps.Copy(headers, w.workspaceIDHeaders())
	return w.apiClient.Do(ctx, http.MethodPost, "/api/2.0/workspace/import", headers, nil, buf.Bytes(), nil)
}

// Messages import-file returns when a node of another type holds the upload's
// name. The endpoint sets no error code for them. Matching is best-effort: if the
// wording changes, the original error is returned as before.
var (
	// A file or directory holds the name of a notebook upload. Captures the name.
	fileHoldsNotebookName = regexp.MustCompile(`(?:Node named|A node with name) '(.+)' already exists`)
	// A notebook holds the name of a file upload (SQL notebook "x" holds "x.sql").
	// Captures the upload's path.
	notebookHoldsFileName = regexp.MustCompile(`Creating file failed\. An item with path (.+) already exists`)
)

// messageNames reports whether msg matches re and names name.
func messageNames(re *regexp.Regexp, msg, name string) bool {
	m := re.FindStringSubmatch(msg)
	return m != nil && m[1] == name
}

// deleteNodeOfOtherType deletes the node that blocks an overwrite of absPath
// because its type differs from the upload's, and reports whether it did.
// CLI v1.21 and v1.22 uploaded some notebooks as files this way.
func (w *WorkspaceFilesClient) deleteNodeOfOtherType(ctx context.Context, absPath string, uploadErr error) (bool, error) {
	aerr, ok := errors.AsType[*apierr.APIError](uploadErr)
	if !ok {
		return false, nil
	}

	var nodePath string
	var nodeType workspace.ObjectType
	switch {
	case messageNames(fileHoldsNotebookName, aerr.Message, path.Base(absPath)):
		nodePath, nodeType = absPath, workspace.ObjectTypeFile
	case messageNames(notebookHoldsFileName, aerr.Message, absPath):
		nodePath, nodeType = strings.TrimSuffix(absPath, path.Ext(absPath)), workspace.ObjectTypeNotebook
	default:
		return false, nil
	}

	// The second message is also returned when a directory holds the path or
	// when two writers create it at once, so only delete a node of the expected
	// type. A notebook only holds the name with its language's extension: SQL
	// notebook "x" holds "x.sql", not "x.py".
	info, err := w.workspaceClient.Workspace.GetStatusByPath(ctx, nodePath)
	if errors.Is(err, apierr.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if info.ObjectType != nodeType {
		return false, nil
	}
	if nodeType == workspace.ObjectTypeNotebook && info.Language != notebook.ExtensionToLanguage[strings.ToLower(path.Ext(absPath))] {
		return false, nil
	}

	err = w.workspaceClient.Workspace.Delete(ctx, workspace.Delete{Path: nodePath})
	if err != nil {
		return false, fmt.Errorf("failed to delete %s to replace it with %s: %w", nodePath, absPath, err)
	}
	return true, nil
}

func (w *WorkspaceFilesClient) Read(ctx context.Context, name string) (io.ReadCloser, error) {
	absPath, err := w.root.Join(name)
	if err != nil {
		return nil, err
	}

	// This stat call serves two purposes:
	// 1. Checks file at path exists, and throws an error if it does not
	// 2. Allows us to error out if the path is a directory. This is needed
	// because the /workspace/export API does not error out, and returns the directory
	// as a DBC archive even if format "SOURCE" is specified
	stat, err := w.Stat(ctx, name)
	if err != nil {
		return nil, err
	}
	if stat.IsDir() {
		return nil, notAFile{absPath}
	}

	// Export file contents. Note the /workspace/export API has a limit of 10MBs
	// for the file size
	return downloadWorkspaceObject(ctx, w.workspaceClient, absPath)
}

// downloadWorkspaceObject exports a file or notebook. A path deleted after the stat that
// precedes it is reported as fs.ErrNotExist, like a stat of a missing path and like the
// Files client.
func downloadWorkspaceObject(ctx context.Context, client *databricks.WorkspaceClient, absPath string, opts ...workspace.DownloadOption) (io.ReadCloser, error) {
	r, err := client.Workspace.Download(ctx, absPath, opts...)
	if errors.Is(err, apierr.ErrNotFound) {
		return nil, fileDoesNotExistError{absPath}
	}
	return r, err
}

func (w *WorkspaceFilesClient) Delete(ctx context.Context, name string, mode ...DeleteMode) error {
	absPath, err := w.root.Join(name)
	if err != nil {
		return err
	}

	// Illegal to delete the root path.
	if absPath == w.root.rootPath {
		return cannotDeleteRootError{}
	}

	recursive := slices.Contains(mode, DeleteRecursively)

	err = w.workspaceClient.Workspace.Delete(ctx, workspace.Delete{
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
		if aerr.ErrorCode == "DIRECTORY_NOT_EMPTY" {
			return directoryNotEmptyError{absPath}
		}
	case http.StatusNotFound:
		return fileDoesNotExistError{absPath}
	}

	return err
}

func (w *WorkspaceFilesClient) ReadDir(ctx context.Context, name string) ([]fs.DirEntry, error) {
	absPath, err := w.root.Join(name)
	if err != nil {
		return nil, err
	}

	objects, err := w.workspaceClient.Workspace.ListAll(ctx, workspace.ListWorkspaceRequest{
		Path: absPath,
	})

	if len(objects) == 1 && objects[0].Path == absPath {
		return nil, notADirectory{absPath}
	}

	if err != nil {
		// If we got an API error we deal with it below.
		aerr, ok := errors.AsType[*apierr.APIError](err)
		if !ok {
			return nil, err
		}

		// NOTE: This API returns a 404 if the specified path does not exist,
		// but can also do so if we don't have read access.
		if aerr.StatusCode == http.StatusNotFound {
			return nil, noSuchDirectoryError{path.Dir(absPath)}
		}
		return nil, err
	}

	// Convert to fs.DirEntry.
	return wsfsDirEntriesFromObjectInfos(objects), nil
}

func (w *WorkspaceFilesClient) Mkdir(ctx context.Context, name string) error {
	dirPath, err := w.root.Join(name)
	if err != nil {
		return err
	}
	err = w.workspaceClient.Workspace.Mkdirs(ctx, workspace.Mkdirs{
		Path: dirPath,
	})
	if aerr, ok := errors.AsType[*apierr.APIError](err); ok && aerr.StatusCode == http.StatusForbidden && aerr.ErrorCode == maxChildNodeSizeExceeded {
		return childNodeLimitError{dirPath, aerr}
	}
	return err
}

func (w *WorkspaceFilesClient) Stat(ctx context.Context, name string) (fs.FileInfo, error) {
	absPath, err := w.root.Join(name)
	if err != nil {
		return nil, err
	}

	var stat wsfsFileInfo

	// Perform bespoke API call because "return_export_info" is not exposed by the SDK.
	// We need "repos_export_format" to determine if the file is a py or a ipynb notebook.
	// This is not exposed by the SDK so we need to make a direct API call.
	err = w.apiClient.Do(
		ctx,
		http.MethodGet,
		"/api/2.0/workspace/get-status",
		w.workspaceIDHeaders(),
		nil,
		map[string]string{
			"path":               absPath,
			"return_export_info": "true",
		},
		&stat,
	)
	if err != nil {
		// If we got an API error we deal with it below.
		aerr, ok := errors.AsType[*apierr.APIError](err)
		if !ok {
			return nil, err
		}

		// This API returns a 404 if the specified path does not exist.
		if aerr.StatusCode == http.StatusNotFound {
			return nil, fileDoesNotExistError{absPath}
		}

		return nil, err
	}

	return stat, nil
}
