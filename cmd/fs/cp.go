package fs

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/filer"
	"github.com/spf13/cobra"
	"golang.org/x/sync/errgroup"
)

// defaultConcurrency is the number of files copied in parallel. Each in-flight
// file drives Files API requests (a single-shot PUT, or the multipart
// control-plane calls), which allow only ~10 concurrent requests, so this stays
// conservative regardless of whether multipart upload is enabled.
const defaultConcurrency = 8

// errInvalidConcurrency is returned when the value of the concurrency
// flag is invalid.
var errInvalidConcurrency = errors.New("--concurrency must be at least 1")

type copy struct {
	overwrite   bool
	recursive   bool
	concurrency int

	sourceFiler  filer.Filer
	targetFiler  filer.Filer
	sourceScheme string
	targetScheme string

	// showProgress renders an upload progress bar. It is set only for a single
	// large-file copy to a Volume, not for recursive copies (where many files
	// would each fight for the spinner line).
	showProgress bool

	mu sync.Mutex // protect output from concurrent writes
}

// cpDirToDir recursively copies the content of a directory to another
// directory.
//
// There is no guarantee on the order in which the files are copied.
//
// The method does not take care of retrying on error; this is considered to
// be the responsibility of the Filer implementation. If a file copy fails,
// the error is returned and the other copies are canceled.
func (c *copy) cpDirToDir(ctx context.Context, sourceDir, targetDir string) error {
	if !c.recursive {
		return fmt.Errorf("source path %s is a directory. Please specify the --recursive flag", sourceDir)
	}

	// Create a cancelable context purely for the purpose of having a way to
	// cancel the goroutines in case of error walking the directory.
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	// Pool of workers to process copy operations in parallel. The created
	// context is the real context for this operation. It is shared by the
	// walking function and the goroutines and can be canceled manually
	// by calling the cancel() function of its parent context.
	g, ctx := errgroup.WithContext(ctx)
	g.SetLimit(c.concurrency)

	// Walk the source directory, queueing file copy operations for processing.
	sourceFs := filer.NewFS(ctx, c.sourceFiler)
	err := fs.WalkDir(sourceFs, sourceDir, func(sourcePath string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}

		// Compute path relative to the source directory.
		relPath, err := filepath.Rel(sourceDir, sourcePath)
		if err != nil {
			return err
		}
		relPath = filepath.ToSlash(relPath)

		// Compute target path for the file.
		targetPath := path.Join(targetDir, relPath)

		// Create the directory synchronously. This must happen before files
		// are copied into it, and WalkDir guarantees directories are visited
		// before their contents.
		if d.IsDir() {
			return c.targetFiler.Mkdir(ctx, targetPath)
		}

		g.Go(func() error {
			// Goroutines are queued and may start after the context is already
			// canceled (e.g. a prior copy failed). This check aims to avoid
			// starting work that will inevitably fail.
			if ctx.Err() != nil {
				return ctx.Err()
			}
			// The walk has already created the target directory for this file,
			// so tell the filer not to check that it exists before every write.
			return c.cpFileToFile(ctx, sourcePath, targetPath, entrySize(d), filer.CreateParentDirectories)
		})
		return nil
	})
	if err != nil {
		cancel()     // cancel the goroutines
		_ = g.Wait() // wait for the goroutines to finish
		return err   // return the "real" error that led to cancellation
	}
	return g.Wait()
}

// entrySize returns the size of the file at d from the directory listing, or
// -1 if the listing doesn't have it.
func entrySize(d fs.DirEntry) int64 {
	info, err := d.Info()
	if err != nil {
		return -1
	}
	return info.Size()
}

func (c *copy) cpFileToDir(ctx context.Context, sourcePath, targetDir string, size int64) error {
	fileName := filepath.Base(sourcePath)
	targetPath := path.Join(targetDir, fileName)

	return c.cpFileToFile(ctx, sourcePath, targetPath, size)
}

