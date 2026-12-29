package sync

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/databricks/cli/libs/fileset"
	"github.com/databricks/cli/libs/git"
	"github.com/databricks/cli/libs/testfile"
	"github.com/databricks/cli/libs/vfs"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func assertKeysOfMap[T any](t *testing.T, m map[string]T, expectedKeys []string) {
	keys := make([]string, len(m))
	i := 0
	for k := range m {
		keys[i] = k
		i++
	}
	assert.ElementsMatch(t, expectedKeys, keys)
}

func TestDiff(t *testing.T) {
	ctx := t.Context()

	// Create temp project dir
	projectDir := t.TempDir()
	fileSet, err := git.NewFileSetAtRoot(ctx, vfs.MustNew(projectDir))
	require.NoError(t, err)
	state := Snapshot{
		SnapshotState: &SnapshotState{
			LastModifiedTimes:  make(map[string]time.Time),
			LocalToRemoteNames: make(map[string]string),
			RemoteToLocalNames: make(map[string]string),
		},
	}

	f1 := testfile.CreateFile(t, filepath.Join(projectDir, "hello.txt"))
	defer f1.Close(t)
	worldFilePath := filepath.Join(projectDir, "world.txt")
	f2 := testfile.CreateFile(t, worldFilePath)
	defer f2.Close(t)

	// New files are put
	files, err := fileSet.Files()
	assert.NoError(t, err)
	change, err := state.diff(ctx, files, nil)
	assert.NoError(t, err)
	assert.Empty(t, change.delete)
	assert.Len(t, change.put, 2)
	assert.Contains(t, change.put, "hello.txt")
	assert.Contains(t, change.put, "world.txt")
	assertKeysOfMap(t, state.LastModifiedTimes, []string{"hello.txt", "world.txt"})
	assert.Equal(t, map[string]string{"hello.txt": "hello.txt", "world.txt": "world.txt"}, state.LocalToRemoteNames)
	assert.Equal(t, map[string]string{"hello.txt": "hello.txt", "world.txt": "world.txt"}, state.RemoteToLocalNames)

	// world.txt is editted
	f2.Overwrite(t, "bunnies are cute.")
	assert.NoError(t, err)
	files, err = fileSet.Files()
	assert.NoError(t, err)
	change, err = state.diff(ctx, files, nil)
	assert.NoError(t, err)

	assert.Empty(t, change.delete)
	assert.Len(t, change.put, 1)
	assert.Contains(t, change.put, "world.txt")
	assertKeysOfMap(t, state.LastModifiedTimes, []string{"hello.txt", "world.txt"})
	assert.Equal(t, map[string]string{"hello.txt": "hello.txt", "world.txt": "world.txt"}, state.LocalToRemoteNames)
	assert.Equal(t, map[string]string{"hello.txt": "hello.txt", "world.txt": "world.txt"}, state.RemoteToLocalNames)

	// hello.txt is deleted
	f1.Remove(t)
	assert.NoError(t, err)
	files, err = fileSet.Files()
	assert.NoError(t, err)
	change, err = state.diff(ctx, files, nil)
	assert.NoError(t, err)
	assert.Len(t, change.delete, 1)
	assert.Empty(t, change.put)
	assert.Contains(t, change.delete, "hello.txt")
	assertKeysOfMap(t, state.LastModifiedTimes, []string{"world.txt"})
	assert.Equal(t, map[string]string{"world.txt": "world.txt"}, state.LocalToRemoteNames)
	assert.Equal(t, map[string]string{"world.txt": "world.txt"}, state.RemoteToLocalNames)
}

func TestSymlinkDiff(t *testing.T) {
	ctx := t.Context()

	// Create temp project dir
	projectDir := t.TempDir()
	fileSet, err := git.NewFileSetAtRoot(ctx, vfs.MustNew(projectDir))
	require.NoError(t, err)
	state := Snapshot{
		SnapshotState: &SnapshotState{
			LastModifiedTimes:  make(map[string]time.Time),
			LocalToRemoteNames: make(map[string]string),
			RemoteToLocalNames: make(map[string]string),
		},
	}

	err = os.Mkdir(filepath.Join(projectDir, "foo"), os.ModePerm)
	assert.NoError(t, err)

	f1 := testfile.CreateFile(t, filepath.Join(projectDir, "foo", "hello.txt"))
	defer f1.Close(t)

	err = os.Symlink(filepath.Join(projectDir, "foo"), filepath.Join(projectDir, "bar"))
	assert.NoError(t, err)

	files, err := fileSet.Files()
	assert.NoError(t, err)
	change, err := state.diff(ctx, files, nil)
	assert.NoError(t, err)
	assert.Len(t, change.put, 1)
}

