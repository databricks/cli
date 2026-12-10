package tape

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/databricks/cli/libs/termemu"
	"github.com/databricks/cli/libs/termemu/driver"
)

// teardownWait bounds how long a killed program's output is drained before the
// failure is reported. It keeps a program that ignores KILL, or a grandchild
// holding the terminal, from holding the run open.
const teardownWait = 2 * time.Second

// Runner drives a program through a Tape and reports to a Sink. Each command is one
// call on a driver.Driver, which decides when the step has happened; the Runner adds
// what a tape has: the snapshots, the steps shown with them, the exit lines and the
// failure report.
type Runner struct {
	// Term is the program to drive.
	Term driver.Terminal
	// Sink receives the snapshots, the exit status and any failure.
	Sink Sink
	// Opts tunes the waits. A zero option is its default.
	Opts driver.Options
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
	drv, err := driver.New(r.Term, r.Opts)
	if err != nil {
		return err
	}
	st := &run{r: r, drv: drv}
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
	if st.exitReported {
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
	r   *Runner
	drv *driver.Driver
	// steps are the raw lines since the last snapshot.
	steps []string
	// view is the failure view, taken the first time a failure needs it. It is kept
	// because a later read would show the screen after an exit's drain, which is
	// not what failed.
	view *driver.View
	// exitReported is set once the program's status has gone to the Sink, so a
	// failure after the exit does not report it again.
	exitReported bool
	// truncated is set once a drain after the exit gave up on output that was still
	// arriving.
	truncated bool
	// killed is set once the run has asked the Terminal to kill the program, and
	// killErr is what that returned, so the program is killed at most once.
	killed  bool
	killErr error
}

// kill kills the program once per run and returns what the Terminal reported.
func (st *run) kill() error {
	if !st.killed {
		st.killed = true
		st.killErr = st.r.Term.Kill()
	}
	return st.killErr
}

// failureView returns the view the failure reports, taken once per run.
func (st *run) failureView() driver.View {
	if st.view == nil {
		v := st.drv.View()
		st.view = &v
	}
	return *st.view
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
	case *typeOp:
		return st.drv.Type(ctx, o.text)
	case *keyOp:
		return st.drv.Key(ctx, o.name, o.repeat)
	case *eofOp:
		return st.drv.EOF(ctx)
	case *waitOp:
		return st.wait(ctx, o)
	case *settleOp:
		_, err := st.drv.Settle(ctx, o.window, o.max)
		return err
	case *snapshotOp:
		return st.snapshot(ctx, o)
	case *resizeOp:
		return st.drv.Resize(o.cols, o.rows)
	case *signalOp:
		return st.drv.Signal(o.sig)
	case *sleepOp:
		return st.drv.Sleep(ctx, o.d)
	case *waitExitOp:
		status, err := st.drv.WaitExit(ctx, o.timeout)
		if err != nil {
			return err
		}
		return st.publishExit(ctx, status)
	case *expectExitOp:
		status, err := st.drv.ExpectExit(ctx, o.code, o.timeout)
		return st.checkExit(ctx, status, err, "")
	case *expectSignalOp:
		status, err := st.drv.ExpectSignal(ctx, o.sig, o.timeout)
		return st.checkExit(ctx, status, err, o.name)
	}
	panic(fmt.Sprintf("tape: no executor for %T", o))
}

// wait runs a wait, wait-not or wait-regex command.
func (st *run) wait(ctx context.Context, o *waitOp) error {
	timeout := o.timeout
	var err error
	switch {
	case o.negate:
		_, err = st.drv.WaitNot(ctx, o.text, timeout)
	case o.re != nil:
		_, err = st.drv.WaitRegex(ctx, o.re, driver.WaitOptions{History: o.history, Timeout: timeout})
	default:
		_, err = st.drv.Wait(ctx, o.text, driver.WaitOptions{History: o.history, Timeout: timeout})
	}
	return err
}

