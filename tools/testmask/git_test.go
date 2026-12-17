package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// git runs git in the current directory.
func git(t *testing.T, args ...string) {
	t.Helper()
	if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

// newTestRepo makes a new repository on branch main the current directory. The repository
// is self-contained so a test does not depend on the depth of the surrounding clone.
func newTestRepo(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skipf("git not available: %v", err)
	}

	t.Chdir(t.TempDir())

	git(t, "init", "-q", "-b", "main")
	git(t, "config", "user.email", "test@example.invalid")
	git(t, "config", "user.name", "Test")
	// A developer's global setting would otherwise ask for a signing key.
	git(t, "config", "commit.gpgsign", "false")
}

// writeFile writes a file below the current directory, creating its parent directories.
func writeFile(t *testing.T, name, contents string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(name), 0o755))
	require.NoError(t, os.WriteFile(name, []byte(contents), 0o600))
}

// commitFile commits a file with the given contents.
func commitFile(t *testing.T, name, contents string) {
	t.Helper()
	writeFile(t, name, contents)
	git(t, "add", name)
	git(t, "commit", "-q", "-m", name)
}

func TestGetChangedFiles(t *testing.T) {
	// Build a repository where main advances after a feature branch is cut.
	// This is the situation GetChangedFiles must handle correctly: the diff
	// should report only the feature branch's own changes, not files that moved
	// on main in the meantime.
	newTestRepo(t)

	commitFile(t, "base.txt", "base") // common ancestor
	git(t, "checkout", "-q", "-b", "feature")
	commitFile(t, "feature.txt", "feature") // the change that belongs to the PR
	git(t, "checkout", "-q", "main")
	commitFile(t, "main-only.txt", "main-only") // main advances after the branch was cut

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

func TestGetFilesChangedFromMain(t *testing.T) {
	newTestRepo(t)

	commitFile(t, "old/name.txt", "moved without a change\n")
	git(t, "checkout", "-q", "-b", "feature")
	require.NoError(t, os.Mkdir("new", 0o755))
	git(t, "mv", "old/name.txt", "new/name.txt")
	git(t, "commit", "-q", "-m", "move")
	commitFile(t, "dir/файл with space.txt", "feature")

	// main advances after the branch was cut, and the fetched origin/main with it.
	git(t, "checkout", "-q", "main")
	commitFile(t, "main-only.txt", "main-only")
	git(t, "update-ref", "refs/remotes/origin/main", "main")
	git(t, "checkout", "-q", "feature")

	// The moved file is listed under both paths; with rename detection, git lists the new
	// one only. The unusual name is returned as it is; without -z, git quotes it and escapes
	// its bytes. What only main changed is not listed.
	files, err := GetFilesChangedFromMain("origin/main")
	require.NoError(t, err)
	assert.Equal(t, []string{"dir/файл with space.txt", "new/name.txt", "old/name.txt"}, files)

	_, err = GetFilesChangedFromMain("origin/missing")
	assert.Error(t, err)
}
