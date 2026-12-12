package driver

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/databricks/cli/libs/termemu"
)

// untilFrame returns the first boundary frame that pred accepts. On a gapped
// terminal, pred never sees a frame that is still changing or has a held grapheme:
// the first frame is no exception, so a text that shows only for a moment, before
// the program redraws the frame, does not match. On a BoundaryReporter terminal the
// end of each write is a frame, so a screen drawn in several writes is seen after
// each (see the package documentation).
//
// A program that exits stops the frames. Once it has exited and its output has
// been drained, the final frame is judged once, and the wait fails at once if pred
// rejects it, since no later frame can differ. negate is the wait-not form.
func (d *Driver) untilFrame(ctx context.Context, timeout time.Duration, history, negate bool, pred func(*termemu.Snapshot) bool) (*termemu.Snapshot, error) {
	// The deadline is taken before the screen is read or subscribed to. Subscribing
	// waits for the screen's lock, which a feed holds, and that wait is part of the
	// time the wait allowed.
	deadline := time.Now().Add(timeout)
	screen := d.term.Screen()
	changed, cancel := subscribeChanges(screen)
	defer cancel()
	wctx, stop := context.WithDeadline(ctx, deadline)
	fctx, endFrames := context.WithCancel(wctx)
	defer endFrames()
	exited, watcherDone := d.watchExit(wctx, endFrames)
	obs := newFrameObserver(d.watch(screen, changed, history))
	defer obs.stop()
	// The watcher is joined before the wait returns, so it cannot drain the program
	// after the caller has moved on. stop ends its Wait and Drain.
	defer func() {
		stop()
		<-watcherDone
	}()
	for {
		frame, err := obs.next(fctx, nil)
		if err != nil {
			if errors.Is(err, ErrNoFrame) {
				return nil, err
			}
			select {
			case res := <-exited:
				return finalFrameWait(wctx, ctx, timeout, screen, history, res, negate, pred)
			default:
			}
			return nil, waitEnded(ctx, timeout)
		}
		if pred(frame) {
			// The match runs after the frame was read, so the deadline can pass while
			// it runs. Reporting the match then would pass a wait that ran out of time.
			if deadlineErr(wctx) != nil {
				return nil, waitEnded(ctx, timeout)
			}
			return frame, nil
		}
	}
}

// exitResult is what the exit watcher learned. A reap error means there is no
// status. A drain error is kept with the status, since the output is what the final
// frame shows; it is neither a timeout nor a match.
type exitResult struct {
	status termemu.ExitStatus
	reap   error
	drain  error
}

// watchExit reports the program's exit on the returned channel once it has exited
// and its output has been drained, then calls endFrames. A reap that failed, or a
// drain that failed for another reason than the wait's end, is reported as the
// result's error, so the wait can fail with it. The done channel is closed when the
// watcher has returned, so the caller can wait for it.
//
// Only the exit stops the frames this way. A wait that ends first, or a drain that
// the deadline cuts short, reports nothing, and the wait's own error is the outcome.
func (d *Driver) watchExit(ctx context.Context, endFrames context.CancelFunc) (<-chan exitResult, <-chan struct{}) {
	exited := make(chan exitResult, 1)
	done := make(chan struct{})
	go func() {
		defer close(done)
		status, err := d.term.Wait(ctx)
		if err != nil {
			// A terminal reports a program that ended after the deadline as
			// DeadlineExceeded, possibly before ctx's timer has fired. That is the
			// wait's own timeout, not a failed reap, as in WaitExit.
			if ctx.Err() == nil && !errors.Is(err, context.DeadlineExceeded) {
				exited <- exitResult{reap: fmt.Errorf("waiting for the program to exit: %w", err)}
				endFrames()
			}
			return
		}
		if status.Killed {
			return
		}
		_, drainErr := splitDrain(d.term.Drain(ctx))
		if ctx.Err() != nil {
			return
		}
		exited <- exitResult{status: status, drain: drainErr}
		endFrames()
	}()
	return exited, done
}

