package driver

import (
	"context"
	"errors"
	"regexp"
	"testing"
	"testing/synctest"
	"time"

	"github.com/databricks/cli/libs/termemu"
	"github.com/databricks/cli/libs/termemu/internal/termfake"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newTestDriver(t *testing.T, term *termfake.Term) *Driver {
	t.Helper()
	d, err := New(term, Options{NoFrameTimeout: time.Second})
	require.NoError(t, err)
	return d
}

func TestDriverWaitReturnsTheMatchedFrame(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := termfake.New(t, 20, 5)
		term.Emit("READY")
		d := newTestDriver(t, term)

		snap, err := d.Wait(t.Context(), "READY", WaitOptions{})
		require.NoError(t, err)
		assert.Contains(t, snap.Text(), "READY")
	})
}

func TestDriverWaitFailsAtItsTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := termfake.New(t, 20, 5)
		d := newTestDriver(t, term)

		_, err := d.Wait(t.Context(), "never", WaitOptions{Timeout: 40 * time.Millisecond})
		require.EqualError(t, err, "timed out after 40ms")
	})
}

func TestDriverWaitNotPassesWhenTextClears(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := termfake.New(t, 20, 5)
		term.Emit("busy")
		d := newTestDriver(t, term)
		go func() {
			time.Sleep(50 * time.Millisecond)
			term.Emit("\r\x1b[2Kidle")
		}()

		snap, err := d.WaitNot(t.Context(), "busy", time.Second)
		require.NoError(t, err)
		assert.NotContains(t, snap.Text(), "busy")
	})
}

func TestDriverWaitRegexAndWaitFunc(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := termfake.New(t, 20, 5)
		term.Emit("profile 42")
		d := newTestDriver(t, term)

		_, err := d.WaitRegex(t.Context(), regexp.MustCompile(`profile \d+`), WaitOptions{})
		require.NoError(t, err)
		_, err = d.WaitFunc(t.Context(), func(s *termemu.Snapshot) bool {
			return s.Contains("42")
		}, WaitOptions{})
		require.NoError(t, err)
	})
}

func TestDriverRefusesWhatATapeRefuses(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := termfake.New(t, 20, 5)
		d := newTestDriver(t, term)

		_, err := d.Wait(t.Context(), "   ", WaitOptions{})
		assert.EqualError(t, err, "empty text: nothing to wait for")
		_, err = d.WaitRegex(t.Context(), regexp.MustCompile(""), WaitOptions{})
		assert.EqualError(t, err, "empty pattern: nothing to wait for")
		assert.EqualError(t, d.Key(t.Context(), "NoSuchKey", 1), `unknown key "NoSuchKey"`)
		assert.Error(t, d.Key(t.Context(), "Enter", 0))
		assert.Error(t, d.Resize(0, 5))
	})
}

func TestDriverTypeAndKeyWriteWhatTheTapeWould(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := termfake.New(t, 20, 5)
		d := newTestDriver(t, term)

		require.NoError(t, d.Type(t.Context(), "ab"))
		require.NoError(t, d.Key(t.Context(), "Enter", 2))
		require.NoError(t, d.EOF(t.Context()))

		var got []string
		for _, w := range term.Written() {
			got = append(got, string(w.Data))
		}
		enter := string(termemu.KeyEnter)
		assert.Equal(t, []string{"ab", enter, enter, "\x04"}, got)
	})
}

func TestDriverExpectExitReportsMismatchAfterStatus(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := termfake.New(t, 20, 5)
		term.Exit(termemu.ExitStatus{Code: 1})
		d := newTestDriver(t, term)

		status, err := d.ExpectExit(t.Context(), 0, time.Second)
		assert.Equal(t, 1, status.Code, "a mismatch carries the status it got")
		mismatch, ok := errors.AsType[ExitMismatchError](err)
		require.True(t, ok, "got %v", err)
		assert.Equal(t, termemu.ExitStatus{Code: 1}, mismatch.Got)
		assert.ErrorContains(t, err, "expected exit code 0")

		term2 := termfake.New(t, 20, 5)
		term2.Exit(termemu.ExitStatus{Code: 0})
		_, err = newTestDriver(t, term2).ExpectExit(t.Context(), 0, time.Second)
		require.NoError(t, err)
	})
}

