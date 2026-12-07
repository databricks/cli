package tape

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/databricks/cli/libs/termemu"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeTerm is a Terminal whose output is written by the test into a real
// Screen, so the runner's waits and settles run against the real change
// notifications. The test decides when the program exits.
type fakeTerm struct {
	screen *termemu.Screen
	// dieOn is a signal that ends the program when sent, as SIGINT does to a
	// program that does not handle it. The program does not die at once: it
	// writes dieTail to the screen dieLag later and then exits, as a real
	// process does while its output is still in flight.
	dieOn   os.Signal
	dieLag  time.Duration
	dieTail string
	// onWrite, if set, runs after each Write.
	onWrite func()
	// onScreen, if set, runs before Screen returns, as a slow wait for the
	// screen's lock does.
	onScreen func()
	// blockWrites makes a write wait for its context, as a write to a full
	// input queue does.
	blockWrites bool
	// drainFor is how long the output keeps arriving after the exit. truncate
	// makes Drain report that the drain gave up on it.
	drainFor time.Duration
	truncate bool
	// drainErr, if set, is what Drain returns instead of a truncation.
	drainErr error
	// onDrain, if set, runs when Drain is entered, before it waits.
	onDrain func()
	// rawErr is what RawLogError reports: a RawLog write that failed while the
	// program was still running.
	rawErr error

	mu      sync.Mutex
	writes  []timedWrite
	resizes [][2]int
	signals []os.Signal

	done   chan struct{}
	exited bool // guarded by mu; done is closed by the first exit
	status termemu.ExitStatus
	// waitErr, when set before exit, makes the exit a reap without a status.
	waitErr error
}

type timedWrite struct {
	at   time.Time
	data []byte
}

func newFakeTerm(t *testing.T, cols, rows int) *fakeTerm {
	t.Helper()
	return newFakeTermWith(t, cols, rows)
}

// newFakeTermWith is newFakeTerm with options for its Screen, such as a text
// filter, which changes how trailing text is held back.
func newFakeTermWith(t *testing.T, cols, rows int, opts ...termemu.ScreenOption) *fakeTerm {
	t.Helper()
	screen := termemu.NewScreen(cols, rows, opts...)
	t.Cleanup(func() { _ = screen.Close() })
	return &fakeTerm{screen: screen, done: make(chan struct{})}
}

func (f *fakeTerm) WriteContext(ctx context.Context, p []byte) (int, error) {
	f.mu.Lock()
	f.writes = append(f.writes, timedWrite{at: time.Now(), data: append([]byte(nil), p...)})
	f.mu.Unlock()
	if f.onWrite != nil {
		f.onWrite()
	}
	if f.blockWrites {
		// A write to a full input queue waits until the program reads, which it
		// never does here, or until ctx ends.
		<-ctx.Done()
		return 0, ctx.Err()
	}
	return len(p), nil
}

func (f *fakeTerm) Resize(cols, rows int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.resizes = append(f.resizes, [2]int{cols, rows})
	return nil
}

// Kill records the SIGKILL that a teardown sends, the same as a caller's Signal.
func (f *fakeTerm) Kill() error { return f.Signal(os.Kill) }

func (f *fakeTerm) Signal(sig os.Signal) error {
	f.mu.Lock()
	f.signals = append(f.signals, sig)
	f.mu.Unlock()
	if sig == f.dieOn {
		time.AfterFunc(f.dieLag, func() {
			f.emit(f.dieTail)
			f.exit(termemu.ExitStatus{Signal: sig})
		})
	}
	return nil
}

func (f *fakeTerm) Screen() *termemu.Screen {
	if f.onScreen != nil {
		f.onScreen()
	}
	return f.screen
}

func (f *fakeTerm) Wait(ctx context.Context) (termemu.ExitStatus, error) {
	select {
	case <-f.done:
		return f.status, nil
	case <-ctx.Done():
		return termemu.ExitStatus{}, ctx.Err()
	}
}

// Exited returns the status without blocking, once exit has been called. A
// fake with waitErr set reaped without a status, as a failed wait does.
func (f *fakeTerm) Exited() (termemu.ExitStatus, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.exited && f.waitErr != nil {
		return termemu.ExitStatus{}, false, f.waitErr
	}
	return f.status, f.exited, nil
}

// RawLogError returns rawErr without waiting for the output.
func (f *fakeTerm) RawLogError() error { return f.rawErr }

// Drain waits for the exit, then for drainFor more, as output still in flight
// does. It returns termemu.ErrOutputTruncated if truncate is set, joined with
// drainErr when both are set, as ptyterm's Drain reports them.
func (f *fakeTerm) Drain(ctx context.Context) error {
	if f.onDrain != nil {
		f.onDrain()
	}
	select {
	case <-f.done:
	case <-ctx.Done():
		return ctx.Err()
	}
	timer := time.NewTimer(f.drainFor)
	defer timer.Stop()
	select {
	case <-timer.C:
	case <-ctx.Done():
		return ctx.Err()
	}
	if f.truncate {
		return errors.Join(f.drainErr, termemu.ErrOutputTruncated)
	}
	return f.drainErr
}

// emit writes program output and then lets the idle gap pass. A Session flushes
// a held run once the output has been silent for the hold gap; here the gap is
// taken at once, so the fake's output is visible as soon as it is written.
func (f *fakeTerm) emit(text string) {
	_, _ = f.screen.Write([]byte(text))
	f.screen.Flush()
}

// exit ends the program with status. Later calls have no effect.
func (f *fakeTerm) exit(status termemu.ExitStatus) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.exited {
		return
	}
	f.exited = true
	f.status = status
	close(f.done)
}

func (f *fakeTerm) sentSignals() []os.Signal {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]os.Signal(nil), f.signals...)
}

func (f *fakeTerm) written() []timedWrite {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]timedWrite(nil), f.writes...)
}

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
func runTape(t *testing.T, term Terminal, sink Sink, opts Options, src string) error {
	t.Helper()
	return runCtx(t.Context(), term, sink, opts, src)
}

// runCtx is runTape with the caller's context.
func runCtx(ctx context.Context, term Terminal, sink Sink, opts Options, src string) error {
	tape, err := Parse(strings.NewReader(src))
	if err != nil {
		return err
	}
	r := &Runner{Term: term, Sink: sink, Opts: opts}
	return r.Run(ctx, tape)
}

func TestRunWaitSucceedsWhenTextAppears(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := newFakeTerm(t, 20, 5)
		go func() {
			time.Sleep(20 * time.Millisecond)
			term.emit("ready")
			term.exit(termemu.ExitStatus{Code: 0})
		}()
		var sink captureSink

		err := runTape(t, term, &sink, Options{}, "wait \"ready\"\nexpect-exit 0\n")
		require.NoError(t, err)
		assert.Equal(t, []string{"exit"}, sink.calls)
	})
}

func TestRunWaitTimesOutWithScreenAndTail(t *testing.T) {
	term := newFakeTerm(t, 20, 5)
	term.emit("nothing here")
	var sink captureSink
	opts := Options{RawTail: func() []byte { return []byte("nothing here") }}

	err := runTape(t, term, &sink, opts, `wait "never" --timeout 50ms`+"\n")
	require.Error(t, err)
	assert.Equal(t, `line 1: wait "never" --timeout 50ms: timed out after 50ms`, err.Error())
	assert.Equal(t, []string{"failure"}, sink.calls)
	assert.Equal(t, "nothing here", sink.failScreen.Text())
	assert.Equal(t, []byte("nothing here"), sink.failTail)
	assert.Empty(t, term.sentSignals(), "a wait timeout leaves the program running")
}

func TestRunWaitNotPassesWhenTextClears(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := newFakeTerm(t, 20, 5)
		term.emit("busy")
		go func() {
			time.Sleep(20 * time.Millisecond)
			term.emit("\x1b[2J\x1b[Hidle")
			term.exit(termemu.ExitStatus{Code: 0})
		}()
		var sink captureSink

		err := runTape(t, term, &sink, Options{}, "wait-not \"busy\"\nwait \"idle\"\nexpect-exit 0\n")
		require.NoError(t, err)
	})
}

// A program draws a frame in several writes. The title is on screen before the
// rest of the frame arrives 10ms later, so a wait that returned on the first
// match would snapshot a half-drawn frame. The wait must hold for the frame gap.
func TestRunWaitReturnsAfterFrameGap(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := newFakeTerm(t, 40, 5)
		term.emit("Where should")
		go func() {
			time.Sleep(10 * time.Millisecond)
			term.emit(" skills")
			term.exit(termemu.ExitStatus{Code: 0})
		}()
		var sink captureSink

		err := runTape(t, term, &sink, Options{}, "wait \"Where should\"\nsnapshot --now\nexpect-exit 0\n")
		require.NoError(t, err)
		require.Len(t, sink.frames, 1)
		assert.Equal(t, "Where should skills", sink.frames[0].Snapshot.Text())
	})
}

// A spinner redraws every 200ms, longer than the frame gap, so a wait on text
// that is already shown returns one gap after the match, not one spinner period.
func TestRunWaitDoesNotWaitOutSpinnerPeriod(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := newFakeTerm(t, 40, 5)
		term.emit("spin")
		go func() {
			for i := range 4 {
				time.Sleep(200 * time.Millisecond)
				term.emit("\rspin " + strconv.Itoa(i))
			}
			term.exit(termemu.ExitStatus{Code: 0})
		}()
		var sink captureSink
		start := time.Now()

		err := runTape(t, term, &sink, Options{}, "wait \"spin\"\nsnapshot --now\nexpect-exit 0\n")
		require.NoError(t, err)
		require.Len(t, sink.frames, 1)
		assert.Equal(t, 20*time.Millisecond, sink.frameAt[0].Sub(start))
	})
}

