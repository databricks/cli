package rules

import (
	"path/filepath"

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

//spec:set bundle.git.actual_branch
func actualBranch(gitDetails gitRepository) string {
	return gitDetails.info.CurrentBranch
}

//spec:default bundle.git.branch
func defaultBranch(gitDetails gitRepository) string {
	return gitDetails.info.CurrentBranch
}

//spec:default bundle.git.commit
func defaultCommit(gitDetails gitRepository) string {
	return gitDetails.info.LatestCommit
}

//spec:default bundle.git.origin_url
func defaultOriginURL(gitDetails gitRepository) string {
	return gitDetails.info.OriginURL
}

//spec:set bundle.git.bundle_root_path
//spec:arg bundleRoot b.BundleRoot
func bundleRootPath(worktreeRoot, bundleRoot vfs.Path) (string, diag.Diagnostics) {
	rel, err := filepath.Rel(worktreeRoot.Native(), bundleRoot.Native())
	if err != nil {
		return "", diag.FromErr(err)
	}
	return filepath.ToSlash(rel), nil
}
