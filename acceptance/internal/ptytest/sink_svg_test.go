package main

import (
	"testing"

	"github.com/databricks/cli/libs/termemu/driver"
	"github.com/databricks/cli/libs/termemu/pipeterm"
	"github.com/databricks/cli/libs/termemu/tape"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A snapshot's name is a mark in the recording, so the replay can label the frame
// the snapshot showed.
func TestMarkSinkNamesCapturesInTheRecording(t *testing.T) {
	pt, err := pipeterm.New(20, 3)
	require.NoError(t, err)
	t.Cleanup(func() { _ = pt.Close() })
	rec := driver.Record(t.Context(), pt)

	sink := markSink{rec}
	require.NoError(t, sink.Snapshot(tape.Frame{Name: "first"}))
	require.NoError(t, sink.Snapshot(tape.Frame{Name: "second"}))

	var marks []string
	for _, ev := range rec.Stop().Events {
		if ev.Kind == driver.EventMark {
			marks = append(marks, ev.Label)
		}
	}
	assert.Equal(t, []string{"first", "second"}, marks)
}