// checkExit finishes an expect-exit or expect-signal command. A mismatch fails the
// run, and the program's exit is still reported with it, since the mismatch is what
// the tape asserted and the output that followed the exit is shown. signal is the
// name the tape spelled for an expect-signal, which the message uses; it is empty
// for expect-exit.
func (st *run) checkExit(ctx context.Context, status termemu.ExitStatus, err error, signal string) error {
	if err == nil {
		return st.publishExit(ctx, status)
	}
	mismatch, ok := errors.AsType[driver.ExitMismatchError](err)
	if !ok {
		return err
	}
	if signal != "" {
		err = fmt.Errorf("expected exit signal %s, got %s", signal, mismatch.Got)
	}
	return st.exitMismatch(ctx, mismatch.Got, err)
}

// exitMismatch fails a run whose program exited differently from what the tape
// expected. The view is taken before the status is published, which drains the
// output that follows the exit, as report does. The mismatch stays the failure:
// an error from that drain is attached to it, because the mismatch is what the
// tape asserted and the drain error does not say what the program did.
func (st *run) exitMismatch(ctx context.Context, status termemu.ExitStatus, mismatch error) error {
	st.failureView()
	if err := st.publishExit(ctx, status); err != nil {
		return errors.Join(mismatch, err)
	}
	return mismatch
}

