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
	"sync"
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

// newCodeSourceScan returns the scan for cfg's code_source at configPath. A run
// makes one and passes it to each local source check.
func newCodeSourceScan(cfg *runConfig, configPath string) *codeSourceScan {
	return &codeSourceScan{cfg: cfg, configPath: configPath}
}

// codeSourceScan is a run's code_source for the local source checks, which run one
// after another. It resolves the snapshot and lists its working-tree files once,
// and keeps each result only once it succeeds, so a transient git failure is
// retried by the next check instead of silencing both.
type codeSourceScan struct {
	cfg        *runConfig
	configPath string

	resolved bool
	repoPath string
	plan     snapshotPlan

	listed bool
	files  []snapshotFile
}

// ensureResolved reports whether there is a code_source to check, resolving it
// until that succeeds.
func (s *codeSourceScan) ensureResolved(ctx context.Context) bool {
	if s.resolved {
		return true
	}
	repoPath, plan, ok := resolveCodeSource(ctx, s.cfg, s.configPath)
	if ok {
		s.repoPath, s.plan, s.resolved = repoPath, plan, true
	}
	return ok
}

// workingTreeFiles lists the snapshot's working-tree files until that succeeds.
func (s *codeSourceScan) workingTreeFiles(ctx context.Context) ([]snapshotFile, error) {
	if s.listed {
		return s.files, nil
	}
	files, err := snapshotFiles(ctx, s.repoPath, s.plan.includePaths, s.plan.isGitRepo)
	if err != nil {
		return nil, err
	}
	s.files, s.listed = files, true
	return files, nil
}

// findPyFileMatchingAll returns the snapshot-relative path of the first .py file
// in which every pattern matches some line, or "". It reads the same source
// submission packages: the pinned commit for git.commit and git.branch, else the
// working tree. Patterns use the syntax Go's regexp and `git grep -E` share
// (POSIX classes such as [[:space:]], no \s or \b), and match one line at a
// time in both modes.
func (s *codeSourceScan) findPyFileMatchingAll(ctx context.Context, patterns ...string) (string, error) {
	res, err := compilePatterns(patterns)
	if err != nil {
		return "", err
	}
	return s.findPyFile(ctx, patterns, func(lines []string) bool {
		for _, re := range res {
			if firstMatchingLine(lines, re, 0) < 0 {
				return false
			}
		}
		return true
	})
}

// findPyFile returns the snapshot-relative path of the first .py file whose code
// lines satisfy match, or "". Each prefilter pattern must match some line of a
// file before match sees it; on a pinned commit, git grep applies them.
func (s *codeSourceScan) findPyFile(ctx context.Context, prefilter []string, match func(lines []string) bool) (string, error) {
	if !s.ensureResolved(ctx) {
		return "", nil
	}
	res, err := compilePatterns(prefilter)
	if err != nil {
		return "", err
	}
	check := func(content []byte) bool {
		lines := pyCodeLines(content)
		for _, re := range res {
			if firstMatchingLine(lines, re, 0) < 0 {
				return false
			}
		}
		return match(lines)
	}
	if s.plan.mode == modeGitArchive {
		return findPyFileAtCommit(ctx, newGitRepo(s.repoPath), s.plan, prefilter, check)
	}
	files, err := s.workingTreeFiles(ctx)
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
		content, err := os.ReadFile(filepath.Join(s.repoPath, f.rel))
		if err != nil {
			continue
		}
		if check(content) {
			return filepath.ToSlash(f.rel), nil
		}
	}
	return "", nil
}

func compilePatterns(patterns []string) ([]*regexp.Regexp, error) {
	res := make([]*regexp.Regexp, len(patterns))
	for i, p := range patterns {
		re, err := regexp.Compile(p)
		if err != nil {
			return nil, err
		}
		res[i] = re
	}
	return res, nil
}

// pyTripleQuotedRe matches Python triple-quoted strings, which are usually
// docstrings that mention code without running it.
var pyTripleQuotedRe = sync.OnceValue(func() *regexp.Regexp {
	return regexp.MustCompile(`(?s)""".*?"""|'''.*?'''`)
})

// pyCodeLines splits a file into lines after dropping its triple-quoted strings.
// Patterns match one line at a time, as git grep does, so a [^#] in a pattern
// can't run past the end of a line.
func pyCodeLines(content []byte) []string {
	return strings.Split(string(pyTripleQuotedRe().ReplaceAll(content, nil)), "\n")
}

// firstMatchingLine returns the index of the first line at or after from that re
// matches, or -1.
func firstMatchingLine(lines []string, re *regexp.Regexp, from int) int {
	for i := from; i < len(lines); i++ {
		if re.MatchString(lines[i]) {
			return i
		}
	}
	return -1
}

// findPyFileAtCommit greps the .py files under the snapshot root (and
// include_paths) at plan.commitSHA for candidates, then checks each candidate's
// content like a working-tree file, so docstrings don't count.
func findPyFileAtCommit(ctx context.Context, g gitRepo, plan snapshotPlan, patterns []string, check func([]byte) bool) (string, error) {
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
	for line := range strings.SplitSeq(strings.TrimSpace(out), "\n") {
		// Each line is "<commit>:<repo-relative path>".
		_, file, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		content, err := g.runBytes(ctx, "show", plan.commitSHA+":"+file)
		if err != nil || !check(content) {
			continue
		}
		if rel, ok := strings.CutPrefix(file, plan.subtreePrefix); ok && plan.subtreePrefix != "" {
			file = strings.TrimPrefix(rel, "/")
		}
		return file, nil
	}
	return "", nil
}