func TestFolderDiff(t *testing.T) {
	ctx := t.Context()

	// Create temp project dir
	projectDir := t.TempDir()
	fileSet, err := git.NewFileSetAtRoot(ctx, vfs.MustNew(projectDir))
	require.NoError(t, err)
	state := Snapshot{
		SnapshotState: &SnapshotState{
			LastModifiedTimes:  make(map[string]time.Time),
			LocalToRemoteNames: make(map[string]string),
			RemoteToLocalNames: make(map[string]string),
		},
	}

	err = os.Mkdir(filepath.Join(projectDir, "foo"), os.ModePerm)
	assert.NoError(t, err)
	f1 := testfile.CreateFile(t, filepath.Join(projectDir, "foo", "bar.py"))
	defer f1.Close(t)
	f1.Overwrite(t, "# Databricks notebook source\nprint(\"abc\")")

	files, err := fileSet.Files()
	assert.NoError(t, err)
	change, err := state.diff(ctx, files, nil)
	assert.NoError(t, err)
	assert.Empty(t, change.delete)
	assert.Empty(t, change.rmdir)
	assert.Len(t, change.mkdir, 1)
	assert.Len(t, change.put, 1)
	assert.Contains(t, change.mkdir, "foo")
	assert.Contains(t, change.put, "foo/bar.py")

	f1.Remove(t)
	files, err = fileSet.Files()
	assert.NoError(t, err)
	change, err = state.diff(ctx, files, nil)
	assert.NoError(t, err)
	assert.Len(t, change.delete, 1)
	assert.Len(t, change.rmdir, 1)
	assert.Empty(t, change.mkdir)
	assert.Empty(t, change.put)
	assert.Contains(t, change.delete, "foo/bar")
	assert.Contains(t, change.rmdir, "foo")
}

func TestPythonNotebookDiff(t *testing.T) {
	ctx := t.Context()

	// Create temp project dir
	projectDir := t.TempDir()
	fileSet, err := git.NewFileSetAtRoot(ctx, vfs.MustNew(projectDir))
	require.NoError(t, err)
	state := Snapshot{
		SnapshotState: &SnapshotState{
			LastModifiedTimes:  make(map[string]time.Time),
			LocalToRemoteNames: make(map[string]string),
			RemoteToLocalNames: make(map[string]string),
		},
	}

	foo := testfile.CreateFile(t, filepath.Join(projectDir, "foo.py"))
	defer foo.Close(t)

	// Case 1: notebook foo.py is uploaded
	files, err := fileSet.Files()
	assert.NoError(t, err)
	foo.Overwrite(t, "# Databricks notebook source\nprint(\"abc\")")
	change, err := state.diff(ctx, files, nil)
	assert.NoError(t, err)
	assert.Empty(t, change.delete)
	assert.Len(t, change.put, 1)
	assert.Contains(t, change.put, "foo.py")
	assertKeysOfMap(t, state.LastModifiedTimes, []string{"foo.py"})
	assert.Equal(t, map[string]string{"foo.py": "foo"}, state.LocalToRemoteNames)
	assert.Equal(t, map[string]string{"foo": "foo.py"}, state.RemoteToLocalNames)

	// Case 2: notebook foo.py is converted to python script by removing
	// magic keyword
	foo.Overwrite(t, "print(\"abc\")")
	files, err = fileSet.Files()
	assert.NoError(t, err)
	change, err = state.diff(ctx, files, nil)
	assert.NoError(t, err)
	assert.Len(t, change.delete, 1)
	assert.Len(t, change.put, 1)
	assert.Contains(t, change.put, "foo.py")
	assert.Contains(t, change.delete, "foo")
	assertKeysOfMap(t, state.LastModifiedTimes, []string{"foo.py"})
	assert.Equal(t, map[string]string{"foo.py": "foo.py"}, state.LocalToRemoteNames)
	assert.Equal(t, map[string]string{"foo.py": "foo.py"}, state.RemoteToLocalNames)

	// Case 3: Python script foo.py is converted to a databricks notebook
	foo.Overwrite(t, "# Databricks notebook source\nprint(\"def\")")
	files, err = fileSet.Files()
	assert.NoError(t, err)
	change, err = state.diff(ctx, files, nil)
	assert.NoError(t, err)
	assert.Len(t, change.delete, 1)
	assert.Len(t, change.put, 1)
	assert.Contains(t, change.put, "foo.py")
	assert.Contains(t, change.delete, "foo.py")
	assertKeysOfMap(t, state.LastModifiedTimes, []string{"foo.py"})
	assert.Equal(t, map[string]string{"foo.py": "foo"}, state.LocalToRemoteNames)
	assert.Equal(t, map[string]string{"foo": "foo.py"}, state.RemoteToLocalNames)

	// Case 4: Python notebook foo.py is deleted, and its remote name is used in change.delete
	foo.Remove(t)
	assert.NoError(t, err)
	files, err = fileSet.Files()
	assert.NoError(t, err)
	change, err = state.diff(ctx, files, nil)
	assert.NoError(t, err)
	assert.Len(t, change.delete, 1)
	assert.Empty(t, change.put)
	assert.Contains(t, change.delete, "foo")
	assert.Empty(t, state.LastModifiedTimes)
	assert.Equal(t, map[string]string{}, state.LocalToRemoteNames)
	assert.Equal(t, map[string]string{}, state.RemoteToLocalNames)
}

