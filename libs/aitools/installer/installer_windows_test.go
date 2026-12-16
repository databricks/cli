//go:build windows

package installer

import (
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/databricks/cli/libs/cmdio"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/sys/windows"
)

func TestBackupThirdPartySkillWindowsNotSameDeviceFallback(t *testing.T) {
	ctx := cmdio.MockDiscard(t.Context())
	tmp := t.TempDir()
	skillName := "databricks-windows-cross-device"

	cleanupBackups := func() {
		matches, _ := filepath.Glob(filepath.Join(os.TempDir(), "databricks-skill-backup-"+skillName+"-*"))
		for _, match := range matches {
			_ = os.RemoveAll(match)
		}
	}
	cleanupBackups()
	t.Cleanup(cleanupBackups)

	destDir := filepath.Join(tmp, "agent", "skills", skillName)
	require.NoError(t, os.MkdirAll(destDir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(destDir, "custom.md"), []byte("custom"), 0o644))

	orig := renamePathFn
	t.Cleanup(func() { renamePathFn = orig })
	renameCalled := false
	renamePathFn = func(oldpath, newpath string) error {
		if oldpath == destDir {
			renameCalled = true
			return &os.LinkError{Op: "rename", Old: oldpath, New: newpath, Err: syscall.Errno(17)}
		}
		return os.Rename(oldpath, newpath)
	}

	err := backupThirdPartySkill(ctx, destDir, "/some/canonical", skillName, "Test Agent", true)
	require.NoError(t, err)
	assert.True(t, renameCalled)

	_, err = os.Stat(destDir)
	assert.ErrorIs(t, err, os.ErrNotExist)

	matches, err := filepath.Glob(filepath.Join(os.TempDir(), "databricks-skill-backup-"+skillName+"-*", skillName, "custom.md"))
	require.NoError(t, err)
	require.Len(t, matches, 1)

	content, err := os.ReadFile(matches[0])
	require.NoError(t, err)
	assert.Equal(t, "custom", string(content))
}

func TestRenamePathRetriesWindowsLockErrors(t *testing.T) {
	for _, errno := range []windows.Errno{
		windows.ERROR_ACCESS_DENIED,
		windows.ERROR_SHARING_VIOLATION,
		windows.ERROR_LOCK_VIOLATION,
	} {
		t.Run(errno.Error(), func(t *testing.T) {
			ctx := cmdio.MockDiscard(t.Context())
			setupFetchMock(t)
			destDir := filepath.Join(t.TempDir(), "skills", "databricks-test")

			orig := renamePathFn
			t.Cleanup(func() { renamePathFn = orig })
			calls := 0
			renamePathFn = func(oldpath, newpath string) error {
				if newpath == destDir {
					calls++
					if calls <= 2 {
						return &os.LinkError{Op: "rename", Old: oldpath, New: newpath, Err: errno}
					}
				}
				return os.Rename(oldpath, newpath)
			}

			_, err := installSkillToDir(ctx, testSkillsRef, stableSkillsRepoPath, "databricks-test", destDir, []string{"one.md"})
			require.NoError(t, err)
			assert.Equal(t, 3, calls)
			assert.FileExists(t, filepath.Join(destDir, "one.md"))
		})
	}
}

func TestRenamePathWaitsForOpenFile(t *testing.T) {
	parent := t.TempDir()
	src := filepath.Join(parent, ".src.tmp")
	dest := filepath.Join(parent, "dest")
	require.NoError(t, os.MkdirAll(src, 0o755))
	// Go opens files without FILE_SHARE_DELETE, so Windows refuses to rename
	// the directory while the file is open.
	f, err := os.Create(filepath.Join(src, "SKILL.md"))
	require.NoError(t, err)

	// Precondition: a bare rename fails while the file is open, so the test
	// exercises the lock.
	require.ErrorIs(t, os.Rename(src, dest), fs.ErrPermission)

	go func() {
		time.Sleep(200 * time.Millisecond)
		_ = f.Close()
	}()
	require.NoError(t, renamePath(t.Context(), src, dest))
	assert.FileExists(t, filepath.Join(dest, "SKILL.md"))
}
