package sync

import (
	"context"
	"errors"
	"fmt"
	stdsync "sync"
	"time"

	"github.com/databricks/cli/libs/filer"
	"github.com/databricks/cli/libs/fileset"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/retry"
	"github.com/databricks/cli/libs/vfs"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/service/iam"
)

type OutputHandler func(context.Context, <-chan Event)

// FileCounts reports how many files a sync run uploaded and deleted. A file
// whose remote name changed (e.g. a script converted to a notebook) is counted
// as both an upload and a delete, because that is what the sync performs.
type FileCounts struct {
	Uploaded int
	Deleted  int
}

type SyncOptions struct {
	WorktreeRoot vfs.Path
	LocalRoot    vfs.Path
	Paths        []string
	Include      []string
	Exclude      []string

	// ProtectedPaths are slash-separated paths, relative to LocalRoot and
	// RemotePath, whose remote copies another writer owns (for example, a
	// deployment's state and lock under the synced directory). Sync never
	// uploads or deletes them, or anything under them. New cleans them and
	// rejects entries that name no path under the root: empty, ".", absolute,
	// or leaving it through "..". On Windows it also rejects entries with a
	// backslash or a drive letter.
	ProtectedPaths []string

	RemotePath string

	Full bool

	SnapshotBasePath string

	PollInterval time.Duration

	WorkspaceClient *databricks.WorkspaceClient

	CurrentUser *iam.User

	Host string

	OutputHandler OutputHandler

	DryRun bool

	NoValidateRemotePath bool
}

type Sync struct {
	*SyncOptions

	fileList *FileList

	snapshot *Snapshot
	filer    filer.Filer

	// Synchronization progress events are sent to this event notifier.
	notifier EventNotifier
	seq      int

	// fileCounts holds the counts from the most recent run. Kept here rather than
	// derived from the event stream because the notifier is a no-op unless the
	// caller supplies an OutputHandler.
	fileCounts FileCounts

	// snapshotFileLacksID is set while the snapshot file on disk is one an older CLI
	// saved without the remote object ID, which New has since set on the snapshot.
	snapshotFileLacksID bool

	// WaitGroup is automatically created when an output handler is provided in the SyncOptions.
	// Close call is required to ensure the output handler goroutine handles all events in time.
	outputWaitGroup *stdsync.WaitGroup
}

// New initializes and returns a new [Sync] instance.
func New(ctx context.Context, opts SyncOptions) (*Sync, error) {
	protected, err := normalizeProtectedPaths(opts.ProtectedPaths)
	if err != nil {
		return nil, err
	}
	opts.ProtectedPaths = protected

	fileList, err := NewFileList(ctx, opts.WorktreeRoot, opts.LocalRoot, opts.Paths, opts.Include, opts.Exclude)
	if err != nil {
		return nil, err
	}

	WriteGitIgnore(ctx, opts.LocalRoot.Native())

	var remoteObjectID int64
	remotePathMissing := false
	if !opts.NoValidateRemotePath {
		// Verify that the remote path we're about to synchronize to is valid and allowed.
		remoteObjectID, remotePathMissing, err = EnsureRemotePathIsUsable(ctx, opts.WorkspaceClient, opts.RemotePath, opts.CurrentUser, opts.DryRun, func() error {
			// The snapshot file describes files that are gone. Remove it before the remote
			// path is created again: a snapshot from an older CLI has no object ID that
			// tells it apart from the new directory, so if this run fails or is interrupted
			// before it saves a new snapshot (and "bundle validate" never saves), the next
			// run would trust it. The lookup got a response, so the host is resolved by now.
			opts.Host = opts.WorkspaceClient.Config.Host
			return RemoveSnapshot(&opts)
		})
		if err != nil {
			return nil, err
		}
	}

	// TODO: The host may be late-initialized in certain Azure setups where we
	// specify the workspace by its resource ID. tracked in: https://databricks.atlassian.net/browse/DECO-194
	opts.Host = opts.WorkspaceClient.Config.Host
	if opts.Host == "" {
		return nil, errors.New("failed to resolve host for snapshot")
	}

	// For full sync, we start with an empty snapshot.
	// For incremental sync, we try to load an existing snapshot to start from.
	// A snapshot of a remote path that was missing is stale: the path was deleted
	// after the last sync (e.g. in the workspace UI), so every file has to be
	// uploaded again (https://github.com/databricks/cli/issues/1976).
	var snapshot *Snapshot
	if opts.Full || remotePathMissing {
		snapshot, err = newSnapshot(ctx, &opts)
		if err != nil {
			return nil, fmt.Errorf("unable to instantiate new sync snapshot: %w", err)
		}
	} else {
		snapshot, err = loadOrNewSnapshot(ctx, &opts, remoteObjectID)
		if err != nil {
			return nil, fmt.Errorf("unable to load sync snapshot: %w", err)
		}
	}

	// A snapshot from an older CLI gets the ID when it is saved, which RunOnce does
	// even when there is nothing to sync.
	snapshotFileLacksID := !snapshot.New && snapshot.RemoteObjectID == 0 && remoteObjectID != 0
	snapshot.RemoteObjectID = remoteObjectID

	workspaceFiler, err := filer.NewWorkspaceFilesClient(opts.WorkspaceClient, opts.RemotePath)
	if err != nil {
		return nil, err
	}
	filer := retry.Filer(workspaceFiler)

	var notifier EventNotifier
	outputWaitGroup := &stdsync.WaitGroup{}
	if opts.OutputHandler != nil {
		ch := make(chan Event, MaxRequestsInFlight)
		notifier = &ChannelNotifier{ch}
		outputWaitGroup.Go(func() {
			opts.OutputHandler(ctx, ch)
		})
	} else {
		notifier = &NopNotifier{}
	}

	return &Sync{
		SyncOptions: &opts,

		fileList:            fileList,
		snapshot:            snapshot,
		snapshotFileLacksID: snapshotFileLacksID,
		filer:               filer,
		notifier:            notifier,
		outputWaitGroup:     outputWaitGroup,
		seq:                 0,
	}, nil
}

