package ptyterm

import (
	"context"
	"errors"
	"fmt"
	"image/color"
	"io"
	"os"
	"os/exec"
	"sync"
	"sync/atomic"
	"time"

	"github.com/charmbracelet/x/xpty"

	"github.com/databricks/cli/libs/termemu"
)

const (
	defaultCols = 120
	defaultRows = 40
	defaultTerm = "xterm-256color"
	// defaultHoldGap is the silence after which a printable run that the
	// screen still holds is committed, so a prompt without a newline shows up.
	defaultHoldGap = 20 * time.Millisecond

	// rawTailSize bounds RawTail. The last output is what a failing test
	// needs; keeping all of it would make long-running sessions expensive.
	rawTailSize = 4 << 10
)

// ErrUnsupported is returned by the functions in this package on platforms
// where the PTY session is not implemented yet. It wraps xpty.ErrUnsupported,
// so errors.Is matches either.
var ErrUnsupported = fmt.Errorf("ptyterm: %w", xpty.ErrUnsupported)

// ErrOutputTruncated is returned by Drain when the terminal stayed open after the
// child exited, and the drain gave up on it (see drainIdle and drainLimit). The
// drain cannot tell a silent holder of the terminal from output still on its way,
// so the output may be incomplete.
var ErrOutputTruncated = termemu.ErrOutputTruncated

// truncatedMarker ends RawTail when the drain gave up after the exit and the pump
// has finished. It is for a person reading the bytes. Drain reports the same case
// as ErrOutputTruncated, whether or not the tail has the marker.
const truncatedMarker = "\n[ptyterm: the terminal stayed open after exit]\n"

// Options configures Start. The zero value runs the command at 120x40 with
// TERM=xterm-256color, a scrubbed copy of the environment, and stdout on the
// PTY.
type Options struct {
	// Cols and Rows are the initial size. Zero means 120 and 40.
	Cols, Rows int
	// Term is the TERM the child sees, unless Env sets TERM. Empty means
	// xterm-256color.
	Term string
	// Env is the child environment. Nil means ScrubEnv(os.Environ()) without its
	// TERM. If Env has no TERM, Term is appended to it; a TERM in Env wins.
	Env []string
	// Dir is the working directory of the child. Empty means the current one.
	Dir string
	// Stdout, if set, receives the child's stdout instead of the PTY. Stdin and
	// stderr stay on the PTY. Unix only.
	//
	// It is an *os.File because exec copies any other writer through a pipe, and
	// a grandchild that inherited that pipe would hold the drain open past its
	// cutoff. An *os.File is handed to the child as is.
	Stdout *os.File
	// RawLog, if set, receives a copy of every byte read from the PTY. Use it
	// to see the escape sequences the screen had to interpret. Writes run on the
	// output pump, outside the lock that guards the Screen, so a slow writer
	// delays output but not Resize. A writer that blocks holds the pump, which
	// delays Drain and Close, since both wait for the pump to stop. Use a writer
	// that returns promptly, such as a file.
	RawLog io.Writer
	// TextFilter, if set, rewrites printable text before the screen lays it
	// out, so a replacement is wrapped as its own text is. See
	// termemu.WithTextFilter. It is applied to the screen only, not to RawLog
	// or Stdout.
	TextFilter func(string) string
	// HoldGap is how long the output must be silent before the screen commits
	// a printable run that is still held, so that a prompt without a newline
	// becomes visible. Zero means 20 ms, and a negative value makes Start fail. The
	// run is committed at the gap, so a value split by a longer pause is not
	// replaced by TextFilter.
	HoldGap time.Duration
	// Foreground and Background are the colors the screen reports for OSC 10 and
	// 11 queries, see termemu.WithDefaultColors. Nil keeps the screen's dark default.
	Foreground, Background color.Color
}

