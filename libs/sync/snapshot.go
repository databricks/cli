package sync

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/databricks/cli/libs/atomicfile"
	"github.com/databricks/cli/libs/fileset"
	"github.com/databricks/cli/libs/log"
)

// Bump it up every time a potentially breaking change is made to the snapshot schema
const LatestSnapshotVersion = "v1"

// A snapshot is a persistent store of knowledge this CLI has about state of files
// in the remote repo. We use the last modified times (mtime) of files to determine
// whether a files need to be updated in the remote repo.
//
// 1. Any stale files in the remote repo are updated. That is if the last modified
// time recorded in the snapshot is less than the actual last modified time of the file
//
// 2. Any files present in snapshot but absent locally are deleted from remote path
//
// Changing either the databricks workspace (ie Host) or the remote path (ie RemotePath)
// local files are being synced to will make this CLI switch to a different
// snapshot for persisting/loading sync state
type Snapshot struct {
	// Path where this snapshot was loaded from and will be saved to.
	// Intentionally not part of the snapshot state because it may be moved by the user.
	snapshotPath string

	// localRoot is the absolute sync root. Save recreates a deleted .databricks
	// only below it.
	localRoot string

	// New indicates if this is a fresh snapshot or if it was loaded from disk.
	New bool `json:"-"`

	// version for snapshot schema. Only snapshots matching the latest snapshot
	// schema version are used and older ones are invalidated (by deleting them)
	Version string `json:"version"`

	// hostname of the workspace this snapshot is for
	Host string `json:"host"`

	// Path in workspace for project repo
	RemotePath string `json:"remote_path"`

	// Object ID of the directory at RemotePath when this snapshot was saved. Not
	// in snapshots saved by older CLI versions.
	RemoteObjectID int64 `json:"remote_object_id,omitempty"`

	*SnapshotState
}

const syncSnapshotDirName = "sync-snapshots"

func NewSnapshot(localFiles []fileset.File, opts *SyncOptions) (*Snapshot, error) {
	snapshotPath, err := SnapshotPath(opts)
	if err != nil {
		return nil, err
	}

	snapshotState, err := NewSnapshotState(localFiles)
	if err != nil {
		return nil, err
	}

	// Reset last modified times to make sure all files are synced
	snapshotState.ResetLastModifiedTimes()

	return &Snapshot{
		snapshotPath:  snapshotPath,
		localRoot:     opts.LocalRoot.Native(),
		New:           true,
		Version:       LatestSnapshotVersion,
		Host:          opts.Host,
		RemotePath:    opts.RemotePath,
		SnapshotState: snapshotState,
	}, nil
}

func GetFileName(host, remotePath string) string {
	hash := md5.Sum([]byte(host + remotePath))
	hashString := hex.EncodeToString(hash[:])
	return hashString[:16] + ".json"
}

// Compute path of the snapshot file on the local machine
// The file name for unique for a tuple of (host, remotePath)
// precisely it's the first 16 characters of md5(concat(host, remotePath))
func SnapshotPath(opts *SyncOptions) (string, error) {
	snapshotDir := filepath.Join(opts.SnapshotBasePath, syncSnapshotDirName)
	if _, err := os.Stat(snapshotDir); errors.Is(err, fs.ErrNotExist) {
		err = os.MkdirAll(snapshotDir, 0o755)
		if err != nil {
			return "", fmt.Errorf("failed to create config directory: %w", err)
		}
	}
	fileName := GetFileName(opts.Host, opts.RemotePath)
	return filepath.Join(snapshotDir, fileName), nil
}

func newSnapshot(ctx context.Context, opts *SyncOptions) (*Snapshot, error) {
	path, err := SnapshotPath(opts)
	if err != nil {
		return nil, err
	}

	return &Snapshot{
		snapshotPath: path,
		localRoot:    opts.LocalRoot.Native(),
		New:          true,

		Version:    LatestSnapshotVersion,
		Host:       opts.Host,
		RemotePath: opts.RemotePath,
		SnapshotState: &SnapshotState{
			LastModifiedTimes:  make(map[string]time.Time),
			LocalToRemoteNames: make(map[string]string),
			RemoteToLocalNames: make(map[string]string),
		},
	}, nil
}

func (s *Snapshot) Save(ctx context.Context) error {
	// persist snapshot to disk
	bytes, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return fmt.Errorf("failed to json marshal in-memory snapshot: %w", err)
	}
	err = atomicfile.Write(s.snapshotPath, bytes, 0o644)
	if errors.Is(err, fs.ErrNotExist) && s.recreateSnapshotDir(ctx) {
		err = atomicfile.Write(s.snapshotPath, bytes, 0o644)
	}
	if err != nil {
		return fmt.Errorf("failed to write sync snapshot to disk: %v", err) //nolint:errorlint // files.Upload treats fs.ErrPermission as a workspace permission problem; this is a local file
	}
	return nil
}

