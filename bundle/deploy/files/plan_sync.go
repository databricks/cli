package files

import (
	"context"
	"os"
	"path/filepath"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/bundle/direct/dresources"
	"github.com/databricks/cli/bundle/libraries"
	"github.com/databricks/cli/libs/sync"
)

// RegisterFilesNode registers resources.internal_files.bundle, the node that records the hash of
// the files and artifacts the deploy uploads, so the plan shows when they changed. The node
// uploads nothing: files.Upload and the library upload do, as before the node existed. libs are
// the artifacts phases.Build returns.
//
// planFile is the file "bundle plan -o json" writes its plan to, if its output is one: it is
// still empty while the hash is computed, so neither the hash nor the check of the local sync
// snapshot counts it. Run it as a mutator, so the node reaches the configuration the plan reads.
// It returns a function that attaches the sync options, which the node reads the snapshot with
// when it is planned, to the command's context.
func RegisterFilesNode(ctx context.Context, b *bundle.Bundle, libs map[string][]libraries.LocationToUpdate, planFile os.FileInfo) (func(context.Context) context.Context, error) {
	none := func(ctx context.Context) context.Context { return ctx }
	// An immutable folder deployment uploads the files in its snapshot, and a source-linked one
	// doesn't copy them.
	if b.IsImmutableFolder() || b.IsSourceLinkedDeployment() {
		return none, nil
	}
	// The deployment metadata service has no type for the node yet (see dms.FilesStateKey), so
	// where it holds the state, the node would be planned as a create on every deploy.
	if b.DeploymentBundle.StateDB.IsDeploymentMetadataService() {
		return none, nil
	}

	opts, err := GetSyncOptions(ctx, b)
	if err != nil {
		return none, err
	}
	ignore, err := syncedPath(ctx, b, *opts, planFile)
	if err != nil {
		return none, err
	}
	hash, err := ContentHash(ctx, b, libs, ignore)
	if err != nil {
		return none, err
	}

	if b.Config.Resources.Files == nil {
		b.Config.Resources.Files = make(map[string]*resources.Files)
	}
	b.Config.Resources.Files[resources.FilesResourceKey] = &resources.Files{
		RemotePath:  b.Config.Workspace.FilePath,
		ContentHash: hash,
	}
	return func(ctx context.Context) context.Context {
		return dresources.WithFilesSyncOptions(ctx, *opts, ignore)
	}, nil
}

// syncedPath returns the slash-separated path, relative to the sync root, of the synced file
// that info describes, and "" when info is nil or no synced file is it.
func syncedPath(ctx context.Context, b *bundle.Bundle, opts sync.SyncOptions, info os.FileInfo) (string, error) {
	if info == nil || !info.Mode().IsRegular() {
		return "", nil
	}
	files, err := sync.SyncedFiles(ctx, opts)
	if err != nil {
		return "", err
	}
	for _, f := range files {
		// Compare sizes first, so that only the few files it could be are opened.
		if size, ok := f.Size(); !ok || size != info.Size() {
			continue
		}
		candidate, err := os.Stat(filepath.Join(b.SyncRootPath, filepath.FromSlash(f.Relative)))
		if err == nil && os.SameFile(candidate, info) {
			return f.Relative, nil
		}
	}
	return "", nil
}
