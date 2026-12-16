package driver

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/databricks/cli/libs/termemu"
)

// ErrHarnessKilled is a wait for exit that ended on the harness's kill, which is
// not the program's own exit status.
var ErrHarnessKilled = errors.New("the program was killed by the harness, not by its own exit")

// ExitTimeoutError is a wait for exit that ran out of time. The program is still
// running: WaitExit does not kill it, and whoever started the program decides what
// happens to it.
type ExitTimeoutError struct {
	Timeout time.Duration
}

func (e ExitTimeoutError) Error() string {
	return fmt.Sprintf("timed out after %v waiting for exit", e.Timeout)
}

// ExitMismatchError is the error of ExpectExit and ExpectSignal when the program
// exited in another way. Got is the status it did exit with, so the caller can
// show what happened. WantSignal is set for ExpectSignal and WantCode for
// ExpectExit.
type ExitMismatchError struct {
	Got        termemu.ExitStatus
	WantCode   int
	WantSignal os.Signal
}

func (e ExitMismatchError) Error() string {
	if e.WantSignal != nil {
		return fmt.Sprintf("expected exit signal %v, got %s", e.WantSignal, e.Got)
	}
	return fmt.Sprintf("expected exit code %d, got %s", e.WantCode, e.Got)
}

// WaitExit waits for the program to exit, bounded by timeout, as the wait-exit
// command does. It returns the status without waiting for the output: the caller
// reports the status, then drains the output with Drain. A zero timeout is
// Options.ExitTimeout. A program still running at the timeout is left running.
func (d *Driver) WaitExit(ctx context.Context, timeout time.Duration) (termemu.ExitStatus, error) {
	if err := checkDuration("timeout", timeout); err != nil {
		return termemu.ExitStatus{}, err
	}
	timeout = orDefault(timeout, d.opts.ExitTimeout)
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
		return termemu.ExitStatus{}, ErrHarnessKilled
	}
	d.rec.exit(status)
	return status, nil
}

// ExpectExit is WaitExit, and fails with an ExitMismatchError unless the program
// exited with code, as the expect-exit command does. The status is returned with
// the mismatch too.
func (d *Driver) ExpectExit(ctx context.Context, code int, timeout time.Duration) (termemu.ExitStatus, error) {
	status, err := d.WaitExit(ctx, timeout)
	if err != nil {
		return status, err
	}
	if status.Signal != nil || status.Code != code {
		return status, ExitMismatchError{Got: status, WantCode: code}
	}
	return status, nil
}

// ExpectSignal is WaitExit, and fails with an ExitMismatchError unless the program
// was killed by sig, as the expect-signal command does. A nil sig is refused: a
// normal exit has no signal, so a nil expectation would match it. The status is
// returned with the mismatch too.
func (d *Driver) ExpectSignal(ctx context.Context, sig os.Signal, timeout time.Duration) (termemu.ExitStatus, error) {
	if sig == nil {
		return termemu.ExitStatus{}, errors.New("nil signal: a normal exit has no signal to expect")
	}
	status, err := d.WaitExit(ctx, timeout)
	if err != nil {
		return status, err
	}
	if status.Signal != sig {
		return status, ExitMismatchError{Got: status, WantSignal: sig}
	}
	return status, nil
}