func (s *Sync) Close() {
	if s.notifier == nil {
		return
	}
	s.notifier.Close()
	s.notifier = nil
	s.outputWaitGroup.Wait()
}

func (s *Sync) notifyStart(ctx context.Context, d diff) {
	// If this is not the initial iteration we can ignore no-ops.
	if s.seq > 0 && d.IsEmpty() {
		return
	}
	s.notifier.Notify(ctx, newEventStart(s.seq, d.put, d.delete, s.DryRun))
}

func (s *Sync) notifyProgress(ctx context.Context, action EventAction, path string, progress float32) {
	s.notifier.Notify(ctx, newEventProgress(s.seq, action, path, progress, s.DryRun))
}

func (s *Sync) notifyComplete(ctx context.Context, d diff) {
	// If this is not the initial iteration we can ignore no-ops.
	if s.seq > 0 && d.IsEmpty() {
		return
	}
	s.notifier.Notify(ctx, newEventComplete(s.seq, d.put, d.delete, s.DryRun))
	s.seq++
}

// Upload all files in the file tree rooted at the local path configured in the
// SyncOptions to the remote path configured in the SyncOptions.
//
// Returns the list of files tracked (and synchronized) by the syncer during the run,
// and an error if any occurred.
func (s *Sync) RunOnce(ctx context.Context) ([]fileset.File, error) {
	files, err := s.GetFileList(ctx)
	if err != nil {
		return files, err
	}

	change, err := s.snapshot.diff(ctx, files, s.ProtectedPaths)
	if err != nil {
		return files, err
	}
	s.fileCounts = FileCounts{Uploaded: len(change.put), Deleted: len(change.delete)}

	s.notifyStart(ctx, change)
	if change.IsEmpty() && !change.resetMtimes {
		// Save the ID even with nothing to sync: until the file has it, a deploy after
		// the directory was deleted and created again would trust this snapshot.
		if s.snapshotFileLacksID && !s.DryRun {
			err = s.snapshot.Save(ctx)
			if err != nil {
				log.Errorf(ctx, "cannot store snapshot: %s", err)
				return files, err
			}
			s.snapshotFileLacksID = false
		}
		s.notifyComplete(ctx, change)
		return files, nil
	}

	err = s.applyDiff(ctx, change)
	if err != nil {
		return files, err
	}

	if !s.DryRun {
		err = s.snapshot.Save(ctx)
		if err != nil {
			log.Errorf(ctx, "cannot store snapshot: %s", err)
			return files, err
		}
		s.snapshotFileLacksID = false
	}

	s.notifyComplete(ctx, change)
	return files, nil
}

// FileCounts returns the upload and delete counts from the most recent run.
func (s *Sync) FileCounts() FileCounts {
	return s.fileCounts
}

// GetFileList returns the local files selected for sync, without syncing them.
func (s *Sync) GetFileList(ctx context.Context) ([]fileset.File, error) {
	files, err := s.fileList.Files(ctx)
	if err != nil {
		return nil, err
	}
	return withoutProtected(files, s.ProtectedPaths), nil
}

func (s *Sync) RunContinuous(ctx context.Context) error {
	ticker := time.NewTicker(s.PollInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
			_, err := s.RunOnce(ctx)
			if err != nil {
				return err
			}
		}
	}
}