func TestBrokenJupyterNotebookDiff(t *testing.T) {
	ctx := t.Context()

	projectDir := t.TempDir()
	fileSet, err := git.NewFileSetAtRoot(ctx, vfs.MustNew(projectDir))
	require.NoError(t, err)
	state := Snapshot{
		SnapshotState: &SnapshotState{
			LastModifiedTimes:  make(map[string]time.Time),
			LocalToRemoteNames: make(map[string]string),
			RemoteToLocalNames: make(map[string]string),
		},
	}

	const validNotebook = `{"cells":[],"metadata":{"language_info":{"name":"python"}},"nbformat":4,"nbformat_minor":2}`
	const brokenNotebook = `{"cells": [`

	foo := testfile.CreateFile(t, filepath.Join(projectDir, "foo.ipynb"))
	defer foo.Close(t)

	// The valid notebook foo.ipynb is uploaded as foo.
	foo.Overwrite(t, validNotebook)
	files, err := fileSet.Files()
	require.NoError(t, err)
	change, err := state.diff(ctx, files, nil)
	require.NoError(t, err)
	assert.Empty(t, change.delete)
	assert.Equal(t, []string{"foo.ipynb"}, change.put)
	assert.Equal(t, map[string]string{"foo.ipynb": "foo"}, state.LocalToRemoteNames)

	// Breaking its JSON neither uploads it nor deletes the remote notebook.
	foo.Overwrite(t, brokenNotebook)
	files, err = fileSet.Files()
	require.NoError(t, err)
	change, err = state.diff(ctx, files, nil)
	require.NoError(t, err)
	assert.Empty(t, change.delete)
	assert.Empty(t, change.put)
	assert.Equal(t, map[string]string{"foo.ipynb": "foo"}, state.LocalToRemoteNames)
	assert.Equal(t, map[string]string{"foo": "foo.ipynb"}, state.RemoteToLocalNames)

	// Once fixed, it is uploaded again.
	foo.Overwrite(t, validNotebook)
	files, err = fileSet.Files()
	require.NoError(t, err)
	change, err = state.diff(ctx, files, nil)
	require.NoError(t, err)
	assert.Empty(t, change.delete)
	assert.Equal(t, []string{"foo.ipynb"}, change.put)

	// A broken notebook that was never synced stays untracked.
	bar := testfile.CreateFile(t, filepath.Join(projectDir, "bar.ipynb"))
	defer bar.Close(t)
	bar.Overwrite(t, brokenNotebook)
	files, err = fileSet.Files()
	require.NoError(t, err)
	change, err = state.diff(ctx, files, nil)
	require.NoError(t, err)
	assert.Empty(t, change.delete)
	assert.Empty(t, change.put)
	assertKeysOfMap(t, state.LastModifiedTimes, []string{"foo.ipynb"})

	// A tracked file removed after it was listed is deleted remotely.
	files, err = fileSet.Files()
	require.NoError(t, err)
	foo.Remove(t)
	change, err = state.diff(ctx, files, nil)
	require.NoError(t, err)
	assert.Equal(t, []string{"foo"}, change.delete)
	assert.Empty(t, change.put)
	assert.Empty(t, state.LastModifiedTimes)
}

func TestBrokenNotebookRepairedWithOlderMtime(t *testing.T) {
	ctx := t.Context()

	projectDir := t.TempDir()
	fileSet, err := git.NewFileSetAtRoot(ctx, vfs.MustNew(projectDir))
	require.NoError(t, err)
	state := Snapshot{
		SnapshotState: &SnapshotState{
			LastModifiedTimes:  make(map[string]time.Time),
			LocalToRemoteNames: make(map[string]string),
			RemoteToLocalNames: make(map[string]string),
		},
	}

	uploaded := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	write := func(name, content string, mtime time.Time) {
		path := filepath.Join(projectDir, name)
		require.NoError(t, os.WriteFile(path, []byte(content), 0o644))
		require.NoError(t, os.Chtimes(path, mtime, mtime))
	}
	syncDiff := func() diff {
		files, err := fileSet.Files()
		require.NoError(t, err)
		change, err := state.diff(ctx, files, nil)
		require.NoError(t, err)
		return change
	}

	const validNotebook = `{"cells":[],"metadata":{"language_info":{"name":"python"}},"nbformat":4,"nbformat_minor":2}`
	write("foo.ipynb", validNotebook, uploaded)
	assert.Equal(t, []string{"foo.ipynb"}, syncDiff().put)

	// While broken, nothing is synced, but the snapshot must be saved so the
	// reset mtime survives into the next run.
	write("foo.ipynb", `{"cells": [`, uploaded.Add(time.Hour))
	change := syncDiff()
	assert.True(t, change.IsEmpty())
	assert.True(t, change.resetMtimes)
	assert.False(t, syncDiff().resetMtimes)

	// Restored with an mtime older than the last upload: still uploaded.
	write("foo.ipynb", validNotebook, uploaded.Add(-time.Hour))
	change = syncDiff()
	assert.Empty(t, change.delete)
	assert.Equal(t, []string{"foo.ipynb"}, change.put)
}

