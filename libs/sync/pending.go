package sync

import "context"

// HasPendingChanges reports whether an incremental sync with opts would upload or delete
// anything, going by the local sync snapshot: a file added, removed, or modified since the last
// sync, or a missing snapshot. It syncs nothing and makes no workspace call. This catches what
// a content hash of the files can't: the remote side moving away from them, as after a
// "bundle sync" of other edits or a sync that failed partway.
func HasPendingChanges(ctx context.Context, opts SyncOptions) (bool, error) {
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
	change, err := snapshot.diff(ctx, files, protected)
	if err != nil {
		return false, err
	}
	return !change.IsEmpty(), nil
}
