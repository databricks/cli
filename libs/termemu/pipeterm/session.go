// Package pipeterm runs a program as a goroutine of the test process and gives it
// the same surface a PTY session gives a program: typed input, a Screen that
// shows its output, and a status once it returns. It satisfies driver.Terminal
// structurally, as ptyterm.Session does, so this package does not import driver.
//
// The program's input is an os.Pipe. Output is not piped: the program's writes
// go straight into the Screen, so a write has reached the Screen by the time it
// returns. A pipe would leave the bytes in the kernel until a reader copied them,
// and a snapshot taken in between would miss them. A frame is judged at the end of
// a program write (see BoundaryFrame), not after a quiet gap.
//
// Windows: an anonymous pipe has no write deadline, so WriteContext cannot end a
// write that a full input pipe blocks. It blocks until the program reads, whatever
// ctx does, so a caller that writes to a program that may stop reading should not
// rely on the context.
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
var ErrUnsupported error = unsupportedError{}

// unsupportedError matches errors.ErrUnsupported too, so a caller that knows only
// the Terminal interface can tell a kill that cannot happen from one that failed.
type unsupportedError struct{}

func (unsupportedError) Error() string {
	return "pipeterm: a program in the test process cannot be signaled or killed"
}

func (unsupportedError) Is(target error) bool { return target == errors.ErrUnsupported }

// Session is a program running in the test process. It is safe for concurrent
// use: the program writes its output from its own goroutines while the test
// reads the screen.
type Session struct {
	// stdinR and stdinW are the program's input and the test's end of it.
	stdinR, stdinW *os.File
	// writeSem lets one writer at a time use stdinW. WriteContext sets a write
	// deadline on stdinW while it holds the semaphore, so no other write can see
	// that deadline.
	writeSem chan struct{}

	// screen is written under mu, which orders output against the raw log.
	mu     sync.Mutex
	screen *termemu.Screen
	// raw is every byte the program wrote, including bytes written after the
	// screen stopped taking output.
	raw bytes.Buffer
	// returned is set once the program has returned, and closed once Close has
	// run. The screen takes output only before either.
	returned bool
	closed   bool

	// started guards Run. status and doneAt are written by the program's goroutine
	// before done is closed, so Wait and Exited read them after receiving from done.
	started bool
	status  termemu.ExitStatus
	doneAt  time.Time
	done    chan struct{}
}

// New returns a terminal whose screen is cols by rows, built with opts. Run
// starts the program.
func New(cols, rows int, opts ...termemu.ScreenOption) (*Session, error) {
	r, w, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	return &Session{
		stdinR:   r,
		stdinW:   w,
		writeSem: make(chan struct{}, 1),
		screen:   termemu.NewScreen(cols, rows, opts...),
		done:     make(chan struct{}),
	}, nil
}

// Stdin returns the program's input. It is an *os.File because bubbletea can
// stop a blocked read on an *os.File, and not on other readers.
func (s *Session) Stdin() *os.File {
	return s.stdinR
}

// Output returns the writer the program writes its output to. The writes reach
// the Screen until the program returns or the terminal is closed. Later writes
// still land in the raw log, so a failure can show what came after.
func (s *Session) Output() io.Writer {
	return (*output)(s)
}

type output Session

func (o *output) Write(p []byte) (int, error) {
	s := (*Session)(o)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.raw.Write(p)
	if !s.returned && !s.closed {
		_, _ = s.screen.Write(p)
	}
	return len(p), nil
}

// BoundaryFrame returns the frame at the screen's last boundary, and false while
// the screen is between boundaries: a write ended inside an escape sequence, a
// control string or a UTF-8 sequence. The frame is judged here, not after a quiet
// gap, so a prompt that ends mid-line matches as its write returns.
//
// The frame shows the held run as a commit would show it (see
// termemu.Screen.Preview), so the run stays held and a mark in the program's next
// write still joins its base. Its Generation is the live screen's, so a reader can
// tell whether the frame is still current.
func (s *Session) BoundaryFrame(withScrollback bool) (*termemu.Snapshot, bool) {
	return s.screen.Preview(withScrollback)
}

// Run starts fn in a goroutine. A non-nil error from fn ends the program with
// exit code 1. Run may be called once, and not after Close.
func (s *Session) Run(fn func() error) {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		panic("pipeterm: Run called after Close")
	}
	if s.started {
		s.mu.Unlock()
		panic("pipeterm: Run called twice")
	}
	s.started = true
	s.mu.Unlock()
	go func() {
		err := fn()
		s.mu.Lock()
		s.returned = true
		// The output has ended, so the run is final. The screen commits what it still
		// holds, as a PTY's end of output does.
		s.screen.Flush()
		s.mu.Unlock()
		if err != nil {
			s.status.Code = 1
		}
		s.doneAt = time.Now()
		// Completion is published before the read end closes. Closing a pipe's read
		// end can block on Windows until the write end is closed too, and a waiter
		// for the program must not be held up by that.
		close(s.done)
		// The read end closes only once fn has returned, so the program never reads
		// from a closed pipe.
		_ = s.stdinR.Close()
	}()
}