func TestRunWaitHistoryFindsScrolledOffText(t *testing.T) {
	const script = "wait \"row-001\" --timeout 50ms\n"
	scrolled := func(t *testing.T) *fakeTerm {
		term := newFakeTerm(t, 20, 3)
		for i := 1; i <= 100; i++ {
			term.emit("row-" + fmt.Sprintf("%03d", i) + "\r\n")
		}
		term.exit(termemu.ExitStatus{Code: 0})
		return term
	}

	t.Run("visible screen only", func(t *testing.T) {
		var sink captureSink
		err := runTape(t, scrolled(t), &sink, Options{}, script)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "timed out after 50ms")
	})

	t.Run("history", func(t *testing.T) {
		var sink captureSink
		err := runTape(t, scrolled(t), &sink, Options{}, "wait \"row-001\" --history\nsnapshot --all\nexpect-exit 0\n")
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
		term := newFakeTerm(t, 20, 5)
		changeAt(term, "start", "mid", "final")
		var sink captureSink
		start := time.Now()

		err := runTape(t, term, &sink, Options{}, "settle 150ms --max 5s\nsnapshot --now\nexpect-exit 0\n")
		require.NoError(t, err)
		require.Len(t, sink.frames, 1)
		assert.Equal(t, "final", sink.frames[0].Snapshot.Text())
		assert.Equal(t, 270*time.Millisecond, sink.frameAt[0].Sub(start))
	})
}

func TestRunSnapshotNowWithoutSettleMissesChanges(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := newFakeTerm(t, 20, 5)
		changeAt(term, "start", "mid", "final")
		var sink captureSink

		err := runTape(t, term, &sink, Options{}, "snapshot --now\nexpect-exit 0\n")
		require.NoError(t, err)
		require.Len(t, sink.frames, 1)
		assert.Equal(t, "start", sink.frames[0].Snapshot.Text())
	})
}

// changeAt shows first on the screen, then replaces it with the later texts at
// 50ms and 100ms, and ends the program at 100ms. The screen is quiet after 100ms.
func changeAt(term *fakeTerm, first string, rest ...string) {
	term.emit(first)
	go func() {
		for _, text := range rest {
			time.Sleep(50 * time.Millisecond)
			term.emit("\r" + text)
		}
		term.exit(termemu.ExitStatus{Code: 0})
	}()
}

// A change that the quiet timer sees before its gap has ended is not quiet yet:
// its notification is on its way, and the gap after it is the first boundary that
// can show it. Here the change is notified at 50ms, so the frame "b" is a boundary
// at 150ms, the window runs from there, and settle returns at 250ms. The timer at
// 100ms does not accept "b" on its own.
func TestAwaitQuietRestartsWhenChangeIsPendingAtTimer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const window = 100 * time.Millisecond
		src := newFrameSource("a", false)
		changed := make(chan struct{}, 1)
		go func() {
			time.Sleep(50 * time.Millisecond)
			src.set("b", false)
			changed <- struct{}{}
		}()

		start := time.Now()
		w := withProgress(frameWatch{observe: src.observe, changed: changed, gap: window})
		_, err := awaitQuiet(t.Context(), w, window, time.Now().Add(time.Second))
		require.NoError(t, err)
		assert.Equal(t, 250*time.Millisecond, time.Since(start))
	})
}

// A change whose notification is late must not count as quiet within a FrameGap of
// the change. "b" is notified at 288ms, "c" changes at 307ms, and its notification
// arrives at 310ms. The gap read at 308ms finds "c", so the first boundary that
// can show it is at 328ms, and the window runs from there: settle returns at
// 628ms, not at 608ms. The notification at 310ms reports that change, so it does
// not move the boundary.
func TestAwaitQuietWaitsOneGapAfterLateNotification(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const window, gap = 300 * time.Millisecond, 20 * time.Millisecond
		src := newFrameSource("a", false)
		changed := make(chan struct{}, 1)
		notify := func() {
			select {
			case changed <- struct{}{}:
			default:
			}
		}
		time.AfterFunc(288*time.Millisecond, func() {
			src.set("b", false)
			notify()
		})
		time.AfterFunc(307*time.Millisecond, func() { src.set("c", false) })
		time.AfterFunc(310*time.Millisecond, notify)

		w := withProgress(frameWatch{observe: src.observe, changed: changed, gap: gap})
		start := time.Now()
		got, err := awaitQuiet(t.Context(), w, window, time.Now().Add(2*time.Second))
		require.NoError(t, err)
		assert.Equal(t, "c", got.Text())
		assert.Equal(t, 628*time.Millisecond, time.Since(start))
	})
}

// frameOf returns a one-cell snapshot showing text.
func frameOf(text string) *termemu.Snapshot {
	return &termemu.Snapshot{Cols: 1, Rows: 1, Cells: [][]termemu.Cell{{{Content: text, Width: 1}}}}
}

// frameSource stands in for a Screen in the observer tests. Each set is a change,
// so it advances the generation as a Write or Flush does on a Screen. The test
// decides when the change is notified, which is what the observer must not rely
// on for its judgment.
type frameSource struct {
	mu      sync.Mutex
	snap    *termemu.Snapshot
	pending bool
}

func newFrameSource(text string, pending bool) *frameSource {
	return &frameSource{snap: frameOf(text), pending: pending}
}

func (f *frameSource) set(text string, pending bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	snap := frameOf(text)
	snap.Generation = f.snap.Generation + 1
	f.snap, f.pending = snap, pending
}

func (f *frameSource) observe() (*termemu.Snapshot, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.snap, f.pending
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
		term := newFakeTerm(t, 20, 5)
		term.emit("frame")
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
		time.AfterFunc(300*time.Millisecond, func() { term.exit(termemu.ExitStatus{Code: 0}) })
		var sink captureSink
		start := time.Now()

		err := runTape(t, term, &sink, Options{}, "settle 150ms --max 300ms\nsnapshot --now\nexpect-exit 0\n")
		require.NoError(t, err)
		require.Len(t, sink.frames, 1)
		assert.Equal(t, 150*time.Millisecond, sink.frameAt[0].Sub(start))
	})
}

// writeThenFlush writes program output and flushes it gap later, as ptyterm
// does once the output has been idle for its hold gap. Until the flush the
// trailing run is not on the screen.
func writeThenFlush(term *fakeTerm, text string, gap time.Duration) {
	_, _ = term.screen.Write([]byte(text))
	time.AfterFunc(gap, term.screen.Flush)
}

// The same 50ms cadence with a frame that changes each time does not settle,
// so the redraw is not mistaken for a quiet screen.
func TestRunSettleFailsWhenFrameChangesEvery50ms(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := newFakeTerm(t, 20, 5)
		term.emit("frame 0")
		stop := make(chan struct{})
		t.Cleanup(func() { close(stop) })
		go func() {
			for i := 1; ; i++ {
				select {
				case <-stop:
					return
				case <-time.After(50 * time.Millisecond):
					term.emit("\rframe " + strconv.Itoa(i))
				}
			}
		}()
		var sink captureSink

		err := runTape(t, term, &sink, Options{}, "settle 150ms --max 300ms\n")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "screen kept changing for 300ms")
	})
}

// The same cadence with frames that end in printable text, flushed 20ms after
// each write, changes the frame at every boundary, so settle never returns.
func TestRunSettleFailsWhenHeldFrameChangesEvery50ms(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := newFakeTerm(t, 20, 5)
		term.emit("frame 0")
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

		err := runTape(t, term, &sink, Options{}, "settle 150ms --max 300ms\n")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "screen kept changing for 300ms")
	})
}

// The frame ends in the text the wait matches, which is held until the flush
// 30ms in. The wait returns one frame gap after that boundary, at 50ms, and the
// snapshot after it shows the whole frame, not the text alone.
func TestRunWaitOnTextEndingFrameReturnsOnceWithCompleteFrame(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := newFakeTerm(t, 40, 5)
		term.emit("Loading")
		go func() {
			time.Sleep(10 * time.Millisecond)
			writeThenFlush(term, "\rStatus: ready", 20*time.Millisecond)
			time.Sleep(100 * time.Millisecond)
			term.exit(termemu.ExitStatus{Code: 0})
		}()
		var sink captureSink
		start := time.Now()

		err := runTape(t, term, &sink, Options{}, "wait \"ready\"\nsnapshot --now\nexpect-exit 0\n")
		require.NoError(t, err)
		require.Len(t, sink.frames, 1)
		assert.Equal(t, "Status: ready", sink.frames[0].Snapshot.Text())
		assert.Equal(t, 50*time.Millisecond, sink.frameAt[0].Sub(start))
	})
}

func TestRunSettleFailsWhenScreenNeverSettles(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := newFakeTerm(t, 20, 5)
		stop := make(chan struct{})
		t.Cleanup(func() { close(stop) })
		go func() {
			for i := 0; ; i++ {
				select {
				case <-stop:
					return
				case <-time.After(5 * time.Millisecond):
					term.emit("\rtick " + fmt.Sprintf("%03d", i))
				}
			}
		}()
		var sink captureSink
		start := time.Now()

		err := runTape(t, term, &sink, Options{}, "settle 100ms --max 300ms\n")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "line 1: settle 100ms --max 300ms: screen kept changing for 300ms")
		assert.Equal(t, 300*time.Millisecond, time.Since(start))
		assert.Equal(t, []string{"failure"}, sink.calls)
	})
}

func TestRunSnapshotNamesAndSteps(t *testing.T) {
	term := newFakeTerm(t, 20, 5)
	term.exit(termemu.ExitStatus{Code: 0})
	var sink captureSink
	opts := Options{SettleWindow: 10 * time.Millisecond}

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
		term := newFakeTerm(t, 20, 5)
		stop := make(chan struct{})
		t.Cleanup(func() { close(stop) })
		go func() {
			for {
				select {
				case <-stop:
					return
				case <-time.After(2 * time.Millisecond):
					term.emit("\rspin")
				}
			}
		}()
		var sink captureSink
		start := time.Now()

		err := runTape(t, term, &sink, Options{SettleMax: 10 * time.Second, ExitTimeout: 50 * time.Millisecond}, "snapshot --now\n")
		require.Error(t, err, "the program never exits, so the implicit wait-exit fails")
		require.Len(t, sink.frames, 1)
		assert.Equal(t, time.Duration(0), sink.frameAt[0].Sub(start), "the capture is taken at once, not after the screen goes quiet")
	})
}

func TestRunKeyRepeat(t *testing.T) {
	term := newFakeTerm(t, 20, 5)
	term.exit(termemu.ExitStatus{Code: 0})
	var sink captureSink

	err := runTape(t, term, &sink, Options{}, "key Down 3\nexpect-exit 0\n")
	require.NoError(t, err)
	var got []string
	for _, w := range term.written() {
		got = append(got, string(w.data))
	}
	assert.Equal(t, []string{"\x1b[B", "\x1b[B", "\x1b[B"}, got)
}

