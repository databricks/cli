package git

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"strings"

	"github.com/databricks/cli/libs/vfs"
)

// RepositorySize holds cheap proxies for the size of a local repository. They
// come from git metadata only, so the worktree is never walked. A field is nil
// when it is not known.
type RepositorySize struct {
	// Number of entries in the index, which is the number of tracked files.
	// Nil without an index, or when the index header does not hold the full
	// count (split index or sparse index).
	TrackedFileCount *int64

	// Total size in bytes of the files in objects/pack. Loose objects and
	// alternates are not counted. Nil without a pack directory, and for
	// shallow and partial clones.
	PackSizeBytes *int64
}

// The index starts with a 12 byte header: the "DIRC" signature, a version and
// the entry count, all big-endian.
// See https://git-scm.com/docs/index-format
var indexSignature = []byte("DIRC")

const indexHeaderSize = 12

// FetchRepositorySize reads the size proxies of the repository whose worktree
// root is root. The index lives in $GIT_DIR and packs in $GIT_COMMON_DIR, so
// both are read correctly from a linked worktree. The fields are read
// independently, so on error the ones that could be read are still set.
func FetchRepositorySize(root vfs.Path) (RepositorySize, error) {
	var size RepositorySize

	gitDir, gitCommonDir, err := resolveGitDirs(root)
	if err != nil {
		return size, err
	}

	var countErr, packErr error
	size.TrackedFileCount, countErr = indexEntryCount(gitDir, gitCommonDir)
	size.PackSizeBytes, packErr = packSize(gitCommonDir)
	return size, errors.Join(countErr, packErr)
}

func indexEntryCount(gitDir, gitCommonDir vfs.Path) (*int64, error) {
	partial, err := indexHeaderIsPartial(gitDir, gitCommonDir)
	if err != nil || partial {
		return nil, err
	}

	f, err := gitDir.Open("index")
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()

	header := make([]byte, indexHeaderSize)
	if _, err := io.ReadFull(f, header); err != nil {
		return nil, fmt.Errorf("failed to read git index header: %w", err)
	}
	if !bytes.Equal(header[:4], indexSignature) {
		return nil, errors.New("git index has an invalid signature")
	}
	count := int64(binary.BigEndian.Uint32(header[8:12]))
	return &count, nil
}

// indexHeaderIsPartial reports whether the index header may not count every
// tracked file. A split index keeps most entries in a sharedindex.<hash> file.
// A sparse index (index.sparse) collapses directories outside the sparse cone
// into one entry. A plain sparse checkout keeps an entry per file, so its
// count is complete. Detecting either from the index itself needs a full
// parse, so this checks the files git keeps next to it.
func indexHeaderIsPartial(gitDir, gitCommonDir vfs.Path) (bool, error) {
	entries, err := gitDir.ReadDir(".")
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), "sharedindex.") {
			return true, nil
		}
	}

	// `git sparse-checkout init --sparse-index` writes index.sparse to the
	// worktree config when worktree config is enabled, else to the repo config.
	cfg := config{variables: make(map[string]string)}
	if err := cfg.loadFile(gitCommonDir, "config"); err != nil {
		return false, err
	}
	if err := cfg.loadFile(gitDir, "config.worktree"); err != nil {
		return false, err
	}
	return isTrue(cfg.variables["index.sparse"]), nil
}

// isTrue parses a git boolean value.
// See https://git-scm.com/docs/git-config#Documentation/git-config.txt-boolean
func isTrue(value string) bool {
	switch strings.ToLower(value) {
	case "true", "yes", "on", "1":
		return true
	}
	return false
}

// packSize returns nil for shallow and partial clones. Their packs hold only
// part of the history, so the size would understate the repository.
func packSize(gitCommonDir vfs.Path) (*int64, error) {
	// A shallow clone has a shallow file in $GIT_COMMON_DIR, also when read
	// from a linked worktree.
	if _, err := gitCommonDir.Stat("shallow"); err == nil {
		return nil, nil
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}

	entries, err := gitCommonDir.ReadDir(path.Join("objects", "pack"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}

	var total int64
	for _, entry := range entries {
		// A partial clone (e.g. --filter=blob:none) marks every pack it fetched
		// with a .promisor file. The config marker differs across git versions.
		// See https://git-scm.com/docs/partial-clone
		if strings.HasSuffix(entry.Name(), ".promisor") {
			return nil, nil
		}
		// Skip packs that a concurrent fetch or gc is still writing.
		if !entry.Type().IsRegular() || strings.HasPrefix(entry.Name(), "tmp_") {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			return nil, err
		}
		total += info.Size()
	}
	return &total, nil
}
