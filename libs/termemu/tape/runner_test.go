package tape

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/databricks/cli/libs/termemu"
	"github.com/databricks/cli/libs/termemu/driver"
	"github.com/databricks/cli/libs/termemu/internal/termfake"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// captureSink records every call in order, so tests can check both what was
// reported and the order it was reported in.
type captureSink struct {
	calls      []string
	frames     []Frame
	frameAt    []time.Time
	exits      []termemu.ExitStatus
	notes      []string
	failures   []error
	failScreen *termemu.Snapshot
	failTail   []byte
	failCut    bool
	snapErr    error
}

func (s *captureSink) Snapshot(f Frame) error {
	s.calls = append(s.calls, "snapshot "+f.Name)
	s.frames = append(s.frames, f)
	s.frameAt = append(s.frameAt, time.Now())
	return s.snapErr
}

func (s *captureSink) Exit(status termemu.ExitStatus) error {
	s.calls = append(s.calls, "exit")
	s.exits = append(s.exits, status)
	return nil
}

func (s *captureSink) Note(text string) error {
	s.calls = append(s.calls, "note")
	s.notes = append(s.notes, text)
	return nil
}

func (s *captureSink) Failure(err error, screen *termemu.Snapshot, tail []byte, cut bool) error {
	s.calls = append(s.calls, "failure")
	s.failures = append(s.failures, err)
	s.failScreen = screen
	s.failTail = tail
	s.failCut = cut
	return nil
}

// runTape parses src and runs it against term.
func runTape(t *testing.T, term driver.Terminal, sink Sink, opts driver.Options, src string) error {
	t.Helper()
	return runCtx(t.Context(), term, sink, opts, src)
}

// runCtx is runTape with the caller's context.
func runCtx(ctx context.Context, term driver.Terminal, sink Sink, opts driver.Options, src string) error {
	tape, err := Parse(strings.NewReader(src))
	if err != nil {
		return err
	}
	r := &Runner{Term: term, Sink: sink, Opts: opts}
	return r.Run(ctx, tape)
}

func TestRunWaitSucceedsWhenTextAppears(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := termfake.New(t, 20, 5)
		go func() {
			time.Sleep(20 * time.Millisecond)
			term.Emit("ready")
			term.Exit(termemu.ExitStatus{Code: 0})
		}()
		var sink captureSink

		err := runTape(t, term, &sink, driver.Options{}, "wait \"ready\"\nexpect-exit 0\n")
		require.NoError(t, err)
		assert.Equal(t, []string{"exit"}, sink.calls)
	})
}

func TestRunWaitTimesOutWithScreenAndTail(t *testing.T) {
	term := termfake.New(t, 20, 5)
	term.Emit("nothing here")
	var sink captureSink
	opts := driver.Options{RawTail: func() []byte { return []byte("nothing here") }}

	err := runTape(t, term, &sink, opts, `wait "never" --timeout 50ms`+"\n")
	require.Error(t, err)
	assert.Equal(t, `line 1: wait "never" --timeout 50ms: timed out after 50ms`, err.Error())
	assert.Equal(t, []string{"failure"}, sink.calls)
	assert.Equal(t, "nothing here", sink.failScreen.Text())
	assert.Equal(t, []byte("nothing here"), sink.failTail)
	assert.Empty(t, term.SentSignals(), "a wait timeout leaves the program running")
}

func TestRunWaitNotPassesWhenTextClears(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := termfake.New(t, 20, 5)
		term.Emit("busy")
		go func() {
			time.Sleep(20 * time.Millisecond)
			term.Emit("\x1b[2J\x1b[Hidle")
			term.Exit(termemu.ExitStatus{Code: 0})
		}()
		var sink captureSink

		err := runTape(t, term, &sink, driver.Options{}, "wait-not \"busy\"\nwait \"idle\"\nexpect-exit 0\n")
		require.NoError(t, err)
	})
}

// A program draws a frame in several writes. The title is on screen before the
// rest of the frame arrives 10ms later, so a wait that returned on the first
// match would snapshot a half-drawn frame. The wait must hold for the frame gap.
func TestRunWaitReturnsAfterFrameGap(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := termfake.New(t, 40, 5)
		term.Emit("Where should")
		go func() {
			time.Sleep(10 * time.Millisecond)
			term.Emit(" skills")
			term.Exit(termemu.ExitStatus{Code: 0})
		}()
		var sink captureSink

		err := runTape(t, term, &sink, driver.Options{}, "wait \"Where should\"\nsnapshot --now\nexpect-exit 0\n")
		require.NoError(t, err)
		require.Len(t, sink.frames, 1)
		assert.Equal(t, "Where should skills", sink.frames[0].Snapshot.Text())
	})
}

// A spinner redraws every 200ms, longer than the frame gap, so a wait on text
// that is already shown returns one gap after the match, not one spinner period.
func TestRunWaitDoesNotWaitOutSpinnerPeriod(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := termfake.New(t, 40, 5)
		term.Emit("spin")
		go func() {
			for i := range 4 {
				time.Sleep(200 * time.Millisecond)
				term.Emit("\rspin " + strconv.Itoa(i))
			}
			term.Exit(termemu.ExitStatus{Code: 0})
		}()
		var sink captureSink
		start := time.Now()

		err := runTape(t, term, &sink, driver.Options{}, "wait \"spin\"\nsnapshot --now\nexpect-exit 0\n")
		require.NoError(t, err)
		require.Len(t, sink.frames, 1)
		assert.Equal(t, 20*time.Millisecond, sink.frameAt[0].Sub(start))
	})
}

func TestRunWaitHistoryFindsScrolledOffText(t *testing.T) {
	const script = "wait \"row-001\" --timeout 50ms\n"
	scrolled := func(t *testing.T) *termfake.Term {
		term := termfake.New(t, 20, 3)
		for i := 1; i <= 100; i++ {
			term.Emit("row-" + fmt.Sprintf("%03d", i) + "\r\n")
		}
		term.Exit(termemu.ExitStatus{Code: 0})
		return term
	}

	t.Run("visible screen only", func(t *testing.T) {
		var sink captureSink
		err := runTape(t, scrolled(t), &sink, driver.Options{}, script)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "the program exited (exit code: 0) before the text appeared")
	})

	t.Run("history", func(t *testing.T) {
		var sink captureSink
		err := runTape(t, scrolled(t), &sink, driver.Options{}, "wait \"row-001\" --history\nsnapshot --all\nexpect-exit 0\n")
		require.NoError(t, err)
		require.Len(t, sink.frames, 1)
		assert.True(t, sink.frames[0].Scrollback)
		assert.Contains(t, sink.frames[0].Snapshot.TextWithScrollback(), "row-001")
	})
}

// The screen changes at 50ms and 100ms and then stays put. An explicit settle
// of 150ms must wait for that: the last change is at 100ms, its boundary frame
// is 20ms later, and the window counts from that boundary, so settle returns at
// 270ms. A snapshot --now without the settle would see the first frame instead.
func TestRunSettleWaitsForQuietScreen(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := termfake.New(t, 20, 5)
		changeAt(term, "start", "mid", "final")
		var sink captureSink
		start := time.Now()

		err := runTape(t, term, &sink, driver.Options{}, "settle 150ms --max 5s\nsnapshot --now\nexpect-exit 0\n")
		require.NoError(t, err)
		require.Len(t, sink.frames, 1)
		assert.Equal(t, "final", sink.frames[0].Snapshot.Text())
		assert.Equal(t, 270*time.Millisecond, sink.frameAt[0].Sub(start))
	})
}

func TestRunSnapshotNowWithoutSettleMissesChanges(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := termfake.New(t, 20, 5)
		changeAt(term, "start", "mid", "final")
		var sink captureSink

		err := runTape(t, term, &sink, driver.Options{}, "snapshot --now\nexpect-exit 0\n")
		require.NoError(t, err)
		require.Len(t, sink.frames, 1)
		assert.Equal(t, "start", sink.frames[0].Snapshot.Text())
	})
}

// changeAt shows first on the screen, then replaces it with the later texts at
// 50ms and 100ms, and ends the program at 100ms. The screen is quiet after 100ms.
func changeAt(term *termfake.Term, first string, rest ...string) {
	term.Emit(first)
	go func() {
		for _, text := range rest {
			time.Sleep(50 * time.Millisecond)
			term.Emit("\r" + text)
		}
		term.Exit(termemu.ExitStatus{Code: 0})
	}()
}

