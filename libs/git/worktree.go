package git

import (
	"bufio"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"strings"

	"github.com/databricks/cli/libs/vfs"
)

func readLines(root vfs.Path, name string) ([]string, error) {
	file, err := root.Open(name)
	if err != nil {
		return nil, err
	}

	defer file.Close()

	var lines []string
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		lines = append(lines, scanner.Text())
	}

	return lines, scanner.Err()
}

// readGitDir reads the value of the `.git` file in a worktree.
func readGitDir(root vfs.Path) (string, error) {
	lines, err := readLines(root, GitDirectoryName)
	if err != nil {
		return "", err
	}

	var gitDir string
	for _, line := range lines {
		parts := strings.SplitN(line, ": ", 2)
		if len(parts) != 2 {
			continue
		}

		if parts[0] == "gitdir" {
			gitDir = strings.TrimSpace(parts[1])
		}
	}

	if gitDir == "" {
		return "", fmt.Errorf(`expected %q to contain a line with "gitdir: [...]"`, filepath.Join(root.Native(), GitDirectoryName))
	}

	return gitDir, nil
}

// readGitCommonDir reads the value of the `commondir` file in the `.git` directory of a worktree.
// This file typically contains "../.." to point to $GIT_COMMON_DIR.
func readGitCommonDir(gitDir vfs.Path) (string, error) {
	lines, err := readLines(gitDir, "commondir")
	if err != nil {
		return "", err
	}

	if len(lines) == 0 {
		return "", errors.New("file is empty")
	}

	return strings.TrimSpace(lines[0]), nil
}

// resolveGitDirs resolves the paths for $GIT_DIR and $GIT_COMMON_DIR.
// The path argument is the root of the checkout where (supposedly) a `.git` file or directory exists.
func resolveGitDirs(root vfs.Path) (vfs.Path, vfs.Path, error) {
	fileInfo, err := root.Stat(GitDirectoryName)
	if err != nil {
		// If the `.git` file or directory does not exist, then this is not a git repository.
		// Return paths that we know don't exist, so we do not need to perform nil checks in the caller.
		if errors.Is(err, fs.ErrNotExist) {
			gitDir := vfs.MustNew(filepath.Join(root.Native(), GitDirectoryName))
			return gitDir, gitDir, nil
		}
		return nil, nil, err
	}

	// If the path is a directory, then it is the main working tree.
	// Both $GIT_DIR and $GIT_COMMON_DIR point to the same directory.
	if fileInfo.IsDir() {
		gitDir := vfs.MustNew(filepath.Join(root.Native(), GitDirectoryName))
		return gitDir, gitDir, nil
	}

	// If the path is not a directory, then it is a linked worktree or a submodule.
	// Read value for $GIT_DIR.
	gitDirValue, err := readGitDir(root)
	if err != nil {
		return nil, nil, err
	}

	// Resolve $GIT_DIR.
	var gitDir vfs.Path
	if filepath.IsAbs(gitDirValue) {
		gitDir = vfs.MustNew(gitDirValue)
	} else {
		// Git joins a relative gitdir with the physical checkout path, so in a
		// checkout reached through a symlink ".." leads to the real parent.
		physicalRoot, err := filepath.EvalSymlinks(root.Native())
		if err != nil {
			// The `.git` file was just read through this path, so this is not
			// expected to fail. If it does, keep the lexical join used before,
			// which is the same whenever the path has no symlinks.
			physicalRoot = root.Native()
		}
		gitDir = vfs.MustNew(filepath.Join(physicalRoot, gitDirValue))
	}

	// Check $GIT_DIR is a directory so that a dangling `.git` file is reported
	// instead of being mistaken for a git folder without "commondir" below.
	gitDirInfo, err := gitDir.Stat(".")
	if err != nil {
		return nil, nil, fmt.Errorf("expected %q to point to a git folder at %q: %w", filepath.Join(root.Native(), GitDirectoryName), gitDir.Native(), err)
	}
	if !gitDirInfo.IsDir() {
		return nil, nil, fmt.Errorf("expected %q to point to a git folder at %q: not a directory", filepath.Join(root.Native(), GitDirectoryName), gitDir.Native())
	}

	// Read value for $GIT_COMMON_DIR.
	gitCommonDirValue, err := readGitCommonDir(gitDir)
	if errors.Is(err, fs.ErrNotExist) {
		// Without a "commondir" file, $GIT_DIR is a complete repository and is
		// also $GIT_COMMON_DIR. A submodule's `.git` file points to such a folder
		// under the superproject's `.git/modules`.
		// See https://git-scm.com/docs/gitrepository-layout#Documentation/gitrepository-layout.txt-commondir
		return gitDir, gitDir, nil
	}
	if err != nil {
		return nil, nil, fmt.Errorf(`expected "commondir" file in worktree git folder at %q: %w`, gitDir.Native(), err)
	}

	// Resolve $GIT_COMMON_DIR.
	var gitCommonDir vfs.Path
	if filepath.IsAbs(gitCommonDirValue) {
		gitCommonDir = vfs.MustNew(gitCommonDirValue)
	} else {
		gitCommonDir = vfs.MustNew(filepath.Join(gitDir.Native(), gitCommonDirValue))
	}

	return gitDir, gitCommonDir, nil
}
