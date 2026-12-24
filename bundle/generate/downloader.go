package generate

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/databricks/cli/libs/auth"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/notebook"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/service/jobs"
	"github.com/databricks/databricks-sdk-go/service/pipelines"
	"github.com/databricks/databricks-sdk-go/service/workspace"
	"golang.org/x/sync/errgroup"

	"github.com/databricks/databricks-sdk-go/client"
)

type exportFile struct {
	path   string
	format workspace.ExportFormat
}

type Downloader struct {
	files     map[string]exportFile
	w         *databricks.WorkspaceClient
	sourceDir string
	configDir string
	basePath  string

	// downloadSparkPythonFiles controls whether workspace files referenced by a
	// spark_python_task are downloaded. It is opt-in because a Python file often
	// imports sibling files that are not captured, so downloading only the entry
	// point can produce a job that fails at runtime with missing imports.
	downloadSparkPythonFiles bool
}

// DownloaderOption configures a Downloader.
type DownloaderOption func(*Downloader)

// WithSparkPythonFiles enables downloading workspace files referenced by a
// spark_python_task.
func WithSparkPythonFiles() DownloaderOption {
	return func(n *Downloader) {
		n.downloadSparkPythonFiles = true
	}
}

// addFile records a workspace object to save at targetPath. Two different objects can map to the
// same local path (same name in different directories); keeping one would point every reference at
// the wrong code, so that is an error.
func (n *Downloader) addFile(targetPath string, f exportFile) error {
	if existing, ok := n.files[targetPath]; ok && !sameWorkspaceObject(existing.path, f.path) {
		return fmt.Errorf("%s and %s would both be saved as %s; rename one of them in the workspace and update the task or library that refers to it", existing.path, f.path, filepath.ToSlash(targetPath))
	}
	n.files[targetPath] = f
	return nil
}

// sameWorkspaceObject reports whether two workspace paths name the same object: "/Workspace/Users/x"
// and "/Users/x" are aliases, and a job or pipeline may use both forms for one notebook.
func sameWorkspaceObject(a, b string) bool {
	return normalizeWorkspacePath(a) == normalizeWorkspacePath(b)
}

// normalizeWorkspacePath returns one spelling of a workspace path, so that paths that differ only
// in the /Workspace prefix, repeated slashes or dot segments compare equal.
func normalizeWorkspacePath(p string) string {
	return ensureWorkspacePrefix(path.Clean(p))
}

func (n *Downloader) MarkTaskForDownload(ctx context.Context, task *jobs.Task) error {
	if task.NotebookTask != nil {
		return n.markNotebookForDownload(ctx, &task.NotebookTask.NotebookPath)
	}

	if n.downloadSparkPythonFiles && task.SparkPythonTask != nil && isWorkspaceFileTask(task.SparkPythonTask.Source, task.SparkPythonTask.PythonFile) {
		return n.markFileForDownload(ctx, &task.SparkPythonTask.PythonFile)
	}

	return nil
}

// isWorkspaceFileTask reports whether a task file lives in the Databricks
// workspace and should be downloaded. Files sourced from Git (source: GIT) are
// left to the Git repository, and python_file also accepts cloud URIs
// (dbfs:/, s3:/, adls:/, gcs:/) which are not workspace paths; per the Jobs API,
// workspace files are absolute and begin with "/".
func isWorkspaceFileTask(source jobs.Source, filePath string) bool {
	return source != jobs.SourceGit && strings.HasPrefix(filePath, "/")
}

func (n *Downloader) MarkPipelineLibraryForDownload(ctx context.Context, lib *pipelines.PipelineLibrary) error {
	if lib.Notebook != nil {
		return n.markNotebookForDownload(ctx, &lib.Notebook.Path)
	}

	if lib.File != nil {
		return n.markFileForDownload(ctx, &lib.File.Path)
	}

	return nil
}

func (n *Downloader) markFileForDownload(ctx context.Context, filePath *string) error {
	_, err := n.w.Workspace.GetStatusByPath(ctx, *filePath)
	if err != nil {
		return err
	}

	relPath := n.relativePath(*filePath)
	targetPath := filepath.Join(n.sourceDir, relPath)

	err = n.addFile(targetPath, exportFile{
		path:   *filePath,
		format: workspace.ExportFormatSource,
	})
	if err != nil {
		return err
	}

	rel, err := filepath.Rel(n.configDir, targetPath)
	if err != nil {
		return err
	}

	*filePath = filepath.ToSlash(rel)
	return nil
}

