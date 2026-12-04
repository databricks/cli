package git

import (
	"context"
	"encoding/binary"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/vfs"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// testContext isolates the global git config in an empty home directory.
func testContext(t *testing.T) context.Context {
	ctx := env.WithUserHomeDir(t.Context(), t.TempDir())
	return env.Set(ctx, "XDG_CONFIG_HOME", "")
}

func writeIndex(t *testing.T, gitDir string, entries uint32) {
	// Bytes after the header stand in for the entries, which are never read.
	content := make([]byte, indexHeaderSize+64)
	copy(content, indexSignature)
	binary.BigEndian.PutUint32(content[4:8], 2)
	binary.BigEndian.PutUint32(content[8:12], entries)
	require.NoError(t, os.MkdirAll(gitDir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(gitDir, "index"), content, 0o644))
}

func writePack(t *testing.T, gitCommonDir, name string, size int) {
	dir := filepath.Join(gitCommonDir, "objects", "pack")
	require.NoError(t, os.MkdirAll(dir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, name), make([]byte, size), 0o644))
}

func TestFetchRepositorySize(t *testing.T) {
	root := t.TempDir()
	gitDir := filepath.Join(root, ".git")
	require.NoError(t, os.MkdirAll(gitDir, 0o755))
	writeIndex(t, gitDir, 4321)
	writePack(t, gitDir, "pack-1.pack", 1000)
	writePack(t, gitDir, "pack-1.idx", 200)
	writePack(t, gitDir, "pack-2.pack", 30)
	// Directories in objects/pack are not counted.
	require.NoError(t, os.MkdirAll(filepath.Join(gitDir, "objects", "pack", "tmp"), 0o755))

	size, err := FetchRepositorySize(testContext(t), vfs.MustNew(root))
	require.NoError(t, err)
	require.NotNil(t, size.TrackedFileCount)
	require.NotNil(t, size.PackSizeBytes)
	assert.Equal(t, int64(4321), *size.TrackedFileCount)
	assert.Equal(t, int64(1230), *size.PackSizeBytes)
}

func TestFetchRepositorySizeWorktree(t *testing.T) {
	dir := setupWorktree(t)
	writeGitDir(t, dir, "gitdir: ../.git/worktrees/my_worktree")
	writeGitCommonDir(t, dir, "../..")

	// The index is per worktree, packs are shared.
	writeIndex(t, filepath.Join(dir, ".git", "worktrees", "my_worktree"), 7)
	writeIndex(t, filepath.Join(dir, ".git"), 99)
	writePack(t, filepath.Join(dir, ".git"), "pack-1.pack", 512)

	size, err := FetchRepositorySize(testContext(t), vfs.MustNew(filepath.Join(dir, "my_worktree")))
	require.NoError(t, err)
	require.NotNil(t, size.TrackedFileCount)
	require.NotNil(t, size.PackSizeBytes)
	assert.Equal(t, int64(7), *size.TrackedFileCount)
	assert.Equal(t, int64(512), *size.PackSizeBytes)
}

func TestFetchRepositorySizeEmptyRepository(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, ".git"), 0o755))

	size, err := FetchRepositorySize(testContext(t), vfs.MustNew(root))
	require.NoError(t, err)
	assert.Nil(t, size.TrackedFileCount)
	assert.Nil(t, size.PackSizeBytes)
}

func TestFetchRepositorySizeIndexEntryCount(t *testing.T) {
	tests := []struct {
		name    string
		entries uint32
	}{
		{name: "empty index"},
		{name: "one entry", entries: 1},
		{name: "many entries", entries: 4321},
		// The count is a 32 bit field, so the largest value must not wrap.
		{name: "largest 32 bit count", entries: math.MaxUint32},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			writeIndex(t, filepath.Join(root, ".git"), tt.entries)

			size, err := FetchRepositorySize(testContext(t), vfs.MustNew(root))
			require.NoError(t, err)
			require.NotNil(t, size.TrackedFileCount)
			assert.Equal(t, int64(tt.entries), *size.TrackedFileCount)
		})
	}
}