func TestUnreadableNotebookRepairedAsScript(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs a file the current user cannot read")
	}
	ctx := t.Context()

	projectDir := t.TempDir()
	fileSet, err := git.NewFileSetAtRoot(ctx, vfs.MustNew(projectDir))
	require.NoError(t, err)
	state := Snapshot{
		SnapshotState: &SnapshotState{
			LastModifiedTimes:  make(map[string]time.Time),
			LocalToRemoteNames: make(map[string]string),
			RemoteToLocalNames: make(map[string]string),
		},
	}

	path := filepath.Join(projectDir, "foo.py")
	uploaded := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	require.NoError(t, os.WriteFile(path, []byte("# Databricks notebook source\nprint(1)"), 0o644))
	require.NoError(t, os.Chtimes(path, uploaded, uploaded))
	files, err := fileSet.Files()
	require.NoError(t, err)
	change, err := state.diff(ctx, files, nil)
	require.NoError(t, err)
	assert.Equal(t, []string{"foo.py"}, change.put)
	assert.Equal(t, map[string]string{"foo.py": "foo"}, state.LocalToRemoteNames)

	// An unreadable file keeps its remote notebook.
	require.NoError(t, os.Chmod(path, 0))
	files, err = fileSet.Files()
	require.NoError(t, err)
	change, err = state.diff(ctx, files, nil)
	require.NoError(t, err)
	assert.True(t, change.IsEmpty())
	assert.Equal(t, map[string]string{"foo.py": "foo"}, state.LocalToRemoteNames)

	// Readable again as a plain script with its old mtime: the notebook is
	// replaced by the file, not just deleted.
	require.NoError(t, os.Chmod(path, 0o644))
	require.NoError(t, os.WriteFile(path, []byte("print(1)"), 0o644))
	require.NoError(t, os.Chtimes(path, uploaded, uploaded))
	files, err = fileSet.Files()
	require.NoError(t, err)
	change, err = state.diff(ctx, files, nil)
	require.NoError(t, err)
	assert.Equal(t, []string{"foo"}, change.delete)
	assert.Equal(t, []string{"foo.py"}, change.put)
}

func newEmptySnapshot() Snapshot {
	return Snapshot{
		SnapshotState: &SnapshotState{
			LastModifiedTimes:  make(map[string]time.Time),
			LocalToRemoteNames: make(map[string]string),
			RemoteToLocalNames: make(map[string]string),
		},
	}
}

func writeFileWithMtime(t *testing.T, path, content string, mtime time.Time) {
	t.Helper()
	require.NoError(t, os.WriteFile(path, []byte(content), 0o644))
	require.NoError(t, os.Chtimes(path, mtime, mtime))
}

func diffFileSet(t *testing.T, state *Snapshot, fileSet *git.FileSet) diff {
	t.Helper()
	files, err := fileSet.Files()
	require.NoError(t, err)
	change, err := state.diff(t.Context(), files, nil)
	require.NoError(t, err)
	return change
}

// A file that turns from a notebook into a plain script without a newer mtime,
// as a tool that keeps mtimes leaves it, is replaced in the same sync: the
// notebook must not be deleted without the script being uploaded.
func TestTypeChangeWithoutNewerMtimeReplacesRemoteCopy(t *testing.T) {
	projectDir := t.TempDir()
	fileSet, err := git.NewFileSetAtRoot(t.Context(), vfs.MustNew(projectDir))
	require.NoError(t, err)
	state := newEmptySnapshot()
	path := filepath.Join(projectDir, "foo.py")
	mtime := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

	writeFileWithMtime(t, path, "# Databricks notebook source\nprint(1)", mtime)
	assert.Equal(t, []string{"foo.py"}, diffFileSet(t, &state, fileSet).put)

	writeFileWithMtime(t, path, "print(1)", mtime)
	change := diffFileSet(t, &state, fileSet)
	assert.Equal(t, []string{"foo"}, change.delete)
	assert.Equal(t, []string{"foo.py"}, change.put)
	assert.True(t, diffFileSet(t, &state, fileSet).IsEmpty())
}

// staleEntry is a directory entry whose Info was taken before the file was
// replaced, as a Windows directory listing returns it.
type staleEntry struct {
	fs.DirEntry
	info fs.FileInfo
}

func (e staleEntry) Info() (fs.FileInfo, error) { return e.info, nil }

