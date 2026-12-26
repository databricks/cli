package completion

import (
	"fmt"
	"io/fs"
	"os"
	"os/exec"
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
	home := t.TempDir()
	filePath := TargetFilePath(Fish, home)
	require.NoError(t, os.MkdirAll(filepath.Dir(filePath), 0o755))
	symlinkOrSkip(t, filepath.Join(home, "dotfiles", "databricks.fish"), filePath)

	_, _, err := Install(t.Context(), Fish, home)
	assert.ErrorContains(t, err, "which does not exist")

	info, err := os.Lstat(filePath)
	require.NoError(t, err)
	assert.NotZero(t, info.Mode()&os.ModeSymlink, "the link must not be replaced")
}

func TestInstallSymlinkLoopRefused(t *testing.T) {
	home := t.TempDir()
	rcPath := filepath.Join(home, ".zshrc")
	symlinkOrSkip(t, rcPath, rcPath)

	_, _, err := Install(t.Context(), Zsh, home)
	assert.ErrorContains(t, err, "resolve ")

	info, err := os.Lstat(rcPath)
	require.NoError(t, err)
	assert.NotZero(t, info.Mode()&os.ModeSymlink, "the link must not be replaced")
}

// symlinkOrSkip skips the test where the OS refuses to create links (Windows
// without developer mode), so the symlink tests still run where it allows them.
func symlinkOrSkip(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlinks are unavailable: %v", err)
	}
}

func TestInstallUninstallThroughSymlink(t *testing.T) {
	home := t.TempDir()
	dotfile := filepath.Join(home, "dotfiles", "zshrc")
	require.NoError(t, os.MkdirAll(filepath.Dir(dotfile), 0o755))
	require.NoError(t, os.WriteFile(dotfile, []byte("# user config\n"), 0o600))
	rcPath := filepath.Join(home, ".zshrc")
	symlinkOrSkip(t, dotfile, rcPath)

	_, _, err := Install(t.Context(), Zsh, home)
	require.NoError(t, err)
	assertSymlink(t, rcPath)
	content, err := os.ReadFile(dotfile)
	require.NoError(t, err)
	assert.Contains(t, string(content), BeginMarker)
	if runtime.GOOS != "windows" {
		// Windows does not keep unix modes; it reports writable files as 0666.
		info, err := os.Stat(dotfile)
		require.NoError(t, err)
		assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())
	}

	_, wasInstalled, err := Uninstall(Zsh, home)
	require.NoError(t, err)
	assert.True(t, wasInstalled)
	assertSymlink(t, rcPath)
	content, err = os.ReadFile(dotfile)
	require.NoError(t, err)
	assert.Equal(t, "# user config\n", string(content))
}

func TestInstallSymlinkChainTooLongRefused(t *testing.T) {
	home := t.TempDir()
	target := TargetFilePath(Fish, home)
	require.NoError(t, os.MkdirAll(filepath.Dir(target), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(home, "user.fish"), []byte("# user completions\n"), 0o644))
	// Longer than any OS follows (Linux 40, macOS 32, Windows 63), shorter than EvalSymlinks (255).
	prev := filepath.Join(home, "user.fish")
	for i := range 70 {
		link := filepath.Join(home, fmt.Sprintf("link%d", i))
		symlinkOrSkip(t, prev, link)
		prev = link
	}
	symlinkOrSkip(t, prev, target)

	_, _, err := Install(t.Context(), Fish, home)
	assert.ErrorContains(t, err, "resolve ")
	content, err := os.ReadFile(filepath.Join(home, "user.fish"))
	require.NoError(t, err)
	assert.Equal(t, "# user completions\n", string(content))
	assertSymlink(t, target)
}

func assertSymlink(t *testing.T, path string) {
	t.Helper()
	info, err := os.Lstat(path)
	require.NoError(t, err)
	assert.NotZero(t, info.Mode()&os.ModeSymlink, "%s must stay a symlink", path)
}

func TestInstallUninstallUnderWindowsJunction(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("junctions exist only on Windows")
	}
	dir := t.TempDir()
	realHome := filepath.Join(dir, "real")
	require.NoError(t, os.Mkdir(realHome, 0o755))
	home := filepath.Join(dir, "junction")
	out, err := exec.Command("cmd", "/c", "mklink", "/J", home, realHome).CombinedOutput()
	require.NoError(t, err, string(out))
	require.NoError(t, os.WriteFile(filepath.Join(home, ".zshrc"), []byte("# user config\n"), 0o644))

	_, _, err = Install(t.Context(), Zsh, home)
	require.NoError(t, err)
	content, err := os.ReadFile(filepath.Join(realHome, ".zshrc"))
	require.NoError(t, err)
	assert.Contains(t, string(content), BeginMarker)

	_, wasInstalled, err := Uninstall(Zsh, home)
	require.NoError(t, err)
	assert.True(t, wasInstalled)
	content, err = os.ReadFile(filepath.Join(realHome, ".zshrc"))
	require.NoError(t, err)
	assert.Equal(t, "# user config\n", string(content))
}