// A program that redraws an identical frame every 50ms is quiet for the
// purposes of settle: the first window ends at 150ms, as if nothing were drawn.
// The frames end in printable text and each is flushed 20ms after it is written,
// as ptyterm flushes an idle run. The redraws start at 5ms, so the flushes land
// at 25ms, 75ms, 125ms and 175ms, and none falls within a frame gap of the 150ms
// deadline. A flush is a change, so a deadline inside that gap waits for the
// boundary after it (README principle 3).
func TestRunSettleIgnoresIdenticalRedraws(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := termfake.New(t, 20, 5)
		term.Emit("frame")
		stop := make(chan struct{})
		t.Cleanup(func() { close(stop) })
		go func() {
			time.Sleep(5 * time.Millisecond)
			for {
				writeThenFlush(term, "\rframe", 20*time.Millisecond)
				select {
				case <-stop:
					return
				case <-time.After(50 * time.Millisecond):
				}
			}
		}()
		time.AfterFunc(300*time.Millisecond, func() { term.Exit(termemu.ExitStatus{Code: 0}) })
		var sink captureSink
		start := time.Now()

		err := runTape(t, term, &sink, driver.Options{}, "settle 150ms --max 300ms\nsnapshot --now\nexpect-exit 0\n")
		require.NoError(t, err)
		require.Len(t, sink.frames, 1)
		assert.Equal(t, 150*time.Millisecond, sink.frameAt[0].Sub(start))
	})
}

// writeThenFlush writes program output and flushes it gap later, as ptyterm
// does once the output has been idle for its hold gap. Until the flush the
// trailing run is not on the screen.
func writeThenFlush(term *termfake.Term, text string, gap time.Duration) {
	_, _ = term.Screen().Write([]byte(text))
	time.AfterFunc(gap, term.Screen().Flush)
}

// The same 50ms cadence with a frame that changes each time does not settle,
// so the redraw is not mistaken for a quiet screen.
func TestRunSettleFailsWhenFrameChangesEvery50ms(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := termfake.New(t, 20, 5)
		term.Emit("frame 0")
		stop := make(chan struct{})
		t.Cleanup(func() { close(stop) })
		go func() {
			for i := 1; ; i++ {
				select {
				case <-stop:
					return
				case <-time.After(50 * time.Millisecond):
					term.Emit("\rframe " + strconv.Itoa(i))
				}
			}
		}()
		var sink captureSink

		err := runTape(t, term, &sink, driver.Options{}, "settle 150ms --max 300ms\n")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "screen kept changing for 300ms")
	})
}

// The same cadence with frames that end in printable text, flushed 20ms after
// each write, changes the frame at every boundary, so settle never returns.
func TestRunSettleFailsWhenHeldFrameChangesEvery50ms(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := termfake.New(t, 20, 5)
		term.Emit("frame 0")
		stop := make(chan struct{})
		t.Cleanup(func() { close(stop) })
		go func() {
			for i := 1; ; i++ {
				writeThenFlush(term, "\rframe "+strconv.Itoa(i), 20*time.Millisecond)
				select {
				case <-stop:
					return
				case <-time.After(50 * time.Millisecond):
				}
			}
		}()
		var sink captureSink

		err := runTape(t, term, &sink, driver.Options{}, "settle 150ms --max 300ms\n")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "screen kept changing for 300ms")
	})
}

// The frame ends in the text the wait matches, which is held until the flush
// 30ms in. The wait returns one frame gap after that boundary, at 50ms, and the
// snapshot after it shows the whole frame, not the text alone.
func TestRunWaitOnTextEndingFrameReturnsOnceWithCompleteFrame(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := termfake.New(t, 40, 5)
		term.Emit("Loading")
		go func() {
			time.Sleep(10 * time.Millisecond)
			writeThenFlush(term, "\rStatus: ready", 20*time.Millisecond)
			time.Sleep(100 * time.Millisecond)
			term.Exit(termemu.ExitStatus{Code: 0})
		}()
		var sink captureSink
		start := time.Now()

		err := runTape(t, term, &sink, driver.Options{}, "wait \"ready\"\nsnapshot --now\nexpect-exit 0\n")
		require.NoError(t, err)
		require.Len(t, sink.frames, 1)
		assert.Equal(t, "Status: ready", sink.frames[0].Snapshot.Text())
		assert.Equal(t, 50*time.Millisecond, sink.frameAt[0].Sub(start))
	})
}

func TestRunSettleFailsWhenScreenNeverSettles(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := termfake.New(t, 20, 5)
		stop := make(chan struct{})
		t.Cleanup(func() { close(stop) })
		go func() {
			for i := 0; ; i++ {
				select {
				case <-stop:
					return
				case <-time.After(5 * time.Millisecond):
					term.Emit("\rtick " + fmt.Sprintf("%03d", i))
				}
			}
		}()
		var sink captureSink
		start := time.Now()

		err := runTape(t, term, &sink, driver.Options{}, "settle 100ms --max 300ms\n")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "line 1: settle 100ms --max 300ms: screen kept changing for 300ms")
		assert.Equal(t, 300*time.Millisecond, time.Since(start))
		assert.Equal(t, []string{"failure"}, sink.calls)
	})
}

func TestRunSnapshotNamesAndSteps(t *testing.T) {
	term := termfake.New(t, 20, 5)
	term.Exit(termemu.ExitStatus{Code: 0})
	var sink captureSink
	opts := driver.Options{SettleWindow: 10 * time.Millisecond}

	err := runTape(t, term, &sink, opts, `type "a"
snapshot
type "b"
snapshot
type "c"
snapshot agents
snapshot --now
expect-exit 0
`)
	require.NoError(t, err)
	var names []string
	for _, f := range sink.frames {
		names = append(names, f.Name)
	}
	assert.Equal(t, []string{"01", "02", "agents", "03"}, names)
	assert.Equal(t, []string{`type "a"`}, sink.frames[0].Steps)
	assert.Equal(t, []string{`type "b"`}, sink.frames[1].Steps, "steps reset after each snapshot")
}

func TestRunSnapshotNowDoesNotSettle(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := termfake.New(t, 20, 5)
		stop := make(chan struct{})
		t.Cleanup(func() { close(stop) })
		go func() {
			for {
				select {
				case <-stop:
					return
				case <-time.After(2 * time.Millisecond):
					term.Emit("\rspin")
				}
			}
		}()
		var sink captureSink
		start := time.Now()

		err := runTape(t, term, &sink, driver.Options{SettleMax: 10 * time.Second, ExitTimeout: 50 * time.Millisecond}, "snapshot --now\n")
		require.Error(t, err, "the program never exits, so the implicit wait-exit fails")
		require.Len(t, sink.frames, 1)
		assert.Equal(t, time.Duration(0), sink.frameAt[0].Sub(start), "the capture is taken at once, not after the screen goes quiet")
	})
}

func TestRunKeyRepeat(t *testing.T) {
	term := termfake.New(t, 20, 5)
	term.Exit(termemu.ExitStatus{Code: 0})
	var sink captureSink

	err := runTape(t, term, &sink, driver.Options{}, "key Down 3\nexpect-exit 0\n")
	require.NoError(t, err)
	var got []string
	for _, w := range term.Written() {
		got = append(got, string(w.Data))
	}
	assert.Equal(t, []string{"\x1b[B", "\x1b[B", "\x1b[B"}, got)
}

func TestRunLoneEscWaitsBeforeNextWrite(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := termfake.New(t, 20, 5)
		term.Exit(termemu.ExitStatus{Code: 0})
		var sink captureSink

		err := runTape(t, term, &sink, driver.Options{}, "key Esc\ntype \"a\"\nexpect-exit 0\n")
		require.NoError(t, err)
		writes := term.Written()
		require.Len(t, writes, 2)
		assert.Equal(t, []byte("\x1b"), writes[0].Data)
		assert.Equal(t, termemu.EscDisambiguationDelay, writes[1].At.Sub(writes[0].At))
	})
}

// A descendant keeps the output open for longer than ExitTimeout after the
// exit. The drain has its own bounds, so the status must still be reported,
// followed by the note, and the run must not fail with a timeout.
func TestRunExitStatusSurvivesLongDrain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := termfake.New(t, 20, 5)
		term.Exit(termemu.ExitStatus{Code: 0})
		term.DrainFor = 12 * time.Second
		term.Truncate = true
		var out, errOut bytes.Buffer
		sink := NewTextSink(&out, &errOut)

		err := runTape(t, term, sink, driver.Options{}, "expect-exit 0\n")
		require.NoError(t, err)
		assert.Equal(t, "exit code: 0\nnote: output truncated: the terminal stayed open after the process exited\n", out.String())
		assert.Empty(t, errOut.String())
	})
}

