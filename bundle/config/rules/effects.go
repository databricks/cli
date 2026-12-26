package rules

import (
	"context"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/libs/cache"
	"github.com/databricks/cli/libs/git"
	"github.com/databricks/cli/libs/iamutil"
	"github.com/databricks/cli/libs/vfs"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/service/iam"
)

// The other effects take the client from here: b.WorkspaceClientE creates it on the first call
// and is not safe to call from two effects at once. It runs on the goroutine of the rules: it
// reads the whole workspace section, which the rules write.
//
//spec:effect sync
func workspaceClient(ctx context.Context, b *bundle.Bundle) (*databricks.WorkspaceClient, error) {
	return b.WorkspaceClientE(ctx)
}

// The current user is read from the workspace once per user fingerprint (b.Cache).
//
//spec:effect
func currentUser(ctx context.Context, b *bundle.Bundle, workspaceClient *databricks.WorkspaceClient) (*config.User, error) {
	me, err := cache.GetOrCompute(ctx, b.Cache, b.GetUserFingerprint(ctx), func(ctx context.Context) (*iam.User, error) {
		// Deploy measures the identity/me shadow call against this read, but
		// starts it itself once its context carries the state lineage; a read
		// served from the cache is nothing to measure.
		b.CurrentUserReadFromSCIM = true
		return iamutil.GetCurrentUser(ctx, workspaceClient)
	})
	if err != nil {
		return nil, err
	}
	return &config.User{
		ShortName:          iamutil.GetShortUserName(me),
		DomainFriendlyName: iamutil.GetShortUserDomainFriendlyName(me),
		User:               me,
	}, nil
}

// gitRepository is what the bundle's Git repository says. A repository that cannot be read is a
// warning (err), not a failure: the bundle is then not known to be in one.
type gitRepository struct {
	info git.RepositoryInfo
	err  error
}

//spec:effect
func gitDetails(ctx context.Context, b *bundle.Bundle, workspaceClient *databricks.WorkspaceClient) (gitRepository, error) {
	info, err := git.FetchRepositoryInfo(ctx, b.BundleRoot.Native(), workspaceClient)
	return gitRepository{info: info, err: err}, nil
}

// Outside a Git repository the worktree is the sync root.
//
//spec:effect
//spec:arg syncRoot b.SyncRoot
func worktreeRoot(gitDetails gitRepository, syncRoot vfs.Path) (vfs.Path, error) {
	if gitDetails.info.WorktreeRoot == "" {
		return syncRoot, nil
	}
	return vfs.MustNew(gitDetails.info.WorktreeRoot), nil
}
