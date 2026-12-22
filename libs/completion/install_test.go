package completion

import (
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestInstallFreshZsh(t *testing.T) {
	home := t.TempDir()

	filePath, alreadyInstalled, err := Install(t.Context(), Zsh, home)
	require.NoError(t, err)
	assert.False(t, alreadyInstalled)
	assert.Equal(t, filepath.Join(home, ".zshrc"), filePath)

	content, err := os.ReadFile(filePath)
	require.NoError(t, err)
	assert.Contains(t, string(content), BeginMarker)
	assert.Contains(t, string(content), EndMarker)
	assert.Contains(t, string(content), `eval "$(databricks completion zsh)"`)
}

func TestInstallIdempotent(t *testing.T) {
	home := t.TempDir()

	_, _, err := Install(t.Context(), Zsh, home)
	require.NoError(t, err)

	filePath, alreadyInstalled, err := Install(t.Context(), Zsh, home)
	require.NoError(t, err)
	assert.True(t, alreadyInstalled)

	content, err := os.ReadFile(filePath)
	require.NoError(t, err)
	assert.Equal(t, 1, strings.Count(string(content), BeginMarker))
}

func TestInstallAppendsToExistingFile(t *testing.T) {
	home := t.TempDir()
	rcPath := filepath.Join(home, ".zshrc")
	require.NoError(t, os.WriteFile(rcPath, []byte("# existing config\n"), 0o644))

	_, _, err := Install(t.Context(), Zsh, home)
	require.NoError(t, err)

	content, err := os.ReadFile(rcPath)
	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(string(content), "# existing config\n"))
	assert.Contains(t, string(content), BeginMarker)
}

func TestInstallAddsNewlineIfMissing(t *testing.T) {
	home := t.TempDir()
	rcPath := filepath.Join(home, ".zshrc")
	require.NoError(t, os.WriteFile(rcPath, []byte("# no trailing newline"), 0o644))

	_, _, err := Install(t.Context(), Zsh, home)
	require.NoError(t, err)

	content, err := os.ReadFile(rcPath)
	require.NoError(t, err)
	assert.Contains(t, string(content), "# no trailing newline\n"+BeginMarker)
}

func TestInstallPreservesPermissions(t *testing.T) {
	home := t.TempDir()
	rcPath := filepath.Join(home, ".zshrc")
	require.NoError(t, os.WriteFile(rcPath, []byte(""), 0o600))

	_, _, err := Install(t.Context(), Zsh, home)
	require.NoError(t, err)

	info, err := os.Stat(rcPath)
	require.NoError(t, err)

	if runtime.GOOS != "windows" {
		assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())
	} else {
		// Windows has different permission semantics; verify file remains writable.
		err = os.WriteFile(rcPath, []byte("# writable"), 0o600)
		assert.NoError(t, err)
	}
}

func TestInstallFish(t *testing.T) {
	home := t.TempDir()

	filePath, alreadyInstalled, err := Install(t.Context(), Fish, home)
	require.NoError(t, err)
	assert.False(t, alreadyInstalled)
	assert.Equal(t, filepath.Join(home, ".config", "fish", "completions", "databricks.fish"), filePath)

	content, err := os.ReadFile(filePath)
	require.NoError(t, err)
	assert.Contains(t, string(content), "databricks completion fish | source")
}

func TestInstallFishForeignFilePreserved(t *testing.T) {
	home := t.TempDir()
	filePath := filepath.Join(home, ".config", "fish", "completions", "databricks.fish")
	require.NoError(t, os.MkdirAll(filepath.Dir(filePath), 0o755))

	original := "# fish completion from package manager\n"
	require.NoError(t, os.WriteFile(filePath, []byte(original), 0o644))

	gotPath, alreadyInstalled, err := Install(t.Context(), Fish, home)
	require.NoError(t, err)
	assert.True(t, alreadyInstalled)
	assert.Equal(t, filePath, gotPath)

	content, err := os.ReadFile(filePath)
	require.NoError(t, err)
	assert.Equal(t, original, string(content))
}

func TestInstallFishIdempotent(t *testing.T) {
	home := t.TempDir()

	_, _, err := Install(t.Context(), Fish, home)
	require.NoError(t, err)

	_, alreadyInstalled, err := Install(t.Context(), Fish, home)
	require.NoError(t, err)
	assert.True(t, alreadyInstalled)
}

func TestInstallFishCreatesDirectory(t *testing.T) {
	home := t.TempDir()
	fishDir := filepath.Join(home, ".config", "fish", "completions")

	_, err := os.Stat(fishDir)
	assert.ErrorIs(t, err, fs.ErrNotExist)

	_, _, err = Install(t.Context(), Fish, home)
	require.NoError(t, err)

	_, err = os.Stat(fishDir)
	assert.NoError(t, err)
}

func TestInstallPowerShellCreatesDirectory(t *testing.T) {
	home := t.TempDir()

	filePath, _, err := Install(t.Context(), PowerShell, home)
	require.NoError(t, err)

	_, err = os.Stat(filepath.Dir(filePath))
	assert.NoError(t, err)

	content, err := os.ReadFile(filePath)
	require.NoError(t, err)
	assert.Contains(t, string(content), "databricks completion powershell | Out-String | Invoke-Expression")
}

func TestInstallBashShimContent(t *testing.T) {
	home := t.TempDir()

	_, _, err := Install(t.Context(), Bash, home)
	require.NoError(t, err)

	filePath := TargetFilePath(Bash, home)
	content, err := os.ReadFile(filePath)
	require.NoError(t, err)
	assert.Contains(t, string(content), `eval "$(databricks completion bash)"`)
}

func TestInstallEmptyFile(t *testing.T) {
	home := t.TempDir()
	rcPath := filepath.Join(home, ".zshrc")
	require.NoError(t, os.WriteFile(rcPath, []byte(""), 0o644))

	_, _, err := Install(t.Context(), Zsh, home)
	require.NoError(t, err)

	content, err := os.ReadFile(rcPath)
	require.NoError(t, err)
	assert.Contains(t, string(content), BeginMarker)
}

func TestInstallFishDanglingSymlinkRefused(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("creating symlinks needs extra privileges on Windows")
	}
	home := t.TempDir()
	filePath := TargetFilePath(Fish, home)
	require.NoError(t, os.MkdirAll(filepath.Dir(filePath), 0o755))
	require.NoError(t, os.Symlink(filepath.Join(home, "dotfiles", "databricks.fish"), filePath))

	_, _, err := Install(t.Context(), Fish, home)
	assert.ErrorContains(t, err, "is a symlink to a file that does not exist")

	info, err := os.Lstat(filePath)
	require.NoError(t, err)
	assert.NotZero(t, info.Mode()&os.ModeSymlink, "the link must not be replaced")
}

func TestInstallSymlinkLoopRefused(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("creating symlinks needs extra privileges on Windows")
	}
	home := t.TempDir()
	rcPath := filepath.Join(home, ".zshrc")
	require.NoError(t, os.Symlink(rcPath, rcPath))

	_, _, err := Install(t.Context(), Zsh, home)
	assert.ErrorContains(t, err, "resolve ")

	info, err := os.Lstat(rcPath)
	require.NoError(t, err)
	assert.NotZero(t, info.Mode()&os.ModeSymlink, "the link must not be replaced")
}
