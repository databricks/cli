package tape

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"time"

	"github.com/databricks/cli/libs/termemu"
)

// Terminal is the program under test, as the runner sees it. ptyterm.Session
// implements it; tests use a fake.
type Terminal interface {
	// WriteContext sends typed input. It returns early with ctx's error if the
	// program does not take the input before ctx ends.
	WriteContext(ctx context.Context, p []byte) (int, error)
	Resize(cols, rows int) error
	Signal(sig os.Signal) error
	// Kill stops the program as a teardown does. The status it leaves is marked
	// Killed, which Signal(os.Kill) does not do, since that is the caller's signal.
	Kill() error
	// Screen returns the screen the program's output is fed to.
	Screen() *termemu.Screen
	// Wait blocks until the program has exited, or until ctx is done. It does
	// not wait for output.
	Wait(ctx context.Context) (termemu.ExitStatus, error)
	// Exited reports the program's status if it has already been reaped. It
	// does not block. A failure report uses it, so a run that fails after the
	// program exited still shows how the program ended. A reap that gave no
	// status reports ok false with the wait's error.
	Exited() (status termemu.ExitStatus, ok bool, err error)
	// Drain blocks until the program's output has ended, or until ctx is done.
	// It returns termemu.ErrOutputTruncated if the output was cut off after the
	// exit. The Screen does not change once Drain has returned.
	Drain(ctx context.Context) error
	// RawLogError returns the first error the program's raw log has failed with
	// so far, without waiting for the output. A failure report uses it for a
	// program still running, since Drain waits for output that has not ended.
	RawLogError() error
}

// Options tunes a run. A zero duration selects the default shown on the field.
type Options struct {
	// WaitTimeout bounds wait, wait-not and wait-regex. Default 10s.
	WaitTimeout time.Duration
	// SettleWindow is how long the screen must stay unchanged for settle and
	// snapshot. It must exceed the interval between the frames of any animation
	// the program draws, or a settle can return between two frames. Default 300ms.
	SettleWindow time.Duration
	// SettleMax bounds how long a settle may wait for a quiet screen. Default 5s,
	// or twice SettleWindow when that is longer, so a long window can end.
	SettleMax time.Duration
	// ExitTimeout bounds wait-exit, expect-exit and the implicit wait at the end
	// of a tape. Default 10s.
	ExitTimeout time.Duration
	// FrameGap is how long the screen must stay unchanged before its frame is a
	// boundary, which is what wait and settle judge. A program draws a frame in
	// several writes, so a frame read before the gap can be half drawn. The gap
	// must stay below the spinner period, or a wait would sit out a spinner
	// frame. Default 20ms.
	FrameGap time.Duration
	// NoFrameTimeout is how long a wait or settle may run without a frame
	// boundary while the program keeps writing. Then it fails with a message
	// that names the cause, rather than waiting out its own timeout. Default 2s.
	NoFrameTimeout time.Duration
	// RawTail returns the last bytes the program wrote, for failure reports. It
	// may be nil. It is an option rather than a Terminal method, which keeps the
	// interface minimal: only failure reports use the bytes.
	RawTail func() []byte
}

func (o Options) withDefaults() Options {
	o.WaitTimeout = orDefault(o.WaitTimeout, 10*time.Second)
	o.SettleWindow = orDefault(o.SettleWindow, 300*time.Millisecond)
	o.SettleMax = orDefault(o.SettleMax, 5*time.Second)
	o.ExitTimeout = orDefault(o.ExitTimeout, 10*time.Second)
	o.FrameGap = orDefault(o.FrameGap, 20*time.Millisecond)
	o.NoFrameTimeout = orDefault(o.NoFrameTimeout, 2*time.Second)
	return o
}

// teardownWait bounds how long a killed program's output is drained before the
// failure is reported. It keeps a program that ignores KILL, or a grandchild
// holding the terminal, from holding the run open.
const teardownWait = 2 * time.Second

// Runner drives a Terminal through a Tape and reports to a Sink.
type Runner struct {
	// Term is the program to drive.
	Term Terminal
	// Sink receives the snapshots, the exit status and any failure.
	Sink Sink
	Opts Options
}

