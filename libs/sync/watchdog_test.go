package sync

import (
	"bytes"
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/databricks/cli/libs/filer"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/vfs"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestApplyPutDryRunSkipsLocalRead(t *testing.T) {
	s := &Sync{
		SyncOptions: &SyncOptions{
			LocalRoot: vfs.MustNew(t.TempDir()),
			DryRun:    true,
		},
		notifier: &NopNotifier{},
	}

	// The missing file must not fail a dry run; the nil filer guarantees no write is attempted.
	err := s.applyPut(t.Context(), "missing.txt")
	assert.NoError(t, err)
}

// recordingNotifier keeps every event regardless of ctx, unlike ChannelNotifier,
// which may drop events once ctx is cancelled.
type recordingNotifier struct {
	events []Event
}

func (n *recordingNotifier) Notify(ctx context.Context, e Event) {
	n.events = append(n.events, e)
}

func (n *recordingNotifier) Close() {}

func newRmdirTestSync(notifier *recordingNotifier) *Sync {
	return &Sync{
		SyncOptions: &SyncOptions{},
		filer:       filer.NewFakeFiler(nil),
		notifier:    notifier,
	}
}

func warnLogger(ctx context.Context, w *bytes.Buffer) context.Context {
	return log.NewContext(ctx, slog.New(slog.NewTextHandler(w, &slog.HandlerOptions{Level: log.LevelWarn})))
}

func TestApplyRmdirFailedDeleteIsNotReported(t *testing.T) {
	notifier := &recordingNotifier{}
	s := newRmdirTestSync(notifier)
	var warnings bytes.Buffer

	// The fake filer fails every delete: sync goes on, reports no progress
	// for the directory and warns with the error.
	err := s.applyRmdir(warnLogger(t.Context(), &warnings), "dir")
	assert.NoError(t, err)
	assert.Contains(t, warnings.String(), "Failed to delete remote directory dir: not implemented")
	assert.Empty(t, notifier.events)
}

func TestApplyRmdirCancelledDoesNotWarn(t *testing.T) {
	notifier := &recordingNotifier{}
	s := newRmdirTestSync(notifier)
	var warnings bytes.Buffer
	ctx, cancel := context.WithCancel(warnLogger(t.Context(), &warnings))
	cancel()

	err := s.applyRmdir(ctx, "dir")
	assert.NoError(t, err)
	assert.Empty(t, warnings.String())
	assert.Empty(t, notifier.events)
}

// cancelOnDeleteFiler cancels the sync when it deletes cancelPath. With
// deleteFirst the delete is applied before the cancellation (the cancel lands
// between two steps of the sync); otherwise the delete fails with the
// cancellation.
type cancelOnDeleteFiler struct {
	filer.Filer
	cancelPath  string
	deleteFirst bool
	cancel      context.CancelFunc
}

func (f *cancelOnDeleteFiler) Delete(ctx context.Context, path string, mode ...filer.DeleteMode) error {
	if path != f.cancelPath {
		return f.Filer.Delete(ctx, path, mode...)
	}
	if f.deleteFirst {
		err := f.Filer.Delete(ctx, path, mode...)
		f.cancel()
		return err
	}
	f.cancel()
	return ctx.Err()
}

func newRunOnceTestSync(t *testing.T, localDir string) *Sync {
	w, err := databricks.NewWorkspaceClient(&databricks.Config{
		Host:  "https://example.test",
		Token: "x",
		HostMetadataResolver: func(context.Context, string) (*config.HostMetadata, error) {
			return &config.HostMetadata{}, nil
		},
	})
	require.NoError(t, err)
	s, err := New(t.Context(), SyncOptions{
		WorktreeRoot:         vfs.MustNew(localDir),
		LocalRoot:            vfs.MustNew(localDir),
		Paths:                []string{"."},
		RemotePath:           "/Workspace/remote",
		SnapshotBasePath:     t.TempDir(),
		WorkspaceClient:      w,
		NoValidateRemotePath: true,
	})
	require.NoError(t, err)
	t.Cleanup(s.Close)
	return s
}

func TestRunOnceCancelledDoesNotSaveSnapshot(t *testing.T) {
	for _, tc := range []struct {
		name        string
		cancelPath  string
		deleteFirst bool
	}{
		{
			name:       "during directory delete",
			cancelPath: "dir",
		},
		{
			name:        "after file delete",
			cancelPath:  "dir/old.txt",
			deleteFirst: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			localDir := t.TempDir()
			remoteDir := t.TempDir()
			require.NoError(t, os.Mkdir(filepath.Join(localDir, "dir"), 0o755))
			require.NoError(t, os.WriteFile(filepath.Join(localDir, "dir", "old.txt"), []byte("old"), 0o644))

			s := newRunOnceTestSync(t, localDir)
			localFiler, err := filer.NewLocalClient(remoteDir)
			require.NoError(t, err)
			s.filer = localFiler

			_, err = s.RunOnce(t.Context())
			require.NoError(t, err)
			saved, err := os.ReadFile(s.snapshot.snapshotPath)
			require.NoError(t, err)

			// The next run deletes dir/old.txt and dir, then uploads new.txt.
			require.NoError(t, os.RemoveAll(filepath.Join(localDir, "dir")))
			require.NoError(t, os.WriteFile(filepath.Join(localDir, "new.txt"), []byte("new"), 0o644))

			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			s.filer = &cancelOnDeleteFiler{
				Filer:       localFiler,
				cancelPath:  tc.cancelPath,
				deleteFirst: tc.deleteFirst,
				cancel:      cancel,
			}

			_, err = s.RunOnce(ctx)
			assert.ErrorIs(t, err, context.Canceled)

			// new.txt was not uploaded, so a saved snapshot that tracks it
			// would keep the next run from uploading it.
			_, err = os.Stat(filepath.Join(remoteDir, "new.txt"))
			assert.ErrorIs(t, err, os.ErrNotExist)
			current, err := os.ReadFile(s.snapshot.snapshotPath)
			require.NoError(t, err)
			assert.Equal(t, string(saved), string(current))
		})
	}
}

