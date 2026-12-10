package tape

import (
	"testing"
	"time"

	"github.com/databricks/cli/libs/termemu"
	"github.com/databricks/cli/libs/termemu/driver"
	"github.com/databricks/cli/libs/termemu/internal/termfake"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A snapshot's name is a mark in the recording, after the frame it captured, so a
// replay can label that frame.
func TestRunnerMarksSnapshotsInTheRecording(t *testing.T) {
	term := termfake.New(t, 20, 3)
	rec := driver.Record(t.Context(), term)
	term.Emit("ready\r\n")
	time.AfterFunc(20*time.Millisecond, func() { term.Exit(termemu.ExitStatus{}) })

	err := runTape(t, term, &captureSink{}, driver.Options{Recorder: rec}, "wait \"ready\"\nsnapshot first\n")
	require.NoError(t, err)

	got := rec.Stop()
	var marks []string
	for i, ev := range got.Events {
		if ev.Kind != driver.EventMark {
			continue
		}
		marks = append(marks, ev.Label)
		require.Positive(t, i)
		assert.Equal(t, driver.EventFrame, got.Events[i-1].Kind)
		assert.Contains(t, got.Events[i-1].Frame.Text(), "ready")
	}
	assert.Equal(t, []string{"first"}, marks)
}