// A descendant that keeps printing holds the output open past the run's own
// timeout. The status is known as soon as the child is reaped, so it must reach
// the sink before the drain, which the run timeout must not cut short.
func TestRunExitStatusReportedBeforeDrainWhenRunTimesOut(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := termfake.New(t, 20, 5)
		term.Exit(termemu.ExitStatus{Code: 0})
		term.DrainFor = 12 * time.Second
		term.Truncate = true
		var sink captureSink
		term.OnDrain = func() {
			assert.Equal(t, []string{"exit"}, sink.calls, "the status must reach the sink before the drain starts")
		}
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()

		err := runCtx(ctx, term, &sink, driver.Options{}, "expect-exit 0\n")
		require.NoError(t, err)
		assert.Equal(t, []string{"exit", "note"}, sink.calls)
		assert.Equal(t, []termemu.ExitStatus{{Code: 0}}, sink.exits)
	})
}

// A reap that gives no status, such as ECHILD, is reported as the wait error. No
// exit code is printed, since none is known.
func TestRunFailureReportsWaitErrorWithoutStatus(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := termfake.New(t, 20, 5)
		term.WaitErr = errors.New("wait: no child processes")
		term.Exit(termemu.ExitStatus{})
		var out, errOut bytes.Buffer
		sink := NewTextSink(&out, &errOut)

		err := runTape(t, term, sink, driver.Options{}, "wait \"never\" --timeout 1s\n")
		require.Error(t, err)
		assert.NotContains(t, out.String(), "exit code")
		assert.Contains(t, errOut.String(), "wait: no child processes")
	})
}

// A failure after the child has exited still reports the status, so the report
// shows how the program ended and not only that a wait gave up.
func TestRunFailureAfterExitReportsStatus(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := termfake.New(t, 20, 5)
		term.Exit(termemu.ExitStatus{Code: 0})
		var out, errOut bytes.Buffer
		sink := NewTextSink(&out, &errOut)

		err := runTape(t, term, sink, driver.Options{}, "wait \"never\" --timeout 1s\n")
		require.Error(t, err)
		assert.Equal(t, "exit code: 0\n", out.String())
		assert.Contains(t, errOut.String(), "--- ptytest FAILED: line 1: wait \"never\" --timeout 1s: the program exited (exit code: 0) before the text appeared ---\n")
	})
}

// A failure after the exit gets the same drain as an exit command. Without it the
// report shows the status but not that the output was cut off, and the reader
// would take the screen for the program's final output.
func TestRunFailureAfterExitNotesTruncation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := termfake.New(t, 20, 5)
		term.Exit(termemu.ExitStatus{Code: 7})
		term.DrainFor = 3 * time.Second
		term.Truncate = true
		var out, errOut bytes.Buffer
		sink := NewTextSink(&out, &errOut)

		err := runTape(t, term, sink, driver.Options{}, "wait \"never\" --timeout 1s\n")
		require.Error(t, err)
		assert.Equal(t, "exit code: 7\nnote: output truncated: the terminal stayed open after the process exited\n", out.String())
		assert.Contains(t, errOut.String(), "--- ptytest FAILED: line 1: wait \"never\" --timeout 1s: timed out after 1s ---\n")
	})
}

// A write that waits on a full input queue must end with the run's deadline,
// not hold the run past --timeout. The message names the queue, since that is
// why the write waited.
func TestRunTypeBlockedByFullInputQueueEndsAtDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := termfake.New(t, 20, 5)
		term.BlockWrites = true
		var sink captureSink
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()

		err := runCtx(ctx, term, &sink, driver.Options{}, "type \"hello\"\n")
		require.Error(t, err)
		assert.Equal(t, `line 1: type "hello": the program's input queue is full and did not drain before the run ended: context deadline exceeded`, err.Error())
		assert.Equal(t, []string{"failure"}, sink.calls)
	})
}

// The status is reported only when the child has exited at the time of the
// failure. A wait that times out on a running child reports none, even though
// the runner kills the child afterwards.
func TestRunFailureWhileRunningReportsNoStatus(t *testing.T) {
	term := termfake.New(t, 20, 5)
	var sink captureSink

	err := runTape(t, term, &sink, driver.Options{}, "wait \"never\" --timeout 50ms\n")
	require.Error(t, err)
	assert.Equal(t, []string{"failure"}, sink.calls)
	assert.Empty(t, sink.exits)
}

// The harness kills a program when the run's context ends, and the status then
// describes that kill, not the program. The failure must not publish it.
func TestRunFailureDoesNotPublishHarnessKill(t *testing.T) {
	term := termfake.New(t, 20, 5)
	term.Exit(termemu.ExitStatus{Signal: os.Kill, Killed: true})
	var out, errOut bytes.Buffer
	sink := NewTextSink(&out, &errOut)

	err := runTape(t, term, sink, driver.Options{}, "wait \"never\" --timeout 1s\n")
	require.Error(t, err)
	assert.Empty(t, out.String(), "the kill the harness sent is not the program's exit")
	assert.Contains(t, errOut.String(), "--- ptytest FAILED: line 1: wait \"never\" --timeout 1s: timed out after 1s ---\n")
}

// expect-exit must not read a harness kill as the program's exit code.
func TestRunExpectExitRejectsHarnessKill(t *testing.T) {
	term := termfake.New(t, 20, 5)
	term.Exit(termemu.ExitStatus{Signal: os.Kill, Killed: true})
	var sink captureSink

	err := runTape(t, term, &sink, driver.Options{}, "expect-exit 0\n")
	require.Error(t, err)
	assert.Equal(t, "line 1: expect-exit 0: the program was killed by the harness, not by its own exit", err.Error())
	assert.Equal(t, []string{"failure"}, sink.calls)
}

// A read error from the terminal is a failure. Reporting it as the truncation
// note would blame the output for arriving late, and hide the cause.
func TestRunDrainReadErrorFailsRun(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := termfake.New(t, 20, 5)
		term.Exit(termemu.ExitStatus{Code: 0})
		term.DrainErr = errors.New("read from terminal failed: input/output error")
		var sink captureSink

		err := runTape(t, term, &sink, driver.Options{}, "expect-exit 0\n")
		require.Error(t, err)
		assert.Equal(t, "line 1: expect-exit 0: read from terminal failed: input/output error", err.Error())
		assert.Equal(t, []string{"exit", "failure"}, sink.calls, "the status is sent once, before the failure")
		assert.Empty(t, sink.notes)
	})
}

func TestRunExpectExitMismatchReportsStatusFirst(t *testing.T) {
	term := termfake.New(t, 20, 5)
	term.Exit(termemu.ExitStatus{Code: 1})
	var sink captureSink

	err := runTape(t, term, &sink, driver.Options{}, "expect-exit 0\n")
	require.Error(t, err)
	assert.Equal(t, "line 1: expect-exit 0: expected exit code 0, got exit code: 1", err.Error())
	assert.Equal(t, []string{"exit", "failure"}, sink.calls)
	assert.Equal(t, termemu.ExitStatus{Code: 1}, sink.exits[0])
}

func TestRunExpectSignalMismatch(t *testing.T) {
	term := termfake.New(t, 20, 5)
	term.DieOn = syscall.SIGINT
	require.NoError(t, term.Signal(syscall.SIGINT))
	var sink captureSink

	err := runTape(t, term, &sink, driver.Options{}, "expect-signal KILL\n")
	require.Error(t, err)
	assert.Equal(t, "line 1: expect-signal KILL: expected exit signal KILL, got exit signal: SIGINT", err.Error())
}

func TestRunSignalAndResizeReachTerminal(t *testing.T) {
	term := termfake.New(t, 20, 5)
	term.DieOn = syscall.SIGINT
	var sink captureSink

	err := runTape(t, term, &sink, driver.Options{}, "resize 60 20\nsignal INT\nexpect-signal INT\n")
	require.NoError(t, err)
	assert.Equal(t, [][2]int{{60, 20}}, term.Resizes())
	assert.Equal(t, []os.Signal{syscall.SIGINT}, term.SentSignals())
}

func TestRunImplicitWaitExitReportsStatus(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := termfake.New(t, 20, 5)
		go func() {
			time.Sleep(20 * time.Millisecond)
			term.Exit(termemu.ExitStatus{Code: 0})
		}()
		var sink captureSink

		err := runTape(t, term, &sink, driver.Options{}, "type \"x\"\n")
		require.NoError(t, err)
		assert.Equal(t, []string{"exit"}, sink.calls)
	})
}