// snapshot sends a capture to the Sink: the settled frame, or with --now the screen
// as it stands.
func (st *run) snapshot(ctx context.Context, o *snapshotOp) error {
	var snap *termemu.Snapshot
	if o.now {
		snap = st.drv.Snapshot(o.all)
	} else {
		s, err := st.drv.SettleSnapshot(ctx, o.all)
		if err != nil {
			return err
		}
		snap = s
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
	// The recording names the frame the capture showed, so a replay labels it.
	st.r.Opts.Recorder.Mark(f.Name)
	if err := st.r.Sink.Snapshot(f); err != nil {
		return sinkErr{err}
	}
	return nil
}

// publishExit sends the status to the Sink, then drains the output that follows
// the exit and notes it if the drain gave up. The status goes first, so a run
// that ends during the drain still shows it. Both the exit commands and the
// failure report use it, so a failure after the exit shows the same note. A
// truncation is a note, not an error; the drain's other errors are returned for
// the caller to report. A note that cannot be written is joined with that error
// rather than replacing it, since the two say different things: the drain's error
// is what the output hit, and the write error is what stdout refused.
func (st *run) publishExit(ctx context.Context, status termemu.ExitStatus) error {
	st.exitReported = true
	// The drain runs even when the status cannot be written: the output still has
	// to be read, and its errors are still the run's to report. It ignores the run's
	// context, because the output after an exit is part of what the run reports, and
	// a run that is out of time still shows it.
	exitErr := st.r.Sink.Exit(status)
	truncated, err := st.drv.Drain(context.WithoutCancel(ctx))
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

// report sends a failed command to the Sink and returns the error that ends the
// run. The view is taken first, before the exit's drain and before anything is
// killed, so the failure block shows the screen at the moment of failure. A
// failure after the program exited sends its status and drains the output that
// follows, as an exit command does. A program the run kills did not exit on its own,
// so it is not reported. A Sink error that has no failure of the command beside it
// is returned as is, since the Sink has already failed to report. A Sink error that
// comes with one (exitMismatch joins them) does not replace it: the failure still
// goes to the Sinks, and the Sink errors are attached to the returned error, because
// a failed stdout write says nothing about what the program did.
func (st *run) report(ctx context.Context, b base, err error) error {
	tapeErr, sinkFail := splitSink(err)
	if tapeErr == nil {
		// A Sink failure can end a run whose context is done. The caller may not come
		// back to kill the program, so the run still stops it.
		if terr := st.abandon(ctx, nil); terr != nil {
			sinkFail = errors.Join(sinkFail, terr)
		}
		return sinkFail
	}
	// The screen is read at the failure, before a kill changes it.
	view := st.failureView()
	if _, timedOut := errors.AsType[driver.ExitTimeoutError](tapeErr); timedOut {
		// The run kills a program that did not exit in time, so the message says so.
		// A Terminal that cannot kill (pipeterm) leaves it running, and the message
		// must not claim a kill that did not happen.
		if errors.Is(st.kill(), errors.ErrUnsupported) {
			tapeErr = fmt.Errorf("%w; the terminal cannot kill the program", tapeErr)
		} else {
			tapeErr = fmt.Errorf("%w; sent KILL", tapeErr)
		}
	}
	tapeErr = withHint(tapeErr)
	le := &LineError{Line: b.line, Raw: b.raw, Err: tapeErr}
	status, exited, werr := st.r.Term.Exited()
	// A status the harness caused is not the program's exit, so it is not reported.
	if exited && !st.exitReported && !status.Killed {
		if perr := st.publishExit(ctx, status); perr != nil {
			drainErr, noteErr := splitSink(perr)
			sinkFail = errors.Join(sinkFail, noteErr)
			// The wait may already have reported the same drain error, so it is not
			// shown twice.
			if drainErr != nil {
				le.Err = errors.Join(tapeErr, withoutErrors(drainErr, tapeErr))
			}
		}
	}
	if werr != nil {
		le.Err = errors.Join(le.Err, werr)
	}
	if terr := st.abandon(ctx, tapeErr); terr != nil {
		le.Err = errors.Join(le.Err, terr)
	}
	if ferr := st.r.Sink.Failure(le, view.Screen, view.Tail, st.truncated); ferr != nil {
		sinkFail = errors.Join(sinkFail, ferr)
	}
	if sinkFail != nil {
		return errors.Join(le, sinkFail)
	}
	return le
}

// abandon ends a run that failed with err, and returns what the teardown learned.
// A run whose context ended, or whose exit wait timed out, kills the program so the
// failure shows its final screen, since the caller may not come back to stop it.
// Any other failure of a program still running reports the raw log's error, which
// the program's output has already recorded. A nil err with a live context does
// nothing.
func (st *run) abandon(ctx context.Context, err error) error {
	_, timedOut := errors.AsType[driver.ExitTimeoutError](err)
	if ctx.Err() != nil || timedOut {
		return st.teardown(ctx)
	}
	if err == nil {
		return nil
	}
	if _, exited, _ := st.r.Term.Exited(); !exited {
		// Nothing drains a program that is still running, so a raw log error the pump
		// has already recorded would be lost with it. The program is not killed here:
		// the caller closes it.
		return st.rawLogError()
	}
	return nil
}

// teardown kills the program and waits, for at most teardownWait, until its output
// has been read, so the failure shows what the program wrote while it died. It
// returns the drain's errors other than the truncation, and when the bound ends the
// wait or the drain, the raw log error the pump has already recorded, since that is
// the reason the capture is short. It does not close the Terminal: the caller owns
// the program and closes it. ctx is usually done by now, so the wait uses its values
// but not its cancellation.
func (st *run) teardown(ctx context.Context) error {
	// Kill fails with ESRCH when the program is already gone. The Wait below
	// reports that outcome, so the error is not checked here.
	_ = st.kill()
	wctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), teardownWait)
	defer cancel()
	if _, err := st.r.Term.Wait(wctx); err != nil {
		// The bound ended the wait, so the output was not read. Drain would have
		// reported a raw log error too, so the one the pump recorded is returned
		// instead of being dropped.
		return st.rawLogError()
	}
	truncated, err := st.drv.Drain(wctx)
	if wctx.Err() != nil && errors.Is(err, wctx.Err()) {
		// The bound ended the drain before it read the output. That is not an error
		// of the program's output, and the report shows what was read.
		return st.rawLogError()
	}
	if truncated {
		st.truncated = true
	}
	return err
}

// rawLogError returns the error the program's raw log has failed with, when the
// Terminal has a raw log.
func (st *run) rawLogError() error {
	if rl, ok := st.r.Term.(driver.RawLogReporter); ok {
		return rl.RawLogError()
	}
	return nil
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

// withoutErrors returns the leaves of err that have no match in seen. It returns nil
// when every leaf has one.
func withoutErrors(err, seen error) error {
	var keep []error
	for _, e := range joinLeaves(err) {
		if !errors.Is(seen, e) {
			keep = append(keep, e)
		}
	}
	return errors.Join(keep...)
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

// withHint names the tape command that captures a screen the driver could not
// judge. The driver's errors leave it out, since a Go caller has no tape.
func withHint(err error) error {
	switch {
	case errors.Is(err, driver.ErrNoFrame):
		return fmt.Errorf("%w; use snapshot --now to capture continuous output", err)
	case errors.Is(err, driver.ErrStillChanging):
		return fmt.Errorf("%w. Wait for the text you expect, or use snapshot --now", err)
	}
	return err
}
