package files

import (
	"context"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/retry"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/service/workspace"
)

type dropStaleSnapshot struct{}

// DropStaleSnapshot removes the sync snapshot when the remote file path is missing.
// Apply it before the deploy lock is taken: when the state path lies under the file
// path, writing the lock recreates the file path, so the sync in [Upload] finds the
// directory and trusts the snapshot of files that are gone
// (https://github.com/databricks/cli/issues/1976).
func DropStaleSnapshot() bundle.Mutator {
	return &dropStaleSnapshot{}
}

func (m *dropStaleSnapshot) Name() string {
	return "files.DropStaleSnapshot"
}

func (m *dropStaleSnapshot) Apply(ctx context.Context, b *bundle.Bundle) diag.Diagnostics {
	// Only the sync in Upload reads the snapshot, and these modes skip it.
	if b.IsImmutableFolder() || b.IsSourceLinkedDeployment() {
		return nil
	}

	// With the state path elsewhere, nothing recreates the file path before the sync,
	// which then notices the missing path itself.
	if _, ok := statePathInFilePath(b); !ok {
		return nil
	}

	w := b.WorkspaceClient(ctx)
	// The read has no side effects, so a transient failure is safe to replay instead of failing the deploy.
	_, err := retry.With(ctx, retry.IsTransientRead, func() (*workspace.ObjectInfo, error) {
		return w.Workspace.GetStatusByPath(ctx, b.Config.Workspace.FilePath)
	})
	if err == nil {
		return nil
	}
	if !apierr.IsMissing(err) {
		return diag.FromErr(err)
	}

	log.Debugf(ctx, "File path %s does not exist; removing the sync snapshot", b.Config.Workspace.FilePath)
	return diag.FromErr(deleteSnapshotFile(ctx, b))
}
