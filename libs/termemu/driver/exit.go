package driver

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/databricks/cli/libs/termemu"
)

// Exit is a program's exit as WaitExit observed it. Its status is known at once,
// but the output that follows the exit is read only by Drain, so the caller can
// report the status before the drain runs, as a run must.
type Exit struct {
	Status termemu.ExitStatus
	d      *Driver
}

// Drain reads the output that follows the exit, bounded by the Terminal, not by
// the exit timeout. A truncation is returned as truncated, since the caller shows
// it as a note; any other drain error is returned as err. Drain on the zero Exit
// panics, since there is no program to drain.
func (e Exit) Drain(ctx context.Context) (truncated bool, err error) {
	return e.d.drainExit(ctx)
}

// ExitTimeoutError is a wait for exit that ran out of time. The program is still
// running, and Abandon kills it.
type ExitTimeoutError struct {
	Timeout time.Duration
}

func (e ExitTimeoutError) Error() string {
	return fmt.Sprintf("timed out after %v waiting for exit; sent KILL", e.Timeout)
}

// ExitMismatch is the error of ExpectExit and ExpectSignal when the program exited
// in another way. The Exit returned with it is valid, so the output that followed
// the exit can still be drained and shown.
type ExitMismatch struct {
	msg string
}

func (e ExitMismatch) Error() string { return e.msg }

// errHarnessKilled is a wait for exit that ended on the harness's kill, which is
// not the program's own exit status.
var errHarnessKilled = errors.New("the program was killed by the harness, not by its own exit")

// WaitExit waits for the program to exit, bounded by timeout, as the wait-exit
// command does. It does not wait for the output: the caller drains it after the
// status is reported. A zero timeout is Options.ExitTimeout. A program still running
// at the timeout is left running, and Abandon kills it.
func (d *Driver) WaitExit(ctx context.Context, timeout time.Duration) (Exit, error) {
	status, err := d.waitExit(ctx, orDefault(timeout, d.opts.ExitTimeout))
	if err != nil {
		return Exit{}, err
	}
	d.reported = true
	return Exit{Status: status, d: d}, nil
}

// ExpectExit is WaitExit, and fails with an ExitMismatch unless the program exited
// with code, as the expect-exit command does.
func (d *Driver) ExpectExit(ctx context.Context, code int, timeout time.Duration) (Exit, error) {
	exit, err := d.WaitExit(ctx, timeout)
	if err != nil {
		return Exit{}, err
	}
	if status := exit.Status; status.Signal != nil || status.Code != code {
		return exit, ExitMismatch{fmt.Sprintf("expected exit code %d, got %s", code, status)}
	}
	return exit, nil
}

// ExpectSignal is WaitExit, and fails with an ExitMismatch unless the program was
// killed by sig, as the expect-signal command does. name is the signal's name as
// the tape spells it, for the message.
func (d *Driver) ExpectSignal(ctx context.Context, sig os.Signal, name string, timeout time.Duration) (Exit, error) {
	exit, err := d.WaitExit(ctx, timeout)
	if err != nil {
		return Exit{}, err
	}
	if exit.Status.Signal != sig {
		return exit, ExitMismatch{fmt.Sprintf("expected exit signal %s, got %s", name, exit.Status)}
	}
	return exit, nil
}

// Exited reports the program's status if it has been reaped and WaitExit has not
// returned it. A status the harness caused is not the program's exit, so it is not
// returned. The error is the reap's, which a failure report shows with the failure.
func (d *Driver) Exited() (Exit, bool, error) {
	status, exited, err := d.term.Exited()
	if !exited || d.reported || status.Killed {
		return Exit{}, false, err
	}
	return Exit{Status: status, d: d}, true, err
}

// Abandon ends a run that failed with err, and returns what the teardown learned.
// A run whose context ended, or whose exit wait timed out, kills the program so
// the failure shows its final screen, since the caller may not come back to stop
// it. Any other failure of a program still running reports the RawLog error the
// program's output has already recorded. A nil err with a live context does
// nothing.
func (d *Driver) Abandon(ctx context.Context, err error) error {
	_, timedOut := errors.AsType[ExitTimeoutError](err)
	if ctx.Err() != nil || timedOut {
		return d.teardown(ctx)
	}
	if err == nil {
		return nil
	}
	if _, exited, _ := d.term.Exited(); !exited {
		// Nothing drains a program that is still running, so a RawLog error the pump
		// has already recorded would be lost with it. The program is not killed here:
		// the caller closes it.
		return d.term.RawLogError()
	}
	return nil
}

// waitExit waits for the program to exit, bounded by timeout. A program still
// running at timeout is not killed here, so the caller can tell that it was still
// running when the wait gave up.
func (d *Driver) waitExit(ctx context.Context, timeout time.Duration) (termemu.ExitStatus, error) {
	wctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	status, err := d.term.Wait(wctx)
	if err != nil {
		if ctx.Err() != nil {
			return termemu.ExitStatus{}, err
		}
		// The wait's bound ended it. The clock can pass the deadline before the timer
		// that cancels wctx has run, so the error is checked as well.
		if wctx.Err() != nil || errors.Is(err, context.DeadlineExceeded) {
			return termemu.ExitStatus{}, ExitTimeoutError{timeout}
		}
		return termemu.ExitStatus{}, err
	}
	if status.Killed {
		// The run's context ended while the program was being reaped. The status is
		// the harness's kill, so the wait fails instead of passing it on.
		return termemu.ExitStatus{}, errHarnessKilled
	}
	return status, nil
}

// drainExit reads the output that follows the exit. The drain ignores ctx: the
// Terminal bounds it (see ptyterm), and a whole-run timeout must not cut it short.
func (d *Driver) drainExit(ctx context.Context) (truncated bool, err error) {
	truncated, err = splitDrain(d.term.Drain(context.WithoutCancel(ctx)))
	if truncated {
		d.truncated = true
	}
	return truncated, err
}

// teardown kills the program and waits, for at most teardownWait, until its output
// has been read, so the failure shows what the program wrote while it died. It
// returns the drain's errors other than the truncation, and when the bound ends the
// wait or the drain, the RawLog error the pump has already recorded, since that is
// the reason the capture is short. It does not close the Terminal: the caller owns
// the program and closes it. ctx is usually done by now, so the wait uses its values
// but not its cancellation.
func (d *Driver) teardown(ctx context.Context) error {
	// Kill fails with ESRCH when the program is already gone. The Wait below
	// reports that outcome, so the error is not checked here.
	_ = d.term.Kill()
	wctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), teardownWait)
	defer cancel()
	if _, err := d.term.Wait(wctx); err != nil {
		// The bound ended the wait, so the output was not read. Drain would have
		// reported a RawLog error too, so the one the pump recorded is returned
		// instead of being dropped.
		return d.term.RawLogError()
	}
	err := d.term.Drain(wctx)
	if wctx.Err() != nil && errors.Is(err, wctx.Err()) {
		// The bound ended the drain before it read the output. That is not an error
		// of the program's output, and the report shows what was read.
		return d.term.RawLogError()
	}
	truncated, rest := splitDrain(err)
	if truncated {
		d.truncated = true
	}
	return rest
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
