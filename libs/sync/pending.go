package sync

import (
	"context"
	"slices"
	"time"
)

// HasPendingChanges reports whether the next sync with opts would upload or delete anything.
// It compares the local files with the local sync snapshot and makes no workspace call; with no
// usable snapshot it returns true, since the sync then uploads everything. A change to the file at
// path ignore, relative to the sync root, doesn't count.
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