// Session is a running program attached to a PTY and to a Screen that shows
// what the PTY displays. It is safe for concurrent use.
type Session struct {
	cmd    *exec.Cmd
	pty    *xpty.UnixPty
	master *os.File
	// replies is a second descriptor on the master that carries the screen's
	// answers to queries. It has its own write deadline, which WriteContext
	// never sets, so a deadline for typed input cannot drop an answer.
	replies *os.File
	// writeSem holds the turn of the one WriteContext call that may set the
	// master's write deadline; see WriteContext.
	writeSem chan struct{}
	screen   *termemu.Screen
	// holdGap is the output silence after which the pump flushes the screen.
	holdGap time.Duration
	rawLog  io.Writer

	// ingest is held while the output pump feeds the screen and while Resize
	// changes it. Holding it in Resize means output is never written into a
	// screen whose size does not match the one the child was told about.
	ingest sync.Mutex
	// tail keeps the last rawTailSize bytes of output. The screen writes it under
	// ingest, so it is current with the screen.
	tail *termemu.Tail

	// readMu guards the master's read deadline and the fields below it.
	// Close sets stopping before it interrupts the pump, so a deadline the pump
	// arms afterwards cannot undo the interruption.
	readMu   sync.Mutex
	exitedAt time.Time // zero until the child has exited
	// quietFrom is when the output last went quiet: the exit, or the end of the
	// last read that returned output. The drain's silence bound counts from it.
	quietFrom time.Time
	// drainEnd is when the drain gives up, once the child has exited.
	drainEnd time.Time
	// drainLimit is the cap on the drain after the exit; see drainLimit in
	// session_unix.go.
	drainLimit time.Duration
	// deadline is the read deadline last armed. A timeout on an earlier deadline
	// is stale, see timeoutResumes.
	deadline time.Time
	stopping bool
	// leaderReaped is set once reap has collected the child. From then on the
	// child's group ID is not the child's to signal; see signalGroup.
	leaderReaped bool

	// pumpDone is closed when the output pump has finished, at the PTY's end or
	// when the drain gave up. truncated is written before it is closed.
	pumpDone  chan struct{}
	truncated bool
	// readErr is an unexpected master read error, which is not truncation. It
	// is written before pumpDone is closed, like truncated.
	readErr error
	// rawErr is the first error from RawLog. The pump keeps running after it,
	// so the child is not blocked, and Drain reports the error. The pump writes
	// it while the program runs, so rawMu guards it; see RawLogError.
	rawMu  sync.Mutex
	rawErr error
	// exited is closed once the child has been reaped. status, waitErr and
	// reapedAt are written before it is closed.
	exited   chan struct{}
	status   termemu.ExitStatus
	waitErr  error
	reapedAt time.Time

	// closeFn runs teardown once and returns its result to every Close call.
	closeFn func() error
	// harnessTerm and harnessKill are set before the harness signals the group
	// with TERM or KILL. callerTerm and callerKill are set before Signal sends
	// TERM or KILL. The status reaped afterwards is marked Killed only for a
	// signal the harness sent and the caller did not (see harnessStatus).
	harnessTerm, harnessKill atomic.Bool
	callerTerm, callerKill   atomic.Bool
}

// maxSize is the largest column or row count. The PTY stores the window size
// in two uint16 fields (struct winsize), so larger values cannot be set.
const maxSize = 1<<16 - 1

// checkSize rejects sizes the PTY cannot hold. It runs before any allocation
// sized by cols or rows, because the screen panics on a negative count.
func checkSize(cols, rows int) error {
	if cols < 1 || cols > maxSize || rows < 1 || rows > maxSize {
		return fmt.Errorf("ptyterm: size %dx%d out of range: cols and rows must each be 1..%d", cols, rows, maxSize)
	}
	return nil
}

// Write sends p to the child as typed input. It waits as long as the child's
// input queue stays full; use WriteContext to bound the wait. A WriteContext
// whose context ends can also end a Write that is blocked at the time, which
// then returns os.ErrDeadlineExceeded.
func (s *Session) Write(p []byte) (int, error) {
	return s.master.Write(p)
}

// WriteContext sends p to the child as typed input. If the child does not take
// all of it before ctx ends, it returns the bytes taken so far and ctx's error.
// A child that does not read fills the PTY input queue, after a few kilobytes,
// and a larger write then blocks in the kernel. The wait is ended by a write
// deadline on the master, which the runtime poller honors, so the blocked write
// returns and the goroutine does not leak.
//
// The deadline is shared by all writes on the master, so WriteContext calls take
// turns: a call that cannot start before its ctx ends returns that error without
// setting a deadline. A plain Write does not take a turn, see Write. The screen's
// answers to queries are written on another descriptor, so they are not affected.
func (s *Session) WriteContext(ctx context.Context, p []byte) (int, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	select {
	case s.writeSem <- struct{}{}:
	case <-ctx.Done():
		return 0, ctx.Err()
	}
	defer func() { <-s.writeSem }()
	// AfterFunc runs in its own goroutine, so fired lets us wait for the deadline
	// to be set before it is cleared.
	fired := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		defer close(fired)
		_ = s.master.SetWriteDeadline(time.Now())
	})
	n, err := s.master.Write(p)
	if !stop() {
		<-fired
		_ = s.master.SetWriteDeadline(time.Time{})
	}
	if err != nil && ctx.Err() != nil && errors.Is(err, os.ErrDeadlineExceeded) {
		return n, ctx.Err()
	}
	return n, err
}