// finalFrameWait judges the screen after the program exited and its output was
// drained. The screen does not change from here on, so a frame that pred rejects
// is the last one, and the wait fails with the exit status instead of its timeout.
// The judgment is checked against the deadline like any match, so a predicate that
// runs past the deadline does not pass. wctx carries the deadline, ctx the caller's
// cancellation.
func finalFrameWait(wctx, ctx context.Context, timeout time.Duration, screen *termemu.Screen, history bool, res exitResult, negate bool, pred func(*termemu.Snapshot) bool) (*termemu.Snapshot, error) {
	if res.reap != nil {
		return nil, res.reap
	}
	snap, _ := screen.Preview(history)
	if !pred(snap) {
		exited := ProgramExitedError{Status: res.status, Negated: negate}
		if res.drain != nil {
			return nil, errors.Join(exited, res.drain)
		}
		return nil, exited
	}
	if res.drain != nil {
		return nil, res.drain
	}
	if deadlineErr(wctx) != nil {
		return nil, waitEnded(ctx, timeout)
	}
	return snap, nil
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
	return WaitTimeoutError{Timeout: timeout}
}

// WaitTimeoutError is a wait that ran out of time before a frame matched.
type WaitTimeoutError struct {
	Timeout time.Duration
}

func (e WaitTimeoutError) Error() string {
	return fmt.Sprintf("timed out after %v", e.Timeout)
}

// ProgramExitedError is a wait that the program's exit ended, since no frame after
// it can match. Negated is set for the wait-not form, where the text was still on
// the screen when the program exited.
type ProgramExitedError struct {
	Status  termemu.ExitStatus
	Negated bool
}

func (e ProgramExitedError) Error() string {
	if e.Negated {
		return fmt.Sprintf("the program exited (%s) with the text still on the screen", e.Status)
	}
	return fmt.Sprintf("the program exited (%s) before the text appeared", e.Status)
}

// settle returns the boundary frame it accepted, once the boundary frames have
// been the same for window (see awaitQuiet). A change to the frame moves the
// window, so a steady stream of redraws keeps settle waiting until max. history
// selects the frame with scrollback, as wait does.
func (d *Driver) settle(ctx context.Context, window, max time.Duration, history bool) (*termemu.Snapshot, error) {
	// The maximum is counted from entry, as the wait's timeout is: subscribing can
	// block on the screen's lock, and that time is not free.
	deadline := time.Now().Add(max)
	screen := d.term.Screen()
	// Subscribe before awaitQuiet reads the screen, so no change can fall between
	// the two and be missed.
	changed, cancel := subscribeChanges(screen)
	defer cancel()
	snap, err := awaitQuiet(ctx, d.watch(screen, changed, history), window, deadline)
	if errors.Is(err, ErrStillChanging) {
		return nil, fmt.Errorf("%w for %v, so it never stayed unchanged for the %v window; "+
			"a spinner or progress line may be drawing", ErrStillChanging, max, window)
	}
	return snap, err
}

// ErrStillChanging means a settle ran out of time before the screen was quiet.
var ErrStillChanging = errors.New("screen kept changing")

// ErrNoFrame means no frame boundary was observed within the no-frame timeout.
// A boundary is what waits and settles judge, so the run cannot finish; see
// frameObserver. The message names possible causes, since the observer does not
// measure the program's writes.
var ErrNoFrame = errors.New("no frame boundary")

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
	// boundary. Zero when boundary is set.
	gap time.Duration
	// boundary is BoundaryFrame for a terminal that reports its boundaries, with the
	// scrollback choice of the wait bound in, and nil for a gapped one.
	boundary func() (*termemu.Snapshot, bool)
	// noFrame is NoFrameTimeout. Zero disables the check.
	noFrame time.Duration
}

// baseline is the frame a settle compares its first boundary with. A boundary
// terminal's frames include the held run, so the baseline does too, or the first
// frame would differ from the baseline by the run alone.
func (w frameWatch) baseline() *termemu.Snapshot {
	if w.boundary != nil {
		if cur, ok := w.boundary(); ok {
			return cur
		}
	}
	cur, _ := w.observe()
	return cur
}

func (d *Driver) watch(screen *termemu.Screen, changed <-chan struct{}, history bool) frameWatch {
	return newFrameWatch(d.term, screen, changed, history, d.opts.FrameGap, d.opts.NoFrameTimeout)
}

// newFrameWatch returns the screen of term as the frame observer reads it. A
// terminal that reports its boundaries is judged at them, and any other after gap.
func newFrameWatch(term Terminal, screen *termemu.Screen, changed <-chan struct{}, history bool, gap, noFrame time.Duration) frameWatch {
	observe := screen.Observe
	if history {
		observe = screen.ObserveWithScrollback
	}
	w := frameWatch{
		observe:  observe,
		progress: screen.Progress,
		changed:  changed,
		gap:      gap,
		noFrame:  noFrame,
	}
	if br, ok := term.(BoundaryReporter); ok {
		w.boundary = func() (*termemu.Snapshot, bool) { return br.BoundaryFrame(history) }
		w.gap = 0
	}
	return w
}

