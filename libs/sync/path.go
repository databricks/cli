package sync

import (
	"context"
	"fmt"
	"path"
	"strings"

	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/retry"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/service/iam"
	"github.com/databricks/databricks-sdk-go/service/workspace"
)

// getStatusWithRetry returns the workspace object at remotePath, retrying transient failures.
// The read has no side effects, so a transient server error or a refused HTTP/2 stream
// (https://github.com/databricks/cli/issues/6472) is safe to replay instead of failing the sync.
func getStatusWithRetry(ctx context.Context, wsc *databricks.WorkspaceClient, remotePath string) (*workspace.ObjectInfo, error) {
	return retry.With(ctx, retry.IsTransientRead, func() (*workspace.ObjectInfo, error) {
		return wsc.Workspace.GetStatusByPath(ctx, remotePath)
	})
}

func repoPathForPath(me *iam.User, remotePath string) string {
	base := path.Clean("/Repos/" + me.UserName)
	remotePath = path.Clean(remotePath)
	for strings.HasPrefix(path.Dir(remotePath), base) && path.Dir(remotePath) != base {
		remotePath = path.Dir(remotePath)
	}
	return remotePath
}

// EnsureRemotePathIsUsable checks if the specified path is nested under
// expected base paths and if it is a directory or repository.
// If dryRun is set, a missing remote directory is not created.
// It reports whether the remote path was missing, in which case nothing that
// was synchronized to it before is there anymore. It reports this together with
// an error that follows the lookup, because the directory may exist by then.
func EnsureRemotePathIsUsable(ctx context.Context, wsc *databricks.WorkspaceClient, remotePath string, me *iam.User, dryRun bool) (bool, error) {
	var err error

	// TODO: we should cache CurrentUser.Me at the SDK level
	//      for now we let clients pass in any existing user they might already have
	if me == nil {
		me, err = wsc.CurrentUser.Me(ctx, iam.MeRequest{})
		if err != nil {
			return false, err
		}
	}

	// Ensure that the remote path exists.
	// If it is a repo, it has to exist.
	// If it is a workspace path, it may not exist.
	missing := false
	info, err := getStatusWithRetry(ctx, wsc, remotePath)
	if err != nil {
		// We only deal with 404s below.
		if !apierr.IsMissing(err) {
			return false, err
		}
		missing = true

		// If the path is nested under a repo, the repo has to exist.
		if strings.HasPrefix(remotePath, "/Repos/") {
			repoPath := repoPathForPath(me, remotePath)
			_, err = getStatusWithRetry(ctx, wsc, repoPath)
			if err != nil && apierr.IsMissing(err) {
				return true, fmt.Errorf("%s does not exist; please create it first", repoPath)
			}
		}

		// A dry run must not create the missing directory; nothing left to validate.
		if dryRun {
			return true, nil
		}

		// The workspace path doesn't exist. Create it and try again.
		err = wsc.Workspace.MkdirsByPath(ctx, remotePath)
		if err != nil {
			return true, fmt.Errorf("unable to create directory at %s: %w", remotePath, err)
		}
		info, err = getStatusWithRetry(ctx, wsc, remotePath)
		if err != nil {
			return true, err
		}
	}

	log.Debugf(
		ctx,
		"Path %s has type %s (ID: %d)",
		info.Path,
		strings.ToLower(info.ObjectType.String()),
		info.ObjectId,
	)

	// We expect the object at path to be a directory or a repo.
	if info.ObjectType == workspace.ObjectTypeDirectory || info.ObjectType == workspace.ObjectTypeRepo {
		return missing, nil
	}

	return missing, fmt.Errorf("%s points to a %s", remotePath, strings.ToLower(info.ObjectType.String()))
}