func TestDriverWaitExitDrainsAndNotesTruncation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := termfake.New(t, 20, 5)
		term.DrainFor = 30 * time.Millisecond
		term.Truncate = true
		term.Exit(termemu.ExitStatus{Code: 0})
		d := newTestDriver(t, term)

		status, err := d.WaitExit(t.Context(), time.Second)
		require.NoError(t, err)
		assert.Equal(t, 0, status.Code)
		truncated, err := d.Drain(t.Context())
		require.NoError(t, err)
		assert.True(t, truncated, "a drain that gave up is returned as truncated, not as an error")
	})
}

func TestDriverWaitExitTimesOutWithoutKilling(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := termfake.New(t, 20, 5)
		d := newTestDriver(t, term)

		_, err := d.WaitExit(t.Context(), 40*time.Millisecond)
		require.Error(t, err)
		assert.Empty(t, term.SentSignals(), "the driver leaves the program running; its owner closes it")
	})
}

func TestDriverSettleReturnsTheQuietFrame(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := termfake.New(t, 20, 5)
		term.Emit("ready")
		d := newTestDriver(t, term)

		snap, err := d.Settle(t.Context(), 50*time.Millisecond, time.Second)
		require.NoError(t, err)
		assert.Contains(t, snap.Text(), "ready")
		_, err = d.Settle(t.Context(), time.Second, time.Second)
		assert.ErrorContains(t, err, "leaves no time before the maximum")
	})
}

func TestDriverSettleSnapshotSettlesAndSnapshotDoesNot(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := termfake.New(t, 20, 5)
		term.Emit("first")
		d := newTestDriver(t, term)

		snap, err := d.SettleSnapshot(t.Context(), false)
		require.NoError(t, err)
		assert.Contains(t, snap.Text(), "first")
		assert.Contains(t, d.Snapshot(false).Text(), "first")
	})
}

func TestDriverCanceledContextRunsNoWrite(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := termfake.New(t, 20, 5)
		d := newTestDriver(t, term)
		ctx, cancel := context.WithCancel(t.Context())
		cancel()

		assert.ErrorIs(t, d.Type(ctx, "x"), context.Canceled)
		assert.Empty(t, term.Written())
	})
}

// boundaryTerm is a termfake.Term that reports its boundaries, as pipeterm does. The fake
// commits each write itself with Flush, so a boundary here never holds a run.
type boundaryTerm struct {
	*termfake.Term
}

func (b boundaryTerm) BoundaryFrame(withScrollback bool) (*termemu.Snapshot, bool) {
	return b.Screen().Preview(withScrollback)
}

// A terminal that reports its boundaries is judged at the write that ends a frame,
// not after a gap, so a wait matches at once. FrameGap is an hour here, and the
// match is at the same instant as the write.
func TestDriverWaitMatchesAtWriteEndWithoutGap(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := termfake.New(t, 20, 5)
		term.Emit("Name: ")
		d := mustDriver(t, boundaryTerm{term}, Options{FrameGap: time.Hour, NoFrameTimeout: time.Second})

		start := time.Now()
		snap, err := d.Wait(t.Context(), "Name:", WaitOptions{})
		require.NoError(t, err)
		assert.Contains(t, snap.Text(), "Name:")
		assert.Zero(t, time.Since(start))
	})
}

// A program that draws one frame in several writes is matched at each write that
// ends a frame. A wait for text the first write shows matches before the second
// write, the same exposure a gapped frame has when a pause falls inside a frame. A
// wait for text only the last write adds matches at that write.
func TestDriverMultiWriteFrameIsMatchedAtEachWrite(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := termfake.New(t, 20, 5)
		term.Emit("Hel")
		d := mustDriver(t, boundaryTerm{term}, Options{FrameGap: time.Hour, NoFrameTimeout: time.Second})

		_, err := d.Wait(t.Context(), "Hel", WaitOptions{})
		require.NoError(t, err)

		go func() {
			time.Sleep(10 * time.Millisecond)
			term.Emit("lo")
		}()
		start := time.Now()
		snap, err := d.Wait(t.Context(), "Hello", WaitOptions{})
		require.NoError(t, err)
		assert.Contains(t, snap.Text(), "Hello")
		assert.Equal(t, 10*time.Millisecond, time.Since(start))
	})
}

