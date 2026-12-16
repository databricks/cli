package dresources

import (
	"context"

	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/cli/libs/sync"
	"github.com/databricks/databricks-sdk-go"
)

// ResourceFiles reports the bundle's source files and artifacts in the plan and records their
// ContentHash in the state. It uploads nothing and makes no workspace call: the deploy's file
// sync and artifact upload do that, as they did before the node existed.
//
// The plan updates the node when the deploy would upload something: when the local sync
// snapshot's modification times show a synced file added, changed or removed (or there is no
// snapshot), or when ContentHash changed, as for an artifact with new bytes. Otherwise it is
// skipped and records nothing. Since one hash covers both, a synced file whose bytes changed but
// whose modification time didn't, such as one copied with `cp -p`, also plans an update, while
// the sync uploads nothing for it, as on main.
type ResourceFiles struct{}

type FilesState struct {
	RemotePath  string `json:"remote_path"`
	ContentHash string `json:"content_hash"`
}

// FilesRemote has no content hash: the workspace keeps none to read back.
type FilesRemote struct {
	RemotePath string `json:"remote_path"`

	// FilesChanged is whether the deploy's incremental sync would upload or delete a file, going
	// by the local sync snapshot. It is not part of the state.
	FilesChanged bool `json:"files_changed,omitempty"`
}

type filesSyncOptionsType struct{}

type filesSyncOptions struct {
	opts   sync.SyncOptions
	ignore string
}

// WithFilesSyncOptions attaches the bundle's sync options, which [ResourceFiles] reads the local
// sync snapshot with to tell whether the deploy's sync would change anything. The options'
// RemotePath must be the state's. A change to the file at the slash-separated path ignore,
// relative to the sync root, such as a plan file the command itself writes, doesn't count; pass
// "" for none. Without the options, only a ContentHash change plans an update.
func WithFilesSyncOptions(ctx context.Context, opts sync.SyncOptions, ignore string) context.Context {
	return context.WithValue(ctx, filesSyncOptionsType{}, filesSyncOptions{opts: opts, ignore: ignore})
}

type filesChangedType struct{}

type givenFilesChanged struct {
	remotePath string
	changed    bool
}

// WithFilesChanged tells [ResourceFiles] whether the deploy's sync changes files at remotePath,
// for a caller that read the local sync snapshot before its own sync updated it. DoRead for that
// path then uses changed instead of reading the snapshot.
func WithFilesChanged(ctx context.Context, remotePath string, changed bool) context.Context {
	return context.WithValue(ctx, filesChangedType{}, givenFilesChanged{remotePath: remotePath, changed: changed})
}

func (*ResourceFiles) New(_ *databricks.WorkspaceClient) *ResourceFiles {
	return &ResourceFiles{}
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

// DoRead reads no workspace object: it reports whether the deploy's sync would upload or delete
// files, from WithFilesChanged when attached for id, otherwise from the local sync snapshot.
func (*ResourceFiles) DoRead(ctx context.Context, id string) (*FilesRemote, error) {
	remote := &FilesRemote{RemotePath: id, FilesChanged: false}
	if given, ok := ctx.Value(filesChangedType{}).(givenFilesChanged); ok && given.remotePath == id {
		remote.FilesChanged = given.changed
		return remote, nil
	}
	attached, ok := ctx.Value(filesSyncOptionsType{}).(filesSyncOptions)
	if !ok || attached.opts.RemotePath != id {
		return remote, nil
	}
	changed, err := sync.HasPendingChanges(ctx, attached.opts, attached.ignore)
	if err != nil {
		return nil, err
	}
	remote.FilesChanged = changed
	return remote, nil
}

// OverrideChangeDesc plans an update when the synced files changed while ContentHash didn't, as
// for a file whose modification time moved with the same bytes.
func (*ResourceFiles) OverrideChangeDesc(_ context.Context, path *structpath.PathNode, change *ChangeDesc, remote *FilesRemote) error {
	if path.String() == "content_hash" && change.Action == deployplan.Skip && remote != nil && remote.FilesChanged {
		change.Action = deployplan.Update
		change.Reason = reasonFilesChanged
	}
	return nil
}

// reasonFilesChanged marks the update of an unchanged ContentHash that the local sync snapshot asks for.
const reasonFilesChanged = "files_changed"

func (*ResourceFiles) DoCreate(_ context.Context, state *FilesState) (string, *FilesRemote, error) {
	return state.RemotePath, nil, nil
}

// DoUpdate records the new state; a RemotePath change recreates the resource instead.
func (*ResourceFiles) DoUpdate(_ context.Context, _ string, _ *FilesState, _ *PlanEntry) (*FilesRemote, error) {
	return nil, nil
}

// DoDelete is omitted: removing the node only drops its state, and leaves the files in place.
// bundle destroy deletes them with the bundle root when workspace.file_path is under it.