func TestRunLoneEscWaitsBeforeNextWrite(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := newFakeTerm(t, 20, 5)
		term.exit(termemu.ExitStatus{Code: 0})
		var sink captureSink

		err := runTape(t, term, &sink, Options{}, "key Esc\ntype \"a\"\nexpect-exit 0\n")
		require.NoError(t, err)
		writes := term.written()
		require.Len(t, writes, 2)
		assert.Equal(t, []byte("\x1b"), writes[0].data)
		assert.Equal(t, termemu.EscDisambiguationDelay, writes[1].at.Sub(writes[0].at))
	})
}

// A descendant keeps the output open for longer than ExitTimeout after the
// exit. The drain has its own bounds, so the status must still be reported,
// followed by the note, and the run must not fail with a timeout.
func TestRunExitStatusSurvivesLongDrain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := newFakeTerm(t, 20, 5)
		term.exit(termemu.ExitStatus{Code: 0})
		term.drainFor = 12 * time.Second
		term.truncate = true
		var out, errOut bytes.Buffer
		sink := NewTextSink(&out, &errOut)

		err := runTape(t, term, sink, Options{}, "expect-exit 0\n")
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
		term := newFakeTerm(t, 20, 5)
		term.exit(termemu.ExitStatus{Code: 0})
		term.drainFor = 12 * time.Second
		term.truncate = true
		var sink captureSink
		term.onDrain = func() {
			assert.Equal(t, []string{"exit"}, sink.calls, "the status must reach the sink before the drain starts")
		}
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()

		err := runCtx(ctx, term, &sink, Options{}, "expect-exit 0\n")
		require.NoError(t, err)
		assert.Equal(t, []string{"exit", "note"}, sink.calls)
		assert.Equal(t, []termemu.ExitStatus{{Code: 0}}, sink.exits)
	})
}

// A reap that gives no status, such as ECHILD, is reported as the wait error. No
// exit code is printed, since none is known.
func TestRunFailureReportsWaitErrorWithoutStatus(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := newFakeTerm(t, 20, 5)
		term.waitErr = errors.New("wait: no child processes")
		term.exit(termemu.ExitStatus{})
		var out, errOut bytes.Buffer
		sink := NewTextSink(&out, &errOut)

		err := runTape(t, term, sink, Options{}, "wait \"never\" --timeout 1s\n")
		require.Error(t, err)
		assert.NotContains(t, out.String(), "exit code")
		assert.Contains(t, errOut.String(), "wait: no child processes")
	})
}

// A failure after the child has exited still reports the status, so the report
// shows how the program ended and not only that a wait gave up.
func TestRunFailureAfterExitReportsStatus(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := newFakeTerm(t, 20, 5)
		term.exit(termemu.ExitStatus{Code: 0})
		var out, errOut bytes.Buffer
		sink := NewTextSink(&out, &errOut)

		err := runTape(t, term, sink, Options{}, "wait \"never\" --timeout 1s\n")
		require.Error(t, err)
		assert.Equal(t, "exit code: 0\n", out.String())
		assert.Contains(t, errOut.String(), "--- ptytest FAILED: line 1: wait \"never\" --timeout 1s: timed out after 1s ---\n")
	})
}

// A failure after the exit gets the same drain as an exit command. Without it the
// report shows the status but not that the output was cut off, and the reader
// would take the screen for the program's final output.
func TestRunFailureAfterExitNotesTruncation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := newFakeTerm(t, 20, 5)
		term.exit(termemu.ExitStatus{Code: 7})
		term.drainFor = 3 * time.Second
		term.truncate = true
		var out, errOut bytes.Buffer
		sink := NewTextSink(&out, &errOut)

		err := runTape(t, term, sink, Options{}, "wait \"never\" --timeout 1s\n")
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
		term := newFakeTerm(t, 20, 5)
		term.blockWrites = true
		var sink captureSink
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()

		err := runCtx(ctx, term, &sink, Options{}, "type \"hello\"\n")
		require.Error(t, err)
		assert.Equal(t, `line 1: type "hello": the program's input queue is full and did not drain before the run ended: context deadline exceeded`, err.Error())
		assert.Equal(t, []string{"failure"}, sink.calls)
	})
}

// The status is reported only when the child has exited at the time of the
// failure. A wait that times out on a running child reports none, even though
// the runner kills the child afterwards.
func TestRunFailureWhileRunningReportsNoStatus(t *testing.T) {
	term := newFakeTerm(t, 20, 5)
	var sink captureSink

	err := runTape(t, term, &sink, Options{}, "wait \"never\" --timeout 50ms\n")
	require.Error(t, err)
	assert.Equal(t, []string{"failure"}, sink.calls)
	assert.Empty(t, sink.exits)
}

// The harness kills a program when the run's context ends, and the status then
// describes that kill, not the program. The failure must not publish it.
func TestRunFailureDoesNotPublishHarnessKill(t *testing.T) {
	term := newFakeTerm(t, 20, 5)
	term.exit(termemu.ExitStatus{Signal: os.Kill, Killed: true})
	var out, errOut bytes.Buffer
	sink := NewTextSink(&out, &errOut)

	err := runTape(t, term, sink, Options{}, "wait \"never\" --timeout 1s\n")
	require.Error(t, err)
	assert.Empty(t, out.String(), "the kill the harness sent is not the program's exit")
	assert.Contains(t, errOut.String(), "--- ptytest FAILED: line 1: wait \"never\" --timeout 1s: timed out after 1s ---\n")
}

// expect-exit must not read a harness kill as the program's exit code.
func TestRunExpectExitRejectsHarnessKill(t *testing.T) {
	term := newFakeTerm(t, 20, 5)
	term.exit(termemu.ExitStatus{Signal: os.Kill, Killed: true})
	var sink captureSink

	err := runTape(t, term, &sink, Options{}, "expect-exit 0\n")
	require.Error(t, err)
	assert.Equal(t, "line 1: expect-exit 0: the program was killed by the harness, not by its own exit", err.Error())
	assert.Equal(t, []string{"failure"}, sink.calls)
}

// A read error from the terminal is a failure. Reporting it as the truncation
// note would blame the output for arriving late, and hide the cause.
func TestRunDrainReadErrorFailsRun(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := newFakeTerm(t, 20, 5)
		term.exit(termemu.ExitStatus{Code: 0})
		term.drainErr = errors.New("read from terminal failed: input/output error")
		var sink captureSink

		err := runTape(t, term, &sink, Options{}, "expect-exit 0\n")
		require.Error(t, err)
		assert.Equal(t, "line 1: expect-exit 0: read from terminal failed: input/output error", err.Error())
		assert.Equal(t, []string{"exit", "failure"}, sink.calls, "the status is sent once, before the failure")
		assert.Empty(t, sink.notes)
	})
}

func TestRunExpectExitMismatchReportsStatusFirst(t *testing.T) {
	term := newFakeTerm(t, 20, 5)
	term.exit(termemu.ExitStatus{Code: 1})
	var sink captureSink

	err := runTape(t, term, &sink, Options{}, "expect-exit 0\n")
	require.Error(t, err)
	assert.Equal(t, "line 1: expect-exit 0: expected exit code 0, got exit code: 1", err.Error())
	assert.Equal(t, []string{"exit", "failure"}, sink.calls)
	assert.Equal(t, termemu.ExitStatus{Code: 1}, sink.exits[0])
}

func TestRunExpectSignalMismatch(t *testing.T) {
	term := newFakeTerm(t, 20, 5)
	term.dieOn = syscall.SIGINT
	require.NoError(t, term.Signal(syscall.SIGINT))
	var sink captureSink

	err := runTape(t, term, &sink, Options{}, "expect-signal KILL\n")
	require.Error(t, err)
	assert.Equal(t, "line 1: expect-signal KILL: expected exit signal KILL, got exit signal: SIGINT", err.Error())
}

func TestRunSignalAndResizeReachTerminal(t *testing.T) {
	term := newFakeTerm(t, 20, 5)
	term.dieOn = syscall.SIGINT
	var sink captureSink

	err := runTape(t, term, &sink, Options{}, "resize 60 20\nsignal INT\nexpect-signal INT\n")
	require.NoError(t, err)
	assert.Equal(t, [][2]int{{60, 20}}, term.resizes)
	assert.Equal(t, []os.Signal{syscall.SIGINT}, term.sentSignals())
}

func TestRunImplicitWaitExitReportsStatus(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := newFakeTerm(t, 20, 5)
		go func() {
			time.Sleep(20 * time.Millisecond)
			term.exit(termemu.ExitStatus{Code: 0})
		}()
		var sink captureSink

		err := runTape(t, term, &sink, Options{}, "type \"x\"\n")
		require.NoError(t, err)
		assert.Equal(t, []string{"exit"}, sink.calls)
	})
}

func TestRunImplicitWaitExitKillsHungProgram(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := newFakeTerm(t, 20, 5)
		term.dieOn = os.Kill
		term.dieLag = 30 * time.Millisecond
		term.dieTail = "\r\nflushed"
		term.emit("hung")
		var sink captureSink
		opts := Options{ExitTimeout: 50 * time.Millisecond, RawTail: func() []byte { return []byte("tail") }}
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
		assert.Equal(t, []os.Signal{os.Kill}, term.sentSignals())
	})
}

// A program that ignores KILL must not hold the run open: the teardown gives up
// on the output after teardownWait and the failure is still reported.
func TestRunTeardownIsBounded(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := newFakeTerm(t, 20, 5)
		var sink captureSink
		start := time.Now()

		err := runTape(t, term, &sink, Options{ExitTimeout: 50 * time.Millisecond}, "type \"x\"\n")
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
		term := newFakeTerm(t, 20, 5)
		term.rawErr = errors.New("writing raw log: no space left on device")
		var sink captureSink

		err := runTape(t, term, &sink, Options{ExitTimeout: 50 * time.Millisecond}, "type \"x\"\n")
		require.Error(t, err)
		assert.ErrorContains(t, err, "writing raw log: no space left on device")
	})
}