// Run executes the tape. It returns a *LineError for the first command that
// fails, after reporting the failure to the Sink, or the error from the Sink
// that stopped the run. When a Sink also fails while a command's failure is
// reported, the error joins the *LineError with the Sink's. A run whose context
// ends stops before its next command, and kills the program so the report shows
// its final screen.
//
// The exit status reaches the Sink at an exit command, at the implicit wait at
// the end of the tape, or in a failure report when the program had already
// exited. A program still running when the run fails gets no status.
func (r *Runner) Run(ctx context.Context, t *Tape) error {
	st := &run{r: r, opts: r.Opts.withDefaults()}
	for _, o := range t.ops {
		if err := st.exec(ctx, o); err != nil {
			return st.report(ctx, o.source(), err)
		}
		// A capture ends the steps it is shown with; the capture line is not one of them.
		switch o.(type) {
		case *snapshotOp:
		default:
			st.steps = append(st.steps, o.source().raw)
		}
	}
	if st.exited {
		return nil
	}
	// The implicit wait has no line of its own, so its base keeps line 0.
	end := &waitExitOp{}
	end.raw = "wait-exit"
	if err := st.exec(ctx, end); err != nil {
		return st.report(ctx, end.base, err)
	}
	return nil
}

// run is the state of one Run call.
type run struct {
	r      *Runner
	opts   Options
	steps  []string // raw lines since the last snapshot
	exited bool
	// failed is the screen and tail of the failure, read once, before anything
	// that drains the output. See failureView.
	failed *failureView
	// truncated is set once a drain reports that the output was cut off after
	// the exit, so the failure report can say so.
	truncated bool
}

// failureView is what a failure report shows of the program: the screen and the
// raw tail at the moment of failure.
type failureView struct {
	screen *termemu.Snapshot
	tail   []byte
}

// view returns the failure view, reading the screen and tail the first time it
// is asked for. Every path that can fail reads it before its drain, so output
// that arrives later is not shown as part of the failure.
func (st *run) view() *failureView {
	if st.failed == nil {
		st.failed = &failureView{screen: st.r.Term.Screen().Snapshot()}
		if st.opts.RawTail != nil {
			st.failed.tail = st.opts.RawTail()
		}
	}
	return st.failed
}

// sinkErr marks an error returned by the Sink, which stops the run without a
// second Failure call.
type sinkErr struct {
	err error
}

func (e sinkErr) Error() string { return e.err.Error() }

func (st *run) exec(ctx context.Context, o op) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	switch o := o.(type) {
	case *writeOp:
		return st.write(ctx, o)
	case *waitOp:
		timeout := orDefault(o.timeout, st.opts.WaitTimeout)
		return st.until(ctx, timeout, o.m.history, o.negate, func(s *termemu.Snapshot) bool {
			return o.m.match(s) != o.negate
		})
	case *settleOp:
		window := orDefault(o.window, st.opts.SettleWindow)
		// The parser refuses an explicit window above its max. A default window
		// is only known here, so an explicit max below it is refused here.
		if err := settleBoundsError(window, o.max); err != nil {
			return err
		}
		_, err := st.settle(ctx, window, settleMax(window, o.max, st.opts.SettleMax), false)
		return err
	case *snapshotOp:
		return st.snapshot(ctx, o)
	case *resizeOp:
		return st.r.Term.Resize(o.cols, o.rows)
	case *signalOp:
		return st.r.Term.Signal(o.sig)
	case *sleepOp:
		return sleepCtx(ctx, o.d)
	case *waitExitOp:
		status, err := st.waitExit(ctx, orDefault(o.timeout, st.opts.ExitTimeout))
		if err != nil {
			return err
		}
		st.exited = true
		return st.publishExit(ctx, status)
	case *expectExitOp:
		status, err := st.waitExit(ctx, orDefault(o.timeout, st.opts.ExitTimeout))
		if err != nil {
			return err
		}
		st.exited = true
		if status.Signal == nil && status.Code == o.code {
			return st.publishExit(ctx, status)
		}
		return st.exitMismatch(ctx, status, fmt.Errorf("expected exit code %d, got %s", o.code, status))
	case *expectSignalOp:
		status, err := st.waitExit(ctx, orDefault(o.timeout, st.opts.ExitTimeout))
		if err != nil {
			return err
		}
		st.exited = true
		if status.Signal == o.sig {
			return st.publishExit(ctx, status)
		}
		return st.exitMismatch(ctx, status, fmt.Errorf("expected exit signal %s, got %s", o.name, status))
	}
	panic(fmt.Sprintf("tape: no executor for %T", o))
}

// exitMismatch fails a run whose program exited differently from what the tape
// expected. The screen is read before the status is published, which drains the
// output that follows the exit, as report does. The mismatch stays the failure:
// an error from that drain is attached to it, because the mismatch is what the
// tape asserted and the drain error does not say what the program did.
func (st *run) exitMismatch(ctx context.Context, status termemu.ExitStatus, mismatch error) error {
	st.view()
	if err := st.publishExit(ctx, status); err != nil {
		return errors.Join(mismatch, err)
	}
	return mismatch
}