func (n *Downloader) MarkDirectoryForDownload(ctx context.Context, dirPath *string) error {
	_, err := n.w.Workspace.GetStatusByPath(ctx, *dirPath)
	if err != nil {
		return err
	}

	if n.basePath == "" {
		// Set the base path for relative path calculations
		n.basePath = *dirPath
	}

	objects, err := n.recursiveListWithExclusions(ctx, *dirPath)
	if err != nil {
		return err
	}

	for _, obj := range objects {
		switch obj.ObjectType {
		case workspace.ObjectTypeDirectory:
			continue
		case workspace.ObjectTypeNotebook:
			if err := n.markNotebookForDownload(ctx, &obj.Path); err != nil {
				return err
			}
		default:
			if err := n.markFileForDownload(ctx, &obj.Path); err != nil {
				return err
			}
		}
	}

	rel, err := filepath.Rel(n.configDir, n.sourceDir)
	if err != nil {
		return err
	}

	*dirPath = filepath.ToSlash(rel)
	return nil
}

// recursiveListWithExclusions recursively lists all files in a directory,
// but skips recursing into directories that should be excluded (like node_modules).
func (n *Downloader) recursiveListWithExclusions(ctx context.Context, dirPath string) ([]workspace.ObjectInfo, error) {
	var result []workspace.ObjectInfo

	objects, err := n.w.Workspace.ListAll(ctx, workspace.ListWorkspaceRequest{
		Path: dirPath,
	})
	if err != nil {
		return nil, err
	}

	for _, obj := range objects {
		if obj.ObjectType == workspace.ObjectTypeDirectory {
			if path.Base(obj.Path) == "node_modules" {
				continue
			}

			subObjects, err := n.recursiveListWithExclusions(ctx, obj.Path)
			if err != nil {
				return nil, err
			}
			result = append(result, subObjects...)
		} else {
			result = append(result, obj)
		}
	}

	return result, nil
}

type workspaceStatus struct {
	Language     workspace.Language     `json:"language,omitempty"`
	ObjectType   workspace.ObjectType   `json:"object_type,omitempty"`
	ExportFormat workspace.ExportFormat `json:"repos_export_format,omitempty"`
}

func (n *Downloader) markNotebookForDownload(ctx context.Context, notebookPath *string) error {
	apiClient, err := client.New(n.w.Config)
	if err != nil {
		return err
	}

	var stat workspaceStatus
	err = apiClient.Do(
		ctx,
		http.MethodGet,
		"/api/2.0/workspace/get-status",
		auth.WorkspaceIDHeaders(n.w.Config),
		nil,
		map[string]string{
			"path":               *notebookPath,
			"return_export_info": "true",
		},
		&stat,
	)
	if err != nil {
		return err
	}

	relPath := n.relativePath(*notebookPath)

	relPath = notebook.StripExtension(relPath)

	format := stat.ExportFormat
	if fixed, ok := notebook.FixedExportFormat(stat.ObjectType); ok {
		// These object types carry their full extension in the workspace path
		// (preserved above) and report no export format, so we use a fixed one.
		format = fixed
	} else {
		ext := notebook.GetExtensionByLanguage(&workspace.ObjectInfo{
			Language:   stat.Language,
			ObjectType: stat.ObjectType,
		})
		if format == workspace.ExportFormatJupyter {
			ext = notebook.ExtensionJupyter
		}
		relPath += ext
	}

	targetPath := filepath.Join(n.sourceDir, relPath)

	err = n.addFile(targetPath, exportFile{
		path:   *notebookPath,
		format: format,
	})
	if err != nil {
		return err
	}

	// Update the notebook path to be relative to the config dir
	rel, err := filepath.Rel(n.configDir, targetPath)
	if err != nil {
		return err
	}

	*notebookPath = filepath.ToSlash(rel)
	return nil
}

