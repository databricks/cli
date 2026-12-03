package git

import (
	"bytes"
	"context"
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

	// Total size in bytes of the object store: the files in objects/pack plus
	// loose objects. Nil without an objects directory, and for shallow clones,
	// partial clones and repositories that borrow objects through alternates.
	PackSizeBytes *int64
}

// The index starts with a 12 byte header: the "DIRC" signature, a 4 byte
// version and a 32 bit entry count. The format stores all numbers in network
// byte order, so this is the same on every platform.
// See https://git-scm.com/docs/index-format
var indexSignature = []byte("DIRC")

const indexHeaderSize = 12

// FetchRepositorySize reads the size proxies of the repository whose worktree
// root is root. The index lives in $GIT_DIR and objects in $GIT_COMMON_DIR, so
// both are read correctly from a linked worktree. The fields are read
// independently, so on error the ones that could be read are still set.
// Sizing the object store stats every loose object, so it stops when ctx is
// done. A context cannot interrupt a blocked file call, so on a hung
// filesystem this does not return. Callers that must not wait for that run it
// on their own goroutine.
func FetchRepositorySize(ctx context.Context, root vfs.Path) (RepositorySize, error) {
	var size RepositorySize

	gitDir, gitCommonDir, err := resolveGitDirs(root)
	if err != nil {
		return size, err
	}

	var countErr, packErr error
	size.TrackedFileCount, countErr = indexEntryCount(ctx, gitDir, gitCommonDir)
	size.PackSizeBytes, packErr = objectStoreSize(ctx, gitCommonDir)
	return size, errors.Join(countErr, packErr)
}

func indexEntryCount(ctx context.Context, gitDir, gitCommonDir vfs.Path) (*int64, error) {
	info, err := gitDir.Stat("index")
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	// Opening a FIFO blocks until a writer opens it, and reading a device may
	// never end. Git always writes the index as a regular file.
	if !info.Mode().IsRegular() {
		return nil, errors.New("git index is not a regular file")
	}

	f, err := gitDir.Open("index")
	if err != nil {
		return nil, err
	}
	defer f.Close()

	partial, err := indexHeaderIsPartial(ctx, gitDir, gitCommonDir)
	if err != nil || partial {
		return nil, err
	}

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
// A sparse index collapses directories outside the sparse cone into one entry.
// A plain sparse checkout keeps an entry per file, so its count is complete.
// Detecting either from the index itself needs a full parse, so this checks
// the files and config git keeps next to it.
func indexHeaderIsPartial(ctx context.Context, gitDir, gitCommonDir vfs.Path) (bool, error) {
	split, err := splitIndexIsActive(gitDir)
	if err != nil || split {
		return split, err
	}
	return sparseIndexIsEnabled(ctx, gitDir, gitCommonDir)
}

// splitIndexIsActive reports whether a shared index belongs to the current
// index. Git sets the mtime of the shared index to that of the index on every
// write. After split index is turned off the old shared index files stay
// (splitIndex.sharedIndexExpire, two weeks by default) but are no longer
// touched, so they are older than the index.
func splitIndexIsActive(gitDir vfs.Path) (bool, error) {
	index, err := gitDir.Stat("index")
	if err != nil {
		return false, err
	}
	entries, err := gitDir.ReadDir(".")
	if err != nil {
		return false, err
	}
	for _, entry := range entries {
		if !strings.HasPrefix(entry.Name(), "sharedindex.") {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			return false, err
		}
		if !info.ModTime().Before(index.ModTime()) {
			return true, nil
		}
	}
	return false, nil
}

// sparseIndexIsEnabled reports whether git writes a sparse index, which needs
// both core.sparseCheckout and index.sparse. Settings in included config files
// are not read.
func sparseIndexIsEnabled(ctx context.Context, gitDir, gitCommonDir vfs.Path) (bool, error) {
	cfg, err := globalGitConfig(ctx)
	if err != nil {
		return false, err
	}
	if err := cfg.loadFile(gitCommonDir, "config"); err != nil {
		return false, err
	}
	// `git sparse-checkout init` writes to config.worktree when worktree config
	// is enabled. Git ignores that file otherwise.
	if isTrue(cfg.variables["extensions.worktreeconfig"]) {
		if err := cfg.loadFile(gitDir, "config.worktree"); err != nil {
			return false, err
		}
	}
	return isTrue(cfg.variables["core.sparsecheckout"]) && isTrue(cfg.variables["index.sparse"]), nil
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

// objectStoreSize returns nil when the local objects hold only part of the
// history, so the size would understate the repository.
func objectStoreSize(ctx context.Context, gitCommonDir vfs.Path) (*int64, error) {
	// A shallow clone has a shallow file in $GIT_COMMON_DIR, also when read
	// from a linked worktree. A clone made with --reference or --shared reads
	// most objects from the repositories listed in objects/info/alternates.
	for _, name := range []string{"shallow", path.Join("objects", "info", "alternates")} {
		if _, err := gitCommonDir.Stat(name); err == nil {
			return nil, nil
		} else if !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
	}

	dirs, err := gitCommonDir.ReadDir("objects")
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}

	var total int64
	for _, dir := range dirs {
		// Packs live in objects/pack, loose objects in objects/<2 hex digits>.
		if !dir.IsDir() || (dir.Name() != "pack" && !isLooseObjectDir(dir.Name())) {
			continue
		}
		entries, err := gitCommonDir.ReadDir(path.Join("objects", dir.Name()))
		if err != nil {
			return nil, err
		}
		for _, entry := range entries {
			// Checked per entry, since each one costs a stat.
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			// A partial clone (e.g. --filter=blob:none) marks every pack it
			// fetched with a .promisor file. The config marker differs across
			// git versions. See https://git-scm.com/docs/partial-clone
			if strings.HasSuffix(entry.Name(), ".promisor") {
				return nil, nil
			}
			if !entry.Type().IsRegular() || !isObjectFile(dir.Name(), entry.Name()) {
				continue
			}
			info, err := entry.Info()
			if err != nil {
				return nil, err
			}
			total += info.Size()
		}
	}
	return &total, nil
}

func isLooseObjectDir(name string) bool {
	return len(name) == 2 && isHex(name)
}

// isObjectFile reports whether name is a file that the repository layout
// defines for dir: pack-* files in objects/pack, and loose objects named by the
// rest of their hash elsewhere. Other files, such as ones a concurrent fetch or
// gc is still writing, are not counted.
// See https://git-scm.com/docs/gitrepository-layout
func isObjectFile(dir, name string) bool {
	if dir == "pack" {
		return strings.HasPrefix(name, "pack-")
	}
	return isHex(name)
}

func isHex(s string) bool {
	for _, c := range s {
		if !strings.ContainsRune("0123456789abcdef", c) {
			return false
		}
	}
	return s != ""
}
