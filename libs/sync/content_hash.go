package sync

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	iofs "io/fs"
	"slices"
	"strings"

	"github.com/databricks/cli/libs/fileset"
	"github.com/databricks/cli/libs/vfs"
)

// File kinds written into the content hash. A notebook's remote name can
// differ from its local one, so turning a file into a notebook changes the
// sync.
const (
	contentHashKindFile     byte = 'f'
	contentHashKindNotebook byte = 'n'
)

// ContentHash returns a hex SHA-256 over the local files that a sync with opts
// would upload: their slash-separated paths relative to opts.LocalRoot, their
// kind and their bytes. It ignores modification times and the remote path and
// makes no workspace API call of its own, so the same selected files hash the
// same on any machine. Which files are selected still follows the local Git
// configuration, such as global excludes, as it does for sync. A LocalRoot
// backed by the workspace file system, as bundles use on DBR, reads files
// through it.
func ContentHash(ctx context.Context, opts SyncOptions) (string, error) {
	files, err := SyncedFiles(ctx, opts)
	if err != nil {
		return "", err
	}
	return HashFiles(ctx, opts.LocalRoot, files)
}

// SyncedFiles returns the local files a sync with opts tracks, the list
// [Sync.RunOnce] returns, without syncing them or calling the workspace.
func SyncedFiles(ctx context.Context, opts SyncOptions) ([]fileset.File, error) {
	protected, err := normalizeProtectedPaths(opts.ProtectedPaths)
	if err != nil {
		return nil, err
	}

	// NewFileList cleans the patterns in place; copy them so the caller's
	// options stay unchanged.
	include := slices.Clone(opts.Include)
	exclude := slices.Clone(opts.Exclude)
	fileList, err := NewFileList(ctx, opts.WorktreeRoot, opts.LocalRoot, opts.Paths, include, exclude)
	if err != nil {
		return nil, err
	}

	files, err := fileList.Files(ctx)
	if err != nil {
		return nil, err
	}
	return withoutProtected(files, protected), nil
}

// HashFiles is [ContentHash] over files that [SyncedFiles] listed under root.
// It hashes them in the order of their relative paths, so the result doesn't
// depend on the order they are listed in.
func HashFiles(ctx context.Context, root vfs.Path, files []fileset.File) (string, error) {
	sorted := slices.Clone(files)
	slices.SortFunc(sorted, func(a, b fileset.File) int {
		return strings.Compare(a.Relative, b.Relative)
	})

	// Sync refuses a tree where two files map to the same remote name, so the
	// hash does too. Without the previous snapshot, this sees only collisions
	// between files whose notebook type can be read.
	if _, err := NewSnapshotState(sorted); err != nil {
		return "", err
	}

	h := sha256.New()
	for i := range sorted {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		f := &sorted[i]

		isNotebook, err := f.IsNotebook()
		if err != nil {
			// A sync with no previous snapshot uploads no file whose notebook type
			// it can't read, such as a .ipynb with invalid JSON, nor one removed
			// since it was listed, so neither is hashed.
			continue
		}
		kind := contentHashKindFile
		if isNotebook {
			kind = contentHashKindNotebook
		}

		sum, err := fileSHA256(root, f.Relative)
		if errors.Is(err, iofs.ErrNotExist) {
			// Removed after its notebook type was read.
			continue
		}
		if err != nil {
			return "", err
		}

		// The path is length-prefixed and the kind and digest have fixed sizes,
		// so two different file sets can't produce the same byte stream.
		h.Write(binary.BigEndian.AppendUint64(nil, uint64(len(f.Relative))))
		h.Write([]byte(f.Relative))
		h.Write([]byte{kind})
		h.Write(sum)
	}

	if err := ctx.Err(); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func fileSHA256(root vfs.Path, name string) ([]byte, error) {
	r, err := root.Open(name)
	if err != nil {
		return nil, fmt.Errorf("cannot hash %s: %w", name, err)
	}
	defer r.Close()

	h := sha256.New()
	if _, err := io.Copy(h, r); err != nil {
		return nil, fmt.Errorf("cannot hash %s: %w", name, err)
	}
	return h.Sum(nil), nil
}