func (st *run) write(ctx context.Context, o *writeOp) error {
	for range o.repeat {
		if err := ctx.Err(); err != nil {
			return err
		}
		if _, err := st.r.Term.WriteContext(ctx, o.data); err != nil {
			// A write waits only when the program's input queue is full, so an
			// interrupted write names that queue as the reason.
			if ctx.Err() != nil {
				return fmt.Errorf("the program's input queue is full and did not drain before the run ended: %w", ctx.Err())
			}
			return err
		}
		if string(o.data) == "\x1b" {
			if err := sleepCtx(ctx, termemu.EscDisambiguationDelay); err != nil {
				return err
			}
		}
	}
	return nil
}

// until returns the first boundary frame that pred accepts. pred never sees a
// frame that is still changing or has a held grapheme: the first frame is no
// exception, so a text that shows only for a moment, before the program redraws
// the frame, does not match.
//
// A program that exits stops the frames. Once it has exited and its output has
// been drained, the final frame is judged once, and the wait fails at once if pred
// rejects it, since no later frame can differ. negate is the wait-not form.
func (st *run) until(ctx context.Context, timeout time.Duration, history, negate bool, pred func(*termemu.Snapshot) bool) error {
	// The deadline is taken before the screen is read or subscribed to. Subscribing
	// waits for the screen's lock, which a feed holds, and that wait is part of the
	// time the tape allowed.
	deadline := time.Now().Add(timeout)
	screen := st.r.Term.Screen()
	changed, cancel := subscribeChanges(screen)
	defer cancel()
	wctx, stop := context.WithDeadline(ctx, deadline)
	defer stop()
	fctx, endFrames := context.WithCancel(wctx)
	defer endFrames()
	exited := st.watchExit(wctx, endFrames)
	obs := newFrameObserver(st.watch(screen, changed, history))
	defer obs.stop()
	for {
		frame, err := obs.next(fctx, nil)
		if err != nil {
			if errors.Is(err, errNoFrame) {
				return err
			}
			select {
			case status := <-exited:
				return finalFrameWait(screen, history, status, negate, pred)
			default:
			}
			return waitEnded(ctx, timeout)
		}
		if pred(frame) {
			// The match runs after the frame was read, so the deadline can pass while
			// it runs. Reporting the match then would pass a wait that ran out of time.
			if deadlineErr(wctx) != nil {
				return waitEnded(ctx, timeout)
			}
			return nil
		}
	}
}

// watchExit reports the program's status on the returned channel once it has
// exited and its output has been drained, then calls endFrames. Only the exit
// stops the frames this way. A wait that ends first, or a drain that the deadline
// cuts short, sends nothing.
func (st *run) watchExit(ctx context.Context, endFrames context.CancelFunc) <-chan termemu.ExitStatus {
	exited := make(chan termemu.ExitStatus, 1)
	go func() {
		status, err := st.r.Term.Wait(ctx)
		if err != nil || status.Killed {
			return
		}
		if st.r.Term.Drain(ctx) != nil && ctx.Err() != nil {
			return
		}
		exited <- status
		endFrames()
	}()
	return exited
}

// finalFrameWait judges the screen after the program exited and its output was
// drained. The screen does not change from here on, so a frame that pred rejects
// is the last one, and the wait fails with the exit status instead of its timeout.
func finalFrameWait(screen *termemu.Screen, history bool, status termemu.ExitStatus, negate bool, pred func(*termemu.Snapshot) bool) error {
	observe := screen.Observe
	if history {
		observe = screen.ObserveWithScrollback
	}
	snap, _ := observe()
	if pred(snap) {
		return nil
	}
	if negate {
		return fmt.Errorf("the program exited (%s) with the text still on the screen", status)
	}
	return fmt.Errorf("the program exited (%s) before the text appeared", status)
}

// deadlineErr returns why ctx is done: its error once it has been canceled, and
// DeadlineExceeded once its deadline has passed by the clock. The timer that
// cancels ctx runs on its own schedule, so a read that finishes after the
// deadline can still find ctx live. The clock check closes that gap.
func deadlineErr(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if d, ok := ctx.Deadline(); ok && !time.Now().Before(d) {
		return context.DeadlineExceeded
	}
	return nil
}

// waitEnded is the error for a wait that its deadline ended: the run's context
// error when the run ended, and otherwise the wait's own timeout.
func waitEnded(ctx context.Context, timeout time.Duration) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return fmt.Errorf("timed out after %v", timeout)
}