// The same error must survive the other early return of teardown: the program
// exits on KILL, but its output does not drain within teardownWait.
func TestRunTeardownKeepsRawLogErrorWhenDrainBoundEnds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := newFakeTerm(t, 20, 5)
		term.dieOn = os.Kill
		term.drainFor = time.Hour
		term.rawErr = errors.New("writing raw log: no space left on device")
		var sink captureSink

		err := runTape(t, term, &sink, Options{ExitTimeout: 50 * time.Millisecond}, "type \"x\"\n")
		require.Error(t, err)
		assert.ErrorContains(t, err, "writing raw log: no space left on device")
	})
}

func TestRunCanceledContextRunsNoCommand(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := newFakeTerm(t, 20, 5)
		term.exit(termemu.ExitStatus{Code: 0})
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		var sink captureSink

		err := runCtx(ctx, term, &sink, Options{}, "type \"hello\"\nsnapshot --now\nexpect-exit 0\n")
		require.ErrorIs(t, err, context.Canceled)
		assert.Equal(t, `line 1: type "hello": context canceled`, err.Error())
		assert.Empty(t, term.written(), "no input is written after cancellation")
		assert.Empty(t, sink.frames)
		// The child had already exited, so the failure reports its status first.
		assert.Equal(t, []string{"exit", "failure"}, sink.calls)
	})
}

func TestRunCanceledContextStopsRepeatedWrites(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := newFakeTerm(t, 20, 5)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		term.onWrite = cancel
		var sink captureSink

		err := runCtx(ctx, term, &sink, Options{}, "key Down 3\n")
		require.ErrorIs(t, err, context.Canceled)
		assert.Len(t, term.written(), 1, "the repeat stops at the next key")
	})
}

// When the run's context expires mid-command the program is killed and its
// output drained, so the failure shows the final screen.
func TestRunContextExpiryKillsAndReports(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := newFakeTerm(t, 20, 5)
		term.dieOn = os.Kill
		term.dieLag = 30 * time.Millisecond
		term.dieTail = "\r\nflushed"
		term.emit("working")
		ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
		defer cancel()
		var sink captureSink

		err := runCtx(ctx, term, &sink, Options{}, "wait \"never\"\n")
		require.ErrorIs(t, err, context.DeadlineExceeded)
		assert.Equal(t, `line 1: wait "never": context deadline exceeded`, err.Error())
		assert.Equal(t, []string{"failure"}, sink.calls)
		assert.Equal(t, []os.Signal{os.Kill}, term.sentSignals())
		assert.Equal(t, "working", sink.failScreen.Text())
	})
}

func TestRunSinkErrorStopsRun(t *testing.T) {
	term := newFakeTerm(t, 20, 5)
	term.exit(termemu.ExitStatus{Code: 0})
	boom := errors.New("sink broke")
	sink := captureSink{snapErr: boom}

	err := runTape(t, term, &sink, Options{SettleWindow: 10 * time.Millisecond}, "snapshot a\nsnapshot b\nexpect-exit 0\n")
	assert.ErrorIs(t, err, boom)
	assert.Equal(t, []string{"snapshot a"}, sink.calls, "no further output after the sink fails, and no Failure call")
}

func TestOptionsDefaults(t *testing.T) {
	got := Options{}.withDefaults()
	assert.Equal(t, Options{
		WaitTimeout:    10 * time.Second,
		SettleWindow:   300 * time.Millisecond,
		SettleMax:      5 * time.Second,
		ExitTimeout:    10 * time.Second,
		FrameGap:       20 * time.Millisecond,
		NoFrameTimeout: 2 * time.Second,
	}, got)
}

// screenVariants are the two paths a Screen can take: a plain one, which holds
// back only its last grapheme, and one with a text filter, which holds back the
// whole trailing run. Frame boundaries must behave the same on both.
var screenVariants = []struct {
	name string
	opts []termemu.ScreenOption
}{
	{"unfiltered", nil},
	{"filtered", []termemu.ScreenOption{termemu.WithTextFilter(func(s string) string { return s })}},
}

// redrawEvery writes text(i) every period, starting at the first period, until
// stop is closed. Nothing flushes the screen, so each write leaves its trailing
// text held. A program that writes this often never gives the runner an idle gap,
// so there is no frame to judge.
func redrawEvery(term *fakeTerm, period time.Duration, stop <-chan struct{}, text func(i int) string) {
	go func() {
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			case <-time.After(period):
			}
			_, _ = term.screen.Write([]byte(text(i)))
		}
	}()
}

// redrawFlushedEvery writes text at first and then every period, until stop is
// closed. Each write is flushed 20ms later, as ptyterm flushes an idle run. The
// frame is then quiet for 30ms before the next write, which is long enough for a
// boundary.
func redrawFlushedEvery(term *fakeTerm, first, period time.Duration, stop <-chan struct{}, text string) {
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
	for _, v := range screenVariants {
		t.Run(v.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				term := newFakeTermWith(t, 20, 5, v.opts...)
				stop := make(chan struct{})
				t.Cleanup(func() { close(stop) })
				redrawEvery(term, 10*time.Millisecond, stop, func(int) string { return "\rREADY" })
				var sink captureSink
				start := time.Now()

				err := runTape(t, term, &sink, Options{}, "wait \"READY\"\n")
				require.Error(t, err)
				assert.Equal(t, "line 1: wait \"READY\": "+noFrameMessage, err.Error())
				assert.Equal(t, []string{"failure"}, sink.calls)
				assert.GreaterOrEqual(t, time.Since(start), 2*time.Second)
				assert.Less(t, time.Since(start), 2100*time.Millisecond)
			})
		})
	}
}

// settle has the same limit on identical redraws: with no boundary there is no
// quiet frame to judge, so it fails after NoFrameTimeout, not at the 5s maximum.
func TestRunSettleFailsWithNoFrameOnIdenticalRedrawsEndingInText(t *testing.T) {
	for _, v := range screenVariants {
		t.Run(v.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				term := newFakeTermWith(t, 20, 5, v.opts...)
				stop := make(chan struct{})
				t.Cleanup(func() { close(stop) })
				redrawEvery(term, 10*time.Millisecond, stop, func(int) string { return "\rREADY" })
				var sink captureSink
				start := time.Now()

				err := runTape(t, term, &sink, Options{}, "settle\n")
				require.Error(t, err)
				assert.Equal(t, "line 1: settle: "+noFrameMessage, err.Error())
				assert.GreaterOrEqual(t, time.Since(start), 2*time.Second)
				assert.Less(t, time.Since(start), 2100*time.Millisecond)
			})
		})
	}
}

// Identical redraws spaced more than FrameGap apart leave a boundary after each
// flush, so the first one that shows READY is the one the wait matches. The first
// write is at 5ms and its flush at 25ms, so the boundary is at 45ms.
func TestRunWaitReturnsOnIdenticalRedrawsSlowerThanGap(t *testing.T) {
	for _, v := range screenVariants {
		t.Run(v.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				term := newFakeTermWith(t, 20, 5, v.opts...)
				stop := make(chan struct{})
				t.Cleanup(func() { close(stop) })
				redrawFlushedEvery(term, 5*time.Millisecond, 50*time.Millisecond, stop, "\rREADY")
				time.AfterFunc(200*time.Millisecond, func() { term.exit(termemu.ExitStatus{Code: 0}) })
				var sink captureSink
				start := time.Now()

				err := runTape(t, term, &sink, Options{}, "wait \"READY\"\nsnapshot --now\nexpect-exit 0\n")
				require.NoError(t, err)
				require.Len(t, sink.frames, 1)
				assert.Equal(t, "READY", sink.frames[0].Snapshot.Text())
				assert.Equal(t, 45*time.Millisecond, sink.frameAt[0].Sub(start))
			})
		})
	}
}

// The same redraws settle at the gap path too. Each boundary repeats the frame, so
// the window is not restarted. The writes are at 5, 55 and 105ms, and the quiet
// timer ends the 100ms window at 100ms, between the boundary at 95ms and the next
// write.
func TestRunSettleSettlesOnIdenticalRedrawsSlowerThanGap(t *testing.T) {
	for _, v := range screenVariants {
		t.Run(v.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				term := newFakeTermWith(t, 20, 5, v.opts...)
				term.emit("READY")
				stop := make(chan struct{})
				t.Cleanup(func() { close(stop) })
				redrawFlushedEvery(term, 5*time.Millisecond, 50*time.Millisecond, stop, "\rREADY")
				time.AfterFunc(time.Second, func() { term.exit(termemu.ExitStatus{Code: 0}) })
				var sink captureSink
				start := time.Now()

				err := runTape(t, term, &sink, Options{}, "settle 100ms --max 2s\nsnapshot --now\nexpect-exit 0\n")
				require.NoError(t, err)
				require.Len(t, sink.frames, 1)
				assert.Equal(t, "READY", sink.frames[0].Snapshot.Text())
				assert.Equal(t, 100*time.Millisecond, sink.frameAt[0].Sub(start))
			})
		})
	}
}

// digitRuns is the replacement the growing-value tests apply: every run of digits
// is one placeholder, however long the run is so far.
var digitRuns = regexp.MustCompile(`[0-9]+`)

func digitRunFilter() termemu.ScreenOption {
	return termemu.WithTextFilter(func(s string) string { return digitRuns.ReplaceAllString(s, "[N]") })
}

// A number written one digit at a time, 4ms apart, is one placeholder at every
// prefix. No frame is quiet while the digits keep coming, so a wait for "[N][N]"
// must not match a frame the runner made by committing the run as it grew. It
// fails with the no-frame error instead.
func TestRunWaitDoesNotMatchPrefixOfGrowingReplacement(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := newFakeTermWith(t, 40, 5, digitRunFilter())
		stop := make(chan struct{})
		t.Cleanup(func() { close(stop) })
		go func() {
			for {
				select {
				case <-stop:
					return
				case <-time.After(4 * time.Millisecond):
				}
				_, _ = term.screen.Write([]byte("1"))
			}
		}()
		var sink captureSink
		start := time.Now()

		err := runTape(t, term, &sink, Options{}, "wait \"[N][N]\"\n")
		require.Error(t, err)
		assert.Equal(t, "line 1: wait \"[N][N]\": "+noFrameMessage, err.Error())
		assert.GreaterOrEqual(t, time.Since(start), 2*time.Second)
	})
}

