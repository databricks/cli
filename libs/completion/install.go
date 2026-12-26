package completion

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/databricks/cli/libs/atomicfile"
)

// Install configures shell completion for the given shell. homeDir is used
// as the base for RC file resolution (typically env.UserHomeDir()).
// Returns the file path modified and whether it was already installed.
func Install(ctx context.Context, shell Shell, homeDir string) (filePath string, alreadyInstalled bool, err error) {
	status, err := Status(ctx, shell, homeDir)
	if err != nil {
		return TargetFilePath(shell, homeDir), false, err
	}
	filePath = status.FilePath

	// For fish, any existing file counts as "already installed" — we don't
	// overwrite files that may have been installed by a package manager.
	// For RC-based shells, only our marker block counts.
	if shell == Fish && status.Installed {
		return filePath, true, nil
	}
	if status.Method == "marker" {
		return filePath, true, nil
	}

	// Fish uses a file-drop model; any existing file was ruled out above.
	if shell == Fish {
		writePath, err := resolveSymlinks(filePath)
		if err != nil {
			return filePath, false, err
		}
		return filePath, false, atomicfile.Write(writePath, []byte(ShimContent(shell)), 0o644, atomicfile.MkDir(0o755))
	}
	return installRC(filePath, shell)
}

// installRC handles the RC file model for bash, zsh, and powershell.
// The caller must check Status before calling this — marker checks are not
// repeated here.
func installRC(filePath string, shell Shell) (string, bool, error) {
	var content []byte
	var perm os.FileMode = 0o644

	writePath, err := resolveSymlinks(filePath)
	if err != nil {
		return filePath, false, err
	}

	if info, err := os.Stat(writePath); err == nil {
		perm = info.Mode()
		content, err = os.ReadFile(writePath)
		if err != nil {
			return filePath, false, err
		}
	}

	// Ensure a leading newline before the block if the file doesn't end with one.
	shim := ShimContent(shell)
	if len(content) > 0 && content[len(content)-1] != '\n' {
		shim = "\n" + shim
	}

	// Append our block by rewriting the file atomically, so an interrupted
	// install cannot leave a torn block in the user's RC file. The parent dir
	// may be missing (e.g. for PowerShell profiles), so create it too.
	newContent := append(content, []byte(shim)...)
	return filePath, false, atomicfile.Write(writePath, newContent, perm, atomicfile.MkDir(0o755))
}

// resolveSymlinks returns the file a write to path must replace. RC files are
// often symlinks into a dotfiles repo, and an atomic write renames over the
// path entry itself, so writing to the link would turn it into a regular file
// and leave the dotfile unchanged. Only a path that is itself a link is
// resolved: resolving every path would fail on Windows junctions above a plain
// file. A link the OS cannot follow (a missing target, a loop, a chain longer
// than the OS allows) is refused, since the shell could not read it either.
// Known limit: on Windows, EvalSymlinks also fails when a junction lies above
// a symlinked profile or above its target, so such a link is refused too
// rather than replaced.
func resolveSymlinks(path string) (string, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return path, nil
	}
	if err != nil {
		return "", fmt.Errorf("inspect %s: %w", filepath.ToSlash(path), err)
	}
	if info.Mode()&os.ModeSymlink == 0 {
		return path, nil
	}

	// EvalSymlinks follows more links than the OS does, so check with Stat first.
	if _, err := os.Stat(path); err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			return "", fmt.Errorf("resolve %s: %w", filepath.ToSlash(path), err)
		}
		target, err := os.Readlink(path)
		if err != nil {
			return "", fmt.Errorf("resolve %s: %w", filepath.ToSlash(path), err)
		}
		return "", fmt.Errorf("%s links to %s, which does not exist", filepath.ToSlash(path), filepath.ToSlash(target))
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", fmt.Errorf("resolve %s: %w", filepath.ToSlash(path), err)
	}
	return resolved, nil
}
