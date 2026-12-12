package driver

import (
	"context"
	"io"
	"os"
	"strings"
	"testing"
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

// The frame a wait matched is recorded before the wait returns, so the key the run
// sends next follows the screen it answered. The recorder's own sampler is stopped
// here, so only the wait can record the frame before the key.
func TestRecorderRecordsTheFrameAWaitMatched(t *testing.T) {
	term := termfake.New(t, 20, 3)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	rec := Record(ctx, term)
	d, err := New(term, Options{Recorder: rec, NoFrameTimeout: time.Second})
	require.NoError(t, err)

	term.Emit("ready\r\n")
	_, err = d.Wait(t.Context(), "ready", WaitOptions{Timeout: time.Second})
	require.NoError(t, err)
	require.NoError(t, d.Type(t.Context(), "x"))

	got := rec.Stop()
	var order []string
	for _, ev := range got.Events {
		switch ev.Kind {
		case EventFrame:
			order = append(order, "frame:"+strings.TrimSpace(ev.Frame.Text()))
		case EventInput:
			order = append(order, "input:"+string(ev.Input))
		case EventResize, EventSignal, EventExit, EventMark:
		}
	}
	assert.Equal(t, []string{"frame:", "frame:ready", "input:x"}, order)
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
	rec.Mark("late", nil)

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
	rec.Mark("here", snap)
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

// frameBefore returns the text of the frame recorded right before the mark named
// label, or fails the test if there is none.
func frameBefore(t *testing.T, rec *Recording, label string) string {
	t.Helper()
	for i, ev := range rec.Events {
		if ev.Kind == EventMark && ev.Label == label {
			require.Positive(t, i, "mark %q has no frame before it", label)
			require.Equal(t, EventFrame, rec.Events[i-1].Kind, "mark %q follows a %v", label, rec.Events[i-1].Kind)
			return rec.Events[i-1].Frame.Text()
		}
	}
	require.Failf(t, "no mark", "no mark %q", label)
	return ""
}

// A mark names the screen its snapshot showed, even when a newer screen was
// recorded between the snapshot and the mark, as the sampler can do.
func TestRecorderMarkNamesTheScreenItsSnapshotShowed(t *testing.T) {
	term := termfake.New(t, 20, 3)
	rec := Record(t.Context(), term)
	term.Emit("first")
	shown := term.Screen().Snapshot()
	term.Emit("\r\nsecond")
	rec.frame(term.Screen().Snapshot())

	rec.Mark("first", shown)

	text := frameBefore(t, rec.Stop(), "first")
	assert.Contains(t, text, "first")
	assert.NotContains(t, text, "second")
}

// A copy read before a newer one but recorded after it is dropped, so the recording
// never goes back to an older screen on its own.
func TestRecorderDropsAnOlderCopy(t *testing.T) {
	term := termfake.New(t, 20, 3)
	rec := Record(t.Context(), term)
	term.Emit("old")
	older := term.Screen().Snapshot()
	term.Emit("\r\nnew")
	rec.frame(term.Screen().Snapshot())

	rec.frame(older)

	// Stop records the final screen, so the check is on every frame after the first
	// one that showed the newer screen, not only on the last.
	seen := false
	for _, text := range frameTexts(rec.Stop()) {
		if strings.Contains(text, "new") {
			seen = true
		} else {
			assert.False(t, seen, "an older screen was recorded after a newer one")
		}
	}
	assert.True(t, seen)
}
