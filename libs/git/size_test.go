package git

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"

	"github.com/databricks/cli/libs/vfs"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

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

	size, err := FetchRepositorySize(vfs.MustNew(root))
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

	size, err := FetchRepositorySize(vfs.MustNew(filepath.Join(dir, "my_worktree")))
	require.NoError(t, err)
	require.NotNil(t, size.TrackedFileCount)
	require.NotNil(t, size.PackSizeBytes)
	assert.Equal(t, int64(7), *size.TrackedFileCount)
	assert.Equal(t, int64(512), *size.PackSizeBytes)
}

func TestFetchRepositorySizeEmptyRepository(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, ".git"), 0o755))

	size, err := FetchRepositorySize(vfs.MustNew(root))
	require.NoError(t, err)
	assert.Nil(t, size.TrackedFileCount)
	assert.Nil(t, size.PackSizeBytes)
}

func TestFetchRepositorySizeInvalidIndexKeepsPackSize(t *testing.T) {
	for name, content := range map[string]string{
		"invalid signature":               "not an index",
		"failed to read git index header": "DIRC",
	} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			gitDir := filepath.Join(root, ".git")
			require.NoError(t, os.MkdirAll(gitDir, 0o755))
			require.NoError(t, os.WriteFile(filepath.Join(gitDir, "index"), []byte(content), 0o644))
			writePack(t, gitDir, "pack-1.pack", 100)

			size, err := FetchRepositorySize(vfs.MustNew(root))
			assert.ErrorContains(t, err, name)
			assert.Nil(t, size.TrackedFileCount)
			require.NotNil(t, size.PackSizeBytes)
			assert.Equal(t, int64(100), *size.PackSizeBytes)
		})
	}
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
			"config.worktree": "[index]\n\tsparse = yes\n",
		},
	} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			gitDir := filepath.Join(root, ".git")
			require.NoError(t, os.MkdirAll(gitDir, 0o755))
			writeIndex(t, gitDir, 12)
			for file, content := range files {
				require.NoError(t, os.WriteFile(filepath.Join(gitDir, file), []byte(content), 0o644))
			}

			size, err := FetchRepositorySize(vfs.MustNew(root))
			require.NoError(t, err)
			assert.Nil(t, size.TrackedFileCount)
		})
	}
}

func TestFetchRepositorySizeSparseCheckoutWithoutSparseIndex(t *testing.T) {
	// Without index.sparse the index keeps an entry per tracked file.
	root := t.TempDir()
	gitDir := filepath.Join(root, ".git")
	require.NoError(t, os.MkdirAll(filepath.Join(gitDir, "info"), 0o755))
	writeIndex(t, gitDir, 250_000)
	require.NoError(t, os.WriteFile(filepath.Join(gitDir, "info", "sparse-checkout"), []byte("/*\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(gitDir, "config"), []byte("[core]\n\tsparseCheckout = true\n[index]\n\tsparse = false\n"), 0o644))

	size, err := FetchRepositorySize(vfs.MustNew(root))
	require.NoError(t, err)
	require.NotNil(t, size.TrackedFileCount)
	assert.Equal(t, int64(250_000), *size.TrackedFileCount)
}

func TestFetchRepositorySizeSkipsTemporaryPacks(t *testing.T) {
	root := t.TempDir()
	gitDir := filepath.Join(root, ".git")
	writePack(t, gitDir, "pack-1.pack", 10)
	writePack(t, gitDir, "tmp_pack_abc123", 1000)

	size, err := FetchRepositorySize(vfs.MustNew(root))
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

	size, err := FetchRepositorySize(vfs.MustNew(root))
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

	size, err := FetchRepositorySize(vfs.MustNew(filepath.Join(dir, "my_worktree")))
	require.NoError(t, err)
	assert.Nil(t, size.PackSizeBytes)
}

func TestFetchRepositorySizePartialClone(t *testing.T) {
	root := t.TempDir()
	gitDir := filepath.Join(root, ".git")
	writeIndex(t, gitDir, 12)
	writePack(t, gitDir, "pack-1.pack", 100)
	writePack(t, gitDir, "pack-1.promisor", 0)

	size, err := FetchRepositorySize(vfs.MustNew(root))
	require.NoError(t, err)
	assert.Nil(t, size.PackSizeBytes)
	require.NotNil(t, size.TrackedFileCount)
	assert.Equal(t, int64(12), *size.TrackedFileCount)
}

func TestFetchRepositorySizeNoRepository(t *testing.T) {
	size, err := FetchRepositorySize(vfs.MustNew(t.TempDir()))
	require.NoError(t, err)
	assert.Nil(t, size.TrackedFileCount)
	assert.Nil(t, size.PackSizeBytes)
}
