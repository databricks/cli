package dresources

import (
	"context"
	"errors"
	"fmt"

	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/libs/sync"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/service/workspace"
)

// ResourceFiles syncs the bundle's source files to RemotePath. The files themselves are not
// in its state: ContentHash stands for them, so a change to any file plans an update.
//
// The update syncs incrementally, and that sync picks files by modification time from the local
// snapshot. When the hash changed but that sync finds nothing to do, as for a file rewritten
// with its old modification time, such as one copied with `cp -p`, DoUpdate runs a full sync
// instead (see DoUpdate). Known limit: such a file edited together with another, newer one is not
// uploaded, since the incremental sync then uploads the other one and no full sync runs. A create
// that finds the directory has the same limit.
//
// The resource only syncs. What the bundle deploy does around the sync stays with the caller
// that registers this node and attaches the sync options, since only it has the bundle: skipping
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

type filesSyncResultType struct{}

// FilesSyncResult is what the sync of [ResourceFiles] did, for the deploy to report.
type FilesSyncResult struct {
	// Synced is set once a sync completed.
	Synced bool
	// Counts are what the completed sync uploaded and deleted.
	Counts sync.FileCounts
	// Err is the error of the last sync that failed, for the deploy to explain, as for a
	// permission error on the workspace path.
	Err error
}

type filesSyncedHookType struct{}

// WithFilesSyncedHook has [ResourceFiles] run hook once a create or update synced the files,
// before the nodes that wait for it run, such as to set the permissions of a directory the sync
// created.
func WithFilesSyncedHook(ctx context.Context, hook func(context.Context) error) context.Context {
	return context.WithValue(ctx, filesSyncedHookType{}, hook)
}

type filesSyncedSinceDeployType struct{}

// WithFilesSyncedSinceDeploy tells [ResourceFiles] that a sync outside the deploy, such as
// "bundle sync", uploaded files since the last deploy. An update whose incremental sync then
// finds nothing to do takes the workspace to match, and skips the full sync it would run for a
// file rewritten with its old modification time.
func WithFilesSyncedSinceDeploy(ctx context.Context) context.Context {
	return context.WithValue(ctx, filesSyncedSinceDeployType{}, true)
}

// syncError is a sync that failed after the sync's own per-file retries. IsAlreadyRetried tells
// the engine's update wrapper not to repeat the whole sync; the create wrapper repeats only
// errors marked retrySafe, which this isn't. It unwraps, so the API error's details still print.
type syncError struct {
	err error
}

func (e *syncError) Error() string { return e.err.Error() }

func (e *syncError) Unwrap() error { return e.err }

// IsAlreadyRetried reports whether err comes from a step that already retried its own requests,
// so repeating the step would only multiply those retries.
func IsAlreadyRetried(err error) bool {
	_, ok := errors.AsType[*syncError](err)
	return ok
}

// WithFilesSyncResult has [ResourceFiles] store the result of its sync in result. It stays zero
// when the plan skips the node.
func WithFilesSyncResult(ctx context.Context, result *FilesSyncResult) context.Context {
	return context.WithValue(ctx, filesSyncResultType{}, result)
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
	obj, err := r.client.Workspace.GetStatusByPath(ctx, id)
	if err != nil {
		return nil, err
	}
	// The files can't be under anything else, so a skip would leave them missing. Sync accepts a
	// Repo root as its remote path.
	if obj.ObjectType != workspace.ObjectTypeDirectory && obj.ObjectType != workspace.ObjectTypeRepo {
		return nil, fmt.Errorf("%s is a %s, not a directory", id, obj.ObjectType)
	}
	return &FilesRemote{RemotePath: id}, nil
}

// DoCreate syncs the files (see sync). A failed sync is not repeated: the sync already retried
// each file, and the next deploy syncs what this one left out.
func (r *ResourceFiles) DoCreate(ctx context.Context, state *FilesState) (string, *FilesRemote, error) {
	if _, err := r.sync(ctx, state.RemotePath, false); err != nil {
		return "", nil, err
	}
	if err := runSyncedHook(ctx); err != nil {
		return "", nil, err
	}
	return state.RemotePath, nil, nil
}

func runSyncedHook(ctx context.Context) error {
	if hook, ok := ctx.Value(filesSyncedHookType{}).(func(context.Context) error); ok {
		return hook(ctx)
	}
	return nil
}