func (n *Downloader) MarkTasksForDownload(ctx context.Context, tasks []jobs.Task) error {
	var paths []string
	for _, task := range tasks {
		if task.NotebookTask != nil {
			paths = append(paths, task.NotebookTask.NotebookPath)
		}
		if n.downloadSparkPythonFiles && task.SparkPythonTask != nil && isWorkspaceFileTask(task.SparkPythonTask.Source, task.SparkPythonTask.PythonFile) {
			paths = append(paths, task.SparkPythonTask.PythonFile)
		}
	}
	if len(paths) > 0 {
		n.basePath = commonDirPrefix(paths)
	}
	for i := range tasks {
		if err := n.MarkTaskForDownload(ctx, &tasks[i]); err != nil {
			return err
		}
	}
	return nil
}

func (n *Downloader) CleanupOldFiles(ctx context.Context) {
	for targetPath := range n.files {
		rel, err := filepath.Rel(n.sourceDir, targetPath)
		if err != nil {
			continue
		}
		if filepath.Base(rel) == rel {
			continue
		}
		oldPath := filepath.Join(n.sourceDir, filepath.Base(rel))
		if _, isNewFile := n.files[oldPath]; isNewFile {
			continue
		}
		if err := os.Remove(oldPath); err == nil {
			log.Infof(ctx, "Removed previously generated file %s", filepath.ToSlash(oldPath))
		}
	}
}

// commonDirPrefix returns the longest common directory-aligned prefix of the given paths.
func commonDirPrefix(paths []string) string {
	if len(paths) == 0 {
		return ""
	}
	if len(paths) == 1 {
		return path.Dir(paths[0])
	}

	prefix := paths[0]
	for _, p := range paths[1:] {
		for !strings.HasPrefix(p, prefix) {
			prefix = prefix[:len(prefix)-1]
			if prefix == "" {
				return ""
			}
		}
	}

	// Truncate to last '/' to ensure directory alignment.
	if i := strings.LastIndex(prefix, "/"); i >= 0 {
		prefix = prefix[:i]
	} else {
		prefix = ""
	}
	return prefix
}

// relativePath returns where fullPath goes under the source dir: its path below the base path, or
// only its name when it lies outside the base path (a pipeline library outside root_path).
func (n *Downloader) relativePath(fullPath string) string {
	fullPath = normalizeWorkspacePath(fullPath)
	if n.basePath != "" {
		// A pipeline's root_path and its libraries, or an app's source folder and its listing, may
		// spell one folder differently.
		if rel, ok := strings.CutPrefix(fullPath, normalizeWorkspacePath(n.basePath)+"/"); ok {
			return rel
		}
	}
	return path.Base(fullPath)
}

func (n *Downloader) FlushToDisk(ctx context.Context, force bool) error {
	// First check that all files can be written
	for targetPath := range n.files {
		info, err := os.Stat(targetPath)
		if err == nil {
			if info.IsDir() {
				return fmt.Errorf("%s is a directory", filepath.ToSlash(targetPath))
			}
			if !force {
				return fmt.Errorf("%s already exists. Use --force to overwrite", filepath.ToSlash(targetPath))
			}
		}
	}

	errs, errCtx := errgroup.WithContext(ctx)
	for targetPath, exportFile := range n.files {
		// Create parent directories if they don't exist
		dir := filepath.Dir(targetPath)
		err := os.MkdirAll(dir, 0o755)
		if err != nil {
			return err
		}
		errs.Go(func() error {
			reader, err := n.w.Workspace.Download(errCtx, exportFile.path, workspace.DownloadFormat(exportFile.format))
			if err != nil {
				return err
			}

			file, err := os.Create(targetPath)
			if err != nil {
				return err
			}

			err = writeAndClose(file, reader)
			if err != nil {
				return err
			}

			cmdio.LogString(errCtx, "File successfully saved to "+filepath.ToSlash(targetPath))
			return reader.Close()
		})
	}

	return errs.Wait()
}

// writeAndClose copies src into dst and closes dst. A copy error takes
// precedence; otherwise the Close error is returned because a failed Close
// can mean buffered writes were lost and the file is truncated.
func writeAndClose(dst io.WriteCloser, src io.Reader) error {
	_, err := io.Copy(dst, src)
	cerr := dst.Close()
	if err == nil {
		err = cerr
	}
	return err
}

func NewDownloader(w *databricks.WorkspaceClient, sourceDir, configDir string, opts ...DownloaderOption) *Downloader {
	n := &Downloader{
		files:     make(map[string]exportFile),
		w:         w,
		sourceDir: sourceDir,
		configDir: configDir,
	}
	for _, opt := range opts {
		opt(n)
	}
	return n
}
