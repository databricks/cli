//go:build unix

package ptyterm_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/databricks/cli/libs/termemu"
	"github.com/databricks/cli/libs/termemu/ptyterm"
	"github.com/databricks/cli/libs/termemu/ptyterm/ptytermtest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/term"
)

// The tests below run real shells and utilities on a real PTY. They rely on
// termemu.Screen to show what the child printed, so a failure can be read off
// the screen the way a user would read it.
//
// Assumptions: /bin/sh is POSIX sh, and sleep takes whole seconds. Tests that
// need fractional sleep, or /bin/bash for its read -t, call
// skipUnlessLinuxOrDarwin, since only those two systems are checked for them.

// skipUnlessLinuxOrDarwin skips a test that uses fractional sleep or /bin/bash.
// GNU, BSD and macOS sleep accept fractions, and the tests were checked on Linux
// and macOS only.
func skipUnlessLinuxOrDarwin(t testing.TB) {
	t.Helper()
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skipf("uses fractional sleep or /bin/bash, which are checked only on linux and darwin, not %s", runtime.GOOS)
	}
}

// skipUnlessLinux skips a test whose outcome depends on the terminal outliving
// its session leader. darwin revokes the terminal when the leader exits, so a
// descendant cannot hold it open there (see Drain). Linux keeps it open.
func skipUnlessLinux(t testing.TB) {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("darwin revokes the terminal when the leader exits, so a descendant cannot hold it open")
	}
}

// waitForExit waits for the exit and for the output to end, so the screen is
// final when it returns. It returns ErrOutputTruncated if the drain gave up.
func waitForExit(t *testing.T, s *ptyterm.Session) (termemu.ExitStatus, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	status, err := s.Wait(ctx)
	if err != nil {
		return status, err
	}
	return status, s.Drain(ctx)
}

func TestStartDefaultSizeAndTerm(t *testing.T) {
	s := ptytermtest.Start(t, []string{"/bin/sh", "-c", "stty size; echo term=$TERM"}, ptyterm.Options{})

	ptytermtest.WaitFor(t, s, "40 120")
	ptytermtest.WaitFor(t, s, "term=xterm-256color")
	cols, rows := s.Screen().Size()
	assert.Equal(t, 120, cols)
	assert.Equal(t, 40, rows)
}

func TestStartScrubsAgentVariables(t *testing.T) {
	t.Setenv("CLAUDECODE", "1")
	s := ptytermtest.Start(t, []string{"/bin/sh", "-c", `echo agent=[${CLAUDECODE-unset}]`}, ptyterm.Options{})

	ptytermtest.WaitFor(t, s, "agent=[unset]")
}

// Start appends TERM to the caller's Env. The caller's slice may have room after
// its length, and that room is the caller's, so Start must not write into it.
func TestStartDoesNotWriteIntoCallerEnvCapacity(t *testing.T) {
	env := make([]string, 1, 4)
	env[0] = "MARK=1"
	spare := env[:2]
	spare[1] = "keep"

	s := ptytermtest.Start(t, []string{"/bin/sh", "-c", "echo mark=$MARK term=$TERM"}, ptyterm.Options{Env: env})
	ptytermtest.WaitFor(t, s, "mark=1 term=xterm-256color")
	assert.Equal(t, "keep", spare[1])
}

// Term is the default: a TERM the caller puts in Env wins, as the binary's
// --env TERM=... does.
func TestStartWithExplicitEnvAndTerm(t *testing.T) {
	s := ptytermtest.Start(t, []string{"/bin/sh", "-c", "echo mark=$MARK term=$TERM"}, ptyterm.Options{
		Env:  []string{"MARK=1", "TERM=ignored"},
		Term: "dumb",
	})

	ptytermtest.WaitFor(t, s, "mark=1 term=ignored")
}

func TestStartTermWithoutEnvTERMOverridesInherited(t *testing.T) {
	t.Setenv("TERM", "linux")
	s := ptytermtest.Start(t, []string{"/bin/sh", "-c", "echo term=$TERM"}, ptyterm.Options{Term: "screen"})

	ptytermtest.WaitFor(t, s, "term=screen")
}

// The filter sees the text the child prints, so a value replaced by it is laid
// out at the width of the replacement: the raw value would wrap in 20 columns.
func TestStartTextFilterLaysOutReplacement(t *testing.T) {
	const value = "/tmp/xxxxxxxxxxxxxxxxx"
	s := ptytermtest.Start(t, []string{"/bin/sh", "-c", "printf 'x %s/rest\\n' " + value}, ptyterm.Options{
		Cols: 20,
		Rows: 6,
		TextFilter: func(text string) string {
			return strings.ReplaceAll(text, value, "[D]")
		},
	})

	ptytermtest.WaitFor(t, s, "x [D]/rest")
	assert.False(t, s.Screen().Snapshot().Contains("/rest\n/"), "the value must not wrap")
}

func TestStartInDirectory(t *testing.T) {
	dir := t.TempDir()
	s := ptytermtest.Start(t, []string{"/bin/sh", "-c", "pwd"}, ptyterm.Options{Dir: dir})

	ptytermtest.WaitFor(t, s, filepath.Base(dir))
}

func TestStartRejectsMissingCommand(t *testing.T) {
	_, err := ptyterm.Start(t.Context(), nil, ptyterm.Options{})
	require.Error(t, err)

	_, err = ptyterm.Start(t.Context(), []string{filepath.Join(t.TempDir(), "missing")}, ptyterm.Options{})
	require.Error(t, err)
}

