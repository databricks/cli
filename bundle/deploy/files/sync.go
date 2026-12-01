package files

import (
	"context"
	"fmt"
	"path"
	"strings"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/libs/locker"
	"github.com/databricks/cli/libs/sync"
)

// GetSync returns a new sync instance for the given bundle.
// The sync instance will be in no validate remote path mode because it's only used to validate files to sync.
func GetSync(ctx context.Context, b *bundle.Bundle) (*sync.Sync, error) {
	opts, err := GetSyncOptions(ctx, b)
	if err != nil {
		return nil, fmt.Errorf("cannot get sync options: %w", err)
	}
	return sync.New(ctx, *opts)
}

// GetNoValidateSync returns a new sync instance for the given bundle.
// The sync instance will be in no validate remote path mode.
// This is used when the remote path is not known at bundle configuration validation time (e.g. immutable folder).
func GetNoValidateSync(ctx context.Context, b *bundle.Bundle) (*sync.Sync, error) {
	opts, err := GetSyncOptions(ctx, b)
	if err != nil {
		return nil, fmt.Errorf("cannot get sync options: %w", err)
	}
	opts.NoValidateRemotePath = true
	return sync.New(ctx, *opts)
}

func GetSyncOptions(ctx context.Context, b *bundle.Bundle) (*sync.SyncOptions, error) {
	cacheDir, err := b.LocalStateDir(ctx)
	if err != nil {
		return nil, fmt.Errorf("cannot get bundle cache directory: %w", err)
	}

	includes, err := b.GetSyncIncludePatterns(ctx)
	if err != nil {
		return nil, fmt.Errorf("cannot get list of sync includes: %w", err)
	}

	opts := &sync.SyncOptions{
		WorktreeRoot: b.WorktreeRoot,
		LocalRoot:    b.SyncRoot,
		Paths:        b.Config.Sync.Paths,
		Include:      includes,
		Exclude:      b.Config.Sync.Exclude,

		ProtectedPaths: protectedSyncPaths(b.Config.Workspace.FilePath, b.Config.Workspace.StatePath),

		RemotePath: b.Config.Workspace.FilePath,
		Host:       b.WorkspaceClient(ctx).Config.Host,

		Full: false,

		SnapshotBasePath: cacheDir,
		WorkspaceClient:  b.WorkspaceClient(ctx),
	}

	if b.Config.Workspace.CurrentUser != nil {
		opts.CurrentUser = b.Config.Workspace.CurrentUser.User
	}

	return opts, nil
}

// protectedSyncPaths returns the part of the deployment state directory that
// lies under the synced file path, relative to it. The CLI writes the deploy
// lock and the state files there itself, so a local file at the same path
// must neither replace them nor, once removed, make sync delete them.
func protectedSyncPaths(filePath, statePath string) []string {
	if filePath == "" || statePath == "" {
		return nil
	}
	rel, ok := strings.CutPrefix(path.Clean(statePath), path.Clean(filePath)+"/")
	if !ok {
		if path.Clean(statePath) != path.Clean(filePath) {
			return nil
		}
		// The state shares the synced directory: protect only the lock, since
		// protecting the whole directory would stop syncing every file.
		return []string{locker.LockFileName}
	}
	return []string{rel}
}