// A poll can list a file just before it is replaced and read the replacement
// after. The type change is then synced at once, with the replacement's mtime,
// so the next poll does not upload the same content again.
func TestTypeChangeSeenAfterStaleListingIsSyncedOnce(t *testing.T) {
	projectDir := t.TempDir()
	root := vfs.MustNew(projectDir)
	fileSet, err := git.NewFileSetAtRoot(t.Context(), root)
	require.NoError(t, err)
	state := newEmptySnapshot()
	path := filepath.Join(projectDir, "foo.py")
	before := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

	writeFileWithMtime(t, path, "# Databricks notebook source\nprint(1)", before)
	assert.Equal(t, []string{"foo.py"}, diffFileSet(t, &state, fileSet).put)
	entries, err := fs.ReadDir(root, ".")
	require.NoError(t, err)
	listed, err := entries[0].Info()
	require.NoError(t, err)

	writeFileWithMtime(t, path, "print(1)", before.Add(time.Minute))
	stale := fileset.NewFile(root, staleEntry{entries[0], listed}, "foo.py")
	change, err := state.diff(t.Context(), []fileset.File{stale}, nil)
	require.NoError(t, err)
	assert.Equal(t, []string{"foo"}, change.delete)
	assert.Equal(t, []string{"foo.py"}, change.put)
	assert.True(t, diffFileSet(t, &state, fileSet).IsEmpty())
}

// The listing can also be newer than the replacement, when the replacement keeps
// an older mtime. Recording the listed mtime would make a later edit dated
// between the two look old, so it would never be uploaded.
func TestTypeChangeSeenAfterNewerListingKeepsLaterEdits(t *testing.T) {
	projectDir := t.TempDir()
	root := vfs.MustNew(projectDir)
	fileSet, err := git.NewFileSetAtRoot(t.Context(), root)
	require.NoError(t, err)
	state := newEmptySnapshot()
	path := filepath.Join(projectDir, "foo.py")
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

	writeFileWithMtime(t, path, "# Databricks notebook source\nprint(1)", start)
	assert.Equal(t, []string{"foo.py"}, diffFileSet(t, &state, fileSet).put)

	writeFileWithMtime(t, path, "# Databricks notebook source\nprint(2)", start.Add(2*time.Minute))
	entries, err := fs.ReadDir(root, ".")
	require.NoError(t, err)
	listed, err := entries[0].Info()
	require.NoError(t, err)

	writeFileWithMtime(t, path, "print(3)", start.Add(time.Minute))
	stale := fileset.NewFile(root, staleEntry{entries[0], listed}, "foo.py")
	change, err := state.diff(t.Context(), []fileset.File{stale}, nil)
	require.NoError(t, err)
	assert.Equal(t, []string{"foo.py"}, change.put)

	writeFileWithMtime(t, path, "print(4)", start.Add(90*time.Second))
	assert.Equal(t, []string{"foo.py"}, diffFileSet(t, &state, fileSet).put)
}

func TestErrorWhenIdenticalRemoteName(t *testing.T) {
	ctx := t.Context()

	// Create temp project dir
	projectDir := t.TempDir()
	fileSet, err := git.NewFileSetAtRoot(ctx, vfs.MustNew(projectDir))
	require.NoError(t, err)
	state := Snapshot{
		SnapshotState: &SnapshotState{
			LastModifiedTimes:  make(map[string]time.Time),
			LocalToRemoteNames: make(map[string]string),
			RemoteToLocalNames: make(map[string]string),
		},
	}

	// upload should work since they point to different destinations
	pythonFoo := testfile.CreateFile(t, filepath.Join(projectDir, "foo.py"))
	defer pythonFoo.Close(t)
	vanillaFoo := testfile.CreateFile(t, filepath.Join(projectDir, "foo"))
	defer vanillaFoo.Close(t)
	files, err := fileSet.Files()
	assert.NoError(t, err)
	change, err := state.diff(ctx, files, nil)
	assert.NoError(t, err)
	assert.Empty(t, change.delete)
	assert.Len(t, change.put, 2)
	assert.Contains(t, change.put, "foo.py")
	assert.Contains(t, change.put, "foo")

	// errors out because they point to the same destination
	pythonFoo.Overwrite(t, "# Databricks notebook source\nprint(\"def\")")
	files, err = fileSet.Files()
	assert.NoError(t, err)
	change, err = state.diff(ctx, files, nil)
	assert.ErrorContains(t, err, "both foo and foo.py point to the same remote file location foo. Please remove one of them from your local project")
}