func TestFetchRepositorySizePackBytes(t *testing.T) {
	tests := []struct {
		name      string
		noObjects bool
		packs     map[string]int
		wantNil   bool
		want      int64
	}{
		{name: "no objects directory", noObjects: true, wantNil: true},
		{name: "objects without pack directory"},
		{name: "one pack", packs: map[string]int{"pack-1.pack": 100}, want: 100},
		{name: "several packs", packs: map[string]int{"pack-1.pack": 1000, "pack-1.idx": 200, "pack-2.pack": 30}, want: 1230},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			gitDir := filepath.Join(root, ".git")
			require.NoError(t, os.MkdirAll(gitDir, 0o755))
			if !tt.noObjects {
				require.NoError(t, os.MkdirAll(filepath.Join(gitDir, "objects"), 0o755))
			}
			for name, size := range tt.packs {
				writePack(t, gitDir, name, size)
			}

			size, err := FetchRepositorySize(testContext(t), vfs.MustNew(root))
			require.NoError(t, err)
			if tt.wantNil {
				assert.Nil(t, size.PackSizeBytes)
				return
			}
			require.NotNil(t, size.PackSizeBytes)
			assert.Equal(t, tt.want, *size.PackSizeBytes)
		})
	}
}

func TestFetchRepositorySizeInvalidIndex(t *testing.T) {
	tests := []struct {
		name    string
		content string
		wantErr string
	}{
		{name: "empty file", wantErr: "failed to read git index header"},
		{name: "truncated header", content: "DIRC\x00\x00\x00\x02", wantErr: "failed to read git index header"},
		// Full length with a count of 1: without the signature check, the
		// count would be returned.
		{name: "wrong signature", content: "XXXX\x00\x00\x00\x02\x00\x00\x00\x01", wantErr: "invalid signature"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			gitDir := filepath.Join(root, ".git")
			require.NoError(t, os.MkdirAll(gitDir, 0o755))
			require.NoError(t, os.WriteFile(filepath.Join(gitDir, "index"), []byte(tt.content), 0o644))
			writePack(t, gitDir, "pack-1.pack", 100)

			size, err := FetchRepositorySize(testContext(t), vfs.MustNew(root))
			assert.ErrorContains(t, err, tt.wantErr)
			assert.Nil(t, size.TrackedFileCount)
			require.NotNil(t, size.PackSizeBytes)
			assert.Equal(t, int64(100), *size.PackSizeBytes)
		})
	}
}

func TestFetchRepositorySizeIndexIsNotARegularFile(t *testing.T) {
	root := t.TempDir()
	gitDir := filepath.Join(root, ".git")
	writePack(t, gitDir, "pack-1.pack", 10)
	// A directory stands in for any non-regular file, such as a FIFO. The
	// index must be refused before it is opened.
	require.NoError(t, os.Mkdir(filepath.Join(gitDir, "index"), 0o755))

	size, err := FetchRepositorySize(testContext(t), vfs.MustNew(root))
	assert.ErrorContains(t, err, "git index is not a regular file")
	assert.Nil(t, size.TrackedFileCount)
	require.NotNil(t, size.PackSizeBytes)
	assert.Equal(t, int64(10), *size.PackSizeBytes)
}

func TestFetchRepositorySizePartialIndex(t *testing.T) {
	for name, files := range map[string]map[string]string{
		"split index": {
			"sharedindex.0123456789abcdef0123456789abcdef01234567": "",
		},
		"sparse index in repo config": {
			"config": "[core]\n\tsparseCheckout = true\n[index]\n\tsparse = true\n",
		},
		"sparse index in worktree config": {
			"config":          "[extensions]\n\tworktreeConfig = true\n",
			"config.worktree": "[core]\n\tsparseCheckout = true\n[index]\n\tsparse = yes\n",
		},
	} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			gitDir := filepath.Join(root, ".git")
			writeIndex(t, gitDir, 12)
			for file, content := range files {
				require.NoError(t, os.WriteFile(filepath.Join(gitDir, file), []byte(content), 0o644))
			}

			size, err := FetchRepositorySize(testContext(t), vfs.MustNew(root))
			require.NoError(t, err)
			assert.Nil(t, size.TrackedFileCount)
		})
	}
}

func TestFetchRepositorySizeSparseIndexInGlobalConfig(t *testing.T) {
	root := t.TempDir()
	gitDir := filepath.Join(root, ".git")
	writeIndex(t, gitDir, 12)
	require.NoError(t, os.WriteFile(filepath.Join(gitDir, "config"), []byte("[core]\n\tsparseCheckout = true\n"), 0o644))

	home := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(home, ".gitconfig"), []byte("[index]\n\tsparse = true\n"), 0o644))
	ctx := env.Set(env.WithUserHomeDir(t.Context(), home), "XDG_CONFIG_HOME", "")

	size, err := FetchRepositorySize(ctx, vfs.MustNew(root))
	require.NoError(t, err)
	assert.Nil(t, size.TrackedFileCount)
}

