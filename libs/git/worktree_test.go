package git

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/databricks/cli/internal/testutil"
	"github.com/databricks/cli/libs/vfs"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func setupWorktree(t *testing.T) string {
	// A relative gitdir resolves from the physical path; resolve the temporary
	// directory too, as it goes through symlinks on macOS (/var -> /private/var).
	tmpDir, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)

	// Checkout path
	err = os.MkdirAll(filepath.Join(tmpDir, "my_worktree"), os.ModePerm)
	require.NoError(t, err)

	// Main $GIT_COMMON_DIR
	err = os.MkdirAll(filepath.Join(tmpDir, ".git"), os.ModePerm)
	require.NoError(t, err)

	// Worktree $GIT_DIR
	err = os.MkdirAll(filepath.Join(tmpDir, ".git/worktrees/my_worktree"), os.ModePerm)
	require.NoError(t, err)

	return tmpDir
}

func writeGitDir(t *testing.T, dir, content string) {
	err := os.WriteFile(filepath.Join(dir, "my_worktree/.git"), []byte(content), os.ModePerm)
	require.NoError(t, err)
}

func writeGitCommonDir(t *testing.T, dir, content string) {
	err := os.WriteFile(filepath.Join(dir, ".git/worktrees/my_worktree/commondir"), []byte(content), os.ModePerm)
	require.NoError(t, err)
}

func verifyCorrectDirs(t *testing.T, dir string) {
	gitDir, gitCommonDir, err := resolveGitDirs(vfs.MustNew(filepath.Join(dir, "my_worktree")))
	require.NoError(t, err)
	assert.Equal(t, filepath.Join(dir, ".git/worktrees/my_worktree"), gitDir.Native())
	assert.Equal(t, filepath.Join(dir, ".git"), gitCommonDir.Native())
}

func TestWorktreeResolveGitDir(t *testing.T) {
	dir := setupWorktree(t)
	writeGitCommonDir(t, dir, "../..")

	t.Run("relative", func(t *testing.T) {
		writeGitDir(t, dir, "gitdir: "+"../.git/worktrees/my_worktree")
		verifyCorrectDirs(t, dir)
	})

	t.Run("absolute", func(t *testing.T) {
		writeGitDir(t, dir, "gitdir: "+filepath.Join(dir, ".git/worktrees/my_worktree"))
		verifyCorrectDirs(t, dir)
	})

	t.Run("additional spaces", func(t *testing.T) {
		writeGitDir(t, dir, fmt.Sprintf("gitdir:    %s     \n\n\n", "../.git/worktrees/my_worktree"))
		verifyCorrectDirs(t, dir)
	})

	t.Run("empty", func(t *testing.T) {
		writeGitDir(t, dir, "")

		_, _, err := resolveGitDirs(vfs.MustNew(filepath.Join(dir, "my_worktree")))
		assert.ErrorContains(t, err, ` to contain a line with "gitdir: [...]"`)
	})
}

func TestWorktreeResolveCommonDir(t *testing.T) {
	dir := setupWorktree(t)
	writeGitDir(t, dir, "gitdir: "+"../.git/worktrees/my_worktree")

	t.Run("relative", func(t *testing.T) {
		writeGitCommonDir(t, dir, "../..")
		verifyCorrectDirs(t, dir)
	})

	t.Run("absolute", func(t *testing.T) {
		writeGitCommonDir(t, dir, filepath.Join(dir, ".git"))
		verifyCorrectDirs(t, dir)
	})

	t.Run("additional spaces", func(t *testing.T) {
		writeGitCommonDir(t, dir, "    ../..    \n\n\n")
		verifyCorrectDirs(t, dir)
	})

	t.Run("empty", func(t *testing.T) {
		writeGitCommonDir(t, dir, "")

		_, _, err := resolveGitDirs(vfs.MustNew(filepath.Join(dir, "my_worktree")))
		assert.ErrorContains(t, err, `expected "commondir" file in worktree git folder at `)
	})

	t.Run("missing", func(t *testing.T) {
		// Use a fresh layout, because the subtests above leave a "commondir" file in theirs.
		dir := setupWorktree(t)
		writeGitDir(t, dir, "gitdir: "+"../.git/worktrees/my_worktree")

		// Git treats a git folder without "commondir" as its own $GIT_COMMON_DIR.
		gitDir, gitCommonDir, err := resolveGitDirs(vfs.MustNew(filepath.Join(dir, "my_worktree")))
		require.NoError(t, err)
		assert.Equal(t, filepath.Join(dir, ".git/worktrees/my_worktree"), gitDir.Native())
		assert.Equal(t, gitDir.Native(), gitCommonDir.Native())
	})
}