// Sizes are validated before the child starts, so a rejected size leaves no child
// running.
func TestStartRejectsOutOfRangeSize(t *testing.T) {
	for _, opts := range []ptyterm.Options{{Cols: -1}, {Cols: 70000}, {Rows: -1}, {Rows: 70000}} {
		_, err := ptyterm.Start(t.Context(), []string{"/bin/sleep", "100"}, opts)
		require.Error(t, err, "options %+v", opts)
	}
}

// A negative hold gap is a caller's mistake, so Start reports it instead of
// quietly using the default.
func TestStartRejectsNegativeHoldGap(t *testing.T) {
	_, err := ptyterm.Start(t.Context(), []string{"/bin/sleep", "100"}, ptyterm.Options{HoldGap: -time.Millisecond})
	require.ErrorContains(t, err, "HoldGap")
}

func TestResizeRejectsOutOfRangeSizeAndKeepsScreen(t *testing.T) {
	s := ptytermtest.Start(t, []string{"/bin/sleep", "100"}, ptyterm.Options{})

	require.Error(t, s.Resize(-1, 20))
	require.Error(t, s.Resize(60, 70000))
	cols, rows := s.Screen().Size()
	assert.Equal(t, 120, cols)
	assert.Equal(t, 40, rows)
}

func TestCookedModeEchoesAndChildReadsTypedLine(t *testing.T) {
	s := ptytermtest.Start(t, []string{"/bin/cat"}, ptyterm.Options{})

	_, err := s.Write([]byte("hello\r"))
	require.NoError(t, err)
	// One echo from the line discipline and one from cat.
	require.Eventually(t, func() bool {
		return strings.Count(s.Screen().Snapshot().Text(), "hello") == 2
	}, 10*time.Second, 10*time.Millisecond, "want the echo and the cat output")
}

func TestResizeIsObservedByChild(t *testing.T) {
	s := ptytermtest.Start(t, []string{"/bin/sh", "-c", "stty size; read _; stty size; read _"}, ptyterm.Options{})
	ptytermtest.WaitFor(t, s, "40 120")

	require.NoError(t, s.Resize(60, 20))
	cols, rows := s.Screen().Size()
	require.Equal(t, 60, cols)
	require.Equal(t, 20, rows)

	_, err := s.Write([]byte("\r"))
	require.NoError(t, err)
	ptytermtest.WaitFor(t, s, "20 60")
}

// A child that redraws on SIGWINCH draws at the new width. Its redraw is 100
// columns of x. Drawn at 60 columns, all 100 stay on screen: the row wraps onto
// a second line. Drawn at the old 120 and then resized, the row is cut to 60 and
// 40 x are lost. So the number of x on screen shows which geometry the redraw
// was ingested into.
//
// The child runs a short foreground sleep rather than `sleep 100 & wait`. A
// shell that gets the signal while it forks a background job defers the trap
// until that job ends, which here is 100 s. The window is wider on darwin, so
// the trap fired in 0.04 s on one run and never within 10 s on others.
func TestResizeScreenBeforeChildRedraws(t *testing.T) {
	script := `trap 'printf "%0100d\n" 0 | tr 0 x; echo DONE' WINCH; echo ready; while :; do sleep 0.1; done`
	s := ptytermtest.Start(t, []string{"/bin/sh", "-c", script}, ptyterm.Options{})
	ptytermtest.WaitFor(t, s, "ready")

	require.NoError(t, s.Resize(60, 20))
	snap := ptytermtest.WaitFor(t, s, "DONE")
	assert.Equal(t, 60, snap.Cols)
	assert.Equal(t, 100, strings.Count(snap.Text(), "x"))
}

func TestCtrlCInCookedModeSendsSIGINT(t *testing.T) {
	s := ptytermtest.Start(t, []string{"/bin/sh", "-c", "echo ready; exec cat"}, ptyterm.Options{})
	ptytermtest.WaitFor(t, s, "ready")

	_, err := s.Write([]byte{0x03})
	require.NoError(t, err)
	status, err := waitForExit(t, s)
	require.NoError(t, err)
	assert.Equal(t, syscall.SIGINT, status.Signal)
}

func TestSignalDeliversToChild(t *testing.T) {
	s := ptytermtest.Start(t, []string{"/bin/sh", "-c", "echo ready; exec sleep 100"}, ptyterm.Options{})
	ptytermtest.WaitFor(t, s, "ready")

	require.NoError(t, s.Signal(os.Interrupt))
	status, err := waitForExit(t, s)
	require.NoError(t, err)
	assert.Equal(t, syscall.SIGINT, status.Signal)
}

func TestWaitReturnsExitCode(t *testing.T) {
	s := ptytermtest.Start(t, []string{"/bin/sh", "-c", "exit 3"}, ptyterm.Options{})

	status, err := waitForExit(t, s)
	require.NoError(t, err)
	assert.Equal(t, 3, status.Code)
	assert.Nil(t, status.Signal)
}

// A fast-exiting child writes its whole output before it exits. The output
// must reach the screen before the drain returns, and must not be cut off by the
// master reporting EIO early, so the screen is checked after waitForExit only.
func TestWaitReturnsOnlyAfterFastExitOutputIsOnScreen(t *testing.T) {
	for range 10 {
		s := ptytermtest.Start(t, []string{"/bin/sh", "-c", "echo hi"}, ptyterm.Options{})

		// NoError also means the drain did not give up, which it would with
		// ErrOutputTruncated.
		_, err := waitForExit(t, s)
		require.NoError(t, err)
		assert.Contains(t, s.Screen().Snapshot().Text(), "hi")
		assert.NotContains(t, string(s.RawTail()), "[ptyterm:")
	}
}

