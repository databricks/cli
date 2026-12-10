package pipeterm_test

import (
	"bufio"
	"context"
	"errors"
	"io"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/databricks/cli/libs/termemu"
	"github.com/databricks/cli/libs/termemu/driver"
	"github.com/databricks/cli/libs/termemu/pipeterm"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// preview is the screen as a commit would show it, read without changing it.
func preview(term *pipeterm.Session) *termemu.Snapshot {
	snap, _ := term.Screen().Preview(false)
	return snap
}

func newDriver(t *testing.T, term driver.Terminal, opts driver.Options) *driver.Driver {
	t.Helper()
	d, err := driver.New(term, opts)
	require.NoError(t, err)
	return d
}

func newSession(t *testing.T) *pipeterm.Session {
	t.Helper()
	term, err := pipeterm.New(40, 5, termemu.WithLFMapping())
	require.NoError(t, err)
	t.Cleanup(func() { _ = term.Close() })
	return term
}

// Output is on the screen when the write returns, not when a reader gets to it.
func TestOutputIsOnScreenWhenWriteReturns(t *testing.T) {
	term := newSession(t)
	written := make(chan struct{})
	release := make(chan struct{})
	term.Run(func() error {
		_, err := io.WriteString(term.Output(), "hello")
		close(written)
		<-release
		return err
	})
	<-written
	assert.Equal(t, "hello", preview(term).Text())
	close(release)
	_, err := term.Wait(t.Context())
	require.NoError(t, err)
}

// Preview shows a held run without committing it, and a commit after more output
// keeps the grapheme whole. The first write ends inside a UTF-8 sequence, so its run
// is held rather than committed as a frame.
func TestPreviewDoesNotCommitHeldRun(t *testing.T) {
	term := newSession(t)
	first := make(chan struct{})
	release := make(chan struct{})
	term.Run(func() error {
		_, _ = term.Output().Write([]byte("e\xcc"))
		close(first)
		<-release
		_, err := term.Output().Write([]byte("\x81"))
		return err
	})
	<-first
	assert.Equal(t, "e", preview(term).Text())
	_, pending := term.Screen().Observe()
	assert.True(t, pending, "a preview must leave the run held")
	close(release)
	_, err := term.Wait(t.Context())
	require.NoError(t, err)
	snap := preview(term)
	assert.Equal(t, "e\u0301", snap.Cells[0][0].Content)
	assert.Equal(t, "e\u0301", preview(term).Cells[0][0].Content)
}

// A terminal closed before Run never runs its program, so Close must release the
// input's read end itself; nothing else will.
func TestCloseReleasesInputWhenRunNeverStarted(t *testing.T) {
	term, err := pipeterm.New(10, 2)
	require.NoError(t, err)
	require.NoError(t, term.Close())
	_, err = term.Stdin().Read(make([]byte, 1))
	assert.ErrorIs(t, err, os.ErrClosed)
}

// Run after Close would start a program on a screen that takes no output, so it is
// refused.
func TestRunAfterCloseIsRejected(t *testing.T) {
	term := newSession(t)
	require.NoError(t, term.Close())
	assert.PanicsWithValue(t, "pipeterm: Run called after Close", func() {
		term.Run(func() error { return nil })
	})
}

// A program that scrolls a line off a one-row screen and then blocks is still
// running, so its line is found only by a wait with History, judged while the program
// runs.
func TestHistoryWaitMatchesScrolledLineOfRunningProgram(t *testing.T) {
	term, err := pipeterm.New(10, 1, termemu.WithLFMapping())
	require.NoError(t, err)
	t.Cleanup(func() { _ = term.Close() })
	release := make(chan struct{})
	term.Run(func() error {
		_, err := io.WriteString(term.Output(), "first\r\n")
		<-release
		return err
	})
	t.Cleanup(func() {
		close(release)
		_, _ = term.Wait(context.WithoutCancel(t.Context()))
	})
	d := newDriver(t, term, driver.Options{FrameGap: time.Hour, WaitTimeout: 2 * time.Second})

	_, err = d.Wait(t.Context(), "first", driver.WaitOptions{})
	var timeout driver.WaitTimeoutError
	require.ErrorAs(t, err, &timeout, "without History the scrolled line is not on the screen")

	snap, err := d.Wait(t.Context(), "first", driver.WaitOptions{History: true})
	require.NoError(t, err)
	assert.Contains(t, snap.TextWithScrollback(), "first")
}

// Typed input reaches the program's stdin, and what the program writes back is
// on the screen.
func TestInputReachesProgram(t *testing.T) {
	term := newSession(t)
	term.Run(func() error {
		line, err := bufio.NewReader(term.Stdin()).ReadString('\n')
		if err != nil {
			return err
		}
		_, err = io.WriteString(term.Output(), "got "+strings.TrimSpace(line))
		return err
	})
	_, err := term.Write([]byte("ping\n"))
	require.NoError(t, err)
	_, err = term.Wait(t.Context())
	require.NoError(t, err)
	assert.Equal(t, "got ping", preview(term).Text())
}

func TestExitStatusFromProgramResult(t *testing.T) {
	ok := newSession(t)
	ok.Run(func() error { return nil })
	st, err := ok.Wait(t.Context())
	require.NoError(t, err)
	assert.Equal(t, termemu.ExitStatus{}, st)

	failed := newSession(t)
	failed.Run(func() error { return errors.New("boom") })
	st, err = failed.Wait(t.Context())
	require.NoError(t, err)
	assert.Equal(t, 1, st.Code)
}

// Input written after the program returned fails at once, rather than sitting in the
// pipe until its read end closes.
func TestWriteAfterReturnIsAnError(t *testing.T) {
	term := newSession(t)
	term.Run(func() error { return nil })
	_, err := term.Wait(t.Context())
	require.NoError(t, err)

	_, err = term.Write([]byte("late"))
	assert.ErrorIs(t, err, pipeterm.ErrReturned)
	_, err = term.WriteContext(t.Context(), []byte("late"))
	assert.ErrorIs(t, err, pipeterm.ErrReturned)
}

// A program that returns after a deadline has missed it, even when the waiter only
// looks once both have passed.
func TestWaitAfterDeadlineRejectsALateReturn(t *testing.T) {
	expired, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer cancel()
	term := newSession(t)
	term.Run(func() error { return nil })
	_, err := term.Wait(t.Context())
	require.NoError(t, err)

	_, err = term.Wait(expired)
	assert.ErrorIs(t, err, context.DeadlineExceeded)
}

// A program that returned before the deadline passes, however late the waiter looks.
func TestWaitAfterDeadlineAcceptsAnEarlyReturn(t *testing.T) {
	ctx, cancel := context.WithDeadline(t.Context(), time.Now().Add(100*time.Millisecond))
	defer cancel()
	term := newSession(t)
	term.Run(func() error { return nil })
	_, err := term.Wait(t.Context())
	require.NoError(t, err)
	<-ctx.Done()

	_, err = term.Wait(ctx)
	assert.NoError(t, err)
}

func TestWaitAndExitedBeforeReturn(t *testing.T) {
	term := newSession(t)
	release := make(chan struct{})
	term.Run(func() error {
		<-release
		return nil
	})
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	_, err := term.Wait(ctx)
	assert.ErrorIs(t, err, context.DeadlineExceeded)
	_, ok, err := term.Exited()
	assert.False(t, ok)
	assert.NoError(t, err)

	close(release)
	_, err = term.Wait(t.Context())
	require.NoError(t, err)
	_, ok, _ = term.Exited()
	assert.True(t, ok)
	assert.NoError(t, term.Drain(t.Context()))
}

func TestSignalAndKillAreUnsupported(t *testing.T) {
	term := newSession(t)
	assert.ErrorIs(t, term.Signal(os.Interrupt), pipeterm.ErrUnsupported)
	assert.ErrorIs(t, term.Kill(), pipeterm.ErrUnsupported)
}

// A write after the program returned still reaches the raw log, but the screen
// is final once Drain has returned.
func TestOutputAfterReturnStaysOffScreen(t *testing.T) {
	term := newSession(t)
	term.Run(func() error { return nil })
	_, err := term.Wait(t.Context())
	require.NoError(t, err)
	require.NoError(t, term.Drain(t.Context()))

	n, err := io.WriteString(term.Output(), "late")
	require.NoError(t, err)
	assert.Equal(t, 4, n)
	assert.Equal(t, "late", string(term.Raw()))
	assert.Empty(t, preview(term).Text())
}

// A program still running when the terminal closes may keep writing. Its writes
// must not fail, since a write error would fail the program for the harness's
// close, and they reach the raw log but not the screen.
func TestOutputAfterCloseStaysOffScreen(t *testing.T) {
	term := newSession(t)
	wrote, closed := make(chan struct{}), make(chan struct{})
	var lateErr error
	term.Run(func() error {
		_, err := io.WriteString(term.Output(), "before")
		close(wrote)
		<-closed
		_, lateErr = io.WriteString(term.Output(), " late")
		return err
	})
	<-wrote
	require.NoError(t, term.Close())
	close(closed)
	_, err := term.Wait(t.Context())
	require.NoError(t, err)

	require.NoError(t, lateErr)
	assert.Equal(t, "before late", string(term.Raw()))
	assert.Equal(t, "before", preview(term).Text())
}

// Bytes written after the program returns reach the raw log but not the screen,
// so a read of a held run must not replay them either.
func TestHeldRunReadAfterReturnIgnoresLateBytes(t *testing.T) {
	term := newSession(t)
	term.Run(func() error {
		_, err := io.WriteString(term.Output(), "a")
		return err
	})
	_, err := term.Wait(t.Context())
	require.NoError(t, err)
	require.NoError(t, term.Drain(t.Context()))

	_, err = io.WriteString(term.Output(), "late")
	require.NoError(t, err)
	assert.Equal(t, "a", preview(term).Text())
	assert.Equal(t, "a", preview(term).Text())
}

func TestRawKeepsEveryByte(t *testing.T) {
	term := newSession(t)
	term.Run(func() error {
		_, err := io.WriteString(term.Output(), "a\x1b[1mb")
		return err
	})
	_, err := term.Wait(t.Context())
	require.NoError(t, err)
	assert.Equal(t, "a\x1b[1mb", string(term.Raw()))
}

func TestResizeChangesScreen(t *testing.T) {
	term := newSession(t)
	require.NoError(t, term.Resize(12, 3))
	snap := preview(term)
	assert.Equal(t, 12, snap.Cols)
	assert.Equal(t, 3, snap.Rows)
}

// A pipe nobody reads fills up, and WriteContext must give up on it instead of
// blocking. Windows pipes have no deadline, so the case is Unix only.
func TestWriteContextGivesUpOnFullPipe(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("an anonymous pipe has no write deadline on Windows")
	}
	term := newSession(t)
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	payload := make([]byte, 1<<20)
	n, err := term.WriteContext(ctx, payload)
	assert.ErrorIs(t, err, context.DeadlineExceeded)
	assert.Less(t, n, len(payload))

	// The deadline is cleared, so a later write with a live context is not cut
	// short by the one that expired. The program reads what the expired write
	// left in the pipe plus the new bytes, so it returns after the write did.
	term.Run(func() error {
		_, err := io.ReadFull(term.Stdin(), make([]byte, n+16))
		return err
	})
	n2, err := term.WriteContext(t.Context(), make([]byte, 16))
	require.NoError(t, err)
	assert.Equal(t, 16, n2)
	_, err = term.Wait(t.Context())
	require.NoError(t, err)
}

