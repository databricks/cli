package sync

import (
	"bytes"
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

func TestApplyRmdirFailedDeleteIsNotReported(t *testing.T) {
	events := make(chan Event, 10)
	s := &Sync{
		SyncOptions: &SyncOptions{},
		filer:       filer.NewFakeFiler(nil),
		notifier:    &ChannelNotifier{events},
	}

	var warnings bytes.Buffer
	ctx := log.NewContext(t.Context(), slog.New(slog.NewTextHandler(&warnings, &slog.HandlerOptions{Level: log.LevelWarn})))

	// The fake filer fails every delete with an error other than "not empty":
	// sync goes on, does not report the directory as deleted and does not warn.
	err := s.applyRmdir(ctx, "dir")
	assert.NoError(t, err)
	assert.Empty(t, warnings.String())
	close(events)
	for e := range events {
		assert.Empty(t, e.String())
	}
}