func TestWaitIsCachedAndHonorsContext(t *testing.T) {
	s := ptytermtest.Start(t, []string{"/bin/sleep", "100"}, ptyterm.Options{})

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := s.Wait(ctx)
	require.ErrorIs(t, err, context.Canceled)

	require.NoError(t, s.Signal(os.Kill))
	first, err := waitForExit(t, s)
	require.NoError(t, err)
	second, err := waitForExit(t, s)
	require.NoError(t, err)
	assert.Equal(t, first, second)
	assert.Equal(t, syscall.SIGKILL, first.Signal)
}

func TestStdoutRedirectKeepsStdoutOffScreen(t *testing.T) {
	out, err := os.Create(filepath.Join(t.TempDir(), "stdout.txt"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = out.Close() })

	s := ptytermtest.Start(t, []string{"/bin/sh", "-c", "echo to-file; echo to-screen >&2"}, ptyterm.Options{Stdout: out})
	ptytermtest.WaitFor(t, s, "to-screen")
	_, err = waitForExit(t, s)
	require.NoError(t, err)

	data, err := os.ReadFile(out.Name())
	require.NoError(t, err)
	assert.Equal(t, "to-file\n", string(data))
	assert.NotContains(t, s.Screen().Snapshot().Text(), "to-file")
}

func TestRawLogAndRawTailSeeEveryByte(t *testing.T) {
	var log bytes.Buffer
	script := `printf '\033[31mred\033[0m\n'; i=0; while [ $i -lt 2000 ]; do echo line$i; i=$((i+1)); done; echo END`
	s := ptytermtest.Start(t, []string{"/bin/sh", "-c", script}, ptyterm.Options{RawLog: &log})

	_, err := waitForExit(t, s)
	require.NoError(t, err)
	assert.Contains(t, log.String(), "\x1b[31mred")
	assert.Contains(t, log.String(), "line1999\r\nEND\r\n")

	tail := s.RawTail()
	assert.LessOrEqual(t, len(tail), 4<<10)
	assert.True(t, strings.HasSuffix(string(tail), "END\r\n"), "tail: %q", tail)
}

// A child that exits after a wait's deadline must not pass for one that exited in
// time. Each call below has both the expired deadline and the reaped status ready,
// which select resolves at random, so a status accepted on the tie fails the loop
// with near certainty.
func TestWaitDoesNotReturnStatusReapedAfterDeadline(t *testing.T) {
	skipUnlessLinuxOrDarwin(t)
	// The deadline is taken before the child starts. The child sleeps at least
	// 200 ms after it starts, so it is reaped after the deadline however the test
	// goroutine is scheduled. Taking the deadline after the start would let a delayed
	// goroutine see a child reaped before its deadline.
	ctx, cancel := context.WithDeadline(t.Context(), time.Now().Add(20*time.Millisecond))
	defer cancel()
	s := ptytermtest.Start(t, []string{"/bin/sh", "-c", "sleep 0.2; exit 0"}, ptyterm.Options{})
	<-ctx.Done()
	_, err := waitForExit(t, s)
	require.NoError(t, err)

	for range 50 {
		_, err := s.Wait(ctx)
		require.ErrorIs(t, err, context.DeadlineExceeded)
	}
}

// The other tie: the child was reaped in time, and the context's deadline has
// passed by the time Wait runs. The status was available before the deadline, so
// every call must return it. Both channels are ready on each call, so a Wait that
// reports ctx's error on the tie fails the loop with near certainty.
func TestWaitReturnsStatusReapedBeforeDeadlinePassed(t *testing.T) {
	s := ptytermtest.Start(t, []string{"/bin/sh", "-c", "exit 0"}, ptyterm.Options{})
	_, err := waitForExit(t, s)
	require.NoError(t, err)

	ctx, cancel := context.WithDeadline(t.Context(), time.Now())
	defer cancel()
	<-ctx.Done()

	for range 50 {
		status, err := s.Wait(ctx)
		require.NoError(t, err)
		assert.Equal(t, termemu.ExitStatus{Code: 0}, status)
	}
}

// The exit is reported as soon as the child is reaped. A descendant that keeps
// the terminal open and prints every 100 ms must not hold Wait, which is what
// the exit status depends on. Only Drain waits for the output, and it gives up
// at the cap, drainLimit, so the truncation shows there. The cap is shortened so
// the test does not wait out the default.
func TestWaitReportsExitWhileDescendantKeepsPrinting(t *testing.T) {
	skipUnlessLinux(t)
	defer ptyterm.SetDrainLimit(300 * time.Millisecond)()
	s := ptytermtest.Start(t, []string{"/bin/sh", "-c", "trap '' HUP; (while :; do echo tick; sleep 0.1; done) & echo started"}, ptyterm.Options{})

	began := time.Now()
	status, err := s.Wait(t.Context())
	require.NoError(t, err)
	assert.Less(t, time.Since(began), time.Second)
	assert.Equal(t, termemu.ExitStatus{Code: 0}, status)

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	require.ErrorIs(t, s.Drain(ctx), ptyterm.ErrOutputTruncated)
	assert.Contains(t, s.Screen().Snapshot().Text(), "tick")
	assert.True(t, strings.HasSuffix(string(s.RawTail()), "\n[ptyterm: the terminal stayed open after exit]\n"), "tail: %q", s.RawTail())
}

// The drain must not hold back text that is still on the screen as a held run.
// A prompt without a newline is shown one hold gap after it is written, even
// while a descendant keeps the terminal open after the exit. Only the drain's
// own silence bound, 2 s here, would commit it otherwise.
func TestHeldPromptShowsDuringDrainWithoutWaitingForIdle(t *testing.T) {
	s := ptytermtest.Start(t, []string{"/bin/sh", "-c", "trap '' HUP; (sleep 5) & printf 'prompt> '"}, ptyterm.Options{
		TextFilter: func(text string) string { return text },
	})
	_, err := s.Wait(t.Context())
	require.NoError(t, err)

	began := time.Now()
	ptytermtest.WaitFor(t, s, "prompt>")
	assert.Less(t, time.Since(began), 500*time.Millisecond)
}