// settle returns the boundary frame it accepted, once the boundary frames have
// been the same for window (see awaitQuiet). A change to the frame moves the
// window, so a steady stream of redraws keeps settle waiting until max. history
// selects the frame with scrollback, as wait does.
func (st *run) settle(ctx context.Context, window, max time.Duration, history bool) (*termemu.Snapshot, error) {
	// The maximum is counted from entry, as the wait's timeout is: subscribing can
	// block on the screen's lock, and that time is not free.
	deadline := time.Now().Add(max)
	screen := st.r.Term.Screen()
	// Subscribe before awaitQuiet reads the screen, so no change can fall between
	// the two and be missed.
	changed, cancel := subscribeChanges(screen)
	defer cancel()
	snap, err := awaitQuiet(ctx, st.watch(screen, changed, history), window, deadline)
	if errors.Is(err, errStillChanging) {
		return nil, fmt.Errorf("screen kept changing for %v, so it never stayed unchanged for the %v window; "+
			"a spinner or progress line may be drawing. Wait for the text you expect, or use snapshot --now", max, window)
	}
	return snap, err
}

// settleMax returns the bound a settle runs under. An explicit maximum is used as
// given. Without one the bound is the default or twice the window, whichever is
// larger, so a window longer than the default still has room to end on a screen
// that is quiet.
func settleMax(window, explicit, def time.Duration) time.Duration {
	if explicit > 0 {
		return explicit
	}
	return max(def, 2*window)
}

// errStillChanging means awaitQuiet ran out of time before the screen was quiet.
var errStillChanging = errors.New("screen still changing")

// errNoFrame means no frame boundary was observed within the no-frame timeout.
// A boundary is what waits and settles judge, so the run cannot finish; see
// frameObserver. The message names possible causes, since the observer does not
// measure the program's writes.
var errNoFrame = errors.New("no frame boundary")

// frameWatch is the screen as the frame observer reads it. Taking it as values
// lets tests drive the loop without a Screen.
type frameWatch struct {
	// observe returns the committed frame and whether a flush would commit text
	// that the frame does not show yet, read together (see Screen.Observe). The
	// frame's Generation names the state the flag describes. The observer waits for
	// the flush rather than judge a frame without the held text.
	observe func() (*termemu.Snapshot, bool)
	// progress returns the generation and the pending flag that observe reports,
	// without copying the grid. The observer reads it on every change, so a copy
	// of the scrollback there would hold the screen lock once per write.
	progress func() (gen uint64, pending bool)
	// changed holds one value after each change notification.
	changed <-chan struct{}
	// gap is FrameGap: how long the screen must stay unchanged before a frame is a
	// boundary.
	gap time.Duration
	// noFrame is NoFrameTimeout. Zero disables the check.
	noFrame time.Duration
}

func (st *run) watch(screen *termemu.Screen, changed <-chan struct{}, history bool) frameWatch {
	observe := screen.Observe
	if history {
		observe = screen.ObserveWithScrollback
	}
	return frameWatch{
		observe:  observe,
		progress: screen.Progress,
		changed:  changed,
		gap:      st.opts.FrameGap,
		noFrame:  st.opts.NoFrameTimeout,
	}
}

// awaitQuiet returns the frame at which the last boundary frame that differed has
// stayed the same for window, or errStillChanging once deadline has passed.
//
// Only boundary frames are compared (see frameObserver), so a held grapheme does not
// count as a change, and a frame with a run held back is never compared. The
// window counts from the boundary that last differed, so a program that repaints
// an identical frame, text at the end included, does not restart it. The first
// frame is compared against the screen as it was when the settle began, so a
// change that lands before the first boundary still counts. The quiet timer covers
// a screen that goes quiet after its last boundary: no notification comes to end
// the window, so the observer judges the frame when the timer fires, or when the
// gap that is still running ends.
func awaitQuiet(ctx context.Context, w frameWatch, window time.Duration, deadline time.Time) (*termemu.Snapshot, error) {
	mctx, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	obs := newFrameObserver(w)
	defer obs.stop()
	last, _ := w.observe()
	start := time.Now()
	quiet := time.NewTimer(window)
	defer quiet.Stop()
	for {
		cur, err := obs.next(mctx, quiet.C)
		if err != nil {
			if errors.Is(err, errNoFrame) {
				return nil, err
			}
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return nil, errStillChanging
		}
		now := time.Now()
		if !sameFrame(last, cur) {
			last, start = cur, now
			quiet.Reset(window)
			continue
		}
		if now.Sub(start) >= window {
			// The comparison runs after the frame was read, so the deadline can pass
			// before it returns. The screen was still changing at that point as far as
			// settle may report.
			if err := deadlineErr(mctx); err != nil {
				if ctx.Err() != nil {
					return nil, ctx.Err()
				}
				return nil, errStillChanging
			}
			return cur, nil
		}
	}
}