func TestRunImplicitWaitExitKillsHungProgram(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := termfake.New(t, 20, 5)
		term.DieOn = os.Kill
		term.DieLag = 30 * time.Millisecond
		term.DieTail = "\r\nflushed"
		term.Emit("hung")
		var sink captureSink
		opts := driver.Options{ExitTimeout: 50 * time.Millisecond, RawTail: func() []byte { return []byte("tail") }}
		start := time.Now()

		err := runTape(t, term, &sink, opts, "type \"x\"\n")
		require.Error(t, err)
		assert.Equal(t, "end of tape: timed out after 50ms waiting for exit; sent KILL", err.Error())
		assert.Equal(t, []string{"failure"}, sink.calls)
		// The screen is read at the failure, before the kill, so the output the
		// program writes while dying is not in the report.
		assert.Equal(t, "hung", sink.failScreen.Text())
		assert.Equal(t, []byte("tail"), sink.failTail)
		assert.Equal(t, 80*time.Millisecond, time.Since(start))
		assert.Equal(t, []os.Signal{os.Kill}, term.SentSignals())
	})
}

// A terminal that cannot kill leaves the program running, so the failure must not
// say a kill was sent. The teardown still gives up after teardownWait.
func TestRunExitTimeoutOnTerminalThatCannotKill(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := termfake.New(t, 20, 5)
		term.KillErr = fmt.Errorf("no kill here: %w", errors.ErrUnsupported)
		var sink captureSink

		err := runTape(t, term, &sink, driver.Options{ExitTimeout: 50 * time.Millisecond}, "type \"x\"\n")
		require.Error(t, err)
		assert.Equal(t, "end of tape: timed out after 50ms waiting for exit; the terminal cannot kill the program", err.Error())
		assert.Empty(t, term.SentSignals())
	})
}

// A program that ignores KILL must not hold the run open: the teardown gives up
// on the output after teardownWait and the failure is still reported.
func TestRunTeardownIsBounded(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := termfake.New(t, 20, 5)
		var sink captureSink
		start := time.Now()

		err := runTape(t, term, &sink, driver.Options{ExitTimeout: 50 * time.Millisecond}, "type \"x\"\n")
		require.Error(t, err)
		assert.Equal(t, "end of tape: timed out after 50ms waiting for exit; sent KILL", err.Error())
		assert.Equal(t, []string{"failure"}, sink.calls)
		assert.Equal(t, 50*time.Millisecond+teardownWait, time.Since(start))
	})
}

// A RawLog error recorded before a forced teardown is the reason the capture is
// short. The teardown's bound ends the kill's wait here, and the report must still
// name the error rather than return without it.
func TestRunTeardownKeepsRawLogErrorWhenWaitBoundEnds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := termfake.New(t, 20, 5)
		term.RawErr = errors.New("writing raw log: no space left on device")
		var sink captureSink

		err := runTape(t, term, &sink, driver.Options{ExitTimeout: 50 * time.Millisecond}, "type \"x\"\n")
		require.Error(t, err)
		assert.ErrorContains(t, err, "writing raw log: no space left on device")
	})
}

// The same error must survive the other early return of teardown: the program
// exits on KILL, but its output does not drain within teardownWait.
func TestRunTeardownKeepsRawLogErrorWhenDrainBoundEnds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := termfake.New(t, 20, 5)
		term.DieOn = os.Kill
		term.DrainFor = time.Hour
		term.RawErr = errors.New("writing raw log: no space left on device")
		var sink captureSink

		err := runTape(t, term, &sink, driver.Options{ExitTimeout: 50 * time.Millisecond}, "type \"x\"\n")
		require.Error(t, err)
		assert.ErrorContains(t, err, "writing raw log: no space left on device")
	})
}

func TestRunCanceledContextRunsNoCommand(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := termfake.New(t, 20, 5)
		term.Exit(termemu.ExitStatus{Code: 0})
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		var sink captureSink

		err := runCtx(ctx, term, &sink, driver.Options{}, "type \"hello\"\nsnapshot --now\nexpect-exit 0\n")
		require.ErrorIs(t, err, context.Canceled)
		assert.Equal(t, `line 1: type "hello": context canceled`, err.Error())
		assert.Empty(t, term.Written(), "no input is written after cancellation")
		assert.Empty(t, sink.frames)
		// The child had already exited, so the failure reports its status first.
		assert.Equal(t, []string{"exit", "failure"}, sink.calls)
	})
}

func TestRunCanceledContextStopsRepeatedWrites(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := termfake.New(t, 20, 5)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		term.OnWrite = cancel
		var sink captureSink

		err := runCtx(ctx, term, &sink, driver.Options{}, "key Down 3\n")
		require.ErrorIs(t, err, context.Canceled)
		assert.Len(t, term.Written(), 1, "the repeat stops at the next key")
	})
}

// When the run's context expires mid-command the program is killed and its
// output drained, so the failure shows the final screen.
func TestRunContextExpiryKillsAndReports(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := termfake.New(t, 20, 5)
		term.DieOn = os.Kill
		term.DieLag = 30 * time.Millisecond
		term.DieTail = "\r\nflushed"
		term.Emit("working")
		ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
		defer cancel()
		var sink captureSink

		err := runCtx(ctx, term, &sink, driver.Options{}, "wait \"never\"\n")
		require.ErrorIs(t, err, context.DeadlineExceeded)
		assert.Equal(t, `line 1: wait "never": context deadline exceeded`, err.Error())
		assert.Equal(t, []string{"failure"}, sink.calls)
		assert.Equal(t, []os.Signal{os.Kill}, term.SentSignals())
		assert.Equal(t, "working", sink.failScreen.Text())
	})
}

func TestRunSinkErrorStopsRun(t *testing.T) {
	term := termfake.New(t, 20, 5)
	term.Exit(termemu.ExitStatus{Code: 0})
	boom := errors.New("sink broke")
	sink := captureSink{snapErr: boom}

	err := runTape(t, term, &sink, driver.Options{SettleWindow: 10 * time.Millisecond}, "snapshot a\nsnapshot b\nexpect-exit 0\n")
	assert.ErrorIs(t, err, boom)
	assert.Equal(t, []string{"snapshot a"}, sink.calls, "no further output after the sink fails, and no Failure call")
}

// redrawEvery writes text(i) every period, starting at the first period, until
// stop is closed. Nothing flushes the screen, so each write leaves its trailing
// text held. A program that writes this often never gives the runner an idle gap,
// so there is no frame to judge.
func redrawEvery(term *termfake.Term, period time.Duration, stop <-chan struct{}, text func(i int) string) {
	go func() {
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			case <-time.After(period):
			}
			_, _ = term.Screen().Write([]byte(text(i)))
		}
	}()
}

// redrawFlushedEvery writes text at first and then every period, until stop is
// closed. Each write is flushed 20ms later, as ptyterm flushes an idle run. The
// frame is then quiet for 30ms before the next write, which is long enough for a
// boundary.
func redrawFlushedEvery(term *termfake.Term, first, period time.Duration, stop <-chan struct{}, text string) {
	go func() {
		time.Sleep(first)
		for {
			writeThenFlush(term, text, 20*time.Millisecond)
			select {
			case <-stop:
				return
			case <-time.After(period):
			}
		}
	}()
}

// Identical redraws every 10ms never leave a gap of FrameGap, and their trailing
// text is held, so no frame is quiet. The runner does not commit held text itself,
// so there is no boundary to judge, and the wait fails with the no-frame error
// after NoFrameTimeout.
func TestRunWaitFailsWithNoFrameOnIdenticalRedrawsEndingInText(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := termfake.New(t, 20, 5)
		stop := make(chan struct{})
		t.Cleanup(func() { close(stop) })
		redrawEvery(term, 10*time.Millisecond, stop, func(int) string { return "\rREADY" })
		var sink captureSink
		start := time.Now()

		err := runTape(t, term, &sink, driver.Options{}, "wait \"READY\"\n")
		require.Error(t, err)
		assert.Equal(t, "line 1: wait \"READY\": "+noFrameMessage, err.Error())
		assert.Equal(t, []string{"failure"}, sink.calls)
		assert.GreaterOrEqual(t, time.Since(start), 2*time.Second)
		assert.Less(t, time.Since(start), 2100*time.Millisecond)
	})
}

