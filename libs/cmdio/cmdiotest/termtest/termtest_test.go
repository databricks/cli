package termtest

import (
	"context"
	"io"
	"testing"
	"time"

	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/termemu"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A reply the responder still owes must not hold WaitForExit: the program has
// returned, and the reply is only written to input nobody reads.
func TestWaitForExit_NotHeldByPendingReply(t *testing.T) {
	tm := RunWith(t, Options{Responder: &Responder{Delay: 200 * time.Millisecond}, CaptureLeftover: true}, func(ctx context.Context) (struct{}, error) {
		_, out := Streams(ctx)
		_, err := io.WriteString(out, "\x1b[6n")
		return struct{}{}, err
	})
	assert.True(t, tm.WaitForExit(50*time.Millisecond))
}

// A program that writes OSC 11 and returns without reading leaves the reply
// unread, so the shell reads it next.
func TestLeftover_AnswersOSC11(t *testing.T) {
	tm := RunWith(t, Options{Responder: &Responder{}, CaptureLeftover: true}, func(ctx context.Context) (struct{}, error) {
		_, out := Streams(ctx)
		_, err := io.WriteString(out, "\x1b]11;?\x1b\\")
		return struct{}{}, err
	})
	leftover, err := tm.Leftover()
	require.NoError(t, err)
	assert.Equal(t, DefaultReply("OSC 11"), string(leftover))
}

// The Key constants are the public API of this package; the bytes they name
// must stay the ones termemu.Key sends for the same key.
func TestKeyConstantsMatchTermemu(t *testing.T) {
	tests := map[string]string{
		"Enter":     KeyEnter,
		"Tab":       KeyTab,
		"Backspace": KeyBackspace,
		"Esc":       KeyEsc,
		"Ctrl-C":    KeyCtrlC,
		"Ctrl-D":    KeyCtrlD,
		"Up":        KeyUp,
		"Down":      KeyDown,
		"Right":     KeyRight,
		"Left":      KeyLeft,
		"Home":      KeyHome,
		"End":       KeyEnd,
		"Delete":    KeyDelete,
		"Ctrl-A":    KeyCtrlA,
		"Ctrl-B":    KeyCtrlB,
		"Ctrl-E":    KeyCtrlE,
		"Ctrl-F":    KeyCtrlF,
		"Ctrl-H":    KeyCtrlH,
		"Ctrl-J":    KeyCtrlJ,
		"Ctrl-N":    KeyCtrlN,
		"Ctrl-P":    KeyCtrlP,
		"Ctrl-U":    KeyCtrlU,
		"Ctrl-W":    KeyCtrlW,
	}
	for name, constant := range tests {
		t.Run(name, func(t *testing.T) {
			got, ok := termemu.Key(name)
			require.True(t, ok)
			assert.Equal(t, constant, string(got))
		})
	}
}

func TestWaitForScreenMatchesRenderedText(t *testing.T) {
	tt := Run(t, func(ctx context.Context) (string, error) {
		cmdio.LogString(ctx, "ready: 1 of 3")
		return "", nil
	})
	tt.WaitForScreen("ready: 1")
	assert.Equal(t, "ready: 1 of 3", tt.Snapshot())
	_, err := tt.Result()
	require.NoError(t, err)
}

// Output written just before the command returns must reach the screen even
// though the caller only closes the Term afterwards.
func TestSnapshotAfterResultAndCloseShowsFinalOutput(t *testing.T) {
	tt := Run(t, func(ctx context.Context) (string, error) {
		cmdio.LogString(ctx, "final line")
		return "", nil
	})
	_, err := tt.Result()
	require.NoError(t, err)
	tt.Close()
	assert.Equal(t, "final line", tt.Snapshot())
}

// A command can write after the screen is closed, for example one that is
// still running when Close gives up on it. That write must not fail the test:
// the closed screen cannot show it, and whatever error the test reports must be
// its own. The screen is closed directly, not through Close, which would wait
// out the timeout while the command is still blocked on release.
func TestWriteAfterCloseDoesNotFailTest(t *testing.T) {
	release := make(chan struct{})
	tt := Run(t, func(ctx context.Context) (string, error) {
		cmdio.LogString(ctx, "before close")
		<-release
		cmdio.LogString(ctx, "after close")
		return "", nil
	})
	tt.WaitFor("before close")
	tt.mu.Lock()
	_ = tt.term.Close()
	tt.mu.Unlock()
	close(release)
	<-tt.finished

	assert.Contains(t, tt.Snapshot(), "before close")
	assert.Contains(t, tt.Raw(), "after close", "raw output keeps late bytes for failure messages")
}

// A program that queries the terminal gets its reply written to a sink the
// test never reads. The query must neither stall the program nor the harness,
// and output after it must still reach the screen.
func TestTerminalQueryDoesNotBlockRun(t *testing.T) {
	tt := Run(t, func(ctx context.Context) (string, error) {
		cmdio.LogString(ctx, "\x1b[6n")
		cmdio.LogString(ctx, "after query")
		return "", nil
	})
	_, err := tt.Result()
	require.NoError(t, err)
	assert.Contains(t, tt.Raw(), "\x1b[6n", "the query must reach the harness, or the test proves nothing")
	assert.Contains(t, tt.Snapshot(), "after query")
}

// A prompt that ends in text with no newline must show in Snapshot. The
// program's stderr is the same syncWriter cmdio gets, and nothing follows the
// text, so only the capture in Snapshot, which commits the trailing run, can
// show it.
func TestSnapshotShowsTextWithoutNewline(t *testing.T) {
	release := make(chan struct{})
	defer close(release)
	tt := Run(t, func(ctx context.Context) (string, error) {
		<-release
		return "", nil
	})
	stderr := &syncWriter{mu: &tt.mu, buf: &tt.out}
	_, err := stderr.Write([]byte("Workspace name"))
	require.NoError(t, err)

	assert.Equal(t, "Workspace name", tt.Snapshot())
}

// A poll between a base and its variation selector must not commit the base:
// the selector joins the base's cell only if the base is still held when it
// arrives. The result must match one write of both, cell for cell.
func TestPollBetweenBaseAndVariationSelectorKeepsCell(t *testing.T) {
	const base, selector = "✔", "️ ok"
	release := make(chan struct{})
	tt := Run(t, func(ctx context.Context) (string, error) {
		_, out := Streams(ctx)
		if _, err := io.WriteString(out, base); err != nil {
			return "", err
		}
		<-release
		_, err := io.WriteString(out, selector)
		return "", err
	})
	tt.WaitFor(base)
	for range 3 {
		_ = tt.observeText()
	}
	close(release)
	_, err := tt.Result()
	require.NoError(t, err)

	want := termemu.NewScreen(cmdio.TestTerminalWidth, cmdio.TestTerminalHeight)
	t.Cleanup(func() { _ = want.Close() })
	_, _ = want.Write([]byte(base + selector))
	want.Flush()
	assert.Equal(t, want.Snapshot().Cells[0][0], tt.screenSnapshot().Cells[0][0])
	assert.Equal(t, base+selector, tt.Snapshot())
}

// A capture between the writes of one grapheme must not split it: the mark the
// program writes later still joins its base, so a poll and a capture show the
// same text once the program is done.
func TestCaptureBetweenBaseAndVariationSelectorMatchesPoll(t *testing.T) {
	const base, selector, tail = "\u2764", "\uFE0F", "x"
	release := make(chan struct{})
	tt := Run(t, func(ctx context.Context) (string, error) {
		_, out := Streams(ctx)
		if _, err := io.WriteString(out, base); err != nil {
			return "", err
		}
		<-release
		_, err := io.WriteString(out, selector+tail)
		return "", err
	})
	tt.WaitFor(base)
	assert.Equal(t, base, tt.Snapshot())
	assert.Equal(t, base, tt.observeText())
	close(release)
	want := base + selector + tail
	tt.WaitForScreen(want)
	assert.Equal(t, want, tt.Snapshot())
	_, err := tt.Result()
	require.NoError(t, err)
}

func TestCloseReturnsPromptlyOnceProgramHasExited(t *testing.T) {
	// Close waits for the cmdio call only up to the default timeout. A call that
	// already returned must not cost that wait, and the screen stays readable.
	tm := RunWith(t, Options{}, func(ctx context.Context) (struct{}, error) {
		return struct{}{}, nil
	})
	_, err := tm.Result()
	require.NoError(t, err)
	start := time.Now()
	tm.Close()
	assert.Less(t, time.Since(start), defaultTimeout/2)
	assert.NotPanics(t, func() { _ = tm.Snapshot() })
}