// A grandchild that keeps the terminal open is the case the drain cutoff
// exists for. When the session leader exits the kernel sends SIGHUP to the
// foreground group, so the grandchild must ignore HUP, as a telemetry uploader
// that detaches would. The exit status is still available from Wait, and Drain
// reports the truncation. Close still releases the grandchild.
func TestGrandchildHoldingTerminalTruncatesOutput(t *testing.T) {
	skipUnlessLinux(t)
	s := ptytermtest.Start(t, []string{"/bin/sh", "-c", "trap '' HUP; sleep 30 & echo started"}, ptyterm.Options{})
	ptytermtest.WaitFor(t, s, "started")

	status, err := waitForExit(t, s)
	require.ErrorIs(t, err, ptyterm.ErrOutputTruncated)
	assert.Equal(t, 0, status.Code)
	// Failure dumps print RawTail, so the cut-off must be visible there too.
	assert.True(t, strings.HasSuffix(string(s.RawTail()), "\n[ptyterm: the terminal stayed open after exit]\n"), "tail: %q", s.RawTail())
}

// A child that closes its stdio and reopens its terminal through /dev/tty while
// it runs leaves no slave open for a moment. The output it writes after that must
// still reach the screen, so the pump must not take the gap for the end of output.
func TestOutputAfterChildReopensTerminalIsKept(t *testing.T) {
	s := ptytermtest.Start(t, []string{"/bin/sh", "-c", "exec <&- >&- 2>&-; sleep 1; echo REOPENED >/dev/tty"}, ptyterm.Options{})

	status, err := waitForExit(t, s)
	require.NoError(t, err)
	assert.Equal(t, 0, status.Code)
	assert.Contains(t, s.Screen().Snapshot().Text(), "REOPENED")
}

// The cutoff bounds the wait for output, not the time the pump spends feeding
// it to RawLog. The sink here stalls longer than the cutoff on the output of a
// child that exits normally, which must not be reported as truncation.
func TestSlowRawLogDoesNotCountTowardDrainCutoff(t *testing.T) {
	sink := &stallingWriter{stall: 2500 * time.Millisecond}
	s := ptytermtest.Start(t, []string{"/bin/sh", "-c", "echo hi"}, ptyterm.Options{RawLog: sink})

	_, err := waitForExit(t, s)
	require.NoError(t, err)
	assert.Contains(t, sink.buf.String(), "hi")
}

// stallingWriter sleeps on its first write, as a slow debug sink would. Only
// the output pump writes to it.
type stallingWriter struct {
	stall   time.Duration
	stalled bool
	buf     bytes.Buffer
}

func (w *stallingWriter) Write(p []byte) (int, error) {
	if !w.stalled {
		w.stalled = true
		time.Sleep(w.stall)
	}
	return w.buf.Write(p)
}

// RawLog is a debugging copy, so a slow sink must not hold the lock that
// Resize needs. The sink here blocks until the test releases it.
func TestResizeIsNotBlockedBySlowRawLog(t *testing.T) {
	sink := &gatedWriter{entered: make(chan struct{}), release: make(chan struct{})}
	s := ptytermtest.Start(t, []string{"/bin/sh", "-c", "echo hi; sleep 100"}, ptyterm.Options{RawLog: sink})
	// Registered after Start so it runs before Close: a sink still blocked
	// during teardown would make Close wait for the pump.
	releaseSink := sync.OnceFunc(func() { close(sink.release) })
	t.Cleanup(releaseSink)

	select {
	case <-sink.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("RawLog was never written")
	}
	done := make(chan error, 1)
	go func() { done <- s.Resize(60, 20) }()
	select {
	case err := <-done:
		require.NoError(t, err)
	case <-time.After(5 * time.Second):
		t.Fatal("Resize waited for the RawLog sink")
	}
	releaseSink()
}

// gatedWriter blocks its first write until release is closed. Only the output
// pump writes to it.
type gatedWriter struct {
	entered chan struct{}
	release chan struct{}
	written bool
}

func (w *gatedWriter) Write(p []byte) (int, error) {
	if !w.written {
		w.written = true
		close(w.entered)
		<-w.release
	}
	return len(p), nil
}

// A descendant in its own session keeps the terminal open, and it is outside
// the child's process group, so Close cannot signal it. Close must return
// anyway. The holder is a Go helper rather than setsid(1), which macOS lacks.
func TestCloseReturnsWhileDetachedHolderKeepsTerminal(t *testing.T) {
	holder := "PTYTERM_HELPER=holder '" + os.Args[0] + "' -test.run='^TestHelperDetachedHolder$'"
	s := ptytermtest.Start(t, []string{"/bin/sh", "-c", holder + " & echo started; wait"}, ptyterm.Options{})
	snap := ptytermtest.WaitFor(t, s, "holder=")
	pid := pidAfter(t, snap.Text(), "holder=")
	t.Cleanup(func() { _ = syscall.Kill(pid, syscall.SIGKILL) })

	began := time.Now()
	closed := make(chan error, 1)
	go func() { closed <- s.Close() }()
	select {
	case err := <-closed:
		require.NoError(t, err)
		// Close must not wait for the drain's 2 s cutoff, so the bound is below it.
		assert.Less(t, time.Since(began), time.Second)
	case <-time.After(4 * time.Second): // Only a hang reaches this bound.
		t.Fatal("Close did not return while a detached descendant held the terminal")
	}
}

