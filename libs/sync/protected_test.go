package sync

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/databricks/cli/libs/fileset"
	"github.com/databricks/cli/libs/testfile"
	"github.com/databricks/cli/libs/vfs"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestWithoutProtected(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "state", "sub"), 0o755))
	write := func(name, content string) {
		f := testfile.CreateFile(t, filepath.Join(dir, name))
		f.Overwrite(t, content)
		f.Close(t)
	}
	// Stored as deploy.lock, a protected remote name.
	write("deploy.lock.py", "# Databricks notebook source\nprint(1)\n")
	// A plain Python file keeps its extension remotely.
	write("state/deploy.lock.py", "print(1)\n")
	write("state/deploy.lock", "{}")
	write("state/sub/x.txt", "x")
	write("state/notes.txt", "notes")

	files, err := fileset.New(vfs.MustNew(dir)).Files()
	require.NoError(t, err)
	var got []string
	for _, f := range withoutProtected(files, []string{"deploy.lock", "state/deploy.lock", "state/sub"}) {
		got = append(got, filepath.ToSlash(f.Relative))
	}
	assert.ElementsMatch(t, []string{"state/deploy.lock.py", "state/notes.txt"}, got)
}

func TestHoldsProtectedPath(t *testing.T) {
	protected := []string{"a/state/deploy.lock"}
	assert.True(t, holdsProtectedPath("a", protected))
	assert.True(t, holdsProtectedPath("a/state", protected))
	assert.False(t, holdsProtectedPath("a/st", protected))
	assert.False(t, holdsProtectedPath("b", protected))
	assert.False(t, holdsProtectedPath("a/state/deploy.lock", protected))
}

func TestNormalizeProtectedPaths(t *testing.T) {
	got, err := normalizeProtectedPaths([]string{
		"state",
		"state/",
		"./state",
		"state//deploy.lock",
		"state/../state/deploy.lock",
	})
	require.NoError(t, err)
	assert.Equal(t, []string{"state", "state", "state", "state/deploy.lock", "state/deploy.lock"}, got)
	for _, name := range []string{"state/deploy.lock", "state/sub/x"} {
		assert.True(t, isProtectedPath(name, got), name)
	}
}

func TestNormalizeProtectedPathsRejectsPathsOutsideRoot(t *testing.T) {
	for _, p := range []string{"", ".", "./", "..", "../state", "state/../../x", "/state", "/"} {
		_, err := normalizeProtectedPaths([]string{"ok", p})
		assert.ErrorContains(t, err, "invalid protected path", "%q", p)
	}
}

func TestNewRejectsInvalidProtectedPath(t *testing.T) {
	_, err := New(t.Context(), SyncOptions{ProtectedPaths: []string{"/state"}})
	assert.ErrorContains(t, err, `invalid protected path "/state"`)
}

func TestNormalizeProtectedPathsRejectsNativeWindowsPaths(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("backslashes and drive letters are only path syntax on Windows")
	}
	for _, p := range []string{`state\deploy.lock`, "C:/repo/state", `C:\repo\state`} {
		_, err := normalizeProtectedPaths([]string{p})
		assert.ErrorContains(t, err, "invalid protected path", "%q", p)
	}
}