// Once the digits stop and the line ends, the same number is one placeholder in
// the frame the wait matches. DONE is held until the line end that follows it.
func TestRunWaitOnGrowingReplacementEndsWithOnePlaceholder(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := newFakeTermWith(t, 40, 5, digitRunFilter())
		go func() {
			for range 48 {
				time.Sleep(4 * time.Millisecond)
				_, _ = term.screen.Write([]byte("1"))
			}
			_, _ = term.screen.Write([]byte("\r\nDONE\r\n"))
			time.Sleep(100 * time.Millisecond)
			term.exit(termemu.ExitStatus{Code: 0})
		}()
		var sink captureSink

		err := runTape(t, term, &sink, Options{}, "wait \"DONE\"\nsnapshot --now\nexpect-exit 0\n")
		require.NoError(t, err)
		require.Len(t, sink.frames, 1)
		assert.Equal(t, "[N]\nDONE", sink.frames[0].Snapshot.Text())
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
	for _, v := range screenVariants {
		t.Run(v.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				term := newFakeTermWith(t, 20, 5, v.opts...)
				stop := make(chan struct{})
				t.Cleanup(func() { close(stop) })
				redrawEvery(term, 10*time.Millisecond, stop, func(i int) string { return "\rREADY " + strconv.Itoa(i) })
				var sink captureSink
				start := time.Now()

				err := runTape(t, term, &sink, Options{}, "wait \"READY\"\n")
				require.Error(t, err)
				assert.Equal(t, "line 1: wait \"READY\": "+noFrameMessage, err.Error())
				assert.Equal(t, []string{"failure"}, sink.calls)
				assert.GreaterOrEqual(t, time.Since(start), 2*time.Second)
				assert.Less(t, time.Since(start), 2100*time.Millisecond)
			})
		})
	}
}

// settle has the same limit: a screen that never has a boundary fails with the
// no-frame message after NoFrameTimeout, well before the 5s settle maximum.
func TestRunSettleFailsWithNoFrameBoundaryWhenChanging(t *testing.T) {
	for _, v := range screenVariants {
		t.Run(v.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				term := newFakeTermWith(t, 20, 5, v.opts...)
				stop := make(chan struct{})
				t.Cleanup(func() { close(stop) })
				redrawEvery(term, 10*time.Millisecond, stop, func(i int) string { return "\rREADY " + strconv.Itoa(i) })
				var sink captureSink
				start := time.Now()

				err := runTape(t, term, &sink, Options{}, "settle\n")
				require.Error(t, err)
				assert.Equal(t, "line 1: settle: "+noFrameMessage, err.Error())
				assert.Less(t, time.Since(start), 2100*time.Millisecond)
			})
		})
	}
}

// snapshot --now takes the frame as it is, so it must flush the trailing run
// first: a screen that is still redrawing shows the text the program last wrote,
// not the text before its last idle gap.
func TestRunSnapshotNowFlushesTrailingRunDuringChangingRedraws(t *testing.T) {
	for _, v := range screenVariants {
		t.Run(v.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				term := newFakeTermWith(t, 20, 5, v.opts...)
				stop := make(chan struct{})
				t.Cleanup(func() { close(stop) })
				redrawEvery(term, 10*time.Millisecond, stop, func(i int) string { return "\rREADY " + strconv.Itoa(i) })
				time.AfterFunc(200*time.Millisecond, func() { term.exit(termemu.ExitStatus{Code: 0}) })
				var sink captureSink

				// The write at 100ms is the ninth, "READY 9"; the one at 110ms is still to come.
				err := runTape(t, term, &sink, Options{}, "sleep 105ms\nsnapshot --now\nexpect-exit 0\n")
				require.NoError(t, err)
				require.Len(t, sink.frames, 1)
				assert.Equal(t, "READY 9", sink.frames[0].Snapshot.Text())
			})
		})
	}
}

// The text is on screen when the wait begins, but the program redraws the frame
// at 5ms and again at 10ms, and the text is back in the frame that follows. The
// first frame the wait looks at is not a boundary: it has changed within the last
// FrameGap, so the text it shows does not match yet. The wait returns on the
// boundary at 30ms, one gap after the last change, not on the first frame at 20ms.
func TestRunWaitEvaluatesOnlyBoundaryFramesIncludingTheFirst(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := newFakeTerm(t, 20, 5)
		term.emit("READY")
		go func() {
			time.Sleep(5 * time.Millisecond)
			term.emit("\x1b[2J\x1b[HBUSY")
			time.Sleep(5 * time.Millisecond)
			term.emit("\x1b[2J\x1b[HREADY")
			time.Sleep(20 * time.Millisecond)
			term.exit(termemu.ExitStatus{Code: 0})
		}()
		var sink captureSink
		start := time.Now()

		err := runTape(t, term, &sink, Options{}, "wait \"READY\"\nsnapshot --now\nexpect-exit 0\n")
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
		term := newFakeTerm(t, 20, 5)
		term.emit("BEFORE")
		term.drainFor = time.Second
		term.exit(termemu.ExitStatus{Code: 7})
		time.AfterFunc(600*time.Millisecond, func() { term.emit("\r\nARRIVED") })
		var out, errOut bytes.Buffer
		sink := NewTextSink(&out, &errOut)

		err := runTape(t, term, sink, Options{}, "expect-exit 0\n")
		require.Error(t, err)
		assert.Equal(t, "line 1: expect-exit 0: expected exit code 0, got exit code: 7", err.Error())
		assert.Equal(t, "exit code: 7\n", out.String())
		assert.Contains(t, errOut.String(), "--- screen at failure ---\nBEFORE\n--- end screen at failure ---\n")
		assert.NotContains(t, errOut.String(), "ARRIVED")
		assert.Contains(t, term.screen.Snapshot().Text(), "ARRIVED", "the late output still reaches the screen after the drain")
	})
}

// The same for expect-signal: a program that died of INT, checked for KILL.
func TestRunExpectSignalMismatchFailureOmitsLaterOutput(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := newFakeTerm(t, 20, 5)
		term.emit("BEFORE")
		term.drainFor = time.Second
		term.exit(termemu.ExitStatus{Signal: syscall.SIGINT})
		time.AfterFunc(600*time.Millisecond, func() { term.emit("\r\nARRIVED") })
		var sink captureSink

		err := runTape(t, term, &sink, Options{}, "expect-signal KILL\n")
		require.Error(t, err)
		assert.Equal(t, []string{"exit", "failure"}, sink.calls)
		assert.Equal(t, "BEFORE", sink.failScreen.Text())
		assert.Contains(t, term.screen.Snapshot().Text(), "ARRIVED")
	})
}

// The raw tail is read at the failure, before the drain. A drain that then finds
// the output cut off must still tell the sink, so the note does not depend on
// the tail carrying the marker.
func TestRunFailureReportsTruncationFoundByDrain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := newFakeTerm(t, 20, 5)
		term.exit(termemu.ExitStatus{Code: 0})
		term.drainFor = time.Second
		term.truncate = true
		var sink captureSink
		opts := Options{RawTail: func() []byte { return []byte("BEFORE\r\n") }}

		err := runTape(t, term, &sink, opts, "wait \"never\" --timeout 1s\n")
		require.Error(t, err)
		assert.Equal(t, []byte("BEFORE\r\n"), sink.failTail)
		assert.True(t, sink.failCut, "the drain after the exit found the output cut off")
	})
}

func TestRunFailureWithoutTruncationReportsNone(t *testing.T) {
	term := newFakeTerm(t, 20, 5)
	var sink captureSink

	err := runTape(t, term, &sink, Options{}, "wait \"never\" --timeout 50ms\n")
	require.Error(t, err)
	assert.False(t, sink.failCut)
}

// A flush can commit text at the instant the gap timer fires, and the gap then
// fires before the flush's change notification arrives. The frame the observer
// reads at the gap differs from the one it last observed, so the gap must not
// accept it: the change is not quiet yet. Here the flush comes at 19ms and the
// gap at 20ms reads it, which starts a fresh gap ending at 40ms. The notification
// at 25ms reports that same change, so it does not restart the gap, and the
// boundary is at 40ms.
func TestFrameObserverDoesNotAcceptUnnotifiedFlushAtGap(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		src := newFrameSource("read", true)
		changed := make(chan struct{}, 1)
		w := withProgress(frameWatch{observe: src.observe, changed: changed, gap: 20 * time.Millisecond})
		obs := newFrameObserver(w)
		defer obs.stop()
		changed <- struct{}{}
		start := time.Now()

		go func() {
			time.Sleep(19 * time.Millisecond)
			src.set("ready", false)
			time.Sleep(6 * time.Millisecond)
			changed <- struct{}{}
		}()
		got, err := obs.next(t.Context(), nil)
		require.NoError(t, err)
		assert.Equal(t, "ready", got.Text())
		assert.Equal(t, 40*time.Millisecond, time.Since(start))
	})
}

// The program writes READY with an X in the last column, which the screen holds
// as a trailing run. The idle flush commits it 20ms later, and 10ms after that the
// program overwrites the X and erases the row. The flush leaves the cells as they
// were, so its change must not let the wait accept the frame it made: no boundary
// shows READY, and the wait times out.
func TestRunWaitNeverAcceptsFrameThatAnErasureFollows(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := newFakeTerm(t, 40, 5)
		go func() {
			_, _ = term.screen.Write([]byte("READY\x1b[1;40HX\x1b[1;40HX"))
			time.Sleep(20 * time.Millisecond)
			term.screen.Flush()
			time.Sleep(10 * time.Millisecond)
			_, _ = term.screen.Write([]byte("\x1b[1;40HX\x1b[1;1H\x1b[2K"))
		}()
		var sink captureSink

		err := runTape(t, term, &sink, Options{}, "wait \"READY\" --timeout 300ms\n")
		require.Error(t, err)
		assert.Equal(t, "line 1: wait \"READY\" --timeout 300ms: timed out after 300ms", err.Error())
	})
}

// A flush that redraws the cells the screen already shows is still a change: its
// generation advances, so the gap after it restarts. The wait's first boundary is
// one gap after the flush, at 30ms, not at the 20ms gap that followed the write.
func TestRunIdenticalFlushRestartsGap(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := newFakeTerm(t, 40, 5)
		_, _ = term.screen.Write([]byte("\x1b[1;40HX\x1b[1;40HX"))
		time.AfterFunc(10*time.Millisecond, term.screen.Flush)
		time.AfterFunc(100*time.Millisecond, func() { term.exit(termemu.ExitStatus{Code: 0}) })
		var sink captureSink
		start := time.Now()

		err := runTape(t, term, &sink, Options{}, "wait \"X\"\nsnapshot --now\nexpect-exit 0\n")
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
		term := newFakeTerm(t, 20, 5)
		stop := make(chan struct{})
		t.Cleanup(func() { close(stop) })
		redrawFlushedEvery(term, 0, 30*time.Millisecond, stop, "\rREADY")
		var sink captureSink
		start := time.Now()

		err := runTape(t, term, &sink, Options{}, "wait \"READY\"\n")
		require.Error(t, err)
		assert.Equal(t, "line 1: wait \"READY\": "+noFrameMessage, err.Error())
		assert.GreaterOrEqual(t, time.Since(start), 2*time.Second)
	})
}