// frameObserver reports the boundary frames of a screen. A boundary is a frame
// that has stayed unchanged for FrameGap, with no run held back. The observer
// never commits a held grapheme itself: the Session flushes it once the output has
// been idle for the hold gap, and that flush is a change notification, so the
// observer waits for it.
//
// Unchanged means the screen's generation is the one the observer last read.
// A non-empty Write, a Flush that commits text and a Resize each advance the
// generation, even one that redraws identical cells, so a change is detected
// whether or not its content differs. A frame judged at the end of the gap is a
// boundary only if nothing is held back and no change has landed since the last
// read. A change whose notification has not arrived yet is found by that read,
// and the read becomes the baseline for a fresh gap. A notification can be late,
// or coalesced into one already consumed, so the observer must not wait for one
// to judge a stable frame. The quiet timer that settle passes judges the frame
// in the same way, unless the gap is still running, which judges it itself.
//
// A program that writes less than FrameGap apart has no boundary. A run held back
// stays so until the hold gap after its last write, so after a write that ends in
// printable text the first boundary comes FrameGap plus the hold gap later. After
// NoFrameTimeout without a boundary, next fails with errNoFrame, and only
// snapshot --now captures such a screen.
type frameObserver struct {
	w   frameWatch
	gap *time.Timer // FrameGap after the last observation
	// armed reports that a change has been observed since the gap last ended, so
	// the gap timer is running. It starts true: the screen may hold a change the
	// observer was never notified of, made before it subscribed, so the first
	// boundary waits one gap, as wait does.
	armed bool
	// gen is the generation of the screen at the last observation, and observedAt
	// is when the observer finished reading it. The gap runs from
	// observedAt rather than from the notification: a notification can arrive
	// before its read gets the screen lock, and a later change can land in
	// between, so a gap started at the notification could end before the frame
	// has been unchanged for FrameGap.
	gen        uint64
	pending    bool
	observedAt time.Time
	// noFrameAt is when the first change read after the last boundary was
	// observed, or zero. The no-frame clock runs from it, so silence before a write
	// does not count against the program.
	noFrameAt time.Time
}

func newFrameObserver(w frameWatch) *frameObserver {
	gen, pending := w.progress()
	return &frameObserver{w: w, gap: time.NewTimer(w.gap), armed: true, gen: gen, pending: pending}
}

func (o *frameObserver) stop() {
	o.gap.Stop()
}