// recreateSnapshotDir recreates the snapshot directory after the user deleted
// the .databricks directory that holds it (or a directory under it) while sync
// --watch was running, and reports whether it did. Only a .databricks below the
// sync root qualifies, so a state directory elsewhere (DATABRICKS_BUNDLE_TMP)
// or an unrelated ~/.databricks is never touched.
func (s *Snapshot) recreateSnapshotDir(ctx context.Context) bool {
	snapshotDir, err := filepath.Abs(filepath.Dir(s.snapshotPath))
	if err != nil {
		return false
	}
	stateDir := snapshotDir
	for filepath.Base(stateDir) != ".databricks" {
		parent := filepath.Dir(stateDir)
		if parent == stateDir {
			return false
		}
		stateDir = parent
	}
	rel, err := filepath.Rel(s.localRoot, stateDir)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return false
	}
	below, err := filepath.Rel(stateDir, snapshotDir)
	if err != nil {
		return false
	}

	// Modes match a fresh run. SnapshotPath creates sync-snapshots with 0o755,
	// and for `databricks sync` (.databricks/sync-snapshots) .databricks too.
	// For bundles, Bundle.LocalStateDir creates .databricks and the state
	// directories under it with 0o700.
	names := strings.Split(below, string(filepath.Separator))
	stateMode := os.FileMode(0o700)
	if len(names) == 1 {
		stateMode = 0o755
	}
	if err := mkdirExisting(stateDir, stateMode); err != nil {
		log.Debugf(ctx, "Cannot recreate %s: %s", filepath.ToSlash(stateDir), err)
		return false
	}
	WriteGitIgnore(ctx, filepath.Dir(stateDir))
	dir := stateDir
	for i, name := range names {
		dir = filepath.Join(dir, name)
		mode := os.FileMode(0o700)
		if i == len(names)-1 {
			mode = 0o755
		}
		if err := mkdirExisting(dir, mode); err != nil {
			log.Debugf(ctx, "Cannot recreate %s: %s", filepath.ToSlash(dir), err)
			return false
		}
	}
	return true
}

// mkdirExisting creates dir unless it exists. It never creates a parent: when
// the user deletes the sync root while this runs, a recursive mkdir would
// bring the root back, so the missing parent must fail the recovery instead.
func mkdirExisting(dir string, mode os.FileMode) error {
	err := os.Mkdir(dir, mode)
	if errors.Is(err, fs.ErrExist) {
		return nil
	}
	return err
}

// loadOrNewSnapshot loads the snapshot for opts, or returns a new one if there is
// none or it does not apply to the directory with object ID remoteObjectID. A
// snapshot saved without an object ID is loaded with its mtimes reset.
func loadOrNewSnapshot(ctx context.Context, opts *SyncOptions, remoteObjectID int64) (*Snapshot, error) {
	snapshot, err := newSnapshot(ctx, opts)
	if err != nil {
		return nil, err
	}

	// Snapshot file not found. We return the new copy.
	if _, err := os.Stat(snapshot.snapshotPath); errors.Is(err, fs.ErrNotExist) {
		return snapshot, nil
	}

	bytes, err := os.ReadFile(snapshot.snapshotPath)
	if err != nil {
		return nil, fmt.Errorf("failed to read sync snapshot from disk: %w", err)
	}

	var fromDisk Snapshot
	err = json.Unmarshal(bytes, &fromDisk)
	if err != nil {
		return nil, fmt.Errorf("failed to json unmarshal persisted snapshot: %w", err)
	}

	// invalidate old snapshot with schema versions
	if fromDisk.Version != LatestSnapshotVersion {
		log.Warnf(ctx, "Did not load existing snapshot because its version is %s while the latest version is %s", snapshot.Version, LatestSnapshotVersion)
		return newSnapshot(ctx, opts)
	}

	// A different directory at the remote path means it was deleted and created again
	// since this snapshot was saved, so the files it lists are gone. Anything can create
	// it again before the sync runs: the deploy lock or artifact upload when they live
	// under it, another checkout, or a user (https://github.com/databricks/cli/issues/1976).
	if fromDisk.RemoteObjectID != 0 && fromDisk.RemoteObjectID != remoteObjectID {
		log.Debugf(ctx, "Did not load existing snapshot because it was saved for object ID %d at %s, which now has object ID %d", fromDisk.RemoteObjectID, opts.RemotePath, remoteObjectID)
		return snapshot, nil
	}

	// unmarshal again over the existing snapshot instance
	err = json.Unmarshal(bytes, &snapshot)
	if err != nil {
		return nil, fmt.Errorf("failed to json unmarshal persisted snapshot: %w", err)
	}

	// Ensure that all paths are slash-separated upon loading
	// an existing snapshot file. If it was created by an older
	// CLI version (<= v0.220.0), it may contain backslashes.
	snapshot.SnapshotState = snapshot.ToSlash()

	// A snapshot from an older CLI has no ID, so it cannot tell whether the directory
	// at the remote path is the one it was saved for: after that directory was deleted,
	// an older CLI created it again empty and kept the snapshot. Resetting the mtimes
	// uploads every file once and keeps the file list, so files removed locally are
	// still deleted remotely. This costs one full upload per target after the upgrade,
	// and again after each save by an older CLI.
	if fromDisk.RemoteObjectID == 0 && remoteObjectID != 0 {
		log.Debugf(ctx, "Uploading all files again because the existing snapshot for %s has no object ID", opts.RemotePath)
		snapshot.ResetLastModifiedTimes()
	}

	snapshot.New = false
	return snapshot, nil
}

func (s *Snapshot) diff(ctx context.Context, all []fileset.File, protected []string) (diff, error) {
	currentState := s.SnapshotState
	if err := currentState.validate(); err != nil {
		return diff{}, fmt.Errorf("error parsing existing sync state. Please delete your existing sync snapshot file (%s) and retry: %w", s.snapshotPath, err)
	}

	targetState, reset, err := newSnapshotStateFrom(all, currentState)
	if err != nil {
		return diff{}, fmt.Errorf("error while computing new sync state: %w", err)
	}

	// Forgetting protected files in the current state keeps the diff from
	// deleting their remote copies. The file list already leaves them out, but
	// a notebook whose type cannot be read keeps its previous remote name, so
	// the target state is filtered too, which keeps it from being uploaded.
	currentState.forget(protected)
	targetState.forget(protected)

	// Compute diff to apply to get from current state to new target state.
	diff := computeDiff(targetState, currentState)
	diff.resetMtimes = reset

	// Update state to new value. This is not persisted to the file system before
	// the diff is applied successfully.
	s.SnapshotState = targetState
	return diff, nil
}
