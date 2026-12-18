package sync

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/databricks/cli/internal/testutil"
	"github.com/databricks/cli/libs/fileset"
	"github.com/databricks/cli/libs/vfs"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func setupContentHashTree(t *testing.T) string {
	dir := t.TempDir()
	testutil.WriteFile(t, filepath.Join(dir, "a.txt"), "a")
	testutil.WriteFile(t, filepath.Join(dir, "src", "b.py"), "print(1)")
	testutil.WriteFile(t, filepath.Join(dir, "src", "nb.py"), "# Databricks notebook source\nprint(2)")
	return dir
}

func contentHash(t *testing.T, dir string, include, exclude []string) string {
	root := vfs.MustNew(dir)
	hash, err := ContentHash(t.Context(), SyncOptions{
		WorktreeRoot: root,
		LocalRoot:    root,
		Paths:        []string{"."},
		Include:      include,
		Exclude:      exclude,
	}, nil)
	require.NoError(t, err)
	require.Len(t, hash, 64)
	return hash
}

func TestContentHashIsStable(t *testing.T) {
	dir := setupContentHashTree(t)
	before := contentHash(t, dir, nil, nil)

	assert.Equal(t, before, contentHash(t, dir, nil, nil))

	later := time.Now().Add(time.Hour)
	require.NoError(t, os.Chtimes(filepath.Join(dir, "a.txt"), later, later))
	assert.Equal(t, before, contentHash(t, dir, nil, nil))
}

// The same tree under two different roots hashes the same, so the hash holds
// no absolute path.
func TestContentHashIgnoresRootLocation(t *testing.T) {
	first := setupContentHashTree(t)
	second := setupContentHashTree(t)
	require.NotEqual(t, first, second)
	assert.Equal(t, contentHash(t, first, nil, nil), contentHash(t, second, nil, nil))
}

func TestContentHashChanges(t *testing.T) {
	tests := []struct {
		name   string
		change func(t *testing.T, dir string)
	}{
		{
			name: "bytes change",
			change: func(t *testing.T, dir string) {
				testutil.WriteFile(t, filepath.Join(dir, "a.txt"), "b")
			},
		},
		{
			name: "file added",
			change: func(t *testing.T, dir string) {
				testutil.WriteFile(t, filepath.Join(dir, "c.txt"), "c")
			},
		},
		{
			name: "file removed",
			change: func(t *testing.T, dir string) {
				require.NoError(t, os.Remove(filepath.Join(dir, "a.txt")))
			},
		},
		{
			name: "file renamed",
			change: func(t *testing.T, dir string) {
				require.NoError(t, os.Rename(filepath.Join(dir, "a.txt"), filepath.Join(dir, "z.txt")))
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			dir := setupContentHashTree(t)
			before := contentHash(t, dir, nil, nil)
			tc.change(t, dir)
			assert.NotEqual(t, before, contentHash(t, dir, nil, nil))
		})
	}
}

func TestContentHashNotebookKind(t *testing.T) {
	dir := t.TempDir()
	testutil.WriteFile(t, filepath.Join(dir, "x.py"), "print(1)")
	root := vfs.MustNew(dir)
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	require.Len(t, entries, 1)

	// Same path and bytes, so only the notebook kind differs.
	asFile, err := HashFiles(t.Context(), root, []fileset.File{fileset.NewSourceFile(root, entries[0], "x.py")}, nil)
	require.NoError(t, err)
	asNotebook, err := HashFiles(t.Context(), root, []fileset.File{fileset.NewNotebookFile(root, entries[0], "x.py")}, nil)
	require.NoError(t, err)
	assert.NotEqual(t, asFile, asNotebook)
}

// A source file's type is known without reading it, so a file removed after it
// was listed first fails when its bytes are read. Sync fails the same way.
func TestContentHashFailsOnFileRemovedBeforeRead(t *testing.T) {
	dir := t.TempDir()
	testutil.WriteFile(t, filepath.Join(dir, "x.py"), "print(1)")
	root := vfs.MustNew(dir)
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	require.Len(t, entries, 1)

	_, err = HashFiles(t.Context(), root, []fileset.File{fileset.NewSourceFile(root, entries[0], "gone.py")}, nil)
	assert.ErrorIs(t, err, fs.ErrNotExist)
}

