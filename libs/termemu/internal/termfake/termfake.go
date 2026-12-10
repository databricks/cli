// Package termfake is a driver.Terminal for tests of the driver and the tape
// runner. Its output is written by the test into a real termemu.Screen, so waits
// and settles run against the real change notifications, and the test decides
// when the program exits.
package termfake

import (
	"context"
	"errors"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/databricks/cli/libs/termemu"
)

// Term is a Terminal whose output is written by the test into a real
// Screen, so the runner's waits and settles run against the real change
// notifications. The test decides when the program exits.
type Term struct {
	screen *termemu.Screen
	// DieOn is a signal that ends the program when sent, as SIGINT does to a
	// program that does not handle it. The program does not die at once: it
	// writes DieTail to the screen DieLag later and then exits, as a real
	// process does while its output is still in flight.
	DieOn   os.Signal
	DieLag  time.Duration
	DieTail string
	// OnWrite, if set, runs after each Write.
	OnWrite func()
	// OnScreen, if set, runs before Screen returns, as a slow wait for the
	// screen's lock does.
	OnScreen func()
	// BlockWrites makes a write wait for its context, as a write to a full
	// input queue does.
	BlockWrites bool
	// DrainFor is how long the output keeps arriving after the exit. Truncate
	// makes Drain report that the drain gave up on it.
	DrainFor time.Duration
	Truncate bool
	// DrainErr, if set, is what Drain returns instead of a truncation.
	DrainErr error
	// OnDrain, if set, runs when Drain is entered, before it waits.
	OnDrain func()
	// RawErr is what RawLogError reports: a RawLog write that failed while the
	// program was still running.
	RawErr error
	// KillErr, if set, is what Kill returns instead of killing, as a terminal that
	// cannot kill its program does.
	KillErr error

	mu      sync.Mutex
	writes  []TimedWrite
	resizes [][2]int
	signals []os.Signal
	// killed is set by Kill, so an exit caused by it is marked Killed, as the
	// ptyterm session marks an exit after a harness kill.
	killed bool

	done   chan struct{}
	exited bool // guarded by mu; done is closed by the first exit
	status termemu.ExitStatus
	// WaitErr, when set before exit, makes the exit a reap without a status: Wait
	// and Exited both return it, as the ptyterm session does when its reap fails.
	WaitErr error
}

type TimedWrite struct {
	At   time.Time
	Data []byte
}

func New(t *testing.T, cols, rows int) *Term {
	t.Helper()
	screen := termemu.NewScreen(cols, rows)
	t.Cleanup(func() { _ = screen.Close() })
	return &Term{screen: screen, done: make(chan struct{})}
}

func (f *Term) WriteContext(ctx context.Context, p []byte) (int, error) {
	f.mu.Lock()
	f.writes = append(f.writes, TimedWrite{At: time.Now(), Data: append([]byte(nil), p...)})
	f.mu.Unlock()
	if f.OnWrite != nil {
		f.OnWrite()
	}
	if f.BlockWrites {
		// A write to a full input queue waits until the program reads, which it
		// never does here, or until ctx ends.
		<-ctx.Done()
		return 0, ctx.Err()
	}
	return len(p), nil
}

func (f *Term) Resize(cols, rows int) error {
	f.mu.Lock()
	f.resizes = append(f.resizes, [2]int{cols, rows})
	f.mu.Unlock()
	f.screen.Resize(cols, rows)
	return nil
}

// Kill records the SIGKILL that a teardown sends, as Signal(os.Kill) does, and
// marks the program's exit Killed, since the status is the harness's doing.
func (f *Term) Kill() error {
	if f.KillErr != nil {
		return f.KillErr
	}
	f.mu.Lock()
	f.killed = true
	f.mu.Unlock()
	return f.Signal(os.Kill)
}

func (f *Term) Signal(sig os.Signal) error {
	f.mu.Lock()
	f.signals = append(f.signals, sig)
	f.mu.Unlock()
	if sig == f.DieOn {
		time.AfterFunc(f.DieLag, func() {
			f.Emit(f.DieTail)
			f.Exit(termemu.ExitStatus{Signal: sig})
		})
	}
	return nil
}

func (f *Term) Screen() *termemu.Screen {
	if f.OnScreen != nil {
		f.OnScreen()
	}
	return f.screen
}

// Wait returns the status once exit has been called, or WaitErr when the exit was
// a reap without a status, as the ptyterm session's Wait does.
func (f *Term) Wait(ctx context.Context) (termemu.ExitStatus, error) {
	select {
	case <-f.done:
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.WaitErr != nil {
			return termemu.ExitStatus{}, f.WaitErr
		}
		return f.status, nil
	case <-ctx.Done():
		return termemu.ExitStatus{}, ctx.Err()
	}
}

// Exited returns the status without blocking, once exit has been called. A
// fake with WaitErr set reaped without a status, as a failed wait does.
func (f *Term) Exited() (termemu.ExitStatus, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.exited && f.WaitErr != nil {
		return termemu.ExitStatus{}, false, f.WaitErr
	}
	return f.status, f.exited, nil
}

// RawLogError returns RawErr without waiting for the output.
func (f *Term) RawLogError() error { return f.RawErr }

// Drain waits for the exit, then for DrainFor more, as output still in flight
// does. It returns termemu.ErrOutputTruncated if Truncate is set, joined with
// DrainErr when both are set, as ptyterm's Drain reports them.
func (f *Term) Drain(ctx context.Context) error {
	if f.OnDrain != nil {
		f.OnDrain()
	}
	select {
	case <-f.done:
	case <-ctx.Done():
		return ctx.Err()
	}
	timer := time.NewTimer(f.DrainFor)
	defer timer.Stop()
	select {
	case <-timer.C:
	case <-ctx.Done():
		return ctx.Err()
	}
	if f.Truncate {
		return errors.Join(f.DrainErr, termemu.ErrOutputTruncated)
	}
	return f.DrainErr
}

// emit writes program output and then lets the idle gap pass. A Session flushes
// a held grapheme once the output has been silent for the hold gap; here the gap is
// taken at once, so the fake's output is visible as soon as it is written.
func (f *Term) Emit(text string) {
	_, _ = f.screen.Write([]byte(text))
	f.screen.Flush()
}

// exit ends the program with status. Later calls have no effect.
func (f *Term) Exit(status termemu.ExitStatus) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.exited {
		return
	}
	f.exited = true
	if f.killed && status.Signal == os.Kill {
		status.Killed = true
	}
	f.status = status
	close(f.done)
}

// Resizes returns the sizes Resize was called with, in order.
func (f *Term) Resizes() [][2]int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([][2]int(nil), f.resizes...)
}

func (f *Term) SentSignals() []os.Signal {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]os.Signal(nil), f.signals...)
}

func (f *Term) Written() []TimedWrite {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]TimedWrite(nil), f.writes...)
}
