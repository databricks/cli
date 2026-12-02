package sync

import (
	"bytes"
	"context"
	"log/slog"
	"testing"

	"github.com/databricks/cli/libs/filer"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/vfs"
	"github.com/stretchr/testify/assert"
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

func newRmdirTestSync(events chan Event) *Sync {
	return &Sync{
		SyncOptions: &SyncOptions{},
		filer:       filer.NewFakeFiler(nil),
		notifier:    &ChannelNotifier{events},
	}
}

func warnLogger(ctx context.Context, w *bytes.Buffer) context.Context {
	return log.NewContext(ctx, slog.New(slog.NewTextHandler(w, &slog.HandlerOptions{Level: log.LevelWarn})))
}

func TestApplyRmdirFailedDeleteIsNotReported(t *testing.T) {
	events := make(chan Event, 10)
	s := newRmdirTestSync(events)
	var warnings bytes.Buffer

	// The fake filer fails every delete: sync goes on, reports no progress
	// for the directory and warns with the error.
	err := s.applyRmdir(warnLogger(t.Context(), &warnings), "dir")
	assert.NoError(t, err)
	assert.Contains(t, warnings.String(), "Failed to delete remote directory dir: not implemented")
	assert.Empty(t, events)
}

func TestApplyRmdirCancelledDoesNotWarn(t *testing.T) {
	events := make(chan Event, 10)
	s := newRmdirTestSync(events)
	var warnings bytes.Buffer
	ctx, cancel := context.WithCancel(warnLogger(t.Context(), &warnings))
	cancel()

	err := s.applyRmdir(ctx, "dir")
	assert.NoError(t, err)
	assert.Empty(t, warnings.String())
	assert.Empty(t, events)
}
