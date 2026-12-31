package driver

import (
	"errors"
	"os"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/databricks/cli/libs/termemu"
	"github.com/databricks/cli/libs/termemu/internal/termfake"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNewRefusesNegativeOptions(t *testing.T) {
	term := termfake.New(t, 20, 5)
	_, err := New(term, Options{WaitTimeout: -time.Second})
	assert.ErrorContains(t, err, "WaitTimeout is negative")
	_, err = New(term, Options{})
	assert.NoError(t, err, "zero selects the default")
}

func TestCallsRefuseNegativeDurationsAndNilPredicates(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := termfake.New(t, 20, 5)
		d := mustDriver(t, term, Options{})
		ctx := t.Context()

		_, err := d.Wait(ctx, "x", WaitOptions{Timeout: -time.Second})
		assert.ErrorContains(t, err, "negative timeout")
		_, err = d.WaitNot(ctx, "x", -time.Second)
		assert.ErrorContains(t, err, "negative timeout")
		_, err = d.WaitRegex(ctx, nil, WaitOptions{})
		assert.Error(t, err)
		_, err = d.WaitFunc(ctx, nil, WaitOptions{})
		assert.ErrorIs(t, err, errNilPredicate)
		_, err = d.Settle(ctx, -time.Millisecond, 0)
		assert.ErrorContains(t, err, "negative settle window")
		_, err = d.WaitExit(ctx, -time.Second)
		assert.ErrorContains(t, err, "negative timeout")
		_, err = d.ExpectSignal(ctx, nil, 0)
		assert.Error(t, err, "a nil signal would match a normal exit")
		assert.Error(t, d.Sleep(ctx, -time.Second))
	})
}

// ExitTimeoutError is raised by WaitExit, which leaves the program running, so its
// message must not claim a kill.
func TestExitTimeoutErrorDoesNotClaimKill(t *testing.T) {
	assert.Equal(t, "timed out after 1s waiting for exit", ExitTimeoutError{Timeout: time.Second}.Error())
	synctest.Test(t, func(t *testing.T) {
		term := termfake.New(t, 20, 5)
		d := mustDriver(t, term, Options{})
		_, err := d.WaitExit(t.Context(), 40*time.Millisecond)
		timeout, ok := errors.AsType[ExitTimeoutError](err)
		require.True(t, ok, "got %v", err)
		assert.Equal(t, 40*time.Millisecond, timeout.Timeout)
	})
}

// The final frame of an exited program is judged against the deadline like any other
// match. Here the predicate runs past the timeout, so the wait fails with its timeout
// rather than passing a match that ended late.
func TestFinalFrameCheckedAgainstDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := termfake.New(t, 20, 5)
		term.Emit("READY")
		term.Exit(termemu.ExitStatus{Code: 0})
		d := mustDriver(t, term, Options{})
		slow := func(s *termemu.Snapshot) bool {
			time.Sleep(50 * time.Millisecond)
			return s.Contains("READY")
		}
		_, err := d.untilFrame(t.Context(), 40*time.Millisecond, false, false, slow)
		assert.EqualError(t, err, "timed out after 40ms")
	})
}

// A reap that fails has no status, so the wait reports the reap error, not a timeout
// or a program that exited without the text.
func TestWaitReportsReapErrorInsteadOfTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := termfake.New(t, 20, 5)
		term.WaitErr = errors.New("wait: no child processes")
		term.Exit(termemu.ExitStatus{})
		d := mustDriver(t, term, Options{})

		_, err := d.Wait(t.Context(), "never", WaitOptions{})
		assert.ErrorContains(t, err, "waiting for the program to exit: wait: no child processes")
		_, isTimeout := errors.AsType[WaitTimeoutError](err)
		assert.False(t, isTimeout)
	})
}

// A drain error that is not a truncation is kept on the final frame: the wait reports
// that the program exited and carries the drain error, so the error is not lost.
func TestFinalFrameKeepsDrainError(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		drainErr := errors.New("read output: input/output error")
		term := termfake.New(t, 20, 5)
		term.DrainErr = drainErr
		term.Exit(termemu.ExitStatus{Code: 3})
		d := mustDriver(t, term, Options{})

		_, err := d.Wait(t.Context(), "never", WaitOptions{})
		assert.ErrorIs(t, err, drainErr)
		exited, ok := errors.AsType[ProgramExitedError](err)
		require.True(t, ok, "got %v", err)
		assert.Equal(t, 3, exited.Status.Code)
	})
}

// A boundary terminal whose program stops inside an escape sequence has no frame, so the
// wait fails at NoFrameTimeout, not at its own timeout.
func TestBoundaryTerminalNoFrameTimeoutFiresWithoutFurtherWrites(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := termfake.New(t, 20, 5)
		d := mustDriver(t, boundaryTerm{term}, Options{NoFrameTimeout: time.Second, WaitTimeout: 10 * time.Second})
		// The write lands after the wait subscribes, since the clock starts at a change the
		// observer reads.
		go func() {
			time.Sleep(100 * time.Millisecond)
			term.Emit("\x1b]0;")
		}()
		start := time.Now()

		_, err := d.Wait(t.Context(), "x", WaitOptions{})
		assert.ErrorIs(t, err, ErrNoFrame)
		assert.Equal(t, time.Second, time.Since(start)-100*time.Millisecond)
	})
}

// Preview shows held text in a failure view, so the screen a failure reports is the one
// the program had drawn, including its last run.
func TestViewShowsHeldRun(t *testing.T) {
	term := termfake.New(t, 20, 5)
	_, err := term.Screen().Write([]byte("Name"))
	require.NoError(t, err)
	d := mustDriver(t, term, Options{})
	assert.Equal(t, "Name", d.View().Screen.Text())
	assert.Equal(t, "Name", d.Preview(false).Text())
	_, pending := term.Screen().Observe()
	assert.True(t, pending, "reading the view does not commit the run")
}

// Resize resizes the screen the program draws on, not only the record of the call.
func TestDriverResizeResizesScreen(t *testing.T) {
	term := termfake.New(t, 20, 5)
	d := mustDriver(t, term, Options{})
	require.NoError(t, d.Resize(12, 3))
	cols, rows := term.Screen().Size()
	assert.Equal(t, [2]int{12, 3}, [2]int{cols, rows})
}

// A kill is marked on the status it leaves, and a signal the caller sent is not.
func TestKillMarksStatusKilledSignalDoesNot(t *testing.T) {
	killed := termfake.New(t, 20, 5)
	require.NoError(t, killed.Kill())
	killed.Exit(termemu.ExitStatus{Signal: syscall.SIGKILL})
	st, err := killed.Wait(t.Context())
	require.NoError(t, err)
	assert.True(t, st.Killed)

	signaled := termfake.New(t, 20, 5)
	require.NoError(t, signaled.Signal(os.Kill))
	signaled.Exit(termemu.ExitStatus{Signal: os.Kill})
	st, err = signaled.Wait(t.Context())
	require.NoError(t, err)
	assert.False(t, st.Killed)
}