func TestContentHashHonorsCanceledContext(t *testing.T) {
	dir := t.TempDir()
	testutil.WriteFile(t, filepath.Join(dir, "x.py"), "print(1)")
	root := vfs.MustNew(dir)
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	require.Len(t, entries, 1)

	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	// The check before each file stops the loop before the missing file's
	// read error.
	_, err = HashFiles(ctx, root, []fileset.File{fileset.NewSourceFile(root, entries[0], "gone.py")}, nil)
	assert.ErrorIs(t, err, context.Canceled)

	// With no file to hash, only the check before the digest sees it.
	_, err = HashFiles(ctx, root, nil, nil)
	assert.ErrorIs(t, err, context.Canceled)
}

func TestContentHashFollowsSyncFileSelection(t *testing.T) {
	dir := setupContentHashTree(t)
	base := contentHash(t, dir, nil, nil)

	// Gitignored files are not synced, so they don't change the hash. The
	// .gitignore is synced too, so adding it does.
	testutil.WriteFile(t, filepath.Join(dir, ".gitignore"), "ignored.txt\n")
	withGitignore := contentHash(t, dir, nil, nil)
	assert.NotEqual(t, base, withGitignore)
	testutil.WriteFile(t, filepath.Join(dir, "ignored.txt"), "ignored")
	assert.Equal(t, withGitignore, contentHash(t, dir, nil, nil))

	// sync.include brings a gitignored file back.
	assert.NotEqual(t, withGitignore, contentHash(t, dir, []string{"ignored.txt"}, nil))

	// sync.exclude drops a file, the same as deleting it.
	excluded := contentHash(t, dir, nil, []string{"src/b.py"})
	require.NoError(t, os.Remove(filepath.Join(dir, "src", "b.py")))
	assert.Equal(t, excluded, contentHash(t, dir, nil, nil))
}

func TestContentHashSkipsProtectedPaths(t *testing.T) {
	dir := setupContentHashTree(t)
	root := vfs.MustNew(dir)
	opts := SyncOptions{
		WorktreeRoot:   root,
		LocalRoot:      root,
		Paths:          []string{"."},
		ProtectedPaths: []string{"state"},
	}
	before, err := ContentHash(t.Context(), opts, nil)
	require.NoError(t, err)

	testutil.WriteFile(t, filepath.Join(dir, "state", "resources.json"), "{}")
	after, err := ContentHash(t.Context(), opts, nil)
	require.NoError(t, err)
	assert.Equal(t, before, after)
}

func TestContentHashIgnoresListingOrder(t *testing.T) {
	dir := setupContentHashTree(t)
	root := vfs.MustNew(dir)
	l, err := NewFileList(t.Context(), root, root, []string{"."}, nil, nil)
	require.NoError(t, err)
	files, err := l.Files(t.Context())
	require.NoError(t, err)
	require.Len(t, files, 3)

	sorted := slices.Clone(files)
	slices.SortFunc(sorted, func(a, b fileset.File) int { return strings.Compare(a.Relative, b.Relative) })
	reversed := slices.Clone(sorted)
	slices.Reverse(reversed)

	forward, err := HashFiles(t.Context(), root, sorted, nil)
	require.NoError(t, err)
	backward, err := HashFiles(t.Context(), root, reversed, nil)
	require.NoError(t, err)
	assert.Equal(t, forward, backward)
}

// A sync with no previous snapshot uploads no notebook it can't read, so such
// a file doesn't change the hash.
func TestContentHashSkipsUnreadableNotebook(t *testing.T) {
	dir := setupContentHashTree(t)
	before := contentHash(t, dir, nil, nil)

	testutil.WriteFile(t, filepath.Join(dir, "broken.ipynb"), "{not json")
	assert.Equal(t, before, contentHash(t, dir, nil, nil))
}

func TestContentHashRejectsSameRemoteName(t *testing.T) {
	dir := t.TempDir()
	testutil.WriteFile(t, filepath.Join(dir, "job"), "plain")
	testutil.WriteFile(t, filepath.Join(dir, "job.py"), "# Databricks notebook source\nprint(1)")
	root := vfs.MustNew(dir)

	_, err := ContentHash(t.Context(), SyncOptions{
		WorktreeRoot: root,
		LocalRoot:    root,
		Paths:        []string{"."},
	}, nil)
	assert.ErrorContains(t, err, "point to the same remote file location job")
}