// settle has the same limit on identical redraws: with no boundary there is no
// quiet frame to judge, so it fails after NoFrameTimeout, not at the 5s maximum.
func TestRunSettleFailsWithNoFrameOnIdenticalRedrawsEndingInText(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := termfake.New(t, 20, 5)
		stop := make(chan struct{})
		t.Cleanup(func() { close(stop) })
		redrawEvery(term, 10*time.Millisecond, stop, func(int) string { return "\rREADY" })
		var sink captureSink
		start := time.Now()

		err := runTape(t, term, &sink, driver.Options{}, "settle\n")
		require.Error(t, err)
		assert.Equal(t, "line 1: settle: "+noFrameMessage, err.Error())
		assert.GreaterOrEqual(t, time.Since(start), 2*time.Second)
		assert.Less(t, time.Since(start), 2100*time.Millisecond)
	})
}

// Identical redraws spaced more than FrameGap apart leave a boundary after each
// flush, so the first one that shows READY is the one the wait matches. The first
// write is at 5ms and its flush at 25ms, so the boundary is at 45ms.
func TestRunWaitReturnsOnIdenticalRedrawsSlowerThanGap(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := termfake.New(t, 20, 5)
		stop := make(chan struct{})
		t.Cleanup(func() { close(stop) })
		redrawFlushedEvery(term, 5*time.Millisecond, 50*time.Millisecond, stop, "\rREADY")
		time.AfterFunc(200*time.Millisecond, func() { term.Exit(termemu.ExitStatus{Code: 0}) })
		var sink captureSink
		start := time.Now()

		err := runTape(t, term, &sink, driver.Options{}, "wait \"READY\"\nsnapshot --now\nexpect-exit 0\n")
		require.NoError(t, err)
		require.Len(t, sink.frames, 1)
		assert.Equal(t, "READY", sink.frames[0].Snapshot.Text())
		assert.Equal(t, 45*time.Millisecond, sink.frameAt[0].Sub(start))
	})
}

// The same redraws settle at the gap path too. Each boundary repeats the frame, so
// the window is not restarted. The writes are at 5, 55 and 105ms, and the quiet
// timer ends the 100ms window at 100ms, between the boundary at 95ms and the next
// write.
func TestRunSettleSettlesOnIdenticalRedrawsSlowerThanGap(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := termfake.New(t, 20, 5)
		term.Emit("READY")
		stop := make(chan struct{})
		t.Cleanup(func() { close(stop) })
		redrawFlushedEvery(term, 5*time.Millisecond, 50*time.Millisecond, stop, "\rREADY")
		time.AfterFunc(time.Second, func() { term.Exit(termemu.ExitStatus{Code: 0}) })
		var sink captureSink
		start := time.Now()

		err := runTape(t, term, &sink, driver.Options{}, "settle 100ms --max 2s\nsnapshot --now\nexpect-exit 0\n")
		require.NoError(t, err)
		require.Len(t, sink.frames, 1)
		assert.Equal(t, "READY", sink.frames[0].Snapshot.Text())
		assert.Equal(t, 100*time.Millisecond, sink.frameAt[0].Sub(start))
	})
}

// A number written one digit at a time, 4ms apart, never pauses for a frame
// gap. No frame is quiet while the digits keep coming, so a wait for "11" must
// not match a frame taken while the run grows. It fails with the no-frame error
// instead.
func TestRunWaitFailsWithoutFrameWhileOutputGrows(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := termfake.New(t, 40, 5)
		stop := make(chan struct{})
		t.Cleanup(func() { close(stop) })
		go func() {
			for {
				select {
				case <-stop:
					return
				case <-time.After(4 * time.Millisecond):
				}
				_, _ = term.Screen().Write([]byte("1"))
			}
		}()
		var sink captureSink
		start := time.Now()

		err := runTape(t, term, &sink, driver.Options{}, "wait \"11\"\n")
		require.Error(t, err)
		assert.Equal(t, "line 1: wait \"11\": "+noFrameMessage, err.Error())
		assert.GreaterOrEqual(t, time.Since(start), 2*time.Second)
	})
}

// Once the digits stop and the line ends, the wait matches the frame that shows
// the whole number with DONE on the row below.
func TestRunWaitMatchesOnceGrowingOutputStops(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := termfake.New(t, 40, 5)
		go func() {
			for range 20 {
				time.Sleep(4 * time.Millisecond)
				_, _ = term.Screen().Write([]byte("1"))
			}
			_, _ = term.Screen().Write([]byte("\r\nDONE\r\n"))
			time.Sleep(100 * time.Millisecond)
			term.Exit(termemu.ExitStatus{Code: 0})
		}()
		var sink captureSink

		err := runTape(t, term, &sink, driver.Options{}, "wait \"DONE\"\nsnapshot --now\nexpect-exit 0\n")
		require.NoError(t, err)
		require.Len(t, sink.frames, 1)
		assert.Equal(t, strings.Repeat("1", 20)+"\nDONE", sink.frames[0].Snapshot.Text())
	})
}

// noFrameMessage is the error for a run whose output never has a frame
// boundary, with the wait's or settle's own line in front of it. The clock counts
// flushes as well as writes, so the message says what the screen did, not how
// often the program wrote.
const noFrameMessage = "no frame boundary was observed within 2s: the program may write without a 20ms pause, or its changes may arrive faster than that gap; use snapshot --now to capture continuous output"

// A program that changes its frame every 10ms never has a boundary. A wait must
// fail with the no-frame message after NoFrameTimeout, not sit out its 10s
// timeout, and the frame it matched is not reported as a result.
func TestRunWaitFailsWithNoFrameBoundaryWhenChanging(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := termfake.New(t, 20, 5)
		stop := make(chan struct{})
		t.Cleanup(func() { close(stop) })
		redrawEvery(term, 10*time.Millisecond, stop, func(i int) string { return "\rREADY " + strconv.Itoa(i) })
		var sink captureSink
		start := time.Now()

		err := runTape(t, term, &sink, driver.Options{}, "wait \"READY\"\n")
		require.Error(t, err)
		assert.Equal(t, "line 1: wait \"READY\": "+noFrameMessage, err.Error())
		assert.Equal(t, []string{"failure"}, sink.calls)
		assert.GreaterOrEqual(t, time.Since(start), 2*time.Second)
		assert.Less(t, time.Since(start), 2100*time.Millisecond)
	})
}

// settle has the same limit: a screen that never has a boundary fails with the
// no-frame message after NoFrameTimeout, well before the 5s settle maximum.
func TestRunSettleFailsWithNoFrameBoundaryWhenChanging(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := termfake.New(t, 20, 5)
		stop := make(chan struct{})
		t.Cleanup(func() { close(stop) })
		redrawEvery(term, 10*time.Millisecond, stop, func(i int) string { return "\rREADY " + strconv.Itoa(i) })
		var sink captureSink
		start := time.Now()

		err := runTape(t, term, &sink, driver.Options{}, "settle\n")
		require.Error(t, err)
		assert.Equal(t, "line 1: settle: "+noFrameMessage, err.Error())
		assert.Less(t, time.Since(start), 2100*time.Millisecond)
	})
}

// snapshot --now takes the frame as it is, so it must flush the trailing run
// first: a screen that is still redrawing shows the text the program last wrote,
// not the text before its last idle gap.
func TestRunSnapshotNowFlushesTrailingRunDuringChangingRedraws(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := termfake.New(t, 20, 5)
		stop := make(chan struct{})
		t.Cleanup(func() { close(stop) })
		redrawEvery(term, 10*time.Millisecond, stop, func(i int) string { return "\rREADY " + strconv.Itoa(i) })
		time.AfterFunc(200*time.Millisecond, func() { term.Exit(termemu.ExitStatus{Code: 0}) })
		var sink captureSink

		// The write at 100ms is the ninth, "READY 9"; the one at 110ms is still to come.
		err := runTape(t, term, &sink, driver.Options{}, "sleep 105ms\nsnapshot --now\nexpect-exit 0\n")
		require.NoError(t, err)
		require.Len(t, sink.frames, 1)
		assert.Equal(t, "READY 9", sink.frames[0].Snapshot.Text())
	})
}