// CloseInput ends the program's input: once it has read what is buffered, its
// reads return io.EOF.
func (s *Session) CloseInput() error {
	return s.stdinW.Close()
}

// Close stops the screen taking output and closes it. It does not wait for the
// program: a caller that needs the program's last output waits with Wait first.
// The Screen stays readable after Close. A terminal whose Run never started
// closes its input's read end here, since no goroutine will.
func (s *Session) Close() error {
	_ = s.stdinW.Close()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	s.closed = true
	if !s.started {
		_ = s.stdinR.Close()
	}
	return s.screen.Close()
}

// Screen returns the screen the program's output is fed to. The screen does not
// change once Drain has returned, so a snapshot read after Drain has all the
// output.
func (s *Session) Screen() *termemu.Screen {
	return s.screen
}

// Raw returns every byte the program wrote, including bytes written after the
// screen stopped taking output.
func (s *Session) Raw() []byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	return bytes.Clone(s.raw.Bytes())
}

// ErrReturned is returned for input written after the program has returned.
var ErrReturned = errors.New("pipeterm: the program has returned and takes no more input")

// Write sends p to the program as typed input. It waits as long as the
// program's input stays full, and fails with ErrReturned once the program has
// returned.
func (s *Session) Write(p []byte) (int, error) {
	s.writeSem <- struct{}{}
	defer func() { <-s.writeSem }()
	if s.hasReturned() {
		return 0, ErrReturned
	}
	return s.stdinW.Write(p)
}

// hasReturned reports whether the program has returned. Input written after that
// would sit in the pipe until its read end closes, which comes later, so a write
// checks this first rather than relying on the pipe to fail.
func (s *Session) hasReturned() bool {
	select {
	case <-s.done:
		return true
	default:
		return false
	}
}

// WriteContext sends p to the program as typed input. If the program does not
// take all of it before ctx ends, it returns the bytes taken and ctx's error.
// The wait is ended by a write deadline, which an anonymous pipe has only on
// Unix. On Windows a full pipe blocks until the program reads it, and ctx is not
// checked while it does (see the package documentation). It fails with
// ErrReturned once the program has returned.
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
	if s.hasReturned() {
		return 0, ErrReturned
	}
	// AfterFunc runs in its own goroutine, so fired lets us wait for the deadline
	// to be set before it is cleared.
	fired := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		defer close(fired)
		_ = s.stdinW.SetWriteDeadline(time.Now())
	})
	n, err := s.stdinW.Write(p)
	if !stop() {
		<-fired
		_ = s.stdinW.SetWriteDeadline(time.Time{})
	}
	if err != nil && ctx.Err() != nil && errors.Is(err, os.ErrDeadlineExceeded) {
		return n, ctx.Err()
	}
	return n, err
}

// Resize changes the size of the screen. Nothing is signaled: a program in the
// test process learns its size from its caller, not from the terminal.
func (s *Session) Resize(cols, rows int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.screen.Resize(cols, rows)
	return nil
}

// Signal is not supported; see ErrUnsupported.
func (s *Session) Signal(os.Signal) error {
	return ErrUnsupported
}

// Kill is not supported; see ErrUnsupported.
func (s *Session) Kill() error {
	return ErrUnsupported
}

// Wait blocks until the program has returned, or until ctx ends. It does not
// wait for the terminal to be closed.
func (s *Session) Wait(ctx context.Context) (termemu.ExitStatus, error) {
	select {
	case <-s.done:
	case <-ctx.Done():
		// Both cases can be ready once ctx has ended. A program that returned in
		// time must not lose that pick to ctx's error.
		select {
		case <-s.done:
		default:
			return termemu.ExitStatus{}, ctx.Err()
		}
	}
	// The return time decides, as ptyterm's reap time does, so a program that
	// returned after the deadline does not pass because the waiter ran late.
	if d, ok := ctx.Deadline(); ok && s.doneAt.After(d) {
		return termemu.ExitStatus{}, context.DeadlineExceeded
	}
	return s.status, nil
}

// Exited reports the status once the program has returned. It does not block.
func (s *Session) Exited() (status termemu.ExitStatus, ok bool, err error) {
	select {
	case <-s.done:
		return s.status, true, nil
	default:
		return termemu.ExitStatus{}, false, nil
	}
}

// Drain waits for the program to return. The screen takes no output after
// that, so once Drain returns the screen is final.
func (s *Session) Drain(ctx context.Context) error {
	select {
	case <-s.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