// TestHelperDetachedHolder is the descendant for the test above. It runs only
// when re-executed with PTYTERM_HELPER=holder.
func TestHelperDetachedHolder(t *testing.T) {
	if os.Getenv("PTYTERM_HELPER") != "holder" {
		t.Skip("helper process, run by TestCloseReturnsWhileDetachedHolderKeepsTerminal")
	}
	if _, err := syscall.Setsid(); err != nil {
		t.Fatal(err)
	}
	fmt.Printf("holder=%d\n", os.Getpid())
	time.Sleep(30 * time.Second)
}

// pidAfter returns the number written after label in text, such as a pid that
// a shell echoed.
func pidAfter(t *testing.T, text, label string) int {
	t.Helper()
	_, rest, found := strings.Cut(text, label)
	require.True(t, found, "no %q on screen", label)
	pid, err := strconv.Atoi(strings.Fields(rest)[0])
	require.NoError(t, err)
	return pid
}

// The background subshell survives the leader's exit because it ignores HUP.
// The cutoff ends the drain with ErrOutputTruncated, and "late" is written
// after the cutoff. The screen must not change after Drain returns, so a
// caller's snapshot is final.
func TestOutputAfterCutoffIsNotIngested(t *testing.T) {
	skipUnlessLinux(t)
	s := ptytermtest.Start(t, []string{"/bin/sh", "-c", "trap '' HUP; (sleep 3; echo late) & echo early"}, ptyterm.Options{})
	ptytermtest.WaitFor(t, s, "early")

	_, err := waitForExit(t, s)
	require.ErrorIs(t, err, ptyterm.ErrOutputTruncated)
	gen := s.Screen().Generation()

	// "late" lands 3 s after the start. Checking at about 4 s covers that, so an
	// ingesting pump would have changed the screen by now.
	time.Sleep(2 * time.Second)
	assert.Equal(t, gen, s.Screen().Generation())
	assert.NotContains(t, s.Screen().Snapshot().Text(), "late")
	assert.NotContains(t, string(s.RawTail()), "late")
}

// The darwin form of TestOutputAfterCutoffIsNotIngested. The terminal is revoked
// when the leader exits, so the descendant's later write fails rather than
// reaching the screen, and the drain ends without truncation. What still holds
// is that nothing written after the exit is ingested.
func TestOutputAfterExitIsNotIngestedWhereExitRevokesTerminal(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("checks the darwin form, where the terminal is revoked at the leader's exit")
	}
	s := ptytermtest.Start(t, []string{"/bin/sh", "-c", "trap '' HUP; (sleep 3; echo late) & echo early"}, ptyterm.Options{})
	ptytermtest.WaitFor(t, s, "early")

	_, err := waitForExit(t, s)
	require.NoError(t, err)
	gen := s.Screen().Generation()

	time.Sleep(2 * time.Second)
	assert.Equal(t, gen, s.Screen().Generation())
	assert.NotContains(t, s.Screen().Snapshot().Text(), "late")
	assert.NotContains(t, string(s.RawTail()), "late")
}

// Killing the session kills its whole process group, so the background sleep
// dies too and releases the terminal. Without the group kill this Wait would
// report truncation after the drain cutoff.
func TestSIGKILLReachesProcessGroup(t *testing.T) {
	s := ptytermtest.Start(t, []string{"/bin/sh", "-c", "sleep 100 & echo started; wait"}, ptyterm.Options{})
	ptytermtest.WaitFor(t, s, "started")

	require.NoError(t, s.Signal(os.Kill))
	status, err := waitForExit(t, s)
	require.NoError(t, err)
	assert.Equal(t, syscall.SIGKILL, status.Signal)
}

func TestCloseEscalatesWhenChildIgnoresSIGTERM(t *testing.T) {
	s := ptytermtest.Start(t, []string{"/bin/sh", "-c", `trap "" TERM; echo ready; sleep 100`}, ptyterm.Options{})
	ptytermtest.WaitFor(t, s, "ready")

	began := time.Now()
	require.NoError(t, s.Close())
	// The grace period is a timer, so Close cannot return sooner. The upper
	// bound only catches a hang.
	elapsed := time.Since(began)
	assert.GreaterOrEqual(t, elapsed, time.Second, "Close must give SIGTERM a grace period")
	assert.Less(t, elapsed, 5*time.Second)

	status, err := waitForExit(t, s)
	require.NoError(t, err)
	assert.Equal(t, syscall.SIGKILL, status.Signal)
}

// A child that exits on SIGTERM ends with SIGTERM, not with the KILL that
// follows the grace period. Its exit time is not asserted: a wall-clock bound
// near the grace period would fail on a busy machine.
func TestCloseDoesNotWaitOutGraceWhenChildHonorsSIGTERM(t *testing.T) {
	s := ptytermtest.Start(t, []string{"/bin/sleep", "100"}, ptyterm.Options{})

	require.NoError(t, s.Close())
	status, err := waitForExit(t, s)
	require.NoError(t, err)
	assert.Equal(t, syscall.SIGTERM, status.Signal)
}

// The child closes its terminal descriptors, so the PTY reports EOF at once,
// but its TERM handler takes 0.3 s. Close must wait for the child to exit, not
// for the PTY to end, so the child dies of TERM rather than of the KILL that
// follows the grace period. The handler uses a fractional sleep, which GNU,
// BSD and macOS sleep all accept.
func TestCloseWaitsForChildAfterTERMNotForPTYEOF(t *testing.T) {
	skipUnlessLinuxOrDarwin(t)
	script := `trap 'sleep 0.3; trap - TERM; kill -TERM $$' TERM; echo ready; exec 0<&- 1>&- 2>&-; while :; do sleep 100 & wait; done`
	s := ptytermtest.Start(t, []string{"/bin/sh", "-c", script}, ptyterm.Options{})
	ptytermtest.WaitFor(t, s, "ready")

	began := time.Now()
	require.NoError(t, s.Close())
	elapsed := time.Since(began)
	assert.GreaterOrEqual(t, elapsed, 300*time.Millisecond, "Close must not return before the TERM handler finished")
	assert.Less(t, elapsed, 2*time.Second)

	status, err := waitForExit(t, s)
	require.NoError(t, err)
	assert.Equal(t, syscall.SIGTERM, status.Signal)
}