func TestRunOnceCancelledAfterLastStepSavesSnapshot(t *testing.T) {
	// The cancel lands during the run's last step, after every file delete
	// succeeded: the run skipped nothing the snapshot tracks, so it must save
	// the snapshot, or the next run deletes the file again.
	for _, tc := range []struct {
		name        string
		file        string
		cancelPath  string
		deleteFirst bool
	}{
		{
			name:        "after file delete",
			file:        "old.txt",
			cancelPath:  "old.txt",
			deleteFirst: true,
		},
		{
			// The directory stays, as when its delete fails for another reason.
			name:       "during directory delete",
			file:       "dir/old.txt",
			cancelPath: "dir",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			localDir := t.TempDir()
			remoteDir := t.TempDir()
			localFile := filepath.Join(localDir, filepath.FromSlash(tc.file))
			require.NoError(t, os.MkdirAll(filepath.Dir(localFile), 0o755))
			require.NoError(t, os.WriteFile(localFile, []byte("old"), 0o644))

			s := newRunOnceTestSync(t, localDir)
			localFiler, err := filer.NewLocalClient(remoteDir)
			require.NoError(t, err)
			s.filer = localFiler
			_, err = s.RunOnce(t.Context())
			require.NoError(t, err)

			require.NoError(t, os.Remove(localFile))
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			s.filer = &cancelOnDeleteFiler{
				Filer:       localFiler,
				cancelPath:  tc.cancelPath,
				deleteFirst: tc.deleteFirst,
				cancel:      cancel,
			}

			_, err = s.RunOnce(ctx)
			require.NoError(t, err)
			saved, err := os.ReadFile(s.snapshot.snapshotPath)
			require.NoError(t, err)
			assert.NotContains(t, string(saved), "old.txt")
		})
	}
}