// The flush at 19ms redraws the X the screen already shows, so its frame equals
// the one the observer saw at the write. Its notification arrives at 25ms. The
// gap at 20ms must not accept the frame, since the read that finds the flush
// starts a fresh gap, and the boundary is at 40ms. The notification at 25ms
// reports that change, so it does not move the boundary (see
// TestFrameObserverRedundantNotificationDoesNotDelayBoundary).
func TestFrameObserverDoesNotAcceptUnnotifiedIdenticalFlushAtGap(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		screen := termemu.NewScreen(40, 1)
		t.Cleanup(func() { _ = screen.Close() })
		_, _ = screen.Write([]byte("\x1b[1;40HX\x1b[1;40HX"))
		changed := make(chan struct{}, 1)
		w := withProgress(frameWatch{observe: screen.Observe, changed: changed, gap: 20 * time.Millisecond})
		obs := newFrameObserver(w)
		defer obs.stop()
		start := time.Now()

		go func() {
			time.Sleep(19 * time.Millisecond)
			screen.Flush()
			time.Sleep(6 * time.Millisecond)
			changed <- struct{}{}
		}()
		got, err := obs.next(t.Context(), nil)
		require.NoError(t, err)
		assert.Equal(t, "X", strings.TrimSpace(got.Text()))
		assert.Equal(t, 40*time.Millisecond, time.Since(start))
	})
}

// A change notification can wait for the screen lock before the observer reads
// the screen. Here the notification for "A" arrives at 1ms, but the read waits
// until 19ms, when READY (written at 18ms) is already on the screen. The gap must
// run from that read, not from the notification, so READY is not a boundary
// before 38ms, twenty milliseconds after it was written.
func TestFrameObserverGapStartsAtObservation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		screen := termemu.NewScreen(40, 2)
		t.Cleanup(func() { _ = screen.Close() })
		changed := make(chan struct{}, 1)
		reads := 0
		observe := func() (*termemu.Snapshot, bool) {
			reads++
			if reads == 2 {
				time.Sleep(18 * time.Millisecond)
			}
			return screen.Observe()
		}
		obs := newFrameObserver(withProgress(frameWatch{observe: observe, changed: changed, gap: 20 * time.Millisecond}))
		defer obs.stop()
		start := time.Now()
		time.AfterFunc(time.Millisecond, func() {
			_, _ = screen.Write([]byte("A\r"))
			changed <- struct{}{}
		})
		time.AfterFunc(18*time.Millisecond, func() { _, _ = screen.Write([]byte("READY\r")) })

		got, err := obs.next(t.Context(), nil)
		require.NoError(t, err)
		assert.Equal(t, "READY", strings.TrimSpace(got.Text()))
		assert.GreaterOrEqual(t, time.Since(start), 38*time.Millisecond)
	})
}

// The same race, with READY erased 10ms after it was written. The erasure is
// notified at 29ms, so the observer must not accept READY: the first boundary is
// GONE!, twenty milliseconds after its notification.
func TestFrameObserverNeverAcceptsFrameThatErasureFollows(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		screen := termemu.NewScreen(40, 2)
		t.Cleanup(func() { _ = screen.Close() })
		changed := make(chan struct{}, 1)
		reads := 0
		observe := func() (*termemu.Snapshot, bool) {
			reads++
			if reads == 2 {
				time.Sleep(18 * time.Millisecond)
			}
			return screen.Observe()
		}
		obs := newFrameObserver(withProgress(frameWatch{observe: observe, changed: changed, gap: 20 * time.Millisecond}))
		defer obs.stop()
		start := time.Now()
		time.AfterFunc(time.Millisecond, func() {
			_, _ = screen.Write([]byte("A\r"))
			changed <- struct{}{}
		})
		time.AfterFunc(18*time.Millisecond, func() { _, _ = screen.Write([]byte("READY\r")) })
		time.AfterFunc(28*time.Millisecond, func() { _, _ = screen.Write([]byte("GONE!\r")) })
		time.AfterFunc(29*time.Millisecond, func() { changed <- struct{}{} })

		got, err := obs.next(t.Context(), nil)
		require.NoError(t, err)
		assert.Equal(t, "GONE!", strings.TrimSpace(got.Text()))
		assert.Equal(t, 49*time.Millisecond, time.Since(start))
	})
}

// The no-frame clock runs from the first change the observer reads, even when
// no notification has announced it. The program changes every 20ms, offset from
// the observer's reads, so each gap read finds a change and no boundary is
// accepted. The clock started at the first read, at 20ms, so next fails at about
// 2s from there, on a gap read. The notification at 2115ms is sent only if the
// channel has room, since the observer may already have returned. A clock that
// started at the notification would not fail before 4s.
func TestFrameObserverNoFrameClockStartsAtFirstReadChange(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		src := newFrameSource("a", false)
		changed := make(chan struct{}, 1)
		w := withProgress(frameWatch{observe: src.observe, changed: changed, gap: 20 * time.Millisecond, noFrame: 2 * time.Second})
		obs := newFrameObserver(w)
		defer obs.stop()
		start := time.Now()
		// The program stops when the observer does, so the bubble can end.
		stop := make(chan struct{})
		defer close(stop)
		go func() {
			select {
			case <-stop:
				return
			case <-time.After(15 * time.Millisecond):
			}
			for range 105 {
				src.set("x", false)
				select {
				case <-stop:
					return
				case <-time.After(20 * time.Millisecond):
				}
			}
			src.set("last", false)
			select {
			case changed <- struct{}{}:
			default:
			}
		}()

		got, err := obs.next(t.Context(), nil)
		require.ErrorIs(t, err, errNoFrame, "got frame %v", got)
		assert.Less(t, time.Since(start), 2100*time.Millisecond)
	})
}

// The no-frame clock is checked when a gap read finds a change, not only when a
// notification arrives. The program changes every 20ms and no notification is
// sent, so every change is found by a gap read. The first such read starts the
// clock, and after 2s next must fail with errNoFrame. A check that runs only on
// notifications would never fire here and would wait for the caller's own bound.
func TestFrameObserverNoFrameClockCheckedOnGapReads(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		src := newFrameSource("a", false)
		changed := make(chan struct{}, 1)
		w := withProgress(frameWatch{observe: src.observe, changed: changed, gap: 20 * time.Millisecond, noFrame: 2 * time.Second})
		obs := newFrameObserver(w)
		defer obs.stop()
		// The program stops when the observer does, so the bubble can end.
		stop := make(chan struct{})
		defer close(stop)
		// Each change lands between two gap reads, 15ms into a 20ms gap, so every
		// read finds one and none is notified.
		go func() {
			select {
			case <-stop:
				return
			case <-time.After(15 * time.Millisecond):
			}
			for range 150 {
				src.set("x", false)
				select {
				case <-stop:
					return
				case <-time.After(20 * time.Millisecond):
				}
			}
		}()

		got, err := obs.next(t.Context(), nil)
		require.ErrorIs(t, err, errNoFrame, "got frame %v", got)
	})
}

// A notification for a change the observer already read does not restart the
// gap. "b" is notified at 0ms and its read starts the gap, which ends at 20ms. A
// second notification at 10ms carries no change, so it must not move the boundary
// to 30ms: the frame is a boundary at 20ms, a gap after the read that found it.
func TestFrameObserverRedundantNotificationDoesNotDelayBoundary(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		src := newFrameSource("a", false)
		changed := make(chan struct{}, 1)
		w := withProgress(frameWatch{observe: src.observe, changed: changed, gap: 20 * time.Millisecond})
		obs := newFrameObserver(w)
		defer obs.stop()
		start := time.Now()
		src.set("b", false)
		changed <- struct{}{}
		time.AfterFunc(10*time.Millisecond, func() { changed <- struct{}{} })

		got, err := obs.next(t.Context(), nil)
		require.NoError(t, err)
		assert.Equal(t, "b", got.Text())
		assert.Equal(t, 20*time.Millisecond, time.Since(start))
	})
}

// A run held back by printable text keeps the gap armed, so the flush that
// commits it is found by a read even when its notification is delayed. "prompt"
// is held from 0ms, and its flush at 25ms is notified only at 2.5s. Without a
// running gap the observer would wait for that notification, and the no-frame
// clock, which started at the first notification, would fail the wait with
// errNoFrame on a frame that has been stable since 40ms. Here the gap read at 40ms
// finds the flush and the frame is accepted at 60ms, before the late notification.
func TestFrameObserverHeldRunFlushFoundWithoutNotification(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		src := newFrameSource("", false)
		changed := make(chan struct{}, 1)
		w := withProgress(frameWatch{observe: src.observe, changed: changed, gap: 20 * time.Millisecond, noFrame: 2 * time.Second})
		obs := newFrameObserver(w)
		defer obs.stop()
		start := time.Now()
		src.set("prompt", true)
		changed <- struct{}{}
		time.AfterFunc(25*time.Millisecond, func() { src.set("prompt", false) })
		time.AfterFunc(2500*time.Millisecond, func() { changed <- struct{}{} })

		got, err := obs.next(t.Context(), nil)
		require.NoError(t, err)
		assert.Equal(t, "prompt", got.Text())
		assert.Equal(t, 60*time.Millisecond, time.Since(start))
	})
}

