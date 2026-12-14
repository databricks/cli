package sync

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"hash"
	"io"
	"slices"

	"github.com/databricks/cli/libs/fileset"
	"github.com/databricks/cli/libs/vfs"
)

// ContentHash returns a hex SHA-256 over the local files that a sync with opts
// would upload: their slash-separated paths relative to opts.LocalRoot, the
// names sync gives them relative to the remote path, and their bytes. It
// ignores modification times and the remote path itself and makes no
// workspace API call of its own, so the same selected files hash the same on
// any machine. Which files are selected still follows the local Git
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

	files, err := selectFiles(ctx, fileList, protected)
	if err != nil {
		return nil, err
	}
	return files, nil
}

// HashFiles is [ContentHash] over files that [SyncedFiles] listed under root.
// It hashes the files the way a sync with no previous snapshot maps them, in
// the order of their local paths, so the result doesn't depend on the order
// they are listed in.
//
// The snapshot state leaves out a file whose notebook type can't be read, such
// as a .ipynb with invalid JSON, and fails when two files map to the same
// remote name, as sync does. Except for a file removed since it was listed, an
// incremental sync still keeps the remote copy of an unreadable file that an
// earlier sync uploaded, which a hash of the local tree can't see.
func HashFiles(ctx context.Context, root vfs.Path, files []fileset.File) (string, error) {
	state, err := NewSnapshotState(files)
	if err != nil {
		return "", err
	}

	localNames := make([]string, 0, len(state.LocalToRemoteNames))
	for localName := range state.LocalToRemoteNames {
		localNames = append(localNames, localName)
	}
	slices.Sort(localNames)

	h := sha256.New()
	for _, localName := range localNames {
		if err := ctx.Err(); err != nil {
			return "", err
		}

		sum, err := fileSHA256(root, localName)
		if err != nil {
			return "", err
		}

		// The remote name tells a notebook from a plain file: a notebook loses
		// its extension, and a .ipynb, the only kind that keeps it (as a
		// Designer notebook), is never a plain file. Both names are
		// length-prefixed and the digest has a fixed size, so two different file
		// sets can't produce the same byte stream.
		writeLengthPrefixed(h, localName)
		writeLengthPrefixed(h, state.LocalToRemoteNames[localName])
		h.Write(sum)
	}

	if err := ctx.Err(); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func writeLengthPrefixed(h hash.Hash, s string) {
	h.Write(binary.BigEndian.AppendUint64(nil, uint64(len(s))))
	h.Write([]byte(s))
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
