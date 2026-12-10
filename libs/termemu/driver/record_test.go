package driver

import (
	"fmt"
	"io"
	"os"
	"testing"
	"testing/synctest"
	"time"

	"github.com/databricks/cli/libs/termemu"
	"github.com/databricks/cli/libs/termemu/internal/termfake"
	"github.com/databricks/cli/libs/termemu/pipeterm"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// eventsOf returns the events of kind, in order.
func eventsOf(rec *Recording, kind EventKind) []Event {
	var out []Event
	for _, ev := range rec.Events {
		if ev.Kind == kind {
			out = append(out, ev)
		}
	}
	return out
}

// frameTexts returns the text of each recorded frame, in order.
func frameTexts(rec *Recording) []string {
	var out []string
	for _, ev := range eventsOf(rec, EventFrame) {
		out = append(out, ev.Frame.Text())
	}
	return out
}

// The input, resizes, signals and exit a Driver performs are recorded in the order
// they happened, and the keys are named.
func TestRecorderKeepsInputResizeSignalAndExit(t *testing.T) {
	term := termfake.New(t, 20, 3)
	rec := Record(t.Context(), term)
	d, err := New(term, Options{Recorder: rec, NoFrameTimeout: time.Second})
	require.NoError(t, err)
	ctx := t.Context()

	require.NoError(t, d.Type(ctx, "ab"))
	require.NoError(t, d.Key(ctx, "Enter", 2))
	require.NoError(t, d.Resize(30, 4))
	require.NoError(t, d.Signal(os.Interrupt))
	term.Exit(termemu.ExitStatus{Code: 3})
	_, err = d.ExpectExit(ctx, 3, time.Second)
	require.NoError(t, err)

	got := rec.Stop()
	var kinds []EventKind
	for _, ev := range got.Events {
		if ev.Kind != EventFrame {
			kinds = append(kinds, ev.Kind)
		}
	}
	assert.Equal(t, []EventKind{EventInput, EventInput, EventInput, EventResize, EventSignal, EventExit}, kinds)

	inputs := eventsOf(got, EventInput)
	assert.Equal(t, "ab", string(inputs[0].Input))
	assert.Empty(t, inputs[0].Key)
	assert.Equal(t, "Enter", inputs[1].Key)
	enc, ok := termemu.Key("Enter")
	require.True(t, ok)
	assert.Equal(t, string(enc), string(inputs[1].Input))
	assert.Equal(t, 30, eventsOf(got, EventResize)[0].Cols)
	assert.Equal(t, os.Interrupt, eventsOf(got, EventSignal)[0].Signal)
	assert.Equal(t, 3, eventsOf(got, EventExit)[0].Exit.Code)
}

// Output that arrives while no Driver call is judging the screen is recorded: the
// observer samples the screen on its own, and the frames follow the output.
func TestRecorderSamplesFramesWithoutAWait(t *testing.T) {
	term := termfake.New(t, 20, 3)
	rec := Record(t.Context(), term)

	term.Emit("one\r\n")
	time.Sleep(100 * time.Millisecond)
	term.Emit("two\r\n")
	time.Sleep(100 * time.Millisecond)
	got := rec.Stop()

	texts := frameTexts(got)
	require.Len(t, texts, 3)
	assert.Empty(t, texts[0])
	assert.Contains(t, texts[1], "one")
	assert.NotContains(t, texts[1], "two")
	assert.Contains(t, texts[2], "two")
}

// A screen that never pauses is still recorded as it changes: the recorder reads it
// every RecordInterval rather than waiting for a quiet gap, so a counter that ticks
// every 2ms for 100ms gives a frame per read, each showing a later count.
func TestRecorderRecordsAScreenThatNeverPauses(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := termfake.New(t, 20, 3)
		rec := Record(t.Context(), term)
		for i := range 50 {
			term.Emit(fmt.Sprintf("\r%02d", i))
			time.Sleep(2 * time.Millisecond)
		}
		texts := frameTexts(rec.Stop())

		// The blank screen at Record, a frame per read at 10ms to 100ms, and the last
		// count at Stop, which the read at 100ms may already show.
		require.GreaterOrEqual(t, len(texts), 11)
		assert.Empty(t, texts[0])
		for i := 2; i < len(texts); i++ {
			assert.Greater(t, texts[i], texts[i-1], "frame %d", i)
		}
		assert.Equal(t, "49", texts[len(texts)-1])
	})
}