func TestFetchRepositorySizeCompleteIndex(t *testing.T) {
	for name, files := range map[string]map[string]string{
		// Git writes a full index unless sparse checkout is also on.
		"index.sparse without sparse checkout": {
			"config": "[index]\n\tsparse = true\n",
		},
		// Git reads config.worktree only with extensions.worktreeConfig.
		"worktree config without the extension": {
			"config.worktree": "[core]\n\tsparseCheckout = true\n[index]\n\tsparse = true\n",
		},
	} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			gitDir := filepath.Join(root, ".git")
			writeIndex(t, gitDir, 12)
			for file, content := range files {
				require.NoError(t, os.WriteFile(filepath.Join(gitDir, file), []byte(content), 0o644))
			}

			size, err := FetchRepositorySize(testContext(t), vfs.MustNew(root))
			require.NoError(t, err)
			require.NotNil(t, size.TrackedFileCount)
			assert.Equal(t, int64(12), *size.TrackedFileCount)
		})
	}
}

func TestFetchRepositorySizeStaleSharedIndex(t *testing.T) {
	// After split index is turned off, old shared index files stay but are no
	// longer touched, so they are older than the index.
	root := t.TempDir()
	gitDir := filepath.Join(root, ".git")
	writeIndex(t, gitDir, 12)
	shared := filepath.Join(gitDir, "sharedindex.0123456789abcdef0123456789abcdef01234567")
	require.NoError(t, os.WriteFile(shared, nil, 0o644))
	old := time.Now().Add(-time.Hour)
	require.NoError(t, os.Chtimes(shared, old, old))

	size, err := FetchRepositorySize(testContext(t), vfs.MustNew(root))
	require.NoError(t, err)
	require.NotNil(t, size.TrackedFileCount)
	assert.Equal(t, int64(12), *size.TrackedFileCount)
}

