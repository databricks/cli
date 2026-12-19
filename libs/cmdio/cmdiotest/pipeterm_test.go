package cmdiotest_test

import (
	"context"
	"io"
	"testing"
	"time"

	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/cmdio/cmdiotest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A reply the responder still owes must not hold WaitForExit: the command has
// returned, and the reply is only written to input nobody reads.
func TestWaitForExit_NotHeldByPendingReply(t *testing.T) {
	t.Parallel()
	tm := cmdiotest.StartOnPipetermWith(t, cmdiotest.Options{Responder: &cmdiotest.Responder{Delay: 200 * time.Millisecond}, CaptureLeftover: true}, func(ctx context.Context) (struct{}, error) {
		_, out := cmdiotest.Streams(ctx)
		_, err := io.WriteString(out, "\x1b[6n")
		return struct{}{}, err
	})
	assert.True(t, tm.WaitForExit(50*time.Millisecond))
}

// A command that writes OSC 11 and returns without reading leaves the reply
// unread, so the shell reads it next.
func TestLeftover_AnswersOSC11(t *testing.T) {
	t.Parallel()
	tm := cmdiotest.StartOnPipetermWith(t, cmdiotest.Options{Responder: &cmdiotest.Responder{}, CaptureLeftover: true}, func(ctx context.Context) (struct{}, error) {
		_, out := cmdiotest.Streams(ctx)
		_, err := io.WriteString(out, "\x1b]11;?\x1b\\")
		return struct{}{}, err
	})
	leftover, err := tm.Leftover()
	require.NoError(t, err)
	assert.Equal(t, "\x1b]11;rgb:0000/0000/0000\x1b\\", string(leftover))
}

// A run whose style is still open at the end of the output keeps that style on its
// last character, which the screen holds back for a mark that may follow.
func TestSnapshotStyledKeepsTheStyleOfAHeldCharacter(t *testing.T) {
	t.Parallel()
	tm := cmdiotest.StartOnPipeterm(t, func(ctx context.Context) (struct{}, error) {
		in, out := cmdiotest.Streams(ctx)
		_, _ = io.WriteString(out, "ab\x1b[31mxy")
		_, err := io.ReadAll(in)
		return struct{}{}, err
	})
	tm.WaitForScreen("abxy")
	assert.Equal(t, "ab{fg=1}xy{/}", tm.SnapshotStyled())
}

func TestWaitForScreenMatchesRenderedText(t *testing.T) {
	t.Parallel()
	tm := cmdiotest.StartOnPipeterm(t, func(ctx context.Context) (string, error) {
		cmdio.LogString(ctx, "ready: 1 of 3")
		return "", nil
	})
	tm.WaitForScreen("ready: 1")
	assert.Equal(t, "ready: 1 of 3", tm.Snapshot().Text())
	_, err := tm.Result()
	require.NoError(t, err)
}

// Output written just before the command returns must reach the screen even
// though the caller only closes the program afterwards.
func TestSnapshotAfterResultAndCloseShowsFinalOutput(t *testing.T) {
	t.Parallel()
	tm := cmdiotest.StartOnPipeterm(t, func(ctx context.Context) (string, error) {
		cmdio.LogString(ctx, "final line")
		return "", nil
	})
	_, err := tm.Result()
	require.NoError(t, err)
	tm.Close()
	assert.Equal(t, "final line", tm.Snapshot().Text())
}

// A program that queries the terminal gets no reply unless a responder answers
// it. The query must neither stall the program nor the harness, and output after
// it must still reach the screen.
func TestTerminalQueryDoesNotBlockRun(t *testing.T) {
	t.Parallel()
	tm := cmdiotest.StartOnPipeterm(t, func(ctx context.Context) (string, error) {
		// The query stands for a local program's output, which LogRawString passes
		// through; LogString escapes it.
		cmdio.LogRawString(ctx, "\x1b[6n")
		cmdio.LogString(ctx, "after query")
		return "", nil
	})
	_, err := tm.Result()
	require.NoError(t, err)
	assert.Contains(t, tm.Raw(), "\x1b[6n", "the query must reach the harness, or the test proves nothing")
	assert.Contains(t, tm.Snapshot().Text(), "after query")
}

// A prompt that ends in text with no newline must show on the screen while the
// command is still waiting for input.
func TestSnapshotShowsTextWithoutNewline(t *testing.T) {
	t.Parallel()
	release := make(chan struct{})
	defer close(release)
	tm := cmdiotest.StartOnPipeterm(t, func(ctx context.Context) (string, error) {
		_, out := cmdiotest.Streams(ctx)
		if _, err := io.WriteString(out, "Workspace name"); err != nil {
			return "", err
		}
		<-release
		return "", nil
	})
	tm.WaitForScreen("Workspace name")
	assert.Equal(t, "Workspace name", tm.Snapshot().Text())
}

func TestCloseReturnsPromptlyOnceProgramHasExited(t *testing.T) {
	t.Parallel()
	// Close waits for the command only up to its timeout. A command that already
	// returned must not cost that wait, and the screen stays readable.
	tm := cmdiotest.StartOnPipeterm(t, func(ctx context.Context) (struct{}, error) {
		return struct{}{}, nil
	})
	_, err := tm.Result()
	require.NoError(t, err)
	start := time.Now()
	tm.Close()
	assert.Less(t, time.Since(start), 2*time.Second)
	assert.NotPanics(t, func() { _ = tm.Snapshot() })
}

// Rows at or below zero use the test terminal's height, and a positive count
// sets the screen's height, so a pager that prints more than a screen keeps
// every line.
func TestScreenRows(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		rows int
		want int
	}{
		{
			name: "zero",
			want: cmdio.TestTerminalHeight,
		},
		{
			name: "negative",
			rows: -1,
			want: cmdio.TestTerminalHeight,
		},
		{
			name: "positive",
			rows: 200,
			want: 200,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			tm := cmdiotest.StartOnPipetermWith(t, cmdiotest.Options{ScreenRows: tc.rows}, func(ctx context.Context) (struct{}, error) {
				return struct{}{}, nil
			})
			_, err := tm.Result()
			require.NoError(t, err)
			assert.Len(t, tm.Snapshot().Cells, tc.want)
		})
	}
}