// cpFileToFile copies the file at sourcePath, of size bytes as the source
// listed it (-1 if not known), to targetPath. Callers pass extraModes to add
// write modes beyond the one implied by --overwrite.
func (c *copy) cpFileToFile(ctx context.Context, sourcePath, targetPath string, size int64, extraModes ...filer.WriteMode) error {
	modes := slices.Clone(extraModes)
	if c.overwrite {
		modes = append(modes, filer.OverwriteIfExists)
	}

	if d, localPath, ok := c.localDownloader(ctx, targetPath); ok {
		return c.copied(ctx, sourcePath, targetPath, d.DownloadTo(ctx, sourcePath, localPath, size, modes...))
	}

	// Get reader for file at source path
	r, err := c.sourceFiler.Read(ctx, sourcePath)
	if err != nil {
		return err
	}
	defer r.Close()

	// For a single large-file copy, attach a progress callback to the context
	// that the Files filer forwards to the upload engine, rendering an upload bar.
	// The spinner is stopped before any event line is emitted so its final frame
	// does not overwrite it.
	closeProgress := func() {}
	if c.showProgress {
		fn, stop := newProgressFunc(ctx)
		ctx = filer.WithUploadProgress(ctx, fn)
		closeProgress = stop
	}

	writeErr := c.targetFiler.Write(ctx, targetPath, r, modes...)
	closeProgress()
	return c.copied(ctx, sourcePath, targetPath, writeErr)
}

// copied reports the copy of sourcePath to targetPath, which failed with
// writeErr unless it is nil.
func (c *copy) copied(ctx context.Context, sourcePath, targetPath string, writeErr error) error {
	// skip if file already exists
	if !c.overwrite && writeErr != nil && errors.Is(writeErr, fs.ErrExist) {
		return c.emitFileSkippedEvent(ctx, sourcePath, targetPath)
	}
	if writeErr != nil {
		return writeErr
	}
	return c.emitFileCopiedEvent(ctx, sourcePath, targetPath)
}

// localDownloader returns the source filer as a [filer.LocalDownloader], and
// the local path of targetPath, when a UC Volume file is copied to the local
// filesystem with the download engine on. Downloading straight to the file
// lets the engine resume a broken connection and fetch a large file in
// parallel ranges.
func (c *copy) localDownloader(ctx context.Context, targetPath string) (filer.LocalDownloader, string, bool) {
	if !filer.DownloadEngineEnabled(ctx) {
		return nil, "", false
	}
	d, ok := unwrapFiler(c.sourceFiler).(filer.LocalDownloader)
	if !ok {
		return nil, "", false
	}
	local, ok := unwrapFiler(c.targetFiler).(*filer.LocalClient)
	if !ok {
		return nil, "", false
	}
	localPath, err := local.LocalPath(targetPath)
	if err != nil {
		// Write reports the error.
		return nil, "", false
	}
	return d, localPath, true
}

// unwrapFiler returns the filer f wraps, such as a retrying filer, or f.
func unwrapFiler(f filer.Filer) filer.Filer {
	for {
		u, ok := f.(interface{ Unwrap() filer.Filer })
		if !ok {
			return f
		}
		f = u.Unwrap()
	}
}

// TODO: emit these events on stderr
func (c *copy) emitFileSkippedEvent(ctx context.Context, sourcePath, targetPath string) error {
	fullSourcePath := sourcePath
	if c.sourceScheme != "" {
		fullSourcePath = path.Join(c.sourceScheme+":", sourcePath)
	}
	fullTargetPath := targetPath
	if c.targetScheme != "" {
		fullTargetPath = path.Join(c.targetScheme+":", targetPath)
	}

	event := newFileSkippedEvent(fullSourcePath, fullTargetPath)
	template := "{{.SourcePath}} -> {{.TargetPath}} (skipped; already exists)\n"

	c.mu.Lock()
	defer c.mu.Unlock()
	return cmdio.RenderWithTemplate(ctx, event, "", template)
}

func (c *copy) emitFileCopiedEvent(ctx context.Context, sourcePath, targetPath string) error {
	fullSourcePath := sourcePath
	if c.sourceScheme != "" {
		fullSourcePath = path.Join(c.sourceScheme+":", sourcePath)
	}
	fullTargetPath := targetPath
	if c.targetScheme != "" {
		fullTargetPath = path.Join(c.targetScheme+":", targetPath)
	}

	event := newFileCopiedEvent(fullSourcePath, fullTargetPath)
	template := "{{.SourcePath}} -> {{.TargetPath}}\n"

	c.mu.Lock()
	defer c.mu.Unlock()
	return cmdio.RenderWithTemplate(ctx, event, "", template)
}