// A prompt without a newline is a frame at the end of its write, so a wait matches
// it as soon as the write returns. FrameGap is an hour: a frame that waited for a
// gap could not match within the test.
func TestWaitMatchesPromptAtWriteEnd(t *testing.T) {
	term := newSession(t)
	release := make(chan struct{})
	term.Run(func() error {
		_, err := io.WriteString(term.Output(), "prompt> ")
		<-release
		return err
	})
	d := newDriver(t, term, driver.Options{FrameGap: time.Hour})
	snap, err := d.Wait(t.Context(), "prompt>", driver.WaitOptions{})
	require.NoError(t, err)
	assert.Equal(t, "prompt>", snap.Text())
	close(release)
	_, err = term.Wait(t.Context())
	require.NoError(t, err)
}

// A write that ends inside a UTF-8 sequence is not a frame, since the next write
// completes the rune and may extend the text before it. A wait sees only the frame
// that the completing write leaves.
func TestWriteEndingMidRuneIsNotAFrame(t *testing.T) {
	term := newSession(t)
	release := make(chan struct{})
	term.Run(func() error {
		_, err := io.WriteString(term.Output(), "caf\xc3")
		if err != nil {
			return err
		}
		<-release
		_, err = io.WriteString(term.Output(), "\xa9")
		return err
	})
	// The first write is on the screen before the wait starts, so the wait's first
	// look at the screen is at that write.
	require.Eventually(t, func() bool { return preview(term).Text() == "caf" }, 5*time.Second, time.Millisecond)
	// The program is blocked, so nothing else is written before this check.
	_, atBoundary := term.BoundaryFrame(false)
	assert.False(t, atBoundary, "a write that ends inside a UTF-8 sequence is not a frame")

	d := newDriver(t, term, driver.Options{FrameGap: time.Hour})
	var frames []string
	waited := make(chan error, 1)
	go func() {
		_, err := d.WaitFunc(t.Context(), func(s *termemu.Snapshot) bool {
			frames = append(frames, s.Text())
			return strings.Contains(s.Text(), "café")
		}, driver.WaitOptions{})
		waited <- err
	}()
	close(release)
	require.NoError(t, <-waited)
	assert.Equal(t, []string{"café"}, frames)
	_, err := term.Wait(t.Context())
	require.NoError(t, err)
}

