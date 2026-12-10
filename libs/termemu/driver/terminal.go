package driver

import (
	"context"
	"os"

	"github.com/databricks/cli/libs/termemu"
)

// Terminal is the program under test, as the driver sees it. ptyterm.Session and
// pipeterm.Terminal implement it structurally; tests use a fake.
type Terminal interface {
	// WriteContext sends typed input. It returns early with ctx's error if the
	// program does not take the input before ctx ends.
	WriteContext(ctx context.Context, p []byte) (int, error)
	Resize(cols, rows int) error
	Signal(sig os.Signal) error
	// Kill stops the program as a teardown does. The status it leaves is marked
	// Killed, which Signal(os.Kill) does not do, since that is the caller's signal.
	// A Terminal that cannot kill its program returns an error that matches
	// errors.ErrUnsupported.
	Kill() error
	// Screen returns the screen the program's output is fed to.
	Screen() *termemu.Screen
	// Wait blocks until the program has exited, or until ctx is done. It does
	// not wait for output.
	Wait(ctx context.Context) (termemu.ExitStatus, error)
	// Exited reports the program's status if it has already been reaped. It
	// does not block. A reap that gave no status reports ok false with the
	// wait's error.
	Exited() (status termemu.ExitStatus, ok bool, err error)
	// Drain blocks until the program's output has ended, or until ctx is done.
	// It returns termemu.ErrOutputTruncated if the output was cut off after the
	// exit. The Screen does not change once Drain has returned.
	Drain(ctx context.Context) error
}

// RawLogReporter is an optional extension of Terminal for a terminal that writes
// the program's output to a raw log, which can fail. A failure report of a program
// still running shows the error, since Drain waits for output that has not ended.
type RawLogReporter interface {
	// RawLogError returns the first error the raw log has failed with so far,
	// without waiting for the output.
	RawLogError() error
}

// BoundaryReporter is an optional extension of Terminal, for a terminal that
// knows where the program's writes end. The driver judges a frame at the boundary
// that BoundaryFrame reports, rather than after a quiet gap. A PTY read can split
// a program's write anywhere, so ptyterm does not implement it.
type BoundaryReporter interface {
	// BoundaryFrame returns the frame at the terminal's last boundary, and false
	// while the program's output is between boundaries. withScrollback includes
	// the scrollback in the frame, as a wait with History does. The frame's
	// Generation is the live screen's, see termemu.Screen.Preview.
	BoundaryFrame(withScrollback bool) (*termemu.Snapshot, bool)
}