// Resize changes the size of the screen and of the PTY, which delivers
// SIGWINCH to the child. The screen changes first, so output the child writes
// in response to SIGWINCH lands in the new geometry.
func (s *Session) Resize(cols, rows int) error {
	if err := checkSize(cols, rows); err != nil {
		return err
	}
	s.ingest.Lock()
	defer s.ingest.Unlock()
	s.screen.Resize(cols, rows)
	return s.pty.Resize(cols, rows)
}

// Screen returns the screen the child's output is rendered into. The screen
// keeps changing while the child runs; take a Snapshot to read it.
func (s *Session) Screen() *termemu.Screen {
	return s.screen
}

// RawTail returns the last 4 KiB of output as the child wrote it, escape
// sequences included. If the drain gave up after the child exited and the pump
// has finished, the bytes end with a marker line. A caller must not rely on the
// marker: Drain reports the same case whether or not the tail has it.
func (s *Session) RawTail() []byte {
	tail := s.tail.Bytes()

	// Receiving from pumpDone is what makes the truncated flag safe to read: the
	// pump writes it before closing pumpDone.
	select {
	case <-s.pumpDone:
		if s.truncated {
			tail = append(tail, truncatedMarker...)
		}
	default:
	}
	return tail
}

// Wait returns how the child ended once the child has been reaped. It does not
// wait for output, so a descendant that inherited the terminal cannot hold the
// status back. Wait returns early with ctx's error if ctx ends first, without
// stopping the child. A call whose deadline passed before the reap gets
// DeadlineExceeded, since the status came too late to count.
func (s *Session) Wait(ctx context.Context) (termemu.ExitStatus, error) {
	select {
	case <-s.exited:
	case <-ctx.Done():
		// Once the deadline has passed, both cases can be ready and select picks one
		// at random. A status reaped in time must not lose that pick, so the exit is
		// checked before ctx's error is returned.
		select {
		case <-s.exited:
		default:
			return termemu.ExitStatus{}, ctx.Err()
		}
	}
	// The reap time decides, so a late status does not pass on the tie.
	if d, ok := ctx.Deadline(); ok && s.reapedAt.After(d) {
		return termemu.ExitStatus{}, context.DeadlineExceeded
	}
	return s.status, s.waitErr
}

// Exited returns the status once the child has been reaped, without blocking.
// A reap that failed before it collected the child has no status: ok is false and
// err is the wait's error. The result is the same on every call.
func (s *Session) Exited() (status termemu.ExitStatus, ok bool, err error) {
	select {
	case <-s.exited:
		if s.waitErr != nil {
			return termemu.ExitStatus{}, false, s.waitErr
		}
		return s.status, true, nil
	default:
		return termemu.ExitStatus{}, false, nil
	}
}

// RawLogError returns the first error from RawLog recorded so far, wrapped as
// Drain reports it, or nil. Unlike Drain it does not wait for the output, so a
// caller can see a failed write while the program still runs.
func (s *Session) RawLogError() error {
	s.rawMu.Lock()
	defer s.rawMu.Unlock()
	if s.rawErr == nil {
		return nil
	}
	return fmt.Errorf("writing raw log: %w", s.rawErr)
}

// Drain waits until the output has ended: the PTY reached its end, or the drain
// gave up after drainIdle of silence following the exit, or at drainLimit after
// it. In the last case Drain reports ErrOutputTruncated.
// That case needs a terminal that outlives its leader, which is Linux. darwin
// revokes the terminal when the leader exits, so a descendant's descriptor fails
// and the PTY ends at once: Drain reports nil there, even while a descendant
// keeps running. If the PTY failed for
// any other reason, Drain reports that error, wrapped, and the output may be
// missing for a reason the caller must not blame on late output. If RawLog
// failed, Drain reports its first write error, since the caller asked for those
// bytes and would otherwise get a capture that is silently short. Each outcome
// that happened is reported, joined, so a RawLog failure does not hide the
// truncation and the other way round; errors.Is finds each one. Once Drain
// returns, no more output reaches the Screen, so a snapshot taken then has all of
// it. Resize can still change the Screen's size. Drain returns early with ctx's
// error if ctx ends first, and gives the same result on every call.
func (s *Session) Drain(ctx context.Context) error {
	select {
	case <-s.pumpDone:
	case <-ctx.Done():
		return ctx.Err()
	}
	// The output has ended, so the held run is final.
	s.screen.Flush()
	var errs []error
	if s.readErr != nil {
		errs = append(errs, fmt.Errorf("read from terminal failed: %w", s.readErr))
	}
	if err := s.RawLogError(); err != nil {
		errs = append(errs, err)
	}
	if s.truncated {
		errs = append(errs, ErrOutputTruncated)
	}
	return errors.Join(errs...)
}