// The text is on screen when the wait begins, but the program redraws the frame
// at 5ms and again at 10ms, and the text is back in the frame that follows. The
// first frame the wait looks at is not a boundary: it has changed within the last
// FrameGap, so the text it shows does not match yet. The wait returns on the
// boundary at 30ms, one gap after the last change, not on the first frame at 20ms.
func TestRunWaitEvaluatesOnlyBoundaryFramesIncludingTheFirst(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := termfake.New(t, 20, 5)
		term.Emit("READY")
		go func() {
			time.Sleep(5 * time.Millisecond)
			term.Emit("\x1b[2J\x1b[HBUSY")
			time.Sleep(5 * time.Millisecond)
			term.Emit("\x1b[2J\x1b[HREADY")
			time.Sleep(20 * time.Millisecond)
			term.Exit(termemu.ExitStatus{Code: 0})
		}()
		var sink captureSink
		start := time.Now()

		err := runTape(t, term, &sink, driver.Options{}, "wait \"READY\"\nsnapshot --now\nexpect-exit 0\n")
		require.NoError(t, err)
		require.Len(t, sink.frames, 1)
		assert.Equal(t, "READY", sink.frames[0].Snapshot.Text())
		assert.Equal(t, 30*time.Millisecond, sink.frameAt[0].Sub(start))
	})
}

// A descendant that keeps the terminal open prints ARRIVED after the program has
// exited. An exit check that fails must show the screen as it was at the failure,
// so the drain that publishes the status must not run before the screen is read.
func TestRunExpectExitMismatchFailureOmitsLaterOutput(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := termfake.New(t, 20, 5)
		term.Emit("BEFORE")
		term.DrainFor = time.Second
		term.Exit(termemu.ExitStatus{Code: 7})
		time.AfterFunc(600*time.Millisecond, func() { term.Emit("\r\nARRIVED") })
		var out, errOut bytes.Buffer
		sink := NewTextSink(&out, &errOut)

		err := runTape(t, term, sink, driver.Options{}, "expect-exit 0\n")
		require.Error(t, err)
		assert.Equal(t, "line 1: expect-exit 0: expected exit code 0, got exit code: 7", err.Error())
		assert.Equal(t, "exit code: 7\n", out.String())
		assert.Contains(t, errOut.String(), "--- screen at failure ---\nBEFORE\n--- end screen at failure ---\n")
		assert.NotContains(t, errOut.String(), "ARRIVED")
		assert.Contains(t, term.Screen().Snapshot().Text(), "ARRIVED", "the late output still reaches the screen after the drain")
	})
}

// The same for expect-signal: a program that died of INT, checked for KILL.
func TestRunExpectSignalMismatchFailureOmitsLaterOutput(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := termfake.New(t, 20, 5)
		term.Emit("BEFORE")
		term.DrainFor = time.Second
		term.Exit(termemu.ExitStatus{Signal: syscall.SIGINT})
		time.AfterFunc(600*time.Millisecond, func() { term.Emit("\r\nARRIVED") })
		var sink captureSink

		err := runTape(t, term, &sink, driver.Options{}, "expect-signal KILL\n")
		require.Error(t, err)
		assert.Equal(t, []string{"exit", "failure"}, sink.calls)
		assert.Equal(t, "BEFORE", sink.failScreen.Text())
		assert.Contains(t, term.Screen().Snapshot().Text(), "ARRIVED")
	})
}

// The raw tail is read at the failure, before the drain. A drain that then finds
// the output cut off must still tell the sink, so the note does not depend on
// the tail carrying the marker.
func TestRunFailureReportsTruncationFoundByDrain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := termfake.New(t, 20, 5)
		term.Exit(termemu.ExitStatus{Code: 0})
		term.DrainFor = time.Second
		term.Truncate = true
		var sink captureSink
		opts := driver.Options{RawTail: func() []byte { return []byte("BEFORE\r\n") }}

		err := runTape(t, term, &sink, opts, "wait \"never\" --timeout 1s\n")
		require.Error(t, err)
		assert.Equal(t, []byte("BEFORE\r\n"), sink.failTail)
		assert.True(t, sink.failCut, "the drain after the exit found the output cut off")
	})
}

func TestRunFailureWithoutTruncationReportsNone(t *testing.T) {
	term := termfake.New(t, 20, 5)
	var sink captureSink

	err := runTape(t, term, &sink, driver.Options{}, "wait \"never\" --timeout 50ms\n")
	require.Error(t, err)
	assert.False(t, sink.failCut)
}

// The program writes READY with an X in the last column, which the screen holds
// as a trailing run. The idle flush commits it 20ms later, and 10ms after that the
// program overwrites the X and erases the row. The flush leaves the cells as they
// were, so its change must not let the wait accept the frame it made: no boundary
// shows READY, and the wait times out.
func TestRunWaitNeverAcceptsFrameThatAnErasureFollows(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := termfake.New(t, 40, 5)
		go func() {
			_, _ = term.Screen().Write([]byte("READY\x1b[1;40HX\x1b[1;40HX"))
			time.Sleep(20 * time.Millisecond)
			term.Screen().Flush()
			time.Sleep(10 * time.Millisecond)
			_, _ = term.Screen().Write([]byte("\x1b[1;40HX\x1b[1;1H\x1b[2K"))
		}()
		var sink captureSink

		err := runTape(t, term, &sink, driver.Options{}, "wait \"READY\" --timeout 300ms\n")
		require.Error(t, err)
		assert.Equal(t, "line 1: wait \"READY\" --timeout 300ms: timed out after 300ms", err.Error())
	})
}

// A flush that redraws the cells the screen already shows is still a change: its
// generation advances, so the gap after it restarts. The wait's first boundary is
// one gap after the flush, at 30ms, not at the 20ms gap that followed the write.
func TestRunIdenticalFlushRestartsGap(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := termfake.New(t, 40, 5)
		_, _ = term.Screen().Write([]byte("\x1b[1;40HX\x1b[1;40HX"))
		time.AfterFunc(10*time.Millisecond, term.Screen().Flush)
		time.AfterFunc(100*time.Millisecond, func() { term.Exit(termemu.ExitStatus{Code: 0}) })
		var sink captureSink
		start := time.Now()

		err := runTape(t, term, &sink, driver.Options{}, "wait \"X\"\nsnapshot --now\nexpect-exit 0\n")
		require.NoError(t, err)
		require.Len(t, sink.frames, 1)
		assert.Equal(t, 30*time.Millisecond, sink.frameAt[0].Sub(start))
	})
}

// A program that writes every 30ms, with the idle flush 20ms after each write,
// never leaves the screen unchanged for 20ms, so it has no boundary. The message
// says so. A write cadence of 30ms is not the cause the message would name, since
// the flushes and writes both count as changes.
func TestRunWaitNoFrameMessageForWritesEvery30ms(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := termfake.New(t, 20, 5)
		stop := make(chan struct{})
		t.Cleanup(func() { close(stop) })
		redrawFlushedEvery(term, 0, 30*time.Millisecond, stop, "\rREADY")
		var sink captureSink
		start := time.Now()

		err := runTape(t, term, &sink, driver.Options{}, "wait \"READY\"\n")
		require.Error(t, err)
		assert.Equal(t, "line 1: wait \"READY\": "+noFrameMessage, err.Error())
		assert.GreaterOrEqual(t, time.Since(start), 2*time.Second)
	})
}

// A program that is silent for longer than NoFrameTimeout is not a program that
// never has a boundary. Silence produces no notifications, so the no-frame clock
// must start at the first write after it, and the wait must accept the write.
func TestRunWaitSucceedsAfterSilenceLongerThanNoFrameTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := termfake.New(t, 20, 5)
		go func() {
			time.Sleep(3 * time.Second)
			term.Emit("READY")
			term.Exit(termemu.ExitStatus{Code: 0})
		}()
		var sink captureSink

		err := runTape(t, term, &sink, driver.Options{}, "wait \"READY\" --timeout 5s\nexpect-exit 0\n")
		require.NoError(t, err)
	})
}

// settle has the same rule: a single write after a silence longer than
// NoFrameTimeout settles, because the write is one change followed by a quiet gap.
func TestRunSettleSucceedsAfterSilenceLongerThanNoFrameTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := termfake.New(t, 20, 5)
		go func() {
			time.Sleep(2250 * time.Millisecond)
			term.Emit("READY")
			term.Exit(termemu.ExitStatus{Code: 0})
		}()
		var sink captureSink
		start := time.Now()

		err := runTape(t, term, &sink, driver.Options{}, "settle 3s --max 6s\nsnapshot --now\nexpect-exit 0\n")
		require.NoError(t, err)
		require.Len(t, sink.frames, 1)
		assert.Equal(t, "READY", sink.frames[0].Snapshot.Text())
		// The gap after the write, at 2.27s, is the first boundary. The 3s window
		// counts from it, so settle returns at 5.27s.
		assert.Equal(t, 5270*time.Millisecond, sink.frameAt[0].Sub(start))
	})
}