// A program that returns inside a UTF-8 sequence leaves its complete text
// committed, since no later write can extend it.
func TestReturnCommitsTextBeforePartialRune(t *testing.T) {
	term := newSession(t)
	term.Run(func() error {
		_, err := io.WriteString(term.Output(), "e\xcc")
		return err
	})
	require.NoError(t, term.Drain(t.Context()))
	assert.Equal(t, "e", preview(term).Text())
}

// A frame that ends in a base is judged with the base shown, but the base stays
// held on the screen, so the variation selector in the next write still joins it.
func TestBoundaryFrameKeepsBaseOpenForItsMark(t *testing.T) {
	term := newSession(t)
	release := make(chan struct{})
	term.Run(func() error {
		_, err := io.WriteString(term.Output(), "✔")
		if err != nil {
			return err
		}
		<-release
		_, err = io.WriteString(term.Output(), "️")
		return err
	})
	d := newDriver(t, term, driver.Options{FrameGap: time.Hour})
	_, err := d.Wait(t.Context(), "✔", driver.WaitOptions{})
	require.NoError(t, err)
	_, pending := term.Screen().Observe()
	assert.True(t, pending, "the frame shows the base without committing it")

	close(release)
	_, err = term.Wait(t.Context())
	require.NoError(t, err)
	assert.Equal(t, 2, preview(term).Cells[0][0].Width)
}

// A frame after a resize wraps at the new width, since the held run is drawn on the
// screen's current size.
func TestBoundaryFrameWrapsAtTheCurrentWidth(t *testing.T) {
	term := newSession(t)
	require.NoError(t, term.Resize(4, 5))
	// The program stays running, so the run is held. The frame is judged while it is
	// held, so it shows the wrap at the width the screen has now.
	release := make(chan struct{})
	term.Run(func() error {
		_, err := io.WriteString(term.Output(), "abcdef")
		<-release
		return err
	})
	d := newDriver(t, term, driver.Options{FrameGap: time.Hour})
	snap, err := d.Wait(t.Context(), "ef", driver.WaitOptions{})
	require.NoError(t, err)
	assert.Equal(t, "abcd\nef", snap.Text())
	close(release)
	_, err = term.Wait(t.Context())
	require.NoError(t, err)
}