// Settle on a terminal that reports its boundaries returns the frame of the last
// write once it has not changed for the window. The window counts from the write
// that changed the frame, so the settle ends one window after the second write.
func TestDriverSettleAtBoundariesReturnsLastWrite(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := termfake.New(t, 20, 5)
		term.Emit("a")
		go func() {
			time.Sleep(10 * time.Millisecond)
			term.Emit("ab")
		}()
		d := mustDriver(t, boundaryTerm{term}, Options{FrameGap: time.Hour, NoFrameTimeout: time.Second})

		start := time.Now()
		snap, err := d.Settle(t.Context(), 50*time.Millisecond, time.Second)
		require.NoError(t, err)
		assert.Contains(t, snap.Text(), "ab")
		assert.Equal(t, 60*time.Millisecond, time.Since(start))
	})
}

// Complete writes every 30ms are boundaries, so the no-frame clock restarts at each
// one, and the wait for the last write's text succeeds though the screen changes for
// three seconds, far longer than NoFrameTimeout.
func TestDriverBoundaryNoFrameClockRestartsAtEachBoundary(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := termfake.New(t, 20, 5)
		writerDone := make(chan struct{})
		go func() {
			defer close(writerDone)
			for range 100 {
				time.Sleep(30 * time.Millisecond)
				term.Emit("tick\r\n")
			}
			term.Emit("done")
		}()
		d := mustDriver(t, boundaryTerm{term}, Options{NoFrameTimeout: time.Second})

		snap, err := d.Wait(t.Context(), "done", WaitOptions{Timeout: 10 * time.Second})
		require.NoError(t, err)
		assert.Contains(t, snap.Text(), "done")
		<-writerDone
	})
}

// Writes that never complete a frame, here text inside an OSC that is never
// terminated, leave no boundary, so the wait fails with the no-frame error once
// NoFrameTimeout has passed since the first of them.
func TestDriverBoundaryNoFrameWhenWritesNeverCompleteAFrame(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := termfake.New(t, 20, 5)
		term.Emit("\x1b]0;")
		// The writer ends before the test does, since synctest does not let a
		// goroutine outlive the test function.
		writerDone := make(chan struct{})
		go func() {
			defer close(writerDone)
			for range 50 {
				time.Sleep(30 * time.Millisecond)
				term.Emit("x")
			}
		}()
		d := mustDriver(t, boundaryTerm{term}, Options{NoFrameTimeout: time.Second})

		_, err := d.Wait(t.Context(), "never", WaitOptions{Timeout: 10 * time.Second})
		require.ErrorIs(t, err, ErrNoFrame)
		<-writerDone
	})
}

// A program that stopped inside a sequence before the wait subscribed sends no
// further change, so no notification starts the no-frame clock. The wait's first
// read finds no boundary and starts it, so the wait fails at NoFrameTimeout rather
// than at its own timeout.
func TestDriverBoundaryNoFrameWhenProgramStoppedInsideASequence(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := termfake.New(t, 20, 5)
		term.Emit("\x1b]0;")
		d := mustDriver(t, boundaryTerm{term}, Options{NoFrameTimeout: time.Second})

		start := time.Now()
		_, err := d.Wait(t.Context(), "never", WaitOptions{Timeout: 10 * time.Second})
		require.ErrorIs(t, err, ErrNoFrame)
		assert.Equal(t, time.Second, time.Since(start))
	})
}

// A terminal can report a program that ended after the deadline as
// DeadlineExceeded before the wait's own timer has fired. That is the wait's
// timeout, so the wait fails with WaitTimeoutError, not with a failed reap.
func TestDriverWaitTreatsALateExitAsItsTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := termfake.New(t, 20, 5)
		term.Emit("x")
		term.WaitErr = context.DeadlineExceeded
		term.Exit(termemu.ExitStatus{})
		d := mustDriver(t, term, Options{NoFrameTimeout: time.Second})

		_, err := d.Wait(t.Context(), "never", WaitOptions{Timeout: 200 * time.Millisecond})
		_, timedOut := errors.AsType[WaitTimeoutError](err)
		assert.True(t, timedOut, "got %v", err)
	})
}

// mustDriver is New for a test whose options are valid.
func mustDriver(t *testing.T, term Terminal, opts Options) *Driver {
	t.Helper()
	d, err := New(term, opts)
	require.NoError(t, err)
	return d
}