// A change the observer was not told about (here, one made before settle
// subscribed) must still wait one FrameGap before it counts as quiet. A window
// shorter than the gap must not accept the frame at the window's end.
func TestRunSettleWaitsOneGapBeforeAcceptingWithShortWindow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := termfake.New(t, 20, 5)
		term.Emit("CHANGED")
		time.AfterFunc(time.Second, func() { term.Exit(termemu.ExitStatus{Code: 0}) })
		var sink captureSink
		start := time.Now()

		err := runTape(t, term, &sink, driver.Options{}, "settle 2ms --max 1s\nsnapshot --now\nexpect-exit 0\n")
		require.NoError(t, err)
		require.Len(t, sink.frames, 1)
		assert.Equal(t, "CHANGED", sink.frames[0].Snapshot.Text())
		assert.Equal(t, 20*time.Millisecond, sink.frameAt[0].Sub(start))
	})
}

// One run where the exit check fails, the drain reports that the output was cut
// off, and a RawLog write error came out of the same drain. The mismatch is the
// failure; the drain's error is attached to it, and the truncation is noted.
// None of the three replaces another.
func TestRunExitMismatchKeepsMismatchWhenDrainReportsTwoProblems(t *testing.T) {
	term := termfake.New(t, 20, 5)
	term.Exit(termemu.ExitStatus{Code: 7})
	term.Truncate = true
	term.DrainErr = errors.New("writing raw log: no space left on device")
	var out, errOut bytes.Buffer
	sink := NewTextSink(&out, &errOut)

	err := runTape(t, term, sink, driver.Options{}, "expect-exit 0\n")
	require.Error(t, err)
	assert.Equal(t, "line 1: expect-exit 0: expected exit code 0, got exit code: 7\nwriting raw log: no space left on device", err.Error())
	assert.Equal(t, "exit code: 7\nnote: output truncated: the terminal stayed open after the process exited\n", out.String())
	assert.Contains(t, errOut.String(), "--- ptytest FAILED: line 1: expect-exit 0: expected exit code 0, got exit code: 7\nwriting raw log: no space left on device ---\n")
	assert.Contains(t, errOut.String(), "note: output truncated: the terminal stayed open after the process exited\n")
}

// A drain that finds a RawLog error after a clean exit fails the run, and the
// truncation it also found is still noted and reported with the failure.
func TestRunDrainRawErrorKeepsTruncation(t *testing.T) {
	term := termfake.New(t, 20, 5)
	term.Exit(termemu.ExitStatus{Code: 0})
	term.Truncate = true
	term.DrainErr = errors.New("writing raw log: no space left on device")
	var sink captureSink

	err := runTape(t, term, &sink, driver.Options{}, "expect-exit 0\n")
	require.Error(t, err)
	assert.Equal(t, "line 1: expect-exit 0: writing raw log: no space left on device", err.Error())
	assert.Equal(t, []string{"exit", "note", "failure"}, sink.calls)
	assert.True(t, sink.failCut)
}

// A program that is killed at the exit timeout still has its output drained
// during teardown. A RawLog error found there is part of the run's failure: the
// timeout alone would not say that the raw log is incomplete.
func TestRunTeardownReportsDrainError(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := termfake.New(t, 20, 5)
		term.DieOn = os.Kill
		term.DieLag = time.Millisecond
		term.DrainErr = errors.New("writing raw log: no space left on device")
		var sink captureSink

		err := runTape(t, term, &sink, driver.Options{ExitTimeout: 50 * time.Millisecond}, "type \"x\"\n")
		require.Error(t, err)
		assert.Equal(t, "end of tape: timed out after 50ms waiting for exit; sent KILL\nwriting raw log: no space left on device", err.Error())
	})
}

// exitFailSink is a Sink whose exit line cannot be written, as a stdout that is
// closed before the exit is published refuses it.
type exitFailSink struct {
	captureSink
	err error
}

func (s *exitFailSink) Exit(termemu.ExitStatus) error { return s.err }

// The exit line and the drain run independently, so a stdout write that fails
// for the exit line must not stop the drain from reporting its RawLog error.
func TestRunExitMismatchKeepsDrainErrorWhenExitWriteFails(t *testing.T) {
	term := termfake.New(t, 20, 5)
	term.Exit(termemu.ExitStatus{Code: 7})
	term.Truncate = true
	term.DrainErr = errors.New("writing raw log: no space left on device")
	sink := &exitFailSink{err: errors.New("write /dev/stdout: no space left on device")}

	err := runTape(t, term, sink, driver.Options{}, "expect-exit 0\n")
	require.Error(t, err)
	assert.ErrorContains(t, err, "expected exit code 0, got exit code: 7")
	assert.ErrorContains(t, err, "writing raw log: no space left on device")
	assert.ErrorContains(t, err, "write /dev/stdout: no space left on device")
}

// failingWriter is a stdout that refuses every write, as a full disk does.
type failingWriter struct {
	err error
}

func (w failingWriter) Write([]byte) (int, error) { return 0, w.err }

// A stdout write that fails while the exit is published must not replace the
// exit mismatch the tape asserted. The exit and the failure still reach the other
// sinks, and the write error is attached to the failure, so a reader sees both.
func TestRunExitMismatchSurvivesFailedStdoutWrite(t *testing.T) {
	term := termfake.New(t, 20, 5)
	term.Exit(termemu.ExitStatus{Code: 7})
	var errOut bytes.Buffer
	var failures captureSink
	sink := MultiSink(NewTextSink(failingWriter{errors.New("write /dev/stdout: no space left on device")}, &errOut), &failures)

	err := runTape(t, term, sink, driver.Options{}, "expect-exit 0\n")
	require.Error(t, err)
	var le *LineError
	require.ErrorAs(t, err, &le)
	assert.Equal(t, "line 1: expect-exit 0: expected exit code 0, got exit code: 7", le.Error())
	assert.Contains(t, err.Error(), "write /dev/stdout: no space left on device")
	assert.Contains(t, errOut.String(), "--- ptytest FAILED: line 1: expect-exit 0: expected exit code 0, got exit code: 7 ---\n")
	assert.Equal(t, []string{"exit", "failure"}, failures.calls)
}

// noteFailSink is a Sink whose truncation note cannot be written, as a stdout
// that refuses the note after the exit line was written.
type noteFailSink struct {
	captureSink
	err error
}

func (s *noteFailSink) Note(text string) error {
	_ = s.captureSink.Note(text)
	return s.err
}

// A stdout write that fails for the truncation note must not erase the drain's
// RawLog error from the same drain. Both are reported, and the truncation still
// marks the failure.
func TestRunNoteWriteFailureKeepsDrainError(t *testing.T) {
	term := termfake.New(t, 20, 5)
	term.Exit(termemu.ExitStatus{Code: 0})
	term.Truncate = true
	term.DrainErr = errors.New("writing raw log: no space left on device")
	sink := &noteFailSink{err: errors.New("write /dev/stdout: connection refused")}

	err := runTape(t, term, sink, driver.Options{}, "expect-exit 0\n")
	require.Error(t, err)
	assert.Equal(t, "line 1: expect-exit 0: writing raw log: no space left on device\nwrite /dev/stdout: connection refused", err.Error())
	assert.Equal(t, []string{"exit", "note", "failure"}, sink.calls)
	assert.True(t, sink.failCut)
}

// The same when the drain is reached through a failure after the exit: the
// wait's failure is the exit, the drain's error is attached to it, and the note's
// write error is reported beside both.
func TestRunFailureAfterExitKeepsDrainErrorWhenNoteFails(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := termfake.New(t, 20, 5)
		term.Exit(termemu.ExitStatus{Code: 0})
		term.Truncate = true
		term.DrainErr = errors.New("writing raw log: no space left on device")
		sink := &noteFailSink{err: errors.New("write /dev/stdout: connection refused")}

		err := runTape(t, term, sink, driver.Options{}, "wait \"never\" --timeout 1s\n")
		require.Error(t, err)
		assert.Equal(t, "line 1: wait \"never\" --timeout 1s: the program exited (exit code: 0) before the text appeared\nwriting raw log: no space left on device\nwrite /dev/stdout: connection refused", err.Error())
		assert.Equal(t, []string{"exit", "note", "failure"}, sink.calls)
	})
}