// The leader exits on TERM at once, while a member is still in its TERM handler.
// Close sent TERM while the leader ran, and the member's handler then writes the
// marker. Close does not signal the group once the leader is reaped, so the member
// is not KILLed and the marker appears after Close has returned. The member ignores
// HUP, which the kernel sends to the foreground group when the session leader
// exits; without that it would die before its handler runs.
func TestCloseDoesNotKillMembersAfterLeaderExits(t *testing.T) {
	skipUnlessLinuxOrDarwin(t)
	marker := filepath.Join(t.TempDir(), "marker")
	script := fmt.Sprintf(`(trap '' HUP; trap "sleep 0.3; echo done > '%s'; exit 0" TERM; echo member-ready; while :; do sleep 0.05 & wait; done) & exec sleep 100`, marker)
	s := ptytermtest.Start(t, []string{"/bin/sh", "-c", script}, ptyterm.Options{})
	ptytermtest.WaitFor(t, s, "member-ready")

	require.NoError(t, s.Close())
	require.Eventually(t, func() bool {
		data, err := os.ReadFile(marker)
		return err == nil && string(data) == "done\n"
	}, 5*time.Second, 10*time.Millisecond, "the member must finish its TERM handler, not be KILLed")
}

// Cancellation kills the whole process group, as Signal(os.Kill) does. The
// background sleep ignores HUP, and only a group kill reaches it.
func TestCancelingContextKillsProcessGroup(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	s, err := ptyterm.Start(ctx, []string{"/bin/sh", "-c", "trap '' HUP; sleep 100 & echo bg=$!; wait"}, ptyterm.Options{})
	require.NoError(t, err)
	t.Cleanup(func() { _ = s.Close() })
	snap := ptytermtest.WaitFor(t, s, "bg=")
	bg := pidAfter(t, snap.Text(), "bg=")

	cancel()
	require.Eventually(t, func() bool { return !processAlive(bg) }, 5*time.Second, 10*time.Millisecond,
		"the background sleep survived the cancellation")
	status, err := waitForExit(t, s)
	require.NoError(t, err)
	assert.Equal(t, syscall.SIGKILL, status.Signal)
}

// processAlive reports whether pid is still running. A zombie is not running;
// it only waits for its parent to reap it. Without /proc, kill(2) decides.
func processAlive(pid int) bool {
	if err := syscall.Kill(pid, 0); err != nil {
		return false
	}
	stat, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return true
	}
	// The state is the first field after the parenthesized command name.
	fields := strings.Fields(string(stat[bytes.LastIndexByte(stat, ')')+1:]))
	return fields[0] != "Z"
}

func TestCancelingContextKillsChild(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	s, err := ptyterm.Start(ctx, []string{"/bin/sleep", "100"}, ptyterm.Options{})
	require.NoError(t, err)
	t.Cleanup(func() { _ = s.Close() })

	cancel()
	status, err := waitForExit(t, s)
	require.NoError(t, err)
	assert.Equal(t, syscall.SIGKILL, status.Signal)
}

// Terminals answer queries from programs. A program asks for the background
// color (OSC 11) and the cursor position (DSR 6), and the answers come back on
// its input. termenv relies on both to decide how to draw.
//
// The child is this test binary, not a shell. On darwin, bash's read -n -t
// timed out with no bytes although the answers were queued, so the child reads
// its own input in raw mode with a bounded wait.
func TestScreenAnswersColorAndCursorQueries(t *testing.T) {
	helper := "PTYTERM_HELPER=queries '" + os.Args[0] + "' -test.run='^TestHelperTerminalQueries$'"
	s := ptytermtest.Start(t, []string{"/bin/sh", "-c", helper}, ptyterm.Options{})

	// "reply-end" is printed after the reply line, so once it shows, the whole
	// reply line is on the screen. Waiting for "reply=" could stop mid-line.
	snap := ptytermtest.WaitFor(t, s, "reply-end")
	assert.Contains(t, snap.Text(), "^[]11;rgb:")
	assert.Contains(t, snap.Text(), "^[[1;1R")
}

// TestHelperTerminalQueries is the child for the test above. It runs only when
// re-executed with PTYTERM_HELPER=queries.
func TestHelperTerminalQueries(t *testing.T) {
	if os.Getenv("PTYTERM_HELPER") != "queries" {
		t.Skip("helper process, run by TestScreenAnswersColorAndCursorQueries")
	}
	// Raw mode comes first: in canonical mode the answers would wait in the line
	// buffer for a newline that never comes.
	fd := int(os.Stdin.Fd())
	state, err := term.MakeRaw(fd)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = term.Restore(fd, state) }()

	fmt.Print("\x1b]11;?\x1b\\\x1b[6n")

	input := make(chan []byte)
	go func() {
		for {
			buf := make([]byte, 64)
			n, err := os.Stdin.Read(buf)
			if n > 0 {
				input <- buf[:n]
			}
			if err != nil {
				close(input)
				return
			}
		}
	}()
	osc := regexp.MustCompile(`\x1b\]11;`)
	cpr := regexp.MustCompile(`\x1b\[[0-9]+;[0-9]+R`)
	var got []byte
	deadline := time.Now().Add(2 * time.Second)
	for (!osc.Match(got) || !cpr.Match(got)) && time.Now().Before(deadline) {
		select {
		case chunk, ok := <-input:
			if !ok {
				input = nil
				continue
			}
			got = append(got, chunk...)
		case <-time.After(time.Until(deadline)):
		}
	}
	fmt.Printf("reply=%s\nreply-end\n", strings.ReplaceAll(string(got), "\x1b", "^["))
}

