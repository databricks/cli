package files

import (
	"context"
	"fmt"
	"path"
	"strings"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/deploy/metadata"
	"github.com/databricks/cli/libs/dms"
	"github.com/databricks/cli/libs/fileset"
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

	internalFiles, err := b.GetSyncInternalFiles(ctx)
	if err != nil {
		return nil, fmt.Errorf("cannot get list of sync includes: %w", err)
	}

	opts := &sync.SyncOptions{
		WorktreeRoot:    b.WorktreeRoot,
		LocalRoot:       b.SyncRoot,
		Paths:           b.Config.Sync.Paths,
		Include:         b.Config.Sync.Include,
		Exclude:         b.Config.Sync.Exclude,
		IncludeFileSets: []*fileset.FileSet{internalFiles},

		ProtectedPaths: protectedSyncPaths(b),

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

// protectedSyncPaths returns the files the CLI itself writes to the deployment
// state directory, relative to the synced file path, when the state directory
// is that path or lies under it. A local file at the same path must neither
// replace them (a local deploy.lock replacing the lock the deploy holds) nor,
// once removed, make sync delete them. Other files there are synced as usual.
func protectedSyncPaths(b *bundle.Bundle) []string {
	filePath := path.Clean(b.Config.Workspace.FilePath)
	statePath := path.Clean(b.Config.Workspace.StatePath)

	var rel string
	if statePath != filePath {
		var ok bool
		rel, ok = strings.CutPrefix(statePath, filePath+"/")
		if !ok {
			return nil
		}
	}

	names := []string{
		locker.LockFileName,
		bundle.ResourcesFilename,
		bundle.TerraformStateFilename,
		bundle.TerraformStateBackupFilename,
		metadata.MetadataFileName,
		dms.DeploymentNodeName,
		// deploy.DeploymentStateFileName; that package imports this one.
		"deployment.json",
	}
	out := make([]string, len(names))
	for i, name := range names {
		out[i] = path.Join(rel, name)
	}
	return out
}