// hasTrailingDirSeparator checks if a path ends with a directory separator.
func hasTrailingDirSeparator(path string) bool {
	return strings.HasSuffix(path, string(os.PathSeparator))
}

// trimTrailingDirSeparators removes all trailing directory separators from a path.
func trimTrailingDirSeparators(path string) string {
	return strings.TrimRight(path, string(os.PathSeparator))
}

func newCpCommand(filerForPath PathResolver) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "cp SOURCE_PATH TARGET_PATH",
		Short: "Copy files and directories.",
		Long: `Copy files and directories to and from any paths on DBFS, UC Volumes, UC Skills or your local filesystem.

	  For paths in DBFS, UC Volumes and UC Skills, it is required that you specify the "dbfs" scheme.
	  For example: dbfs:/foo/bar.

	  Recursively copying a directory will copy all files inside directory
	  at SOURCE_PATH to the directory at TARGET_PATH.

	  When copying a file, if TARGET_PATH is a directory, the file will be created
	  inside the directory, otherwise the file is created at TARGET_PATH.
	`,
		Args: root.ExactArgs(2),
	}

	var c copy
	cmd.Flags().BoolVar(&c.overwrite, "overwrite", false, "overwrite existing files")
	cmd.Flags().BoolVarP(&c.recursive, "recursive", "r", false, "recursively copy files from directory")
	cmd.Flags().IntVar(&c.concurrency, "concurrency", defaultConcurrency, "number of parallel copy operations")

	cmd.PreRunE = func(cmd *cobra.Command, args []string) error {
		if c.concurrency <= 0 {
			return errInvalidConcurrency
		}
		return root.MustWorkspaceClient(cmd, args)
	}

	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		ctx := cmd.Context()

		// Get source filer and source path without scheme
		fullSourcePath := args[0]
		sourceFiler, sourcePath, err := filerForPath(ctx, fullSourcePath)
		if err != nil {
			return err
		}

		// Get target filer and target path without scheme.
		fullTargetPath := args[1]
		targetFiler, targetPath, err := filerForPath(ctx, fullTargetPath)
		if err != nil {
			return err
		}

		c.sourceScheme, _ = SplitPath(fullSourcePath)
		c.targetScheme, _ = SplitPath(fullTargetPath)

		c.sourceFiler = sourceFiler
		c.targetFiler = targetFiler

		// Get information about file at source path
		sourceInfo, err := sourceFiler.Stat(ctx, sourcePath)
		if err != nil {
			return err
		}

		// case 1: source path is a directory, then recursively create files at target path
		if sourceInfo.IsDir() {
			return c.cpDirToDir(ctx, sourcePath, targetPath)
		}

		// A single local file copied to a Volume goes through the multipart engine,
		// which reports progress; render an upload bar for it. A remote source is
		// streamed in a single-shot PUT, which reports none.
		c.showProgress = filer.MultipartUploadEnabled(ctx) && c.sourceScheme == "" && strings.HasPrefix(targetPath, "/Volumes/")

		// If target path has a trailing separator, trim it and let case 2 handle it
		if hasTrailingDirSeparator(fullTargetPath) {
			targetPath = trimTrailingDirSeparators(targetPath)
		}

		// case 2: source path is a file, and target path is a directory. In this case
		// we copy the file to inside the directory
		if targetInfo, err := targetFiler.Stat(ctx, targetPath); err == nil && targetInfo.IsDir() {
			return c.cpFileToDir(ctx, sourcePath, targetPath, sourceInfo.Size())
		}

		// case 3: source path is a file, and target path is a file
		return c.cpFileToFile(ctx, sourcePath, targetPath, sourceInfo.Size())
	}

	v := newValidArgs()
	v.filerForPathFunc = filerForPath
	// The copy command has two paths that can be completed (SOURCE_PATH & TARGET_PATH)
	v.pathArgCount = 2
	cmd.ValidArgsFunction = v.Validate

	return cmd
}