func TestNoErrorRenameWithIdenticalRemoteName(t *testing.T) {
	ctx := t.Context()

	// Create temp project dir
	projectDir := t.TempDir()
	fileSet, err := git.NewFileSetAtRoot(ctx, vfs.MustNew(projectDir))
	require.NoError(t, err)
	state := Snapshot{
		SnapshotState: &SnapshotState{
			LastModifiedTimes:  make(map[string]time.Time),
			LocalToRemoteNames: make(map[string]string),
			RemoteToLocalNames: make(map[string]string),
		},
	}

	// upload should work since they point to different destinations
	pythonFoo := testfile.CreateFile(t, filepath.Join(projectDir, "foo.py"))
	defer pythonFoo.Close(t)
	pythonFoo.Overwrite(t, "# Databricks notebook source\n")
	files, err := fileSet.Files()
	assert.NoError(t, err)
	change, err := state.diff(ctx, files, nil)
	assert.NoError(t, err)
	assert.Empty(t, change.delete)
	assert.Len(t, change.put, 1)
	assert.Contains(t, change.put, "foo.py")

	pythonFoo.Remove(t)
	sqlFoo := testfile.CreateFile(t, filepath.Join(projectDir, "foo.sql"))
	defer sqlFoo.Close(t)
	sqlFoo.Overwrite(t, "-- Databricks notebook source\n")
	files, err = fileSet.Files()
	assert.NoError(t, err)
	change, err = state.diff(ctx, files, nil)
	assert.NoError(t, err)
	assert.Len(t, change.delete, 1)
	assert.Len(t, change.put, 1)
	assert.Contains(t, change.put, "foo.sql")
	assert.Contains(t, change.delete, "foo")
}

func defaultOptions(t *testing.T) *SyncOptions {
	return &SyncOptions{
		Host:             "www.foobar.test",
		RemotePath:       "/Repos/foo/bar",
		SnapshotBasePath: t.TempDir(),
		LocalRoot:        vfs.MustNew(t.TempDir()),
	}
}

func TestNewSnapshotDefaults(t *testing.T) {
	opts := defaultOptions(t)
	snapshot, err := newSnapshot(t.Context(), opts)
	require.NoError(t, err)

	assert.Equal(t, LatestSnapshotVersion, snapshot.Version)
	assert.Equal(t, opts.RemotePath, snapshot.RemotePath)
	assert.Equal(t, opts.Host, snapshot.Host)
	assert.Empty(t, snapshot.LastModifiedTimes)
	assert.Empty(t, snapshot.RemoteToLocalNames)
	assert.Empty(t, snapshot.LocalToRemoteNames)
}

func TestOldSnapshotInvalidation(t *testing.T) {
	oldVersionSnapshot := `{
		"version": "v0",
		"host": "www.foobar.test",
		"remote_path": "/Repos/foo/bar",
		"last_modified_times": {},
		"local_to_remote_names": {},
		"remote_to_local_names": {}
	}`

	opts := defaultOptions(t)
	snapshotPath, err := SnapshotPath(opts)
	require.NoError(t, err)
	snapshotFile := testfile.CreateFile(t, snapshotPath)
	snapshotFile.Overwrite(t, oldVersionSnapshot)
	snapshotFile.Close(t)

	// assert snapshot did not get loaded
	snapshot, err := loadOrNewSnapshot(t.Context(), opts, 0)
	require.NoError(t, err)
	assert.True(t, snapshot.New)
}

func TestNoVersionSnapshotInvalidation(t *testing.T) {
	noVersionSnapshot := `{
		"host": "www.foobar.test",
		"remote_path": "/Repos/foo/bar",
		"last_modified_times": {},
		"local_to_remote_names": {},
		"remote_to_local_names": {}
	}`

	opts := defaultOptions(t)
	snapshotPath, err := SnapshotPath(opts)
	require.NoError(t, err)
	snapshotFile := testfile.CreateFile(t, snapshotPath)
	snapshotFile.Overwrite(t, noVersionSnapshot)
	snapshotFile.Close(t)

	// assert snapshot did not get loaded
	snapshot, err := loadOrNewSnapshot(t.Context(), opts, 0)
	require.NoError(t, err)
	assert.True(t, snapshot.New)
}

func TestLatestVersionSnapshotGetsLoaded(t *testing.T) {
	latestVersionSnapshot := fmt.Sprintf(`{
			"version": "%s",
			"host": "www.foobar.test",
			"remote_path": "/Repos/foo/bar",
			"last_modified_times": {},
			"local_to_remote_names": {},
			"remote_to_local_names": {}
	}`, LatestSnapshotVersion)

	opts := defaultOptions(t)
	snapshotPath, err := SnapshotPath(opts)
	require.NoError(t, err)
	snapshotFile := testfile.CreateFile(t, snapshotPath)
	snapshotFile.Overwrite(t, latestVersionSnapshot)
	snapshotFile.Close(t)

	// assert snapshot gets loaded
	snapshot, err := loadOrNewSnapshot(t.Context(), opts, 0)
	require.NoError(t, err)
	assert.False(t, snapshot.New)
	assert.Equal(t, LatestSnapshotVersion, snapshot.Version)
	assert.Equal(t, "www.foobar.test", snapshot.Host)
	assert.Equal(t, "/Repos/foo/bar", snapshot.RemotePath)
}