func TestWorktreeResolveGitDirsSubmodule(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)

	// A submodule's git folder lives in the superproject's `.git/modules` and,
	// unlike a linked worktree's, has no "commondir" file.
	testutil.WriteFile(t, filepath.Join(dir, ".git/modules/lib/HEAD"), "ref: refs/heads/main\n")
	testutil.WriteFile(t, filepath.Join(dir, "lib/.git"), "gitdir: ../.git/modules/lib\n")

	// Nested submodules nest their git folders the same way.
	testutil.WriteFile(t, filepath.Join(dir, ".git/modules/lib/modules/nested/HEAD"), "ref: refs/heads/main\n")
	testutil.WriteFile(t, filepath.Join(dir, "lib/nested/.git"), "gitdir: ../../.git/modules/lib/modules/nested\n")

	for _, tc := range []struct {
		root   string
		gitDir string
	}{
		{root: "lib", gitDir: ".git/modules/lib"},
		{root: "lib/nested", gitDir: ".git/modules/lib/modules/nested"},
	} {
		t.Run(tc.root, func(t *testing.T) {
			gitDir, gitCommonDir, err := resolveGitDirs(vfs.MustNew(filepath.Join(dir, tc.root)))
			require.NoError(t, err)
			assert.Equal(t, filepath.Join(dir, tc.gitDir), gitDir.Native())
			assert.Equal(t, filepath.Join(dir, tc.gitDir), gitCommonDir.Native())
		})
	}
}

func TestWorktreeResolveGitDirsSubmoduleThroughSymlink(t *testing.T) {
	super, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	testutil.WriteFile(t, filepath.Join(super, ".git/modules/lib/HEAD"), "ref: refs/heads/main\n")
	testutil.WriteFile(t, filepath.Join(super, "lib/.git"), "gitdir: ../.git/modules/lib\n")

	for _, tc := range []struct {
		name string
		// Whether the symlink's parent directory has a submodule git folder of
		// the same name, which a lexical join of "link/../.git/modules/lib" finds.
		parentHasLib bool
	}{
		{name: "parent without submodule", parentHasLib: false},
		{name: "parent with its own submodule", parentHasLib: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			parent := t.TempDir()
			if tc.parentHasLib {
				testutil.WriteFile(t, filepath.Join(parent, ".git/modules/lib/HEAD"), "ref: refs/heads/other\n")
			}
			link := filepath.Join(parent, "link")
			if err := os.Symlink(filepath.Join(super, "lib"), link); err != nil {
				t.Skipf("cannot create symlink: %v", err)
			}

			// Like git, resolve the relative gitdir from the physical checkout path.
			gitDir, gitCommonDir, err := resolveGitDirs(vfs.MustNew(link))
			require.NoError(t, err)
			assert.Equal(t, filepath.Join(super, ".git/modules/lib"), gitDir.Native())
			assert.Equal(t, gitDir.Native(), gitCommonDir.Native())
		})
	}
}

func TestWorktreeResolveGitDirsMissingGitDir(t *testing.T) {
	dir := t.TempDir()
	testutil.WriteFile(t, filepath.Join(dir, ".git"), "gitdir: ../does-not-exist\n")

	_, _, err := resolveGitDirs(vfs.MustNew(dir))
	assert.ErrorIs(t, err, fs.ErrNotExist)
	assert.ErrorContains(t, err, ` to point to a git folder at `)
}

func TestWorktreeResolveGitDirsGitDirIsFile(t *testing.T) {
	dir := t.TempDir()
	testutil.WriteFile(t, filepath.Join(dir, "gitdir"), "")
	testutil.WriteFile(t, filepath.Join(dir, "checkout/.git"), "gitdir: ../gitdir\n")

	_, _, err := resolveGitDirs(vfs.MustNew(filepath.Join(dir, "checkout")))
	assert.ErrorContains(t, err, ` to point to a git folder at `)
}
