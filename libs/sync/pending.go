package sync

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"slices"
	"time"
)

// HasPendingChanges reports whether an incremental sync with opts would upload or delete
// anything, going by the local sync snapshot: a file added, removed, or modified since the last
// sync. It syncs nothing and makes no workspace call. This catches what a content hash of the
// files can't: the remote side moving away from them, as after a "bundle sync" of other edits or
// a sync that failed partway.
//
// A snapshot that is missing, or that was rebuilt from the deployment state (as on a fresh
// checkout), has no record of what the workspace holds, so it counts as pending: the sync then
// uploads every file, as a deploy did before the files node, which restores files edited or
// deleted in the workspace.
//
// A change to the file at the slash-separated path ignore, relative to the sync root, doesn't
// count. Leaving that file out of opts instead would read as its deletion.
func HasPendingChanges(ctx context.Context, opts SyncOptions, ignore string) (bool, error) {
	protected, err := normalizeProtectedPaths(opts.ProtectedPaths)
	if err != nil {
		return false, err
	}
	files, err := SyncedFiles(ctx, opts)
	if err != nil {
		return false, err
	}
	// The snapshot is named after the host, which New takes from the client.
	if err := resolveSnapshotHost(&opts); err != nil {
		return false, err
	}
	snapshot, err := loadOrNewSnapshot(ctx, &opts)
	if err != nil {
		return false, err
	}
	// A sync with no files to upload saves no snapshot, so a missing one is then expected.
	if snapshot.New && len(files) == 0 {
		return false, nil
	}
	if snapshot.New || mtimesReset(snapshot.SnapshotState) {
		return true, nil
	}
	ignoredRemote, ignoredBefore := snapshot.LocalToRemoteNames[ignore]
	change, err := snapshot.diff(ctx, files, protected)
	if err != nil {
		return false, err
	}
	if ignore != "" {
		// Puts name local files, deletes their remote names.
		change.put = slices.DeleteFunc(change.put, func(local string) bool { return local == ignore })
		change.delete = slices.DeleteFunc(change.delete, func(remote string) bool {
			return ignoredBefore && remote == ignoredRemote
		})
	}
	return !change.IsEmpty(), nil
}

// mtimesReset reports whether every recorded modification time is the one
// ResetLastModifiedTimes sets.
func mtimesReset(state *SnapshotState) bool {
	if len(state.LastModifiedTimes) == 0 {
		return false
	}
	for _, mtime := range state.LastModifiedTimes {
		if !mtime.Equal(time.Unix(0, 0)) {
			return false
		}
	}
	return true
}

// SnapshotSavedAt returns when the local sync snapshot for opts was last saved, which a sync
// does whenever it uploaded or deleted something, and false when there is none.
func SnapshotSavedAt(opts SyncOptions) (time.Time, bool, error) {
	if err := resolveSnapshotHost(&opts); err != nil {
		return time.Time{}, false, err
	}
	path, err := SnapshotPath(&opts)
	if err != nil {
		return time.Time{}, false, err
	}
	info, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return time.Time{}, false, nil
	}
	if err != nil {
		return time.Time{}, false, err
	}
	return info.ModTime(), true, nil
}