func artifactsHash(t *testing.T, dir string, artifacts []string) string {
	root := vfs.MustNew(dir)
	hash, err := ContentHash(t.Context(), SyncOptions{
		WorktreeRoot: root,
		LocalRoot:    root,
		Paths:        []string{"."},
	}, artifacts)
	require.NoError(t, err)
	require.Len(t, hash, 64)
	return hash
}

func TestContentHashCoversArtifacts(t *testing.T) {
	dir := setupContentHashTree(t)
	build := t.TempDir()
	wheel := filepath.Join(build, "pkg-0.1-py3-none-any.whl")
	testutil.WriteFile(t, wheel, "wheel v1")
	jar := filepath.Join(build, "lib.jar")
	testutil.WriteFile(t, jar, "jar")

	withoutArtifacts := artifactsHash(t, dir, nil)
	withArtifacts := artifactsHash(t, dir, []string{wheel, jar})
	assert.NotEqual(t, withoutArtifacts, withArtifacts)

	// Modification times, the order and the local directory of the artifacts don't count.
	later := time.Now().Add(time.Hour)
	require.NoError(t, os.Chtimes(wheel, later, later))
	assert.Equal(t, withArtifacts, artifactsHash(t, dir, []string{jar, wheel}))
	otherBuild := t.TempDir()
	testutil.WriteFile(t, filepath.Join(otherBuild, "pkg-0.1-py3-none-any.whl"), "wheel v1")
	testutil.WriteFile(t, filepath.Join(otherBuild, "lib.jar"), "jar")
	assert.Equal(t, withArtifacts, artifactsHash(t, dir, []string{
		filepath.Join(otherBuild, "pkg-0.1-py3-none-any.whl"),
		filepath.Join(otherBuild, "lib.jar"),
	}))

	// New bytes, as for a rebuilt wheel, change the hash.
	testutil.WriteFile(t, wheel, "wheel v2")
	assert.NotEqual(t, withArtifacts, artifactsHash(t, dir, []string{wheel, jar}))
}

// The name an artifact is uploaded under counts, as a renamed wheel uploads a new file.
func TestContentHashArtifactName(t *testing.T) {
	dir := setupContentHashTree(t)
	build := t.TempDir()
	first := filepath.Join(build, "a.whl")
	second := filepath.Join(build, "b.whl")
	testutil.WriteFile(t, first, "wheel")
	testutil.WriteFile(t, second, "wheel")
	assert.NotEqual(t, artifactsHash(t, dir, []string{first}), artifactsHash(t, dir, []string{second}))
}

// Two artifacts with the same name sort by their bytes, so their order doesn't count.
func TestContentHashArtifactsWithSameName(t *testing.T) {
	dir := setupContentHashTree(t)
	first := filepath.Join(t.TempDir(), "lib.whl")
	second := filepath.Join(t.TempDir(), "lib.whl")
	testutil.WriteFile(t, first, "one")
	testutil.WriteFile(t, second, "two")
	assert.Equal(t, artifactsHash(t, dir, []string{first, second}), artifactsHash(t, dir, []string{second, first}))
}

func TestContentHashFailsOnMissingArtifact(t *testing.T) {
	dir := setupContentHashTree(t)
	root := vfs.MustNew(dir)
	_, err := ContentHash(t.Context(), SyncOptions{
		WorktreeRoot: root,
		LocalRoot:    root,
		Paths:        []string{"."},
	}, []string{filepath.Join(t.TempDir(), "gone.whl")})
	assert.ErrorIs(t, err, fs.ErrNotExist)
}

func TestContentHashKeepsCallerPatterns(t *testing.T) {
	dir := setupContentHashTree(t)
	include := []string{"./src/*.py"}
	exclude := []string{"./a.txt"}
	root := vfs.MustNew(dir)

	_, err := ContentHash(t.Context(), SyncOptions{
		WorktreeRoot: root,
		LocalRoot:    root,
		Paths:        []string{"."},
		Include:      include,
		Exclude:      exclude,
	}, nil)
	require.NoError(t, err)
	assert.Equal(t, []string{"./src/*.py"}, include)
	assert.Equal(t, []string{"./a.txt"}, exclude)
}
