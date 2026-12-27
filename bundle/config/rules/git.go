package rules

import (
	"path/filepath"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/vfs"
)

//spec:check
func gitWarning(gitDetails gitRepository) diag.Diagnostics {
	if gitDetails.err != nil {
		return diag.WarningFromErr(gitDetails.err)
	}
	return nil
}

// On an error the repository root is unknown, not absent, so InGitRepo stays unset.
//
//spec:output InGitRepo
func inGitRepo(gitDetails gitRepository) (*bool, bool) {
	if gitDetails.err != nil {
		return nil, false
	}
	return new(gitDetails.info.WorktreeRoot != ""), true
}

//spec:output WorktreeRoot
func worktree(worktreeRoot vfs.Path) vfs.Path {
	return worktreeRoot
}

// The branch, the commit and the origin URL come from the repository unless a file wrote them;
// the actual branch and the bundle's folder in the repository are always the repository's.
//
//spec:set bundle.git
//spec:arg bundleRoot b.BundleRoot
func gitConfig(value config.Git, gitDetails gitRepository, worktreeRoot, bundleRoot vfs.Path) (config.Git, diag.Diagnostics) {
	info := gitDetails.info
	value.ActualBranch = info.CurrentBranch
	if value.Branch == "" {
		value.Branch = info.CurrentBranch
	}
	if value.Commit == "" {
		value.Commit = info.LatestCommit
	}
	if value.OriginURL == "" {
		value.OriginURL = info.OriginURL
	}
	rel, err := filepath.Rel(worktreeRoot.Native(), bundleRoot.Native())
	if err != nil {
		return value, diag.FromErr(err)
	}
	value.BundleRootPath = filepath.ToSlash(rel)
	return value, nil
}