// A read that finishes after the caller's deadline does not yield a frame. The
// gap at 20ms reads the screen, which takes 30ms, so it finishes at 50ms with the
// frame unchanged and quiet. The deadline is 40ms, so the frame must not be
// accepted: a wait or settle that ends at its deadline cannot pass on a read that
// landed after it.
func TestFrameObserverDoesNotAcceptFrameReadAfterDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		src := newFrameSource("READY", false)
		changed := make(chan struct{}, 1)
		epoch := time.Now()
		observe := func() (*termemu.Snapshot, bool) {
			// Reads before 15ms are quick; the gap's read is slow.
			if time.Since(epoch) >= 15*time.Millisecond {
				time.Sleep(30 * time.Millisecond)
			}
			return src.observe()
		}
		obs := newFrameObserver(withProgress(frameWatch{observe: observe, changed: changed, gap: 20 * time.Millisecond}))
		defer obs.stop()
		ctx, cancel := context.WithTimeout(t.Context(), 40*time.Millisecond)
		defer cancel()

		got, err := obs.next(ctx, nil)
		require.ErrorIs(t, err, context.DeadlineExceeded)
		assert.Nil(t, got)
	})
}

// The predicate runs after the frame is read, so a match can end after the
// wait's deadline even though the frame was read in time. READY is read at 20ms,
// the match takes 30ms, and the timeout is 40ms, so the match ends at 50ms. The
// wait must fail there rather than report the match.
func TestRunWaitDoesNotPassWhenMatchEndsAfterDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := newFakeTerm(t, 20, 5)
		term.emit("READY")
		st := &run{r: &Runner{Term: term}, opts: Options{}.withDefaults()}
		slowMatch := func(*termemu.Snapshot) bool {
			time.Sleep(30 * time.Millisecond)
			return true
		}

		err := st.until(t.Context(), 40*time.Millisecond, false, slowMatch)
		require.EqualError(t, err, "timed out after 40ms")
	})
}

// The wait's timeout starts at entry. Reaching the screen can take time, since
// subscribing waits for the screen's lock, and that time is part of the timeout.
// Here the screen is slow to arrive, and the text is already on it, so the wait
// must still fail at its timeout rather than match after it.
func TestRunWaitTimeoutCountsTimeBeforeSubscribe(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := newFakeTerm(t, 20, 5)
		term.emit("READY")
		term.onScreen = func() { time.Sleep(50 * time.Millisecond) }
		st := &run{r: &Runner{Term: term}, opts: Options{}.withDefaults()}

		err := st.until(t.Context(), 40*time.Millisecond, false, func(s *termemu.Snapshot) bool {
			return s.Contains("READY")
		})
		require.EqualError(t, err, "timed out after 40ms")
	})
}

// settle's maximum has the same start as the wait's timeout. The screen is quiet
// and was quiet before settle began, but reaching it takes longer than the maximum,
// so settle must not report a quiet screen after its bound has passed.
func TestRunSettleMaxCountsTimeBeforeSubscribe(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := newFakeTerm(t, 20, 5)
		term.emit("READY")
		term.onScreen = func() { time.Sleep(50 * time.Millisecond) }
		st := &run{r: &Runner{Term: term}, opts: Options{}.withDefaults()}

		_, err := st.settle(t.Context(), 20*time.Millisecond, 40*time.Millisecond, false)
		require.ErrorContains(t, err, "kept changing for 40ms")
	})
}

// The settle's --max is checked the same way: the window of 20ms would have
// ended with the frame accepted at 50ms, but the read of the frame ends after the
// 40ms max, so settle reports that the screen kept changing rather than accepting
// it.
func TestAwaitQuietDoesNotAcceptFrameReadAfterMax(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		src := newFrameSource("READY", false)
		changed := make(chan struct{}, 1)
		epoch := time.Now()
		observe := func() (*termemu.Snapshot, bool) {
			if time.Since(epoch) >= 15*time.Millisecond {
				time.Sleep(30 * time.Millisecond)
			}
			return src.observe()
		}
		w := withProgress(frameWatch{observe: observe, changed: changed, gap: 20 * time.Millisecond})
		got, err := awaitQuiet(t.Context(), w, 20*time.Millisecond, time.Now().Add(40*time.Millisecond))
		require.ErrorIs(t, err, errStillChanging)
		assert.Nil(t, got)
	})
}

// The wait must not pass a frame that an erasure follows. The program writes
// READY, and the observer's read of it waits for the screen lock that the write
// holds. The erasure lands 10ms after READY, and Enter follows a pass at once, so
// a wait that passes leaves READY on screen for less than 20ms. The wait must
// time out in every attempt. This runs on real time, not synctest: a goroutine
// that sleeps while holding the screen lock deadlocks a synctest bubble, since
// the lock waiter keeps the bubble from advancing its clock.
func TestRunWaitNeverPassesWhenEnterFollowsErasedFrame(t *testing.T) {
	for attempt := range 16 {
		term := newFakeTermWith(t, 40, 2, termemu.WithTextFilter(func(s string) string {
			if s == "READY" {
				time.Sleep(45 * time.Millisecond)
			}
			return s
		}))
		acted := false
		unsub := term.screen.Subscribe(func() {
			if acted {
				return
			}
			acted = true
			_, _ = term.screen.Write([]byte("READY\r"))
			go func() {
				time.Sleep(10 * time.Millisecond)
				_, _ = term.screen.Write([]byte("GONE!\r"))
			}()
			time.Sleep(45 * time.Millisecond)
		})
		// Enter ends the program, so a wait that passed finishes the tape at once
		// instead of waiting out the exit timeout.
		term.onWrite = func() { term.exit(termemu.ExitStatus{Code: 0}) }
		time.AfterFunc(35*time.Millisecond, func() { _, _ = term.screen.Write([]byte("A\r")) })
		var sink captureSink

		err := runTape(t, term, &sink, Options{}, "wait \"READY\" --timeout 100ms\nkey Enter\n")
		unsub()
		assert.Error(t, err, "attempt %d: the wait passed with READY on screen for under 20ms", attempt)
	}
}

// A program that is silent for longer than NoFrameTimeout is not a program that
// never has a boundary. Silence produces no notifications, so the no-frame clock
// must start at the first write after it, and the wait must accept the write.
func TestRunWaitSucceedsAfterSilenceLongerThanNoFrameTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := newFakeTerm(t, 20, 5)
		go func() {
			time.Sleep(3 * time.Second)
			term.emit("READY")
			term.exit(termemu.ExitStatus{Code: 0})
		}()
		var sink captureSink

		err := runTape(t, term, &sink, Options{}, "wait \"READY\" --timeout 5s\nexpect-exit 0\n")
		require.NoError(t, err)
	})
}

// settle has the same rule: a single write after a silence longer than
// NoFrameTimeout settles, because the write is one change followed by a quiet gap.
func TestRunSettleSucceedsAfterSilenceLongerThanNoFrameTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := newFakeTerm(t, 20, 5)
		go func() {
			time.Sleep(2250 * time.Millisecond)
			term.emit("READY")
			term.exit(termemu.ExitStatus{Code: 0})
		}()
		var sink captureSink
		start := time.Now()

		err := runTape(t, term, &sink, Options{}, "settle 3s --max 6s\nsnapshot --now\nexpect-exit 0\n")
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
		term := newFakeTerm(t, 20, 5)
		term.emit("CHANGED")
		time.AfterFunc(time.Second, func() { term.exit(termemu.ExitStatus{Code: 0}) })
		var sink captureSink
		start := time.Now()

		err := runTape(t, term, &sink, Options{}, "settle 2ms --max 1s\nsnapshot --now\nexpect-exit 0\n")
		require.NoError(t, err)
		require.Len(t, sink.frames, 1)
		assert.Equal(t, "CHANGED", sink.frames[0].Snapshot.Text())
		assert.Equal(t, 20*time.Millisecond, sink.frameAt[0].Sub(start))
	})
}

// settle returns the frame it accepted, so a snapshot after it shows that frame
// and not a later reading of the screen.
func TestAwaitQuietReturnsTheFrameItAccepted(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		src := newFrameSource("a", false)
		w := withProgress(frameWatch{observe: src.observe, changed: make(chan struct{}), gap: 20 * time.Millisecond})

		got, err := awaitQuiet(t.Context(), w, 100*time.Millisecond, time.Now().Add(time.Second))
		require.NoError(t, err)
		src.set("b", false)
		assert.Equal(t, "a", got.Text())
	})
}

// One run where the exit check fails, the drain reports that the output was cut
// off, and a RawLog write error came out of the same drain. The mismatch is the
// failure; the drain's error is attached to it, and the truncation is noted.
// None of the three replaces another.
func TestRunExitMismatchKeepsMismatchWhenDrainReportsTwoProblems(t *testing.T) {
	term := newFakeTerm(t, 20, 5)
	term.exit(termemu.ExitStatus{Code: 7})
	term.truncate = true
	term.drainErr = errors.New("writing raw log: no space left on device")
	var out, errOut bytes.Buffer
	sink := NewTextSink(&out, &errOut)

	err := runTape(t, term, sink, Options{}, "expect-exit 0\n")
	require.Error(t, err)
	assert.Equal(t, "line 1: expect-exit 0: expected exit code 0, got exit code: 7\nwriting raw log: no space left on device", err.Error())
	assert.Equal(t, "exit code: 7\nnote: output truncated: the terminal stayed open after the process exited\n", out.String())
	assert.Contains(t, errOut.String(), "--- ptytest FAILED: line 1: expect-exit 0: expected exit code 0, got exit code: 7\nwriting raw log: no space left on device ---\n")
	assert.Contains(t, errOut.String(), "note: output truncated: the terminal stayed open after the process exited\n")
}