// A frame that shows what the last frame showed is dropped, so a program that redraws
// the same screen does not lengthen the recording.
func TestRecorderDropsARepeatedFrame(t *testing.T) {
	term := termfake.New(t, 20, 3)
	rec := Record(t.Context(), term)

	term.Emit("a\r\n")
	time.Sleep(100 * time.Millisecond)
	term.Emit("\x1b[1;1Ha\r\n")
	time.Sleep(100 * time.Millisecond)

	// The frame at Record, then the one the first write made. The repeat is not a frame.
	assert.Len(t, eventsOf(rec.Stop(), EventFrame), 2)
}

// Output after the exit is recorded up to Stop, since frames can follow the exit
// while the output drains. The exit is recorded once, from the program's status.
func TestRecorderRecordsOutputAfterExit(t *testing.T) {
	term := termfake.New(t, 20, 3)
	rec := Record(t.Context(), term)

	term.Exit(termemu.ExitStatus{Code: 0})
	term.Emit("late\r\n")
	got := rec.Stop()

	assert.Contains(t, frameTexts(got)[len(frameTexts(got))-1], "late")
	require.Len(t, eventsOf(got, EventExit), 1)
	assert.Equal(t, 0, eventsOf(got, EventExit)[0].Exit.Code)
}

// A status the harness caused is not the program's exit, so it is not recorded.
func TestRecorderSkipsAHarnessKill(t *testing.T) {
	term := termfake.New(t, 20, 3)
	rec := Record(t.Context(), term)

	require.NoError(t, term.Kill())
	term.Exit(termemu.ExitStatus{Signal: os.Kill})

	assert.Empty(t, eventsOf(rec.Stop(), EventExit))
}

// Stop returns the same recording each time, and a call made after it records nothing.
func TestRecorderStopEndsRecording(t *testing.T) {
	term := termfake.New(t, 20, 3)
	rec := Record(t.Context(), term)
	d, err := New(term, Options{Recorder: rec})
	require.NoError(t, err)

	first := rec.Stop()
	require.NoError(t, d.Type(t.Context(), "late"))
	rec.Mark("late")

	assert.Same(t, first, rec.Stop())
	assert.Empty(t, eventsOf(first, EventInput))
	assert.Empty(t, eventsOf(first, EventMark))
}

// Mark names the frame the run showed last, and a snapshot the Driver returns is a
// frame, so a name for a capture follows it.
func TestRecorderMarksTheLastFrame(t *testing.T) {
	term := termfake.New(t, 20, 3)
	rec := Record(t.Context(), term)
	d, err := New(term, Options{Recorder: rec})
	require.NoError(t, err)

	term.Emit("now\r\n")
	snap := d.Snapshot(false)
	rec.Mark("here")
	got := rec.Stop()

	assert.Contains(t, snap.Text(), "now")
	var kinds []EventKind
	for _, ev := range got.Events {
		kinds = append(kinds, ev.Kind)
	}
	require.GreaterOrEqual(t, len(kinds), 2)
	last := got.Events[len(got.Events)-1]
	assert.Equal(t, EventMark, last.Kind)
	assert.Equal(t, "here", last.Label)
	assert.Contains(t, got.Events[len(got.Events)-2].Frame.Text(), "now")
}

// A pipeterm program is recorded from its first write, since Record can run before
// Run. The write that ends the program's output is the frame, with no gap to wait for.
func TestRecorderOnPipeterm(t *testing.T) {
	pt, err := pipeterm.New(20, 3)
	require.NoError(t, err)
	rec := Record(t.Context(), pt)
	t.Cleanup(func() { _ = pt.Close() })

	pt.Run(func() error {
		_, err := io.WriteString(pt.Output(), "Name: ")
		return err
	})
	_, err = pt.Wait(t.Context())
	require.NoError(t, err)
	require.NoError(t, pt.Drain(t.Context()))

	got := rec.Stop()
	// The first frame is the blank screen at Record, and the program's write is a frame of its own.
	texts := frameTexts(got)
	require.Len(t, texts, 2)
	assert.NotContains(t, texts[0], "Name:")
	assert.Contains(t, texts[1], "Name:")
	require.Len(t, eventsOf(got, EventExit), 1)
}