// next blocks until the next boundary frame and returns it. quiet, which settle
// passes, fires once the window has ended. ctx ends the wait.
func (o *frameObserver) next(ctx context.Context, quiet <-chan time.Time) (*termemu.Snapshot, error) {
	for {
		select {
		case <-o.w.changed:
			gen, pending := o.w.progress()
			// A notification for a change that a read has already found changes
			// nothing, so it must not restart the gap that the read started.
			if gen == o.gen && pending == o.pending {
				continue
			}
			o.observe(gen, pending, time.Now())
		case <-o.gap.C:
			// The gap is measured from the read, so a timer that fires early must
			// wait out the rest of it rather than judge the frame.
			if rest := o.w.gap - time.Since(o.observedAt); rest > 0 {
				o.gap.Reset(rest)
				continue
			}
			o.armed = false
			if cur, ok := o.judge(); ok {
				return o.accepted(ctx, cur)
			}
		case <-quiet:
			// A running gap judges the frame when it fires, so the window's end waits
			// for it. Its boundary is then at least a window after the last change,
			// which is the check awaitQuiet makes.
			if o.armed {
				continue
			}
			if cur, ok := o.judge(); ok {
				return o.accepted(ctx, cur)
			}
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		// Every read that finds a change can start the clock, whichever path made it,
		// so the clock is checked after each of them, not only on a notification.
		if err := o.noFrameErr(time.Now()); err != nil {
			return nil, err
		}
	}
}

// noFrameErr returns errNoFrame once the no-frame clock has run for NoFrameTimeout.
// The clock starts at the first change read after the last boundary, so it is
// unset until a read finds one.
func (o *frameObserver) noFrameErr(now time.Time) error {
	if o.w.noFrame <= 0 || o.noFrameAt.IsZero() || now.Sub(o.noFrameAt) < o.w.noFrame {
		return nil
	}
	// A flush is a change too, so the clock runs on every change the observer reads,
	// and the message names what the observer checks, not the write cadence.
	return fmt.Errorf("%w was observed within %v: the program may write without a %v pause, "+
		"or its changes may arrive faster than that gap; use snapshot --now to capture continuous output",
		errNoFrame, o.w.noFrame, o.w.gap)
}

// observe records snap as the observation the gap runs from, and starts the gap.
// The gap is measured from the read that found the change, not from the
// notification, so an early notification cannot shorten it.
func (o *frameObserver) observe(gen uint64, pending bool, at time.Time) {
	o.gen = gen
	o.pending = pending
	o.observedAt = at
	o.armed = true
	o.gap.Reset(o.w.gap)
	// A gap read can find the change before its notification arrives, or without
	// one, so the clock starts here rather than only on a notification.
	if o.noFrameAt.IsZero() {
		o.noFrameAt = at
	}
}

// accepted returns cur as the boundary unless the deadline passed while the read
// that judged it was running. A read can finish after a wait's or settle's
// deadline, and a frame that lands after the deadline must not pass for one found
// in time.
func (o *frameObserver) accepted(ctx context.Context, cur *termemu.Snapshot) (*termemu.Snapshot, error) {
	if err := deadlineErr(ctx); err != nil {
		return nil, err
	}
	return cur, nil
}

// judge accepts the frame as a boundary if no run is held back and no change has
// landed since the last observation. The generation and the held flag come from
// one read (Screen.Observe). A change found by that read is not accepted: it
// becomes the observation a fresh gap runs from, so the frame is judged once that
// gap has passed without another change, whether or not its notification arrives
// in time. The caller has already checked that FrameGap has passed since
// observedAt, or is judging a quiet window that is not gapped.
//
// A held grapheme is committed by a flush, and the flush is a change the next read
// finds. While the run is held, judge keeps the gap running, so that read happens
// on its own schedule and does not wait for the flush's notification, which can
// be late.
func (o *frameObserver) judge() (*termemu.Snapshot, bool) {
	cur, pending := o.w.observe()
	if cur.Generation != o.gen || pending != o.pending {
		o.observe(cur.Generation, pending, time.Now())
		return nil, false
	}
	if pending {
		o.armed = true
		o.gap.Reset(o.w.gap)
		return nil, false
	}
	o.noFrameAt = time.Time{}
	return cur, true
}

// sameFrame reports whether two snapshots show the same frame: identical cells,
// cursor position, cursor visibility and scrollback. settle compares consecutive
// boundary frames with it, so a program that redraws the same text does not
// restart the window. The scrollback is nil unless the frames were observed with
// it, so a --all settle restarts when a line scrolls off, even though the visible
// rows did not change. The observer does not use it, because an identical redraw
// is still a change that the gap must wait out.
func sameFrame(a, b *termemu.Snapshot) bool {
	return a.Cursor == b.Cursor && a.CursorVisible == b.CursorVisible &&
		slices.EqualFunc(a.Cells, b.Cells, slices.Equal) &&
		slices.EqualFunc(a.Scrollback, b.Scrollback, slices.Equal)
}

func (st *run) snapshot(ctx context.Context, o *snapshotOp) error {
	var snap *termemu.Snapshot
	if !o.now {
		// The frame is the one settle accepted. Reading the screen again here
		// could show a change that landed after the settle returned.
		s, err := st.settle(ctx, st.opts.SettleWindow, settleMax(st.opts.SettleWindow, 0, st.opts.SettleMax), o.all)
		if err != nil {
			return err
		}
		snap = s
	} else {
		// A real terminal shows a trailing run as soon as it is drawn, so --now
		// shows it too, even on a screen that is still redrawing. The flush and
		// the capture share one lock, so no write can fall between them.
		snap = st.r.Term.Screen().FlushSnapshot(o.all)
	}
	return st.emit(Frame{
		Name:       o.name,
		Scrollback: o.all,
		Snapshot:   snap,
	})
}

// emit sends a capture to the Sink, with the steps that led to it, and starts
// the steps of the next capture.
func (st *run) emit(f Frame) error {
	f.Steps = st.steps
	st.steps = nil
	if err := st.r.Sink.Snapshot(f); err != nil {
		return sinkErr{err}
	}
	return nil
}

// waitExit waits for the program to exit, bounded by timeout. The output is
// not waited for here: publishExit sends the status before it drains. A program
// still running at timeout is killed by report, not here, so the report can
// tell that it was still running when the wait gave up.
func (st *run) waitExit(ctx context.Context, timeout time.Duration) (termemu.ExitStatus, error) {
	wctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	status, err := st.r.Term.Wait(wctx)
	if err != nil {
		if ctx.Err() != nil {
			return termemu.ExitStatus{}, err
		}
		// The wait's bound ended it. The clock can pass the deadline before the timer
		// that cancels wctx has run, so the error is checked as well.
		if wctx.Err() != nil || errors.Is(err, context.DeadlineExceeded) {
			return termemu.ExitStatus{}, exitTimeoutError{timeout}
		}
		return termemu.ExitStatus{}, err
	}
	if status.Killed {
		// The run's context ended while the program was being reaped. The
		// status is the harness's kill, so the wait fails instead of passing it on.
		return termemu.ExitStatus{}, errHarnessKilled
	}
	return status, nil
}

// errHarnessKilled is a wait for exit that ended on the harness's kill, which
// is not the program's own exit status.
var errHarnessKilled = errors.New("the program was killed by the harness, not by its own exit")

// exitTimeoutError is a wait for exit that ran out of time. The program is still
// running, and report kills it.
type exitTimeoutError struct {
	timeout time.Duration
}

func (e exitTimeoutError) Error() string {
	return fmt.Sprintf("timed out after %v waiting for exit; sent KILL", e.timeout)
}

// teardown kills the program and waits, for at most teardownWait, until its
// output has been read. The failure report then shows what the program wrote
// while it died. It returns the drain's errors other than the truncation, which
// the caller reports with the failure, and when the bound ends the wait or the
// drain, the RawLog error the pump has already recorded, since that is the reason
// the capture is short. The Runner does not close the Terminal:
// the caller owns the session and closes it, so teardown only ends the program.
// ctx is usually done by now, so the wait uses its values but not its
// cancellation.
func (st *run) teardown(ctx context.Context) error {
	// Kill fails with ESRCH when the program is already gone. The Wait below
	// reports that outcome, so the error is not checked here.
	_ = st.r.Term.Kill()
	wctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), teardownWait)
	defer cancel()
	if _, err := st.r.Term.Wait(wctx); err != nil {
		// The bound ended the wait, so the output was not read. Drain would have
		// reported a RawLog error too, so the one the pump recorded is returned
		// instead of being dropped.
		return st.r.Term.RawLogError()
	}
	err := st.r.Term.Drain(wctx)
	if wctx.Err() != nil && errors.Is(err, wctx.Err()) {
		// The bound ended the drain before it read the output. That is not an
		// error of the program's output, and the report shows what was read.
		return st.r.Term.RawLogError()
	}
	truncated, rest := splitDrain(err)
	if truncated {
		st.truncated = true
	}
	return rest
}