// A prompt ends in a printable run with no newline after it. The screen shows
// it once the output has been silent for the hold gap, not later.
func TestIdleGapShowsPromptWithoutNewline(t *testing.T) {
	s := ptytermtest.Start(t, []string{"/bin/sh", "-c", "printf 'Install? [y/n]: '; sleep 5"}, ptyterm.Options{})
	start := time.Now()
	require.Eventually(t, func() bool {
		return s.Screen().Snapshot().Contains("Install? [y/n]:")
	}, 2*time.Second, time.Millisecond)
	assert.Less(t, time.Since(start), time.Second)
}

// Text that is still held when the child exits is shown by Wait.
func TestWaitShowsTrailingRun(t *testing.T) {
	s := ptytermtest.Start(t, []string{"/bin/sh", "-c", "printf 'tail'"}, ptyterm.Options{})
	_, err := waitForExit(t, s)
	require.NoError(t, err)
	assert.True(t, s.Screen().Snapshot().Contains("tail"))
}

// A value written in two parts 5 ms apart is one run for the filter, since
// the output is not silent for the hold gap between them.
func TestIdleGapKeepsValueSplitWithinGap(t *testing.T) {
	skipUnlessLinuxOrDarwin(t)
	const value = "/tmp/abcdef"
	// The split is 5 ms and the gap 500 ms: a loaded runner can delay the second
	// write by more than the default 20 ms, but not by half a second. The sibling
	// TestIdleGapSplitValueAcrossLongPauseIsNotReplaced covers the other side, a
	// pause past the default gap.
	s := ptytermtest.Start(t, []string{"/bin/sh", "-c", "printf '/tmp/abc'; sleep 0.005; printf 'def/rest'; sleep 5"}, ptyterm.Options{
		HoldGap:    500 * time.Millisecond,
		TextFilter: func(text string) string { return strings.ReplaceAll(text, value, "[D]") },
	})
	require.Eventually(t, func() bool {
		return s.Screen().Snapshot().Contains("[D]/rest")
	}, 2*time.Second, time.Millisecond)
}

// A value written in two parts 200 ms apart is committed at the gap in between,
// so it is not replaced. This is the documented residual of the hold gap. The
// pause is ten times the default 20 ms gap, so a pump that reads or arms its
// flush timer late under load cannot merge the two writes: the timer would have
// to be delayed by the whole pause.
func TestIdleGapSplitValueAcrossLongPauseIsNotReplaced(t *testing.T) {
	skipUnlessLinuxOrDarwin(t)
	const value = "/tmp/abcdef"
	s := ptytermtest.Start(t, []string{"/bin/sh", "-c", "printf '/tmp/abc'; sleep 0.2; printf 'def/rest'; sleep 5"}, ptyterm.Options{
		TextFilter: func(text string) string { return strings.ReplaceAll(text, value, "[D]") },
	})
	require.Eventually(t, func() bool {
		return s.Screen().Snapshot().Contains("/tmp/abcdef/rest")
	}, 2*time.Second, time.Millisecond)
	assert.False(t, s.Screen().Snapshot().Contains("[D]"))
}

// A raw-mode child that never reads fills the PTY input queue after a few
// kilobytes, and a larger write then blocks in the kernel. In cooked mode the
// line discipline discards input instead of holding it, so the child must turn
// that off. The write must return when its context ends, so a caller's deadline
// is honored.
func TestWriteContextReturnsWhenInputQueueIsFull(t *testing.T) {
	s := ptytermtest.Start(t, []string{"/bin/sh", "-c", "stty raw -echo; echo ready; sleep 100"}, ptyterm.Options{})
	ptytermtest.WaitFor(t, s, "ready")

	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	began := time.Now()
	n, err := s.WriteContext(ctx, bytes.Repeat([]byte("x"), 1<<20))
	require.ErrorIs(t, err, context.DeadlineExceeded)
	assert.Less(t, n, 1<<20, "a write into a full queue cannot finish")
	assert.Less(t, time.Since(began), 5*time.Second)
}

// A WriteContext that waits behind another write must not end that write when its
// own context ends. The holder's context is still live at 250 ms, when the waiter's
// context ends, so the holder must keep writing until its own deadline at 1 s.
func TestWriteContextDeadlineDoesNotEndConcurrentWrite(t *testing.T) {
	s := ptytermtest.Start(t, []string{"/bin/sh", "-c", "stty raw -echo; echo ready; sleep 100"}, ptyterm.Options{})
	ptytermtest.WaitFor(t, s, "ready")
	big := bytes.Repeat([]byte("x"), 1<<20)

	holder, cancelHolder := context.WithTimeout(t.Context(), time.Second)
	defer cancelHolder()
	holderErr := make(chan error, 1)
	go func() {
		_, err := s.WriteContext(holder, big)
		holderErr <- err
	}()
	time.Sleep(50 * time.Millisecond)

	waiter, cancelWaiter := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancelWaiter()
	_, err := s.WriteContext(waiter, big)
	require.ErrorIs(t, err, context.DeadlineExceeded)
	err = <-holderErr
	require.ErrorIs(t, err, context.DeadlineExceeded)
	assert.NotErrorIs(t, err, os.ErrDeadlineExceeded, "the waiting call's deadline ended the holder's write")
}

