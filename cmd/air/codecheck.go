package aircmd

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"strings"
)

// Bounds keep local code checks cheap on large code sources; they are hints,
// not guarantees.
const (
	codeScanMaxFiles     = 200
	codeScanMaxFileBytes = 1 << 20
)

// resolveCodeSource resolves the snapshot a single-command run would upload, so
// its code can be checked before the run waits for a GPU. ok is false when there
// is no such code_source or it can't be resolved.
func resolveCodeSource(ctx context.Context, cfg *runConfig, configPath string) (repoPath string, plan snapshotPlan, ok bool) {
	if len(cfg.Containers) > 0 || cfg.CodeSource == nil || cfg.CodeSource.Snapshot == nil {
		return "", snapshotPlan{}, false
	}
	snap := cfg.CodeSource.Snapshot
	repoPath, err := resolveRootPath(ctx, snap.RootPath, filepath.Dir(configPath))
	if err != nil {
		return "", snapshotPlan{}, false
	}
	plan, err = resolveSnapshotPlan(ctx, newGitRepo(repoPath), snap.Git, snap.IncludePaths)
	if err != nil {
		return "", snapshotPlan{}, false
	}
	return repoPath, plan, true
}

// findPyFileMatchingAll returns the snapshot-relative path of the first .py file
// in which every pattern matches some line, or "". It reads the same source
// submission packages: the pinned commit for git.commit and git.branch, else the
// working tree. Patterns use the syntax Go's regexp and `git grep -E` share
// (POSIX classes such as [[:space:]], no \s or \b).
func findPyFileMatchingAll(ctx context.Context, repoPath string, plan snapshotPlan, patterns ...string) (string, error) {
	if plan.mode == modeGitArchive {
		return findPyFileMatchingAllAtCommit(ctx, newGitRepo(repoPath), plan, patterns)
	}
	res := make([]*regexp.Regexp, len(patterns))
	for i, p := range patterns {
		re, err := regexp.Compile("(?m)" + p)
		if err != nil {
			return "", err
		}
		res[i] = re
	}
	files, err := snapshotFiles(ctx, repoPath, plan.includePaths, plan.isGitRepo)
	if err != nil {
		return "", err
	}
	scanned := 0
	for _, f := range files {
		if !strings.HasSuffix(f.rel, ".py") || f.size > codeScanMaxFileBytes {
			continue
		}
		if scanned++; scanned > codeScanMaxFiles {
			break
		}
		content, err := os.ReadFile(filepath.Join(repoPath, f.rel))
		if err != nil {
			continue
		}
		if matchesAll(content, res) {
			return filepath.ToSlash(f.rel), nil
		}
	}
	return "", nil
}

func matchesAll(content []byte, res []*regexp.Regexp) bool {
	for _, re := range res {
		if !re.Match(content) {
			return false
		}
	}
	return true
}

// findPyFileMatchingAllAtCommit greps the .py files under the snapshot root (and
// include_paths) at plan.commitSHA.
func findPyFileMatchingAllAtCommit(ctx context.Context, g gitRepo, plan snapshotPlan, patterns []string) (string, error) {
	bases := []string{plan.subtreePrefix}
	if len(plan.includePaths) > 0 {
		bases = nil
		for _, p := range plan.includePaths {
			bases = append(bases, path.Join(plan.subtreePrefix, filepath.ToSlash(p)))
		}
	}
	// --all-match keeps only files where every -e pattern matches some line.
	args := []string{"grep", "-l", "-I", "--full-name", "-E", "--all-match"}
	for _, p := range patterns {
		args = append(args, "-e", p)
	}
	args = append(args, plan.commitSHA, "--")
	for _, b := range bases {
		args = append(args, ":(top,glob)"+path.Join(b, "**", "*.py"))
	}
	for _, p := range plan.includePaths {
		if strings.HasSuffix(p, ".py") {
			args = append(args, ":(top,literal)"+path.Join(plan.subtreePrefix, filepath.ToSlash(p)))
		}
	}
	out, err := g.run(ctx, args...)
	if err != nil {
		// git grep exits 1 when nothing matches.
		if exitErr, ok := errors.AsType[*exec.ExitError](err); ok && exitErr.ExitCode() == 1 {
			return "", nil
		}
		return "", err
	}
	first, _, _ := strings.Cut(strings.TrimSpace(out), "\n")
	// Output is "<commit>:<repo-relative path>".
	_, file, _ := strings.Cut(first, ":")
	if rel, ok := strings.CutPrefix(file, plan.subtreePrefix); ok && plan.subtreePrefix != "" {
		file = strings.TrimPrefix(rel, "/")
	}
	return file, nil
}
