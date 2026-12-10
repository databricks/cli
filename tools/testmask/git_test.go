package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// newTestRepo makes a new repository on branch main the current directory and returns a
// function that runs git in it. The repository is self-contained so a test does not depend
// on the depth of the surrounding clone.
func newTestRepo(t *testing.T) func(args ...string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skipf("git not available: %v", err)
	}

	t.Chdir(t.TempDir())

	git := func(args ...string) {
		t.Helper()
		if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}

	git("init", "-q", "-b", "main")
	git("config", "user.email", "test@example.invalid")
	git("config", "user.name", "Test")
	return git
}

// writeFile writes a file below the current directory, creating its parent directories.
func writeFile(t *testing.T, name, contents string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(name), 0o755))
	require.NoError(t, os.WriteFile(name, []byte(contents), 0o600))
}

func TestGetChangedFiles(t *testing.T) {
	// Build a repository where main advances after a feature branch is cut.
	// This is the situation GetChangedFiles must handle correctly: the diff
	// should report only the feature branch's own changes, not files that moved
	// on main in the meantime.
	git := newTestRepo(t)

	commit := func(file, contents string) {
		t.Helper()
		require.NoError(t, os.WriteFile(file, []byte(contents), 0o600))
		git("add", file)
		git("commit", "-q", "-m", file)
	}

	commit("base.txt", "base") // common ancestor
	git("checkout", "-q", "-b", "feature")
	commit("feature.txt", "feature") // the change that belongs to the PR
	git("checkout", "-q", "main")
	commit("main-only.txt", "main-only") // main advances after the branch was cut

	// base is main's tip; head is the feature branch. A two-dot diff would also
	// list main-only.txt (absent on the feature side); the three-dot diff must
	// report only feature.txt.
	files, err := GetChangedFiles("feature", "main")
	require.NoError(t, err)
	assert.Equal(t, []string{"feature.txt"}, files)

	// Identical refs produce no changes.
	files, err = GetChangedFiles("feature", "feature")
	require.NoError(t, err)
	assert.Empty(t, files)

	// Invalid refs error.
	_, err = GetChangedFiles("invalid-ref-12345", "invalid-ref-67890")
	assert.Error(t, err)
}

func TestGetChangedFilesListsBothSidesOfARename(t *testing.T) {
	git := newTestRepo(t)

	writeFile(t, "old/name.txt", "moved without a change\n")
	git("add", ".")
	git("commit", "-q", "-m", "base")

	git("checkout", "-q", "-b", "feature")
	require.NoError(t, os.Mkdir("new", 0o755))
	git("mv", "old/name.txt", "new/name.txt")
	git("commit", "-q", "-m", "move")

	// The file left old/, so what depends on old/ is affected as much as what depends on
	// new/. With rename detection, git lists the new path only.
	files, err := GetChangedFiles("feature", "main")
	require.NoError(t, err)
	assert.Equal(t, []string{"new/name.txt", "old/name.txt"}, files)
}

func TestGetChangedFilesReturnsNamesVerbatim(t *testing.T) {
	git := newTestRepo(t)

	writeFile(t, "base.txt", "base")
	git("add", ".")
	git("commit", "-q", "-m", "base")

	git("checkout", "-q", "-b", "feature")
	writeFile(t, "dir/файл with space.txt", "feature")
	git("add", ".")
	git("commit", "-q", "-m", "add")

	// Without -z, git quotes such a name and escapes its bytes, so it no longer starts
	// with the directory the file is in.
	files, err := GetChangedFiles("feature", "main")
	require.NoError(t, err)
	assert.Equal(t, []string{"dir/файл with space.txt"}, files)
}
