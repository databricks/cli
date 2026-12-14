package dresources

import (
	"context"
	"errors"
	"fmt"

	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/libs/sync"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/apierr"
)

// ResourceFiles syncs the bundle's source files to RemotePath. The files themselves are not
// in its state: ContentHash stands for them, so a change to any file plans an update.
//
// Known limit: the update syncs incrementally, and that sync picks files by modification time
// from the local snapshot, as files.Upload does. A content change that leaves the time unchanged
// or older, such as `cp -p` or a deploy from another machine in between, uploads nothing while
// the state still records the new ContentHash, so later plans skip until a file changes again.
//
// The resource only syncs. What files.Upload does around its sync stays with the caller that
// registers this node and attaches the sync options, since only it has the bundle: skipping
// source-linked deployments, the progress OutputHandler (on the options), recording b.Files and
// b.FileCounts, and reporting fs.ErrPermission as a possible permission problem.
type ResourceFiles struct {
	client *databricks.WorkspaceClient
}

type FilesState struct {
	RemotePath  string `json:"remote_path"`
	ContentHash string `json:"content_hash"`
}

// FilesRemote has no content hash: the workspace keeps none to read back.
type FilesRemote struct {
	RemotePath string `json:"remote_path"`
}

type filesSyncOptionsType struct{}

// WithFilesSyncOptions attaches the bundle's sync options, which [ResourceFiles] runs its sync
// with. The options hold the local sync root, which on DBR is backed by the workspace file
// system and so can't be rebuilt from a path in the state or plan file, and the location of
// the local incremental sync snapshot. The options' RemotePath must be the state's, since their
// ProtectedPaths are relative to it. Their WorkspaceClient is ignored: the sync goes through the
// engine's client.
func WithFilesSyncOptions(ctx context.Context, opts sync.SyncOptions) context.Context {
	return context.WithValue(ctx, filesSyncOptionsType{}, opts)
}

func (*ResourceFiles) New(client *databricks.WorkspaceClient) *ResourceFiles {
	return &ResourceFiles{client: client}
}

func (*ResourceFiles) PrepareState(input *resources.Files) *FilesState {
	return &FilesState{
		RemotePath:  input.RemotePath,
		ContentHash: input.ContentHash,
	}
}

func (*ResourceFiles) RemapState(remote *FilesRemote) *FilesState {
	return &FilesState{
		RemotePath:  remote.RemotePath,
		ContentHash: "",
	}
}

// DoRead checks that the synced directory still exists; a missing one plans a create.
func (r *ResourceFiles) DoRead(ctx context.Context, id string) (*FilesRemote, error) {
	_, err := r.client.Workspace.GetStatusByPath(ctx, id)
	if err != nil {
		return nil, err
	}
	return &FilesRemote{RemotePath: id}, nil
}

// DoCreate syncs from the local sync snapshot while the remote directory exists, as when a
// deployment that uploaded with files.Upload first gets this node, so files removed locally are
// still removed remotely. Without the directory, the snapshot's files are gone too, so it uploads
// every file. It is retry safe: repeating the sync uploads what the failed one left out.
func (r *ResourceFiles) DoCreate(ctx context.Context, state *FilesState) (string, *FilesRemote, error) {
	_, err := r.client.Workspace.GetStatusByPath(ctx, state.RemotePath)
	if err != nil && !apierr.IsMissing(err) {
		return "", nil, retrySafe(err)
	}
	err = r.sync(ctx, state.RemotePath, apierr.IsMissing(err))
	if err != nil {
		return "", nil, retrySafe(err)
	}
	return state.RemotePath, nil, nil
}

// DoUpdate runs only for a ContentHash change, since a RemotePath change recreates the resource.
func (r *ResourceFiles) DoUpdate(ctx context.Context, id string, _ *FilesState, _ *PlanEntry) (*FilesRemote, error) {
	return nil, r.sync(ctx, id, false)
}

// DoDelete is omitted: removing the node only drops its state, and leaves the files in place.
// bundle destroy deletes them with the bundle root when workspace.file_path is under it.

// sync uploads the local files to remotePath. Unless full is set, it starts from the local sync
// snapshot, as files.Upload does. With full set, it starts from no snapshot and uploads every file.
func (r *ResourceFiles) sync(ctx context.Context, remotePath string, full bool) error {
	opts, ok := ctx.Value(filesSyncOptionsType{}).(sync.SyncOptions)
	if !ok {
		return errors.New("internal error: no sync options attached to the context")
	}
	if opts.RemotePath != remotePath {
		return fmt.Errorf("internal error: the sync options are for %s, not %s", opts.RemotePath, remotePath)
	}
	opts.WorkspaceClient = r.client
	opts.Full = full

	if full {
		// Without the stale snapshot, a retry after a partial upload, which finds the directory and
		// syncs incrementally, still uploads every file.
		err := sync.RemoveSnapshot(opts)
		if err != nil {
			return err
		}
	}

	s, err := sync.New(ctx, opts)
	if err != nil {
		return err
	}
	defer s.Close()

	_, err = s.RunOnce(ctx)
	return err
}