func TestSnapshotForAnotherRemoteDirectoryIsNotLoaded(t *testing.T) {
	tcs := []struct {
		name           string
		savedObjectID  string
		remoteObjectID int64
		wantLoaded     bool
		wantMtime      time.Time
	}{
		{
			name:           "same directory",
			savedObjectID:  `"remote_object_id": 4001,`,
			remoteObjectID: 4001,
			wantLoaded:     true,
			wantMtime:      time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
		},
		{
			name:           "directory deleted and created again",
			savedObjectID:  `"remote_object_id": 4001,`,
			remoteObjectID: 4002,
		},
		{
			// Without an ID it cannot tell whether the directory is the one it was saved
			// for, so its mtimes are reset and every file is uploaded again.
			name:           "snapshot from an older CLI",
			remoteObjectID: 4002,
			wantLoaded:     true,
			wantMtime:      time.Unix(0, 0),
		},
	}

	for _, tc := range tcs {
		t.Run(tc.name, func(t *testing.T) {
			opts := defaultOptions(t)
			snapshotPath, err := SnapshotPath(opts)
			require.NoError(t, err)
			snapshotFile := testfile.CreateFile(t, snapshotPath)
			snapshotFile.Overwrite(t, fmt.Sprintf(`{
				"version": "%s",
				"host": "www.foobar.test",
				"remote_path": "/Repos/foo/bar",
				%s
				"last_modified_times": {"foo.txt": "2026-01-01T00:00:00Z"},
				"local_to_remote_names": {"foo.txt": "foo.txt"},
				"remote_to_local_names": {"foo.txt": "foo.txt"}
			}`, LatestSnapshotVersion, tc.savedObjectID))
			snapshotFile.Close(t)

			snapshot, err := loadOrNewSnapshot(t.Context(), opts, tc.remoteObjectID)
			require.NoError(t, err)
			assert.Equal(t, !tc.wantLoaded, snapshot.New)
			if tc.wantLoaded {
				// The file list is kept, so a file removed locally is still deleted remotely.
				assert.Equal(t, map[string]string{"foo.txt": "foo.txt"}, snapshot.LocalToRemoteNames)
				assert.Equal(t, map[string]time.Time{"foo.txt": tc.wantMtime}, snapshot.LastModifiedTimes)
			} else {
				assert.Empty(t, snapshot.LastModifiedTimes)
			}
		})
	}
}

func TestDiffKeepsProtectedPaths(t *testing.T) {
	ctx := t.Context()
	projectDir := t.TempDir()
	fileSet, err := git.NewFileSetAtRoot(ctx, vfs.MustNew(projectDir))
	require.NoError(t, err)

	// The previous sync, by a CLI that did not protect them, uploaded
	// state/deploy.lock and a notebook stored as deploy.lock; both are gone locally.
	state := Snapshot{
		SnapshotState: &SnapshotState{
			LastModifiedTimes:  map[string]time.Time{"state/deploy.lock": {}, "deploy.lock.py": {}},
			LocalToRemoteNames: map[string]string{"state/deploy.lock": "state/deploy.lock", "deploy.lock.py": "deploy.lock"},
			RemoteToLocalNames: map[string]string{"state/deploy.lock": "state/deploy.lock", "deploy.lock": "deploy.lock.py"},
		},
	}
	protected := []string{"state/deploy.lock", "deploy.lock"}

	other := testfile.CreateFile(t, filepath.Join(projectDir, "hello.txt"))
	defer other.Close(t)

	files, err := fileSet.Files()
	require.NoError(t, err)
	change, err := state.diff(ctx, files, protected)
	require.NoError(t, err)
	assert.Equal(t, []string{"hello.txt"}, change.put)
	assert.Empty(t, change.delete)
	assert.Empty(t, change.rmdir)
}

func TestDiffDoesNotUploadUnreadableNotebookToProtectedPath(t *testing.T) {
	ctx := t.Context()
	projectDir := t.TempDir()
	fileSet, err := git.NewFileSetAtRoot(ctx, vfs.MustNew(projectDir))
	require.NoError(t, err)

	// An older CLI uploaded the notebook as deploy.lock; now its JSON is broken,
	// so its type cannot be read and it would keep that remote name.
	state := Snapshot{
		SnapshotState: &SnapshotState{
			LastModifiedTimes:  map[string]time.Time{"deploy.lock.ipynb": {}},
			LocalToRemoteNames: map[string]string{"deploy.lock.ipynb": "deploy.lock"},
			RemoteToLocalNames: map[string]string{"deploy.lock": "deploy.lock.ipynb"},
		},
	}
	protected := []string{"deploy.lock"}
	nb := testfile.CreateFile(t, filepath.Join(projectDir, "deploy.lock.ipynb"))
	nb.Overwrite(t, "{not json")
	defer nb.Close(t)

	files, err := fileSet.Files()
	require.NoError(t, err)
	change, err := state.diff(ctx, withoutProtected(files, protected), protected)
	require.NoError(t, err)
	assert.Empty(t, change.put)
	assert.Empty(t, change.delete)
}

