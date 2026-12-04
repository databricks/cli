package git

import (
	"errors"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/databricks/cli/libs/process"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGitCloneArgs(t *testing.T) {
	// case: No branch / tag specified. In this case git clones the default branch
	assert.Equal(t, []string{"clone", "abc", "/def", "--no-tags", "--depth=1"}, cloneOptions{
		Reference:     "",
		RepositoryUrl: "abc",
		TargetPath:    "/def",
		Shallow:       true,
	}.args())

	// case: A branch is specified.
	assert.Equal(t, []string{"clone", "abc", "/def", "--no-tags", "--branch", "my-branch", "--depth=1"}, cloneOptions{
		Reference:     "my-branch",
		RepositoryUrl: "abc",
		TargetPath:    "/def",
		Shallow:       true,
	}.args())

	// case: deep cloning
	assert.Equal(t, []string{"clone", "abc", "/def", "--no-tags"}, cloneOptions{
		Reference:     "",
		RepositoryUrl: "abc",
		TargetPath:    "/def",
		Shallow:       false,
	}.args())
}

func TestGitCloneWithGitNotFound(t *testing.T) {
	// We set $PATH here so the git CLI cannot be found by the clone function
	t.Setenv("PATH", "")
	tmpDir := t.TempDir()

	err := Clone(t.Context(), "abc", "", tmpDir)
	assert.ErrorIs(t, err, exec.ErrNotFound)
}

// isolateGit makes git ignore the developer's config and any repository the
// test process was started from (a git hook sets GIT_DIR and GIT_INDEX_FILE),
// both for the fixture commands and for [Clone].
func isolateGit(t *testing.T) {
	for _, k := range []string{"GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_OBJECT_DIRECTORY", "GIT_ALTERNATE_OBJECT_DIRECTORIES", "GIT_COMMON_DIR"} {
		if v, ok := os.LookupEnv(k); ok {
			t.Setenv(k, v) // restores the value after the test
			os.Unsetenv(k)
		}
	}
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
}

func runGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, "git %v: %s", args, out)
}

func commitReadme(t *testing.T, dir, content string) {
	t.Helper()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "README.md"), []byte(content), 0o644))
	runGit(t, dir, "add", "README.md")
	runGit(t, dir, "commit", "-q", "-m", content)
}

// fileURL returns a file:// URL for dir. With a file:// URL git uses the same
// transport as for a remote, so --depth is honored (for a plain path git ignores it).
func fileURL(dir string) string {
	path := filepath.ToSlash(dir)
	if !strings.HasPrefix(path, "/") {
		// Windows: file:///C:/...
		path = "/" + path
	}
	return (&url.URL{Scheme: "file", Path: path}).String()
}

// newSourceRepo creates a repository whose default branch "ide" has two commits
// and whose branch "feature" is one commit ahead of it, and returns its file:// URL.
func newSourceRepo(t *testing.T) string {
	t.Helper()
	isolateGit(t)
	dir := t.TempDir()
	runGit(t, dir, "init", "-q", "--initial-branch=ide")
	commitReadme(t, dir, "ide branch, first commit")
	commitReadme(t, dir, "ide branch")
	runGit(t, dir, "checkout", "-q", "-b", "feature")
	commitReadme(t, dir, "feature branch")
	runGit(t, dir, "checkout", "-q", "ide")
	return fileURL(dir)
}

func assertClonedBranch(t *testing.T, dir, branch string) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, "README.md"))
	require.NoError(t, err)
	assert.Equal(t, branch+" branch", string(b))

	b, err = os.ReadFile(filepath.Join(dir, ".git", "HEAD"))
	require.NoError(t, err)
	assert.Equal(t, "ref: refs/heads/"+branch, strings.TrimSpace(string(b)))

	// Clone is shallow: git records the cut-off commit in .git/shallow.
	assert.FileExists(t, filepath.Join(dir, ".git", "shallow"))
}

func TestGitCloneDefaultBranch(t *testing.T) {
	repoURL := newSourceRepo(t)
	tmpDir := t.TempDir()

	err := Clone(t.Context(), repoURL, "", tmpDir)
	require.NoError(t, err)
	assertClonedBranch(t, tmpDir, "ide")
}

func TestGitCloneOnNonDefaultBranch(t *testing.T) {
	repoURL := newSourceRepo(t)
	tmpDir := t.TempDir()

	err := Clone(t.Context(), repoURL, "feature", tmpDir)
	require.NoError(t, err)
	assertClonedBranch(t, tmpDir, "feature")
}

func TestGitCloneErrorsWhenRepositoryDoesNotExist(t *testing.T) {
	isolateGit(t)
	repoURL := fileURL(filepath.Join(t.TempDir(), "does-not-exist"))
	tmpDir := t.TempDir()

	err := Clone(t.Context(), repoURL, "", tmpDir)
	// The error originates from shelling out to `git clone` and carries its stderr.
	assert.ErrorContains(t, err, "git clone failed:")
	processErr, ok := errors.AsType[*process.ProcessError](err)
	require.True(t, ok, "%v", err)
	assert.Contains(t, processErr.Stderr, "does-not-exist")
	assert.ErrorContains(t, err, processErr.Stderr)
}