// A drain that finds a RawLog error after a clean exit fails the run, and the
// truncation it also found is still noted and reported with the failure.
func TestRunDrainRawErrorKeepsTruncation(t *testing.T) {
	term := newFakeTerm(t, 20, 5)
	term.exit(termemu.ExitStatus{Code: 0})
	term.truncate = true
	term.drainErr = errors.New("writing raw log: no space left on device")
	var sink captureSink

	err := runTape(t, term, &sink, Options{}, "expect-exit 0\n")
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
		term := newFakeTerm(t, 20, 5)
		term.dieOn = os.Kill
		term.dieLag = time.Millisecond
		term.drainErr = errors.New("writing raw log: no space left on device")
		var sink captureSink

		err := runTape(t, term, &sink, Options{ExitTimeout: 50 * time.Millisecond}, "type \"x\"\n")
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
	term := newFakeTerm(t, 20, 5)
	term.exit(termemu.ExitStatus{Code: 7})
	term.truncate = true
	term.drainErr = errors.New("writing raw log: no space left on device")
	sink := &exitFailSink{err: errors.New("write /dev/stdout: no space left on device")}

	err := runTape(t, term, sink, Options{}, "expect-exit 0\n")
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
	term := newFakeTerm(t, 20, 5)
	term.exit(termemu.ExitStatus{Code: 7})
	var errOut bytes.Buffer
	var failures captureSink
	sink := MultiSink(NewTextSink(failingWriter{errors.New("write /dev/stdout: no space left on device")}, &errOut), &failures)

	err := runTape(t, term, sink, Options{}, "expect-exit 0\n")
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
	term := newFakeTerm(t, 20, 5)
	term.exit(termemu.ExitStatus{Code: 0})
	term.truncate = true
	term.drainErr = errors.New("writing raw log: no space left on device")
	sink := &noteFailSink{err: errors.New("write /dev/stdout: connection refused")}

	err := runTape(t, term, sink, Options{}, "expect-exit 0\n")
	require.Error(t, err)
	assert.Equal(t, "line 1: expect-exit 0: writing raw log: no space left on device\nwrite /dev/stdout: connection refused", err.Error())
	assert.Equal(t, []string{"exit", "note", "failure"}, sink.calls)
	assert.True(t, sink.failCut)
}

// The same when the drain is reached through a failure after the exit: the
// timeout is the failure, the drain's error is attached to it, and the note's
// write error is reported beside both.
func TestRunFailureAfterExitKeepsDrainErrorWhenNoteFails(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := newFakeTerm(t, 20, 5)
		term.exit(termemu.ExitStatus{Code: 0})
		term.truncate = true
		term.drainErr = errors.New("writing raw log: no space left on device")
		sink := &noteFailSink{err: errors.New("write /dev/stdout: connection refused")}

		err := runTape(t, term, sink, Options{}, "wait \"never\" --timeout 1s\n")
		require.Error(t, err)
		assert.Equal(t, "line 1: wait \"never\" --timeout 1s: timed out after 1s\nwriting raw log: no space left on device\nwrite /dev/stdout: connection refused", err.Error())
		assert.Equal(t, []string{"exit", "note", "failure"}, sink.calls)
	})
}

// An exit mismatch whose drain also needs a note that cannot be written keeps all
// three: the mismatch, the drain's error and the write error.
func TestRunExitMismatchKeepsDrainErrorWhenNoteFails(t *testing.T) {
	term := newFakeTerm(t, 20, 5)
	term.exit(termemu.ExitStatus{Code: 7})
	term.truncate = true
	term.drainErr = errors.New("writing raw log: no space left on device")
	sink := &noteFailSink{err: errors.New("write /dev/stdout: connection refused")}

	err := runTape(t, term, sink, Options{}, "expect-exit 0\n")
	require.Error(t, err)
	assert.Equal(t, "line 1: expect-exit 0: expected exit code 0, got exit code: 7\nwriting raw log: no space left on device\nwrite /dev/stdout: connection refused", err.Error())
	assert.Equal(t, []string{"exit", "note", "failure"}, sink.calls)
	assert.True(t, sink.failCut)
}

// A change whose notification arrives more than a FrameGap late must not cost the
// wait its match. The first notification, at 0, starts the no-frame clock. "ready"
// is written at 19ms, and the gap at 20ms reads it as a change it has not been
// told about, so the observer must take that read as the baseline and judge the
// frame a gap later, at 40ms. The notification comes at 2.1s, past the no-frame
// timeout, so without the baseline the wait would fail with errNoFrame or return
// only when that late notification arrives.
func TestFrameObserverAcceptsStableFrameWhoseNotificationIsLate(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const gap = 20 * time.Millisecond
		src := newFrameSource("read", false)
		changed := make(chan struct{}, 1)
		obs := newFrameObserver(withProgress(frameWatch{observe: src.observe, changed: changed, gap: gap, noFrame: 2 * time.Second}))
		defer obs.stop()
		changed <- struct{}{}
		start := time.Now()

		time.AfterFunc(19*time.Millisecond, func() { src.set("ready", false) })
		time.AfterFunc(2100*time.Millisecond, func() {
			select {
			case changed <- struct{}{}:
			default:
			}
		})
		got, err := obs.next(t.Context(), nil)
		require.NoError(t, err)
		assert.Equal(t, "ready", got.Text())
		assert.LessOrEqual(t, time.Since(start), 19*time.Millisecond+2*gap)
	})
}

// A wait that times out while the program is still running fails the run, and
// the program is left alive for the caller to close. A RawLog write that already
// failed is recorded by the pump, and nothing drains it before the caller closes
// the session, so the failure must name it. The report must not kill the program
// to find it: the program keeps running until the caller decides.
func TestRunFailureWhileRunningReportsRawLogError(t *testing.T) {
	term := newFakeTerm(t, 20, 5)
	term.rawErr = errors.New("writing raw log: no space left on device")
	var sink captureSink

	err := runTape(t, term, &sink, Options{}, "wait \"never\" --timeout 50ms\n")
	require.Error(t, err)
	assert.Equal(t, "line 1: wait \"never\" --timeout 50ms: timed out after 50ms\nwriting raw log: no space left on device", err.Error())
	assert.Equal(t, []string{"failure"}, sink.calls)
	assert.Empty(t, term.sentSignals())
}

// A settle longer than the default maximum passes on a static screen: the bound
// grows with the window, so the window has room to end.
func TestRunSettleLongerThanDefaultMaxPassesOnStaticScreen(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := newFakeTerm(t, 20, 5)
		term.emit("static")
		term.exit(termemu.ExitStatus{Code: 0})
		var sink captureSink
		start := time.Now()

		err := runTape(t, term, &sink, Options{}, "settle 10s\nsnapshot --now\nexpect-exit 0\n")
		require.NoError(t, err)
		require.Len(t, sink.frames, 1)
		assert.Equal(t, 10*time.Second, time.Since(start).Truncate(time.Second))
	})
}

// A default window that the explicit maximum cannot hold is refused at the
// settle, with the window named, rather than failing as if a spinner ran.
func TestRunSettleDefaultWindowAboveExplicitMaxIsRefused(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := newFakeTerm(t, 20, 5)
		term.emit("static")
		var sink captureSink

		err := runTape(t, term, &sink, Options{}, "settle --max 100ms\n")
		require.Error(t, err)
		assert.Equal(t, "line 1: settle --max 100ms: settle window 300ms leaves no time before --max 100ms; the screen cannot stay unchanged for the whole window before its maximum wait ends", err.Error())
		assert.Equal(t, []string{"failure"}, sink.calls)
	})
}

// The bound is the explicit maximum when one is given. Without one it is the
// default or twice the window, whichever is larger, so a long window is not cut
// short by a default that it can never fit under.
func TestSettleMax(t *testing.T) {
	cases := []struct {
		name     string
		window   time.Duration
		explicit time.Duration
		def      time.Duration
		want     time.Duration
	}{
		{name: "explicit wins", window: 150 * time.Millisecond, explicit: 300 * time.Millisecond, def: 5 * time.Second, want: 300 * time.Millisecond},
		{name: "default for a short window", window: 300 * time.Millisecond, def: 5 * time.Second, want: 5 * time.Second},
		{name: "twice a long window", window: 10 * time.Second, def: 5 * time.Second, want: 20 * time.Second},
		{name: "window at the default", window: 2500 * time.Millisecond, def: 5 * time.Second, want: 5 * time.Second},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, settleMax(tc.window, tc.explicit, tc.def))
		})
	}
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
		term := newFakeTerm(t, 20, 5)
		term.dieOn = os.Kill
		term.dieLag = 10 * time.Millisecond
		term.emit("running")
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		boom := errors.New("stdout is closed")
		sink := &cancelingSink{cancel: cancel, err: boom}

		err := runCtx(ctx, term, sink, Options{}, "snapshot --now\nexpect-exit 0\n")
		require.ErrorIs(t, err, boom)
		assert.Equal(t, []os.Signal{os.Kill}, term.sentSignals())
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
	term := newFakeTerm(t, 20, 5)
	boom := errors.New("stderr is full")
	sink := &failureFailSink{err: boom}

	err := runTape(t, term, sink, Options{}, "wait \"never\" --timeout 50ms\n")
	require.ErrorIs(t, err, boom)
	le, ok := errors.AsType[*LineError](err)
	require.True(t, ok, "error chain has no LineError: %v", err)
	assert.Equal(t, 1, le.Line)
	assert.EqualError(t, le.Err, "timed out after 50ms")
}

// An exit line that cannot be written stops the run as a Sink error, and the
// failure is not reported to the Sink a second time.
func TestRunExitWriteErrorStopsRunWithoutFailureReport(t *testing.T) {
	term := newFakeTerm(t, 20, 5)
	term.exit(termemu.ExitStatus{Code: 0})
	boom := errors.New("stdout is closed")
	sink := &exitFailSink{err: boom}

	err := runTape(t, term, sink, Options{}, "expect-exit 0\n")
	require.ErrorIs(t, err, boom)
	assert.Empty(t, sink.failures)
}

// Without RawTail a failure report still has the screen, and its tail is nil
// rather than a read of some other source.
func TestRunFailureWithoutRawTailReportsNilTail(t *testing.T) {
	term := newFakeTerm(t, 20, 5)
	term.emit("shown")
	var sink captureSink

	err := runTape(t, term, &sink, Options{}, "wait \"never\" --timeout 50ms\n")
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
		term := newFakeTerm(t, 20, 1)
		go func() {
			for range 5 {
				term.emit("x\r\n")
				time.Sleep(50 * time.Millisecond)
			}
			term.exit(termemu.ExitStatus{Code: 0})
		}()
		var sink captureSink

		err := runTape(t, term, &sink, Options{SettleWindow: 150 * time.Millisecond}, "snapshot --all\nexpect-exit 0\n")
		require.NoError(t, err)
		require.Len(t, sink.frames, 1)
		assert.Len(t, sink.frames[0].Snapshot.Scrollback, 5, "the snapshot must come after the last scrolled line")
	})
}

// withProgress fills in progress from observe for a watch built without a
// Screen. A fake source has no lock to read the generation under, so the frame
// read stands in for it. The production watch uses Screen.Progress.
func withProgress(w frameWatch) frameWatch {
	if w.progress == nil {
		w.progress = func() (uint64, bool) {
			snap, pending := w.observe()
			return snap.Generation, pending
		}
	}
	return w
}