// awaitQuiet returns the frame at which the last boundary frame that differed has
// stayed the same for window, or ErrStillChanging once deadline has passed.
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
	last := w.baseline()
	start := time.Now()
	quiet := time.NewTimer(window)
	defer quiet.Stop()
	for {
		cur, err := obs.next(mctx, quiet.C)
		if err != nil {
			if errors.Is(err, ErrNoFrame) {
				return nil, err
			}
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return nil, ErrStillChanging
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
				return nil, ErrStillChanging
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
// NoFrameTimeout without a boundary, next fails with ErrNoFrame, and only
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
		// The no-frame clock is armed while a change is unanswered by a boundary, so
		// a program that stops inside a sequence fails at the timeout, not whenever
		// its next write arrives. Each pass arms its own timer, stopped after the
		// select, so no pass leaves one running.
		var noFrame <-chan time.Time
		var noFrameTimer *time.Timer
		if o.w.noFrame > 0 && !o.noFrameAt.IsZero() {
			noFrameTimer = time.NewTimer(time.Until(o.noFrameAt.Add(o.w.noFrame)))
			noFrame = noFrameTimer.C
		}
		select {
		case <-o.w.changed:
			gen, pending := o.w.progress()
			// A notification for a change that a read has already found changes
			// nothing, so it must not restart the gap that the read started.
			if gen != o.gen || pending != o.pending {
				o.observe(gen, pending, time.Now())
			}
		case <-o.gap.C:
			// The gap is measured from the read, so a timer that fires early must
			// wait out the rest of it rather than judge the frame.
			if rest := o.w.gap - time.Since(o.observedAt); rest > 0 {
				o.gap.Reset(rest)
				break
			}
			o.armed = false
			if cur, ok := o.judge(); ok {
				return o.accepted(ctx, cur)
			}
		case <-quiet:
			// A running gap judges the frame when it fires, so the window's end waits
			// for it. Its boundary is then at least a window after the last change,
			// which is the check awaitQuiet makes.
			if !o.armed {
				if cur, ok := o.judge(); ok {
					return o.accepted(ctx, cur)
				}
			}
		case <-noFrame:
		case <-ctx.Done():
			if noFrameTimer != nil {
				noFrameTimer.Stop()
			}
			return nil, ctx.Err()
		}
		if noFrameTimer != nil {
			noFrameTimer.Stop()
		}
		// Every read that finds a change can start the clock, whichever path made it,
		// so the clock is checked after each of them, not only on a notification.
		if err := o.noFrameErr(time.Now()); err != nil {
			return nil, err
		}
	}
}

// noFrameErr returns ErrNoFrame once the no-frame clock has run for NoFrameTimeout.
// The clock starts at the first change read after the last boundary, so it is
// unset until a read finds one.
func (o *frameObserver) noFrameErr(now time.Time) error {
	if o.w.noFrame <= 0 || o.noFrameAt.IsZero() || now.Sub(o.noFrameAt) < o.w.noFrame {
		return nil
	}
	if o.w.boundary != nil {
		// A write that completes a frame is a boundary at once, so only writes that
		// end inside a sequence keep the clock running.
		return fmt.Errorf("%w was observed within %v: the program's writes end inside an escape "+
			"or UTF-8 sequence", ErrNoFrame, o.w.noFrame)
	}
	// A flush is a change too, so the clock runs on every change the observer reads,
	// and the message names what the observer checks, not the write cadence.
	return fmt.Errorf("%w was observed within %v: the program may write without a %v pause, "+
		"or its changes may arrive faster than that gap", ErrNoFrame, o.w.noFrame, o.w.gap)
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
	if o.w.boundary != nil {
		return o.judgeBoundary()
	}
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

// judgeBoundary accepts the frame the terminal reports at its boundary. A
// boundary is judged where the program's write ended, so no gap is waited for.
func (o *frameObserver) judgeBoundary() (*termemu.Snapshot, bool) {
	cur, ok := o.w.boundary()
	if !ok {
		// The change that left the program inside a sequence can predate the
		// subscription, so no notification starts the clock; this read does.
		if o.noFrameAt.IsZero() {
			o.noFrameAt = time.Now()
		}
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