// publishExit sends the status to the Sink, then drains the output that follows
// the exit and notes it if the drain gave up. The status goes first, so a run
// that ends during the drain still shows it. Both the exit commands and the
// failure report use it, so a failure after the exit shows the same note. The
// drain ignores ctx: the Terminal bounds it (see ptyterm), and a whole-run
// timeout must not cut it short. A drain can report truncation and a read or
// RawLog error together; the truncation is noted and the other error is
// returned for the caller to report. A note that cannot be written is joined
// with that error rather than replacing it, since the two say different things:
// the drain's error is what the output hit, and the write error is what stdout
// refused.
func (st *run) publishExit(ctx context.Context, status termemu.ExitStatus) error {
	// The drain runs even when the status cannot be written: the output still has
	// to be read, and its errors are still the run's to report.
	exitErr := st.r.Sink.Exit(status)
	truncated, err := splitDrain(st.r.Term.Drain(context.WithoutCancel(ctx)))
	if truncated {
		st.truncated = true
		if noteErr := st.r.Sink.Note(termemu.ErrOutputTruncated.Error()); noteErr != nil {
			err = errors.Join(sinkErr{noteErr}, err)
		}
	}
	if exitErr != nil {
		return errors.Join(sinkErr{exitErr}, err)
	}
	return err
}

// splitDrain separates the truncation from the other outcomes a drain reports.
// Drain joins them, so both can be present, and the caller reports each one.
func splitDrain(err error) (truncated bool, rest error) {
	if err == nil {
		return false, nil
	}
	parts := []error{err}
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		parts = joined.Unwrap()
	}
	var keep []error
	for _, e := range parts {
		if errors.Is(e, termemu.ErrOutputTruncated) {
			truncated = true
			continue
		}
		keep = append(keep, e)
	}
	return truncated, errors.Join(keep...)
}

