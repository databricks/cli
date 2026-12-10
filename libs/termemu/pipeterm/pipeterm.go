// Package pipeterm runs a program as a goroutine of the test process and gives it
// the same surface a PTY session gives a program: typed input, a Screen that
// shows its output, and a status once it returns. It satisfies driver.Terminal
// structurally, as ptyterm.Session does, so this package does not import tape.
//
// The program's input is an os.Pipe. Output is not piped: the program's writes
// go straight into the Screen, so a write has reached the Screen by the time it
// returns. A pipe would leave the bytes in the kernel until a reader copied them,
// and a snapshot taken in between would miss them. A frame is judged at the end of
// a program write (see BoundaryFrame), not after a quiet gap.
package pipeterm

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"sync"
	"time"

	"github.com/databricks/cli/libs/termemu"
)

// ErrUnsupported is returned for what a goroutine cannot do: it cannot be
// signaled or killed. A program that must stop does so through its own context.
var ErrUnsupported = errors.New("pipeterm: a program in the test process cannot be signaled or killed")

// resizeAt is a Resize call and how many bytes the screen had taken before it.
type resizeAt struct {
	at         int
	cols, rows int
}

// Terminal is a program running in the test process. It is safe for concurrent
// use: the program writes its output from its own goroutines while the test
// reads the screen.
type Terminal struct {
	cols, rows int
	screenOpts []termemu.ScreenOption

	// stdinR and stdinW are the program's input and the test's end of it.
	stdinR, stdinW *os.File
	// writeSem lets one writer at a time use stdinW. WriteContext sets a write
	// deadline on stdinW while it holds the semaphore, so no other write can see
	// that deadline.
	writeSem chan struct{}

	// screen is written under mu, which orders output against the reads and the
	// raw log.
	mu     sync.Mutex
	screen *termemu.Screen
	// raw is every byte the program wrote, including bytes written after the
	// screen stopped taking output.
	raw bytes.Buffer
	// screenAt is how many bytes of raw the screen has taken. The screen stops
	// taking output once the program returns or the terminal is closed.
	screenAt int
	// replay is the screen read from the first replayAt bytes of raw, see
	// replayLocked.
	replay   *termemu.Snapshot
	replayAt int
	// resizes are the Resize calls, each with the bytes the screen had taken when it
	// was made, so a replay resizes at the same point in the output.
	resizes []resizeAt
	// returned is set once the program has returned, and closed once Close has
	// run. The screen takes output only before either.
	returned bool
	closed   bool

	// started guards Run. status and done are written by the program's goroutine
	// before done is closed, so Wait and Exited read them after receiving from
	// done.
	started bool
	status  termemu.ExitStatus
	done    chan struct{}
}

// New returns a terminal whose screen is cols by rows, built with opts. Run
// starts the program.
func New(cols, rows int, opts ...termemu.ScreenOption) (*Terminal, error) {
	r, w, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	return &Terminal{
		cols:       cols,
		rows:       rows,
		screenOpts: opts,
		stdinR:     r,
		stdinW:     w,
		writeSem:   make(chan struct{}, 1),
		screen:     termemu.NewScreen(cols, rows, opts...),
		done:       make(chan struct{}),
	}, nil
}

// Stdin returns the program's input. It is an *os.File because bubbletea can
// stop a blocked read on an *os.File, and not on other readers.
func (t *Terminal) Stdin() *os.File {
	return t.stdinR
}

// Output returns the writer the program writes its output to. The writes reach
// the Screen until the program returns or the terminal is closed. Later writes
// still land in the raw log, so a failure can show what came after.
func (t *Terminal) Output() io.Writer {
	return (*output)(t)
}

type output Terminal

func (o *output) Write(p []byte) (int, error) {
	t := (*Terminal)(o)
	t.mu.Lock()
	defer t.mu.Unlock()
	t.raw.Write(p)
	if !t.returned && !t.closed {
		_, _ = t.screen.Write(p)
		t.screenAt = t.raw.Len()
	}
	return len(p), nil
}

// BoundaryFrame returns the frame at the screen's last boundary, with its trailing
// run shown, and false while the screen is between boundaries: a write ended inside
// an escape sequence, a control string or a UTF-8 sequence. Frames are judged here,
// not after a quiet gap, so a prompt that ends mid-line matches as its write returns.
// The run stays held on the screen, so a mark in the program's next write still joins
// a base that this frame shows.
func (t *Terminal) BoundaryFrame() (*termemu.Snapshot, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	snap, pending := t.screen.Observe()
	if snap.Generation != t.screen.Boundary() {
		return nil, false
	}
	if !pending {
		return snap, true
	}
	return t.replayLocked(), true
}

// Run starts fn in a goroutine. A non-nil error from fn ends the program with
// exit code 1. Run may be called once.
func (t *Terminal) Run(fn func() error) {
	t.mu.Lock()
	if t.started {
		t.mu.Unlock()
		panic("pipeterm: Run called twice")
	}
	t.started = true
	t.mu.Unlock()
	go func() {
		err := fn()
		t.mu.Lock()
		t.returned = true
		// The output has ended, so the run is final. The screen commits what it still
		// holds, as a PTY's end of output does.
		t.screen.Flush()
		t.mu.Unlock()
		if err != nil {
			t.status.Code = 1
		}
		// The read end closes only once fn has returned, so the program never reads
		// from a closed pipe. On Windows Close waits for a read still blocked on
		// the pipe, which CloseInput ends.
		_ = t.stdinR.Close()
		close(t.done)
	}()
}

// CloseInput ends the program's input: once it has read what is buffered, its
// reads return io.EOF.
func (t *Terminal) CloseInput() error {
	return t.stdinW.Close()
}

