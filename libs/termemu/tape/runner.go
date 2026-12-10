package tape

import (
	"context"
	"errors"
	"fmt"

	"github.com/databricks/cli/libs/termemu"
	"github.com/databricks/cli/libs/termemu/driver"
)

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
	st := &run{r: r, drv: driver.NewDriver(r.Term, r.Opts)}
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
	if st.drv.ExitReported() {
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
	r     *Runner
	drv   *driver.Driver
	steps []string // raw lines since the last snapshot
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
		exit, err := st.drv.WaitExit(ctx, o.timeout)
		if err != nil {
			return err
		}
		return st.publishExit(ctx, exit)
	case *expectExitOp:
		exit, err := st.drv.ExpectExit(ctx, o.code, o.timeout)
		return st.checkExit(ctx, exit, err)
	case *expectSignalOp:
		exit, err := st.drv.ExpectSignal(ctx, o.sig, o.name, o.timeout)
		return st.checkExit(ctx, exit, err)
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
// the tape asserted and the output that followed the exit is shown.
func (st *run) checkExit(ctx context.Context, exit driver.Exit, err error) error {
	if err == nil {
		return st.publishExit(ctx, exit)
	}
	if _, mismatch := errors.AsType[driver.ExitMismatch](err); mismatch {
		return st.exitMismatch(ctx, exit, err)
	}
	return err
}

// exitMismatch fails a run whose program exited differently from what the tape
// expected. The screen is read before the status is published, which drains the
// output that follows the exit, as report does. The mismatch stays the failure:
// an error from that drain is attached to it, because the mismatch is what the
// tape asserted and the drain error does not say what the program did.
func (st *run) exitMismatch(ctx context.Context, exit driver.Exit, mismatch error) error {
	st.drv.View()
	if err := st.publishExit(ctx, exit); err != nil {
		return errors.Join(mismatch, err)
	}
	return mismatch
}

// snapshot sends a capture to the Sink: the settled frame, or with --now the screen
// as it stands.
func (st *run) snapshot(ctx context.Context, o *snapshotOp) error {
	var snap *termemu.Snapshot
	if o.now {
		snap = st.drv.SnapshotNow(o.all)
	} else {
		s, err := st.drv.Snapshot(ctx, o.all)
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
func (st *run) publishExit(ctx context.Context, exit driver.Exit) error {
	// The drain runs even when the status cannot be written: the output still has
	// to be read, and its errors are still the run's to report.
	exitErr := st.r.Sink.Exit(exit.Status)
	truncated, err := exit.Drain(ctx)
	if truncated {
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
// run. The view is read first, before the exit's drain and before anything is
// killed, so the failure block shows the screen at the moment of failure. A failure
// after the program exited sends its status and drains the output that follows, as
// an exit command does. A program the run kills did not exit on its own, so it is
// not reported. A Sink error that has no failure of the command beside it is
// returned as is, since the Sink has already failed to report. A Sink error that
// comes with one (exitMismatch joins them) does not replace it: the failure still
// goes to the Sinks, and the Sink errors are attached to the returned error, because
// a failed stdout write says nothing about what the program did.
func (st *run) report(ctx context.Context, b base, err error) error {
	tapeErr, sinkFail := splitSink(err)
	if tapeErr == nil {
		// A Sink failure can end a run whose context is done. The caller may not come
		// back to kill the program, so the run still stops it.
		if terr := st.drv.Abandon(ctx, nil); terr != nil {
			sinkFail = errors.Join(sinkFail, terr)
		}
		return sinkFail
	}
	le := &LineError{Line: b.line, Raw: b.raw, Err: tapeErr}
	view := st.drv.View()
	exit, exited, werr := st.drv.Exited()
	if exited {
		if perr := st.publishExit(ctx, exit); perr != nil {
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
	if terr := st.drv.Abandon(ctx, tapeErr); terr != nil {
		le.Err = errors.Join(le.Err, terr)
	}
	if ferr := st.r.Sink.Failure(le, view.Screen, view.Tail, st.drv.Truncated()); ferr != nil {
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