// report sends a failed command to the Sink and returns the error that ends the
// run. The screen and the raw tail are read first, before the exit's drain and
// before anything is killed, so the failure block shows the screen at the moment
// of failure. Output that arrives later, from a descendant or from a program
// dying under KILL, is drained but not shown. A failure after the program exited
// sends its status and drains the output that follows, as an exit command does,
// unless an exit command already did. A program the runner kills did not exit on
// its own, so it is not reported. A run that ended because its context did, or
// whose exit wait timed out, is torn down after the screen is read, since the
// caller may not come back to kill the program. A Sink error that has no failure
// of the command beside it is returned as is, since the Sink has already failed
// to report. A Sink error that comes with one (exitMismatch joins them) does not
// replace it: the failure still goes to the Sinks, and the Sink errors are
// attached to the returned error, because a failed stdout write says nothing
// about what the program did.
func (st *run) report(ctx context.Context, b base, err error) error {
	tapeErr, sinkFail := splitSink(err)
	if tapeErr == nil {
		// A Sink failure can end a run whose context is done. The caller may not come
		// back to kill the program, so the run still stops it.
		if ctx.Err() != nil {
			if terr := st.teardown(ctx); terr != nil {
				sinkFail = errors.Join(sinkFail, terr)
			}
		}
		return sinkFail
	}
	le := &LineError{Line: b.line, Raw: b.raw, Err: tapeErr}
	view := st.view()
	status, exited, werr := st.r.Term.Exited()
	// A status the harness caused is not the program's exit, so it is not sent.
	if exited && !st.exited && !status.Killed {
		if perr := st.publishExit(ctx, status); perr != nil {
			drainErr, noteErr := splitSink(perr)
			sinkFail = errors.Join(sinkFail, noteErr)
			if drainErr != nil {
				le.Err = errors.Join(tapeErr, drainErr)
			}
		}
	}
	if werr != nil {
		le.Err = errors.Join(le.Err, werr)
	}
	_, timedOut := errors.AsType[exitTimeoutError](tapeErr)
	if ctx.Err() != nil || timedOut {
		if terr := st.teardown(ctx); terr != nil {
			le.Err = errors.Join(le.Err, terr)
		}
	} else if !exited {
		// Nothing drains a program that is still running, so a RawLog error the
		// pump has already recorded would be lost with it. The report does not
		// kill the program to drain it: the caller closes the program.
		if rerr := st.r.Term.RawLogError(); rerr != nil {
			le.Err = errors.Join(le.Err, rerr)
		}
	}
	if ferr := st.r.Sink.Failure(le, view.screen, view.tail, st.truncated); ferr != nil {
		sinkFail = errors.Join(sinkFail, ferr)
	}
	if sinkFail != nil {
		return errors.Join(le, sinkFail)
	}
	return le
}

// splitSink separates the Sink errors from the command's own error in err. The
// command's error comes first. A single error is returned as is, not wrapped in a
// join, so a LineError keeps the error the tape produced. Both results are nil
// when there is no error of that kind. Joins nest (exitMismatch joins a publish
// error that is itself a join), so every leaf is checked.
func splitSink(err error) (tapeErr, sinkFail error) {
	var tapeErrs, sinkErrs []error
	for _, e := range joinLeaves(err) {
		if se, ok := errors.AsType[sinkErr](e); ok {
			sinkErrs = append(sinkErrs, se.err)
		} else {
			tapeErrs = append(tapeErrs, e)
		}
	}
	return joinOne(tapeErrs), joinOne(sinkErrs)
}

// joinLeaves returns the errors that err joins, at any depth, or err itself when
// it joins none.
func joinLeaves(err error) []error {
	if err == nil {
		return nil
	}
	joined, ok := err.(interface{ Unwrap() []error })
	if !ok {
		return []error{err}
	}
	var leaves []error
	for _, e := range joined.Unwrap() {
		leaves = append(leaves, joinLeaves(e)...)
	}
	return leaves
}

// joinOne returns the only error in errs as it is, and joins several.
func joinOne(errs []error) error {
	if len(errs) == 1 {
		return errs[0]
	}
	return errors.Join(errs...)
}

// subscribeChanges returns a channel that holds one value after the screen
// changes. The channel is buffered, so a notification never blocks the screen
// and a burst of changes collapses into one pending value.
func subscribeChanges(s *termemu.Screen) (<-chan struct{}, func()) {
	changed := make(chan struct{}, 1)
	cancel := s.Subscribe(func() {
		select {
		case changed <- struct{}{}:
		default:
		}
	})
	return changed, cancel
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func orDefault[T comparable](v, def T) T {
	var zero T
	if v == zero {
		return def
	}
	return v
}