// DoUpdate runs for a ContentHash change, since a RemotePath change recreates the resource, and
// for an update the deploy adds while the hash still matches: when the local sync snapshot has
// changes left (after "bundle sync" or a failed sync) or is missing, or when a saved plan has no
// files entry. The incremental sync then uploads what the snapshot finds changed, or every file
// without one.
//
// The incremental sync uploads a file only when its modification time moved, while the hash covers
// its bytes. When it found nothing to do, as for a file rewritten with its old modification time,
// a full sync uploads every file, so the hash the state records matches the workspace. That is
// skipped when a sync outside the deploy uploaded files since it (see WithFilesSyncedSinceDeploy),
// which is why the incremental sync then found nothing.
func (r *ResourceFiles) DoUpdate(ctx context.Context, id string, _ *FilesState, _ *PlanEntry) (*FilesRemote, error) {
	counts, err := r.sync(ctx, id, false)
	if err != nil {
		return nil, err
	}
	_, syncedSinceDeploy := ctx.Value(filesSyncedSinceDeployType{}).(bool)
	if counts.Uploaded == 0 && counts.Deleted == 0 && !syncedSinceDeploy {
		if _, err := r.sync(ctx, id, true); err != nil {
			return nil, err
		}
	}
	return nil, runSyncedHook(ctx)
}

// DoDelete is omitted: removing the node only drops its state, and leaves the files in place.
// bundle destroy deletes them with the bundle root when workspace.file_path is under it.

// sync uploads the local files to remotePath. While the remote directory exists, it starts from
// the local sync snapshot, as files.Upload did, so files removed locally are removed remotely too;
// that covers a deployment that uploaded with files.Upload before it got this node. Without the
// directory, the files the snapshot lists are gone too, so it starts from no snapshot and uploads
// every file, as it does with forceFull set. Create and update both check: the directory can be
// deleted after the plan read it. It returns what the sync uploaded and deleted.
func (r *ResourceFiles) sync(ctx context.Context, remotePath string, forceFull bool) (sync.FileCounts, error) {
	opts, ok := ctx.Value(filesSyncOptionsType{}).(sync.SyncOptions)
	if !ok {
		return sync.FileCounts{}, errors.New("internal error: no sync options attached to the context")
	}
	if opts.RemotePath != remotePath {
		return sync.FileCounts{}, fmt.Errorf("internal error: the sync options are for %s, not %s", opts.RemotePath, remotePath)
	}

	obj, err := r.client.Workspace.GetStatusByPath(ctx, remotePath)
	if err != nil && !apierr.IsMissing(err) {
		// A read: the create wrapper may repeat it.
		return sync.FileCounts{}, retrySafe(err)
	}
	missing := apierr.IsMissing(err)
	if !missing && obj.ObjectType != workspace.ObjectTypeDirectory && obj.ObjectType != workspace.ObjectTypeRepo {
		return sync.FileCounts{}, fmt.Errorf("%s is a %s, not a directory", remotePath, obj.ObjectType)
	}
	full := forceFull || missing

	opts.WorkspaceClient = r.client
	opts.Full = full
	// The status read above already checked an existing path. A missing one is left to the
	// sync's own check, which creates it.
	remoteChecked := !missing
	opts.NoValidateRemotePath = remoteChecked

	if full {
		// Without the stale snapshot, a retry after a partial upload, which finds the directory and
		// syncs incrementally, still uploads every file.
		err := sync.RemoveSnapshot(opts)
		if err != nil {
			return sync.FileCounts{}, err
		}
	}

	s, err := sync.New(ctx, opts)
	if err != nil {
		return sync.FileCounts{}, err
	}
	defer s.Close()

	_, err = s.RunOnce(ctx)
	counts := s.FileCounts()
	if result, ok := ctx.Value(filesSyncResultType{}).(*FilesSyncResult); ok {
		if err != nil {
			// Also clears a success an earlier pass of the same update recorded.
			*result = FilesSyncResult{Synced: false, Counts: sync.FileCounts{Uploaded: 0, Deleted: 0}, Err: err}
		} else {
			*result = FilesSyncResult{Synced: true, Counts: counts, Err: nil}
		}
	}
	if err != nil {
		return counts, &syncError{err: err}
	}
	return counts, nil
}