// An exit mismatch whose drain also needs a note that cannot be written keeps all
// three: the mismatch, the drain's error and the write error.
func TestRunExitMismatchKeepsDrainErrorWhenNoteFails(t *testing.T) {
	term := termfake.New(t, 20, 5)
	term.Exit(termemu.ExitStatus{Code: 7})
	term.Truncate = true
	term.DrainErr = errors.New("writing raw log: no space left on device")
	sink := &noteFailSink{err: errors.New("write /dev/stdout: connection refused")}

	err := runTape(t, term, sink, driver.Options{}, "expect-exit 0\n")
	require.Error(t, err)
	assert.Equal(t, "line 1: expect-exit 0: expected exit code 0, got exit code: 7\nwriting raw log: no space left on device\nwrite /dev/stdout: connection refused", err.Error())
	assert.Equal(t, []string{"exit", "note", "failure"}, sink.calls)
	assert.True(t, sink.failCut)
}

// A wait that times out while the program is still running fails the run, and
// the program is left alive for the caller to close. A RawLog write that already
// failed is recorded by the pump, and nothing drains it before the caller closes
// the session, so the failure must name it. The report must not kill the program
// to find it: the program keeps running until the caller decides.
func TestRunFailureWhileRunningReportsRawLogError(t *testing.T) {
	term := termfake.New(t, 20, 5)
	term.RawErr = errors.New("writing raw log: no space left on device")
	var sink captureSink

	err := runTape(t, term, &sink, driver.Options{}, "wait \"never\" --timeout 50ms\n")
	require.Error(t, err)
	assert.Equal(t, "line 1: wait \"never\" --timeout 50ms: timed out after 50ms\nwriting raw log: no space left on device", err.Error())
	assert.Equal(t, []string{"failure"}, sink.calls)
	assert.Empty(t, term.SentSignals())
}

// A settle longer than the default maximum passes on a static screen: the bound
// grows with the window, so the window has room to end.
func TestRunSettleLongerThanDefaultMaxPassesOnStaticScreen(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := termfake.New(t, 20, 5)
		term.Emit("static")
		term.Exit(termemu.ExitStatus{Code: 0})
		var sink captureSink
		start := time.Now()

		err := runTape(t, term, &sink, driver.Options{}, "settle 10s\nsnapshot --now\nexpect-exit 0\n")
		require.NoError(t, err)
		require.Len(t, sink.frames, 1)
		assert.Equal(t, 10*time.Second, time.Since(start).Truncate(time.Second))
	})
}

// A default window that the explicit maximum cannot hold is refused at the
// settle, with the window named, rather than failing as if a spinner ran.
func TestRunSettleDefaultWindowAboveExplicitMaxIsRefused(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := termfake.New(t, 20, 5)
		term.Emit("static")
		var sink captureSink

		err := runTape(t, term, &sink, driver.Options{}, "settle --max 100ms\n")
		require.Error(t, err)
		assert.Equal(t, "line 1: settle --max 100ms: settle window 300ms leaves no time before the maximum 100ms; the screen cannot stay unchanged for the whole window before its maximum wait ends", err.Error())
		assert.Equal(t, []string{"failure"}, sink.calls)
	})
}

// cancelingSink fails its first snapshot and cancels the run as it does, as a
// caller that gives up on the run does when its output is gone.
type cancelingSink struct {
	captureSink
	cancel context.CancelFunc
	err    error
}

func (s *cancelingSink) Snapshot(Frame) error {
	s.cancel()
	return s.err
}

// A run whose context ends stops and kills the program, even when the Sink failure
// is what ended the command. The caller may not come back to kill it.
func TestRunCanceledBySinkFailureKillsProgram(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := termfake.New(t, 20, 5)
		term.DieOn = os.Kill
		term.DieLag = 10 * time.Millisecond
		term.Emit("running")
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		boom := errors.New("stdout is closed")
		sink := &cancelingSink{cancel: cancel, err: boom}

		err := runCtx(ctx, term, sink, driver.Options{}, "snapshot --now\nexpect-exit 0\n")
		require.ErrorIs(t, err, boom)
		assert.Equal(t, []os.Signal{os.Kill}, term.SentSignals())
		assert.Empty(t, sink.failures, "a Sink failure is not reported to the Sink again")
	})
}

// failureFailSink is a Sink whose failure report cannot be written, as a stderr
// that is full is.
type failureFailSink struct {
	captureSink
	err error
}

func (s *failureFailSink) Failure(error, *termemu.Snapshot, []byte, bool) error { return s.err }

// A failed failure report does not hide the failure it was reporting: the
// LineError stays in the error chain beside the Sink's error.
func TestRunFailureReportErrorKeepsTheLineError(t *testing.T) {
	term := termfake.New(t, 20, 5)
	boom := errors.New("stderr is full")
	sink := &failureFailSink{err: boom}

	err := runTape(t, term, sink, driver.Options{}, "wait \"never\" --timeout 50ms\n")
	require.ErrorIs(t, err, boom)
	le, ok := errors.AsType[*LineError](err)
	require.True(t, ok, "error chain has no LineError: %v", err)
	assert.Equal(t, 1, le.Line)
	assert.EqualError(t, le.Err, "timed out after 50ms")
}

// An exit line that cannot be written stops the run as a Sink error, and the
// failure is not reported to the Sink a second time.
func TestRunExitWriteErrorStopsRunWithoutFailureReport(t *testing.T) {
	term := termfake.New(t, 20, 5)
	term.Exit(termemu.ExitStatus{Code: 0})
	boom := errors.New("stdout is closed")
	sink := &exitFailSink{err: boom}

	err := runTape(t, term, sink, driver.Options{}, "expect-exit 0\n")
	require.ErrorIs(t, err, boom)
	assert.Empty(t, sink.failures)
}

// Without RawTail a failure report still has the screen, and its tail is nil
// rather than a read of some other source.
func TestRunFailureWithoutRawTailReportsNilTail(t *testing.T) {
	term := termfake.New(t, 20, 5)
	term.Emit("shown")
	var sink captureSink

	err := runTape(t, term, &sink, driver.Options{}, "wait \"never\" --timeout 50ms\n")
	require.Error(t, err)
	assert.Nil(t, sink.failTail)
	require.NotNil(t, sink.failScreen)
	assert.Equal(t, "shown", sink.failScreen.Text())
}

// With --all, the settle watches the scrollback as the match does. A line that
// scrolls off leaves the visible rows as they were, so a settle that compared only
// those would accept the frame while the scrollback was still growing.
func TestRunSnapshotAllWaitsForScrollbackToSettle(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := termfake.New(t, 20, 1)
		go func() {
			for range 5 {
				term.Emit("x\r\n")
				time.Sleep(50 * time.Millisecond)
			}
			term.Exit(termemu.ExitStatus{Code: 0})
		}()
		var sink captureSink

		err := runTape(t, term, &sink, driver.Options{SettleWindow: 150 * time.Millisecond}, "snapshot --all\nexpect-exit 0\n")
		require.NoError(t, err)
		require.Len(t, sink.frames, 1)
		assert.Len(t, sink.frames[0].Snapshot.Scrollback, 5, "the snapshot must come after the last scrolled line")
	})
}

// A wait for text that the program exits without showing fails at the exit. The
// timeout is an hour, so a wait that ran to it would show on the fake clock.
func TestRunWaitFailsAtExitWithoutTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := termfake.New(t, 40, 5)
		term.Emit("Error: cannot start\r\n")
		term.Exit(termemu.ExitStatus{Code: 1})
		var sink captureSink
		start := time.Now()

		err := runTape(t, term, &sink, driver.Options{}, "wait \"profile name\" --timeout 1h\n")
		require.EqualError(t, err, "line 1: wait \"profile name\" --timeout 1h: the program exited (exit code: 1) before the text appeared")
		assert.Zero(t, time.Since(start))
	})
}

// wait-not on a program that exits with the text still shown fails at the exit.
// The same wait-not passes when the text is gone by the exit.
func TestRunWaitNotJudgesFinalFrameAtExit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := termfake.New(t, 40, 5)
		term.Emit("busy\r\n")
		term.Exit(termemu.ExitStatus{Code: 0})
		var sink captureSink

		err := runTape(t, term, &sink, driver.Options{}, "wait-not \"busy\" --timeout 1h\n")
		require.EqualError(t, err, "line 1: wait-not \"busy\" --timeout 1h: the program exited (exit code: 0) with the text still on the screen")
	})
	synctest.Test(t, func(t *testing.T) {
		term := termfake.New(t, 40, 5)
		term.Emit("busy\r\n\x1b[2J\x1b[Hdone\r\n")
		term.Exit(termemu.ExitStatus{Code: 0})
		var sink captureSink

		require.NoError(t, runTape(t, term, &sink, driver.Options{}, "wait-not \"busy\" --timeout 1h\n"))
	})
}