func TestSaveRecreatesDeletedStateDir(t *testing.T) {
	for _, tc := range []struct {
		name     string
		basePath string
		deleted  string
	}{
		{
			name:     "sync",
			basePath: ".databricks",
			deleted:  ".databricks",
		},
		{
			name:     "sync, only the snapshot directory",
			basePath: ".databricks",
			deleted:  ".databricks/sync-snapshots",
		},
		{
			name:     "bundle",
			basePath: ".databricks/bundle/dev",
			deleted:  ".databricks",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			opts := defaultOptions(t)
			opts.LocalRoot = vfs.MustNew(root)
			opts.SnapshotBasePath = filepath.Join(root, tc.basePath)
			snapshot, err := newSnapshot(t.Context(), opts)
			require.NoError(t, err)

			require.NoError(t, os.RemoveAll(filepath.Join(root, tc.deleted)))
			require.NoError(t, snapshot.Save(t.Context()))
			assert.FileExists(t, snapshot.snapshotPath)
			assert.FileExists(t, filepath.Join(root, ".databricks", ".gitignore"))
		})
	}
}

func TestSaveDoesNotRecreateDeletedSyncRoot(t *testing.T) {
	root := filepath.Join(t.TempDir(), "src")
	opts := defaultOptions(t)
	opts.LocalRoot = vfs.MustNew(root)
	opts.SnapshotBasePath = filepath.Join(root, ".databricks")
	snapshot, err := newSnapshot(t.Context(), opts)
	require.NoError(t, err)

	require.NoError(t, os.RemoveAll(root))
	err = snapshot.Save(t.Context())
	assert.ErrorContains(t, err, "failed to write sync snapshot to disk")
	assert.NoDirExists(t, root)
}

func TestSaveDoesNotRecreateStateDirOutsideSyncRoot(t *testing.T) {
	tmp := t.TempDir()
	opts := defaultOptions(t)
	opts.LocalRoot = vfs.MustNew(filepath.Join(tmp, "src"))
	opts.SnapshotBasePath = filepath.Join(tmp, ".databricks", "tmp")
	snapshot, err := newSnapshot(t.Context(), opts)
	require.NoError(t, err)

	require.NoError(t, os.RemoveAll(filepath.Join(tmp, ".databricks")))
	err = snapshot.Save(t.Context())
	assert.ErrorContains(t, err, "failed to write sync snapshot to disk")
	assert.NoDirExists(t, filepath.Join(tmp, ".databricks"))
}

func TestMkdirExistingDoesNotRecreateDeletedRoot(t *testing.T) {
	// The state Save sees when "rm -rf src" removes src after .databricks was
	// found to exist: creating the levels below it must fail, not bring src back.
	root := filepath.Join(t.TempDir(), "src")
	err := mkdirExisting(filepath.Join(root, ".databricks", "sync-snapshots"), 0o755)
	assert.ErrorIs(t, err, fs.ErrNotExist)
	assert.NoDirExists(t, root)
}

func TestSaveRecreatesDirsWithFreshModes(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix file modes")
	}
	for _, tc := range []struct {
		name     string
		basePath string
		want     map[string]os.FileMode
	}{
		{
			name:     "sync",
			basePath: ".databricks",
			want: map[string]os.FileMode{
				".databricks":                0o755,
				".databricks/sync-snapshots": 0o755,
			},
		},
		{
			name:     "bundle",
			basePath: ".databricks/bundle/dev",
			want: map[string]os.FileMode{
				".databricks":                           0o700,
				".databricks/bundle":                    0o700,
				".databricks/bundle/dev":                0o700,
				".databricks/bundle/dev/sync-snapshots": 0o755,
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			opts := defaultOptions(t)
			opts.LocalRoot = vfs.MustNew(root)
			opts.SnapshotBasePath = filepath.Join(root, tc.basePath)
			snapshot, err := newSnapshot(t.Context(), opts)
			require.NoError(t, err)

			require.NoError(t, os.RemoveAll(filepath.Join(root, ".databricks")))
			require.NoError(t, snapshot.Save(t.Context()))
			for dir, want := range tc.want {
				info, err := os.Stat(filepath.Join(root, dir))
				require.NoError(t, err)
				assert.Equal(t, want&^umask(t), info.Mode().Perm(), dir)
			}
		})
	}
}

// umask returns the bits the process umask clears, so mode checks hold under
// any umask.
func umask(t *testing.T) os.FileMode {
	dir := filepath.Join(t.TempDir(), "probe")
	require.NoError(t, os.Mkdir(dir, 0o777))
	info, err := os.Stat(dir)
	require.NoError(t, err)
	return 0o777 &^ info.Mode().Perm()
}