// Close stops the screen taking output and closes it. It does not wait for the
// program: a caller that needs the program's last output waits with Wait first.
// The Screen stays readable after Close.
func (t *Terminal) Close() error {
	_ = t.stdinW.Close()
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed {
		return nil
	}
	t.closed = true
	return t.screen.Close()
}

// Screen returns the screen the program's output is fed to. The screen does not
// change once Drain has returned, so a snapshot read after Drain has all the
// output.
func (t *Terminal) Screen() *termemu.Screen {
	return t.screen
}

// Snapshot returns the screen as a capture shows it. It is Preview: a capture
// and a poll read the same screen, so a capture between two writes of one
// grapheme does not split it.
func (t *Terminal) Snapshot() *termemu.Snapshot {
	return t.Preview()
}

// Preview returns the screen with its trailing run committed, as a poll sees it.
// The live screen keeps the run held: a commit between two writes of one grapheme
// would start a new cell for the mark that follows, such as a variation selector.
// While a run is held, the view is read from a replay of the bytes the screen has
// taken. Once the terminal is closed the live screen is final, and it is returned as
// it is.
func (t *Terminal) Preview() *termemu.Snapshot {
	t.mu.Lock()
	defer t.mu.Unlock()
	snap, pending := t.screen.Observe()
	if !pending {
		return snap
	}
	return t.replayLocked()
}

// replayLocked returns the screen with its trailing run committed, built by
// replaying the bytes the screen has taken into a second screen, with each resize
// made at the point it was made. The screen gives the same snapshot for any split of
// its bytes, so the replay is the live screen with its run committed at the end of
// its output. It is reused until the screen takes more output or is resized. The
// caller holds t.mu.
func (t *Terminal) replayLocked() *termemu.Snapshot {
	if t.replay != nil && t.replayAt == t.screenAt {
		return t.replay
	}
	s := termemu.NewScreen(t.cols, t.rows, t.screenOpts...)
	defer func() { _ = s.Close() }()
	raw, at := t.raw.Bytes(), 0
	for _, r := range t.resizes {
		_, _ = s.Write(raw[at:r.at])
		s.Resize(r.cols, r.rows)
		at = r.at
	}
	_, _ = s.Write(raw[at:t.screenAt])
	s.Flush()
	t.replay, t.replayAt = s.Snapshot(), t.screenAt
	return t.replay
}

// Raw returns every byte the program wrote, including bytes written after the
// screen stopped taking output.
func (t *Terminal) Raw() []byte {
	t.mu.Lock()
	defer t.mu.Unlock()
	return bytes.Clone(t.raw.Bytes())
}

// Write sends p to the program as typed input. It waits as long as the
// program's input stays full.
func (t *Terminal) Write(p []byte) (int, error) {
	t.writeSem <- struct{}{}
	defer func() { <-t.writeSem }()
	return t.stdinW.Write(p)
}

// WriteContext sends p to the program as typed input. If the program does not
// take all of it before ctx ends, it returns the bytes taken and ctx's error.
// The wait is ended by a write deadline, which an anonymous pipe has only on
// Unix. On Windows a full pipe blocks until the program reads it.
func (t *Terminal) WriteContext(ctx context.Context, p []byte) (int, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	select {
	case t.writeSem <- struct{}{}:
	case <-ctx.Done():
		return 0, ctx.Err()
	}
	defer func() { <-t.writeSem }()
	// AfterFunc runs in its own goroutine, so fired lets us wait for the deadline
	// to be set before it is cleared.
	fired := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		defer close(fired)
		_ = t.stdinW.SetWriteDeadline(time.Now())
	})
	n, err := t.stdinW.Write(p)
	if !stop() {
		<-fired
		_ = t.stdinW.SetWriteDeadline(time.Time{})
	}
	if err != nil && ctx.Err() != nil && errors.Is(err, os.ErrDeadlineExceeded) {
		return n, ctx.Err()
	}
	return n, err
}

// Resize changes the size of the screen. Nothing is signaled: a program in the
// test process learns its size from its caller, not from the terminal.
func (t *Terminal) Resize(cols, rows int) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.screen.Resize(cols, rows)
	if !t.closed {
		t.resizes = append(t.resizes, resizeAt{at: t.screenAt, cols: cols, rows: rows})
		t.replay = nil
	}
	return nil
}

// Signal is not supported; see ErrUnsupported.
func (t *Terminal) Signal(os.Signal) error {
	return ErrUnsupported
}

// Kill is not supported; see ErrUnsupported.
func (t *Terminal) Kill() error {
	return ErrUnsupported
}

// Wait blocks until the program has returned, or until ctx ends. It does not
// wait for the terminal to be closed.
func (t *Terminal) Wait(ctx context.Context) (termemu.ExitStatus, error) {
	select {
	case <-t.done:
		return t.status, nil
	case <-ctx.Done():
		// Both cases can be ready once ctx has ended. A program that returned in
		// time must not lose that pick to ctx's error.
		select {
		case <-t.done:
			return t.status, nil
		default:
			return termemu.ExitStatus{}, ctx.Err()
		}
	}
}

// Exited reports the status once the program has returned. It does not block.
func (t *Terminal) Exited() (status termemu.ExitStatus, ok bool, err error) {
	select {
	case <-t.done:
		return t.status, true, nil
	default:
		return termemu.ExitStatus{}, false, nil
	}
}

// Drain waits for the program to return. The screen takes no output after
// that, so once Drain returns the screen is final.
func (t *Terminal) Drain(ctx context.Context) error {
	select {
	case <-t.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// RawLogError is always nil. The raw log is an in-memory buffer, which does not
// fail.
func (t *Terminal) RawLogError() error {
	return nil
}