// The harness's own kill on cancellation is marked, so the runner can tell it
// from a program that died of a signal by itself.
func TestCancelingContextMarksStatusKilledByHarness(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	s, err := ptyterm.Start(ctx, []string{"/bin/sleep", "100"}, ptyterm.Options{})
	require.NoError(t, err)
	t.Cleanup(func() { _ = s.Close() })

	cancel()
	status, err := waitForExit(t, s)
	require.NoError(t, err)
	assert.Equal(t, syscall.SIGKILL, status.Signal)
	assert.True(t, status.Killed, "the harness killed the child, so the status is not the program's")
}

// A signal the tape sends is the program's own exit, so it is not marked.
func TestSignalKillIsNotMarkedKilledByHarness(t *testing.T) {
	s := ptytermtest.Start(t, []string{"/bin/sleep", "100"}, ptyterm.Options{})
	require.NoError(t, s.Signal(os.Kill))
	status, err := waitForExit(t, s)
	require.NoError(t, err)
	assert.Equal(t, syscall.SIGKILL, status.Signal)
	assert.False(t, status.Killed)
}

// A run tears a program down with Kill, which is the harness's kill, so the status
// it leaves is marked as the harness's, unlike the caller's Signal(os.Kill) above.
func TestHarnessKillMarksStatusKilled(t *testing.T) {
	s := ptytermtest.Start(t, []string{"/bin/sleep", "100"}, ptyterm.Options{})
	require.NoError(t, s.Kill())
	status, err := waitForExit(t, s)
	require.NoError(t, err)
	assert.Equal(t, syscall.SIGKILL, status.Signal)
	assert.True(t, status.Killed)
}

// Close escalates on the harness's behalf, so a status it causes is marked too.
func TestCloseMarksStatusKilledByHarness(t *testing.T) {
	s := ptytermtest.Start(t, []string{"/bin/sleep", "100"}, ptyterm.Options{})
	require.NoError(t, s.Close())
	status, ok, _ := s.Exited()
	require.True(t, ok)
	assert.Equal(t, syscall.SIGTERM, status.Signal)
	assert.True(t, status.Killed)
}

// The caller's SIGTERM is the program's exit as the caller asked for it, even when
// Close also sends TERM because it runs before the reap. Close sends its own TERM
// only while the group still has a member, so the interleaving depends on timing;
// the loop makes the case that was marked Killed likely to show up.
func TestCallerSIGTERMThenCloseIsNotMarkedKilled(t *testing.T) {
	for range 20 {
		s := ptytermtest.Start(t, []string{"/bin/sleep", "100"}, ptyterm.Options{})
		require.NoError(t, s.Signal(syscall.SIGTERM))
		require.NoError(t, s.Close())
		status, ok, _ := s.Exited()
		require.True(t, ok)
		assert.Equal(t, syscall.SIGTERM, status.Signal)
		assert.False(t, status.Killed, "the caller sent the TERM that ended the child")
	}
}

// A RawLog that fails must not stop the pump: the screen keeps the output, and
// the child is not left blocked on a full PTY. The failure reaches the caller
// through Drain, because a --raw test asserts on those bytes, and an empty
// capture from a silently failed write would pass for a program that printed
// nothing. The first error is the one reported.
func TestRawLogWriteErrorFailsDrainAndPumpContinues(t *testing.T) {
	sink := &failingWriter{errs: []error{errors.New("first: no space left on device"), errors.New("second: later")}}
	s := ptytermtest.Start(t, []string{"/bin/sh", "-c", "echo ready; echo done"}, ptyterm.Options{RawLog: sink})

	ptytermtest.WaitFor(t, s, "done")
	_, err := waitForExit(t, s)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "writing raw log: first: no space left on device")
	assert.NotContains(t, err.Error(), "second")
}

// A RawLog write that fails while the child runs is reported by RawLogError at
// once. Drain would wait for the output, which a sleeping child keeps open, so
// a caller that must report a failed write while the program runs depends on
// this method.
func TestRawLogErrorVisibleWhileProgramRuns(t *testing.T) {
	log := &failingWriter{errs: []error{errors.New("no space left on device")}}
	s := ptytermtest.Start(t, []string{"/bin/sh", "-c", "echo ready; sleep 30"}, ptyterm.Options{RawLog: log})
	ptytermtest.WaitFor(t, s, "ready")

	require.Eventually(t, func() bool { return s.RawLogError() != nil }, 5*time.Second, 5*time.Millisecond)
	assert.ErrorContains(t, s.RawLogError(), "writing raw log: no space left on device")
	_, exited, _ := s.Exited()
	assert.False(t, exited)
}

// A RawLog failure and a cut-off drain can both happen in one run: the child
// writes to a failing log and exits, and a descendant that keeps the terminal
// open holds the drain until drainIdle. Drain reports both, so neither hides the
// other.
func TestRawLogErrorAndTruncationBothReportedByDrain(t *testing.T) {
	skipUnlessLinux(t)
	log := &failingWriter{errs: []error{errors.New("no space left on device")}}
	s := ptytermtest.Start(t, []string{"/bin/sh", "-c", "trap '' HUP; (sleep 30) & echo ready"}, ptyterm.Options{RawLog: log})
	ptytermtest.WaitFor(t, s, "ready")

	_, err := waitForExit(t, s)
	require.ErrorIs(t, err, ptyterm.ErrOutputTruncated)
	assert.ErrorContains(t, err, "writing raw log: no space left on device")
}

// failingWriter fails each write with the next of errs, and the last one after
// that. Only the output pump writes to it.
type failingWriter struct {
	errs []error
	n    int
}

func (w *failingWriter) Write(p []byte) (int, error) {
	if w.n < len(w.errs) {
		w.n++
		return 0, w.errs[w.n-1]
	}
	return 0, w.errs[len(w.errs)-1]
}