func TestFetchRepositorySizeCountsLooseObjects(t *testing.T) {
	root := t.TempDir()
	gitDir := filepath.Join(root, ".git")
	writePack(t, gitDir, "pack-1.pack", 100)
	loose := filepath.Join(gitDir, "objects", "ab")
	require.NoError(t, os.MkdirAll(loose, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(loose, "cdef0123456789abcdef0123456789abcdef01"), make([]byte, 30), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(loose, "tmp_obj_abc"), make([]byte, 1000), 0o644))
	// objects/info is not an object directory.
	require.NoError(t, os.MkdirAll(filepath.Join(gitDir, "objects", "info"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(gitDir, "objects", "info", "packs"), make([]byte, 1000), 0o644))

	size, err := FetchRepositorySize(testContext(t), vfs.MustNew(root))
	require.NoError(t, err)
	require.NotNil(t, size.PackSizeBytes)
	assert.Equal(t, int64(130), *size.PackSizeBytes)
}

func TestFetchRepositorySizeIgnoresUnknownFiles(t *testing.T) {
	root := t.TempDir()
	gitDir := filepath.Join(root, ".git")
	writePack(t, gitDir, "pack-1.pack", 10)
	// Only pack-* files and hex named loose objects are counted.
	writePack(t, gitDir, "multi-pack-index", 1000)
	writePack(t, gitDir, "notes.txt", 1000)
	loose := filepath.Join(gitDir, "objects", "ab")
	require.NoError(t, os.MkdirAll(loose, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(loose, "README"), make([]byte, 1000), 0o644))

	size, err := FetchRepositorySize(testContext(t), vfs.MustNew(root))
	require.NoError(t, err)
	require.NotNil(t, size.PackSizeBytes)
	assert.Equal(t, int64(10), *size.PackSizeBytes)
}

func TestFetchRepositorySizeStopsWhenContextIsDone(t *testing.T) {
	root := t.TempDir()
	gitDir := filepath.Join(root, ".git")
	writeIndex(t, gitDir, 12)
	writePack(t, gitDir, "pack-1.pack", 100)

	ctx, cancel := context.WithCancel(testContext(t))
	cancel()

	size, err := FetchRepositorySize(ctx, vfs.MustNew(root))
	require.ErrorIs(t, err, context.Canceled)
	assert.Nil(t, size.PackSizeBytes)
	// The index header is a single small read, so it is still reported.
	require.NotNil(t, size.TrackedFileCount)
	assert.Equal(t, int64(12), *size.TrackedFileCount)
}

func TestFetchRepositorySizeAlternates(t *testing.T) {
	root := t.TempDir()
	gitDir := filepath.Join(root, ".git")
	writeIndex(t, gitDir, 12)
	writePack(t, gitDir, "pack-1.pack", 100)
	require.NoError(t, os.MkdirAll(filepath.Join(gitDir, "objects", "info"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(gitDir, "objects", "info", "alternates"), []byte("/elsewhere/.git/objects\n"), 0o644))

	size, err := FetchRepositorySize(testContext(t), vfs.MustNew(root))
	require.NoError(t, err)
	assert.Nil(t, size.PackSizeBytes)
	require.NotNil(t, size.TrackedFileCount)
	assert.Equal(t, int64(12), *size.TrackedFileCount)
}

func TestFetchRepositorySizeSparseCheckoutWithoutSparseIndex(t *testing.T) {
	// Without index.sparse the index keeps an entry per tracked file.
	root := t.TempDir()
	gitDir := filepath.Join(root, ".git")
	require.NoError(t, os.MkdirAll(filepath.Join(gitDir, "info"), 0o755))
	writeIndex(t, gitDir, 250_000)
	require.NoError(t, os.WriteFile(filepath.Join(gitDir, "info", "sparse-checkout"), []byte("/*\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(gitDir, "config"), []byte("[core]\n\tsparseCheckout = true\n[index]\n\tsparse = false\n"), 0o644))

	size, err := FetchRepositorySize(testContext(t), vfs.MustNew(root))
	require.NoError(t, err)
	require.NotNil(t, size.TrackedFileCount)
	assert.Equal(t, int64(250_000), *size.TrackedFileCount)
}

func TestFetchRepositorySizeSkipsTemporaryPacks(t *testing.T) {
	root := t.TempDir()
	gitDir := filepath.Join(root, ".git")
	writePack(t, gitDir, "pack-1.pack", 10)
	writePack(t, gitDir, "tmp_pack_abc123", 1000)

	size, err := FetchRepositorySize(testContext(t), vfs.MustNew(root))
	require.NoError(t, err)
	require.NotNil(t, size.PackSizeBytes)
	assert.Equal(t, int64(10), *size.PackSizeBytes)
}

func TestFetchRepositorySizeShallowClone(t *testing.T) {
	root := t.TempDir()
	gitDir := filepath.Join(root, ".git")
	writeIndex(t, gitDir, 12)
	writePack(t, gitDir, "pack-1.pack", 100)
	require.NoError(t, os.WriteFile(filepath.Join(gitDir, "shallow"), []byte("0123456789abcdef0123456789abcdef01234567\n"), 0o644))

	size, err := FetchRepositorySize(testContext(t), vfs.MustNew(root))
	require.NoError(t, err)
	assert.Nil(t, size.PackSizeBytes)
	// The index still lists every tracked file.
	require.NotNil(t, size.TrackedFileCount)
	assert.Equal(t, int64(12), *size.TrackedFileCount)
}

func TestFetchRepositorySizeShallowCloneWorktree(t *testing.T) {
	dir := setupWorktree(t)
	writeGitDir(t, dir, "gitdir: ../.git/worktrees/my_worktree")
	writeGitCommonDir(t, dir, "../..")
	writePack(t, filepath.Join(dir, ".git"), "pack-1.pack", 100)
	require.NoError(t, os.WriteFile(filepath.Join(dir, ".git", "shallow"), nil, 0o644))

	size, err := FetchRepositorySize(testContext(t), vfs.MustNew(filepath.Join(dir, "my_worktree")))
	require.NoError(t, err)
	assert.Nil(t, size.PackSizeBytes)
}

func TestFetchRepositorySizePartialClone(t *testing.T) {
	root := t.TempDir()
	gitDir := filepath.Join(root, ".git")
	writeIndex(t, gitDir, 12)
	writePack(t, gitDir, "pack-1.pack", 100)
	writePack(t, gitDir, "pack-1.promisor", 0)

	size, err := FetchRepositorySize(testContext(t), vfs.MustNew(root))
	require.NoError(t, err)
	assert.Nil(t, size.PackSizeBytes)
	require.NotNil(t, size.TrackedFileCount)
	assert.Equal(t, int64(12), *size.TrackedFileCount)
}

func TestFetchRepositorySizeNoRepository(t *testing.T) {
	size, err := FetchRepositorySize(testContext(t), vfs.MustNew(t.TempDir()))
	require.NoError(t, err)
	assert.Nil(t, size.TrackedFileCount)
	assert.Nil(t, size.PackSizeBytes)
}
