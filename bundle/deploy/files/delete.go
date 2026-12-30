package files

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/retry"
	"github.com/databricks/cli/libs/sync"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/service/workspace"
)

type delete struct {
	rootExists bool
}

func (m *delete) Name() string {
	return "files.Delete"
}

func (m *delete) Apply(ctx context.Context, b *bundle.Bundle) diag.Diagnostics {
	if m.rootExists {
		if diags := deleteRoot(ctx, b); diags.HasError() {
			return diags
		}
	}

	// Clean up sync snapshot file
	err := deleteSnapshotFile(ctx, b)
	if err != nil {
		return diag.FromErr(err)
	}
	return nil
}

func deleteRoot(ctx context.Context, b *bundle.Bundle) diag.Diagnostics {
	// A retry that finds the directory gone succeeds: the earlier attempt may have deleted it
	// before its response was lost.
	attempted := false
	err := retry.Delete(ctx, apierr.IsMissing, func(ctx context.Context) error {
		if attempted {
			if landed, err := earlierRootDeleteLanded(ctx, b); landed || err != nil {
				return err
			}
		}
		attempted = true
		return b.WorkspaceClient(ctx).Workspace.Delete(ctx, workspace.Delete{
			Path:      b.Config.Workspace.RootPath,
			Recursive: true,
		})
	})
	if err != nil {
		return diag.FromErr(err)
	}

	removeBundleNameDir(ctx, b)
	return nil
}

// earlierRootDeleteLanded reads the lock back before the root delete is repeated. Another run
// may have taken the lock since, and repeating the delete would remove its files, so a lock that
// is not ours stops the repeat with an error. The root directory holds the lock file, but a
// recursive delete is not atomic: it can remove the lock and fail on another child. A missing lock
// with the root still there does not show that no other run deployed in between, so that case
// fails too, and the next destroy starts over under a fresh lock.
func earlierRootDeleteLanded(ctx context.Context, b *bundle.Bundle) (bool, error) {
	if b.Locker == nil || !b.Locker.Active {
		return false, nil
	}
	root := b.Config.Workspace.RootPath
	state, err := b.Locker.GetActiveLockState(ctx)
	if errors.Is(err, fs.ErrNotExist) {
		_, err := b.WorkspaceClient(ctx).Workspace.GetStatusByPath(ctx, root)
		if apierr.IsMissing(err) {
			log.Debugf(ctx, "The earlier delete of %s landed", root)
			return true, nil
		}
		if err != nil {
			return false, fmt.Errorf("not repeating the delete of %s: reading its status: %w", root, err)
		}
		return false, fmt.Errorf("the earlier delete of %s removed the deploy lock but not the whole tree; run bundle destroy again", root)
	}
	if err != nil {
		return false, fmt.Errorf("not repeating the delete of %s: reading the lock: %w", root, err)
	}
	if state.ID != b.Locker.State.ID {
		return false, fmt.Errorf("not repeating the delete of %s: the deploy lock is now held by %s, acquired at %v", root, state.User, state.AcquisitionTime)
	}
	return false, nil
}

// removeBundleNameDir removes the directory named after the bundle now that the
// deployment under it is gone. Not recursive, so it fails harmlessly while another
// target is still deployed there.
func removeBundleNameDir(ctx context.Context, b *bundle.Bundle) {
	if !b.RootPathIsNameTargetScoped {
		return
	}

	dir := path.Dir(b.Config.Workspace.RootPath)
	err := b.WorkspaceClient(ctx).Workspace.Delete(ctx, workspace.Delete{Path: dir})
	if err != nil {
		log.Infof(ctx, "Leaving %s in place: %s", dir, err)
	}
}

func deleteSnapshotFile(ctx context.Context, b *bundle.Bundle) error {
	opts, err := GetSyncOptions(ctx, b)
	if err != nil {
		return fmt.Errorf("cannot get sync options: %w", err)
	}
	sp, err := sync.SnapshotPath(opts)
	if err != nil {
		return err
	}
	err = os.Remove(sp)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("failed to destroy sync snapshot file: %w", err)
	}
	return nil
}

// Delete removes the deployment's files. rootExists is false for a deployment that never
// created root_path (its file, artifact and state paths are all outside it): there is no
// root directory to delete then.
func Delete(rootExists bool) bundle.Mutator {
	return &delete{rootExists: rootExists}
}
