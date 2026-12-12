package cmdiotest

import (
	"context"
	"errors"
	"io"
	"maps"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/termemu"
	"github.com/databricks/cli/libs/termemu/driver"
	"github.com/databricks/cli/libs/termemu/pipeterm"
	"github.com/databricks/cli/libs/termemu/termtest"
	"github.com/stretchr/testify/require"
)

const (
	// closeTimeout bounds each of cleanup's two waits for the command to return:
	// after its input is closed, and after its context is canceled. resultTimeout
	// bounds how long Result waits for it. Neither bound is a deadline on the
	// command's own work.
	closeTimeout  = 5 * time.Second
	resultTimeout = 10 * time.Second

	// settleQuiet is how long Settle waits for the screen to stop changing. A
	// keystroke's redraw lands well within it, and the goldens were recorded
	// with this window.
	settleQuiet = 50 * time.Millisecond
)

// Program is a cmdio call running on a pipeterm terminal. Its screen is driven
// through a termemu termtest session, and its result comes back through Result.
type Program[T any] struct {
	*termtest.Session
	t  *testing.T
	pt *pipeterm.Session
	// screenOpts are the options the screen was built with, so a copy of it built
	// from the raw output draws the same way.
	screenOpts []termemu.ScreenOption
	// resp answers the program's terminal queries, when Options.Responder is set.
	resp *responder
	// value and err are written by the command before it returns, so they are
	// read only after the terminal reports completion, which follows the return.
	value T
	err   error
	// returned is closed once the command has returned. Completion follows it
	// later, once the leftover is read, so WaitForExit watches this instead.
	returned chan struct{}
	// leftover is the input the program left unread, read before the input's read
	// end closes; see Options.CaptureLeftover.
	captureLeftover bool
	leftover        []byte
	leftoverErr     error
}

// Options adjusts [StartOnPipetermWith]. The zero value is the harness
// [StartOnPipeterm] runs with.
type Options struct {
	// Env sets environment variables in the command's context (see libs/env).
	// An empty value reads as unset to cmdio's color checks.
	Env map[string]string

	// ColorFromEnv derives cmdio's color capability from Env alone, as a real
	// command does from its environment, instead of from the pinned color
	// terminal. The process environment is not inherited, so the goldens do not
	// depend on the machine running the tests.
	ColorFromEnv bool

	// StdoutNotTTY and StderrNotTTY make cmdio treat the stream as redirected.
	StdoutNotTTY bool
	StderrNotTTY bool

	// StdinTTY makes stdin look like a terminal to cmdio, for the paths that need
	// one, such as a huh field waiting for the terminal's replies. Input still comes
	// from the program's stdin pipe.
	StdinTTY bool

	// CaptureStdout feeds cmdio's stdout into the screen as well, for a program that
	// renders there through cmdio, such as the pager. Stdout and stderr then share
	// one screen, as they do on a real terminal.
	CaptureStdout bool

	// HeaderTemplate and Template are the command's text templates; the pager only
	// pages when Template is set.
	HeaderTemplate string
	Template       string

	// ScreenRows, when positive, replaces the screen's height of
	// cmdio.TestTerminalHeight rows. A line feed on the last row scrolls the first
	// line off the screen, so a program that prints more lines than that needs a
	// taller screen to keep every line. The window size the program is told about
	// does not change.
	ScreenRows int

	// MapNewline maps a line feed to CR LF on every OS. Off Windows the screen
	// already does; on Windows bubbletea does not when its input is a pipe, so the
	// mapping is what a terminal in cooked mode shows.
	MapNewline bool

	// Responder, when non-nil, answers the terminal queries the program writes.
	Responder *Responder

	// CaptureLeftover reads the input the program left unread once it returns; see
	// [Program.Leftover]. It is not supported on Windows.
	CaptureLeftover bool
}

// Responder answers the terminal queries a program writes by writing replies to
// its input. A real terminal answers within milliseconds locally and much later
// over a slow link; a long Delay models the latter.
type Responder struct {
	Delay time.Duration

	// AfterReturn holds every reply until the program has returned, then writes it
	// Delay later, as a terminal over a link slower than the program does. A test
	// whose program quits before its terminal answers uses it, so the replies are
	// unread when it returns however long the test's own steps take. A program that
	// waits for the replies before it returns would wait forever.
	AfterReturn bool

	// Replies overrides the reply for a query name. Queries without an entry get
	// the reply a typical xterm-compatible terminal sends.
	Replies map[string]string
}

type streamsKey struct{}

type streams struct {
	in  io.Reader
	out io.Writer
}

// Streams returns the input and output StartOnPipetermWith wired into ctx, for a
// command that takes its streams as arguments instead of reading them from cmdio
// (e.g. libs/tableview). Output goes to the screen.
func Streams(ctx context.Context) (io.Reader, io.Writer) {
	s := ctx.Value(streamsKey{}).(streams)
	return s.in, s.out
}

// StartOnPipeterm runs fn with cmdio on a pipeterm terminal, as a command runs on
// one: input comes from the program's stdin, and the screen is a fake terminal on
// stderr, so cmdio decides color and prompts as it does on a terminal. Stdout is
// discarded. The variables that bubbletea reads for its terminal queries are cleared,
// since the process's values would change the goldens.
//
// Cleanup closes the input and waits closeTimeout. If the command is still running,
// it cancels the command's context and waits closeTimeout more before failing the
// test, so a command that ignores its context or its input cannot pass silently.
func StartOnPipeterm[T any](t *testing.T, fn func(ctx context.Context) (T, error)) *Program[T] {
	t.Helper()
	return StartOnPipetermWith(t, Options{}, fn)
}

// StartOnPipetermWith is [StartOnPipeterm] with the adjustments in opts.
func StartOnPipetermWith[T any](t *testing.T, opts Options, fn func(ctx context.Context) (T, error)) *Program[T] {
	t.Helper()
	// Off Windows the screen maps a line feed to CR LF, as a terminal does in cooked
	// mode. bubbletea does not, on Windows, when its input is a pipe.
	var screenOpts []termemu.ScreenOption
	if runtime.GOOS != "windows" || opts.MapNewline {
		screenOpts = append(screenOpts, termemu.WithLFMapping())
	}
	rows := cmdio.TestTerminalHeight
	if opts.ScreenRows > 0 {
		rows = opts.ScreenRows
	}
	pt, err := pipeterm.New(cmdio.TestTerminalWidth, rows, screenOpts...)
	require.NoError(t, err, "open input pipe")

	p := &Program[T]{t: t, pt: pt, screenOpts: screenOpts, captureLeftover: opts.CaptureLeftover, returned: make(chan struct{})}
	// The test's context is canceled before cleanup runs, so the command's context
	// does not derive its cancellation from it: cleanup cancels it, after the input
	// has closed.
	ctx, cancel := context.WithCancel(context.WithoutCancel(t.Context()))
	// Bubble Tea decides its terminal queries from these, and its environment is the
	// process's. Clear them so the goldens don't depend on the terminal the tests run
	// in; opts.Env can still set them.
	for _, k := range []string{"SSH_TTY", "WT_SESSION", "TERM_PROGRAM"} {
		ctx = env.Set(ctx, k, "") //nolint:fatcontext // one value per variable, set once before the run
	}
	for k, v := range opts.Env {
		ctx = env.Set(ctx, k, v) //nolint:fatcontext // one value per variable, set once before the run
	}

	var in io.Reader = pt.Stdin()
	if opts.StdinTTY {
		in = cmdio.FakeTTYReader(pt.Stdin())
	}
	stdout := io.Discard
	if opts.CaptureStdout {
		stdout = terminalWriter(pt.Output(), !opts.StdoutNotTTY)
	}
	stderr := terminalWriter(pt.Output(), !opts.StderrNotTTY)
	cio := cmdio.NewTestIOWith(in, stdout, stderr, cmdio.TestOptions{
		StdinTTY:       true,
		StdoutTTY:      !opts.StdoutNotTTY,
		StderrTTY:      !opts.StderrNotTTY,
		Environ:        colorEnviron(opts.Env, opts.ColorFromEnv),
		HeaderTemplate: opts.HeaderTemplate,
		Template:       opts.Template,
	})
	ctx = cmdio.InContext(ctx, cio)
	ctx = context.WithValue(ctx, streamsKey{}, streams{in: pt.Stdin(), out: stderr})

	stop := make(chan struct{})
	if opts.Responder != nil {
		p.resp = newResponder(pt, opts.Responder, p.returned)
		go p.resp.run(stop)
	}
	pt.Run(func() error {
		p.value, p.err = fn(ctx)
		close(p.returned)
		// The program has returned, so nothing more is written to it by the
		// program. The leftover is read here, before pipeterm closes the input's
		// read end.
		close(stop)
		if opts.CaptureLeftover {
			p.leftover, p.leftoverErr = captureLeftover(pt, p.resp)
		}
		return p.err
	})
	p.Session = termtest.New(t, pt, pt.Raw, func() {
		// Closing the input first lets the command see end of input, which is what a
		// command that has finished with its prompts expects. Cancellation is only for
		// a command that does not return on its input.
		_ = pt.CloseInput()
		if !waitDone(t, pt, closeTimeout) {
			cancel()
			if !waitDone(t, pt, closeTimeout) {
				t.Errorf("command did not return within %s of its input closing and its context being canceled; raw output:\n%s", 2*closeTimeout, pt.Raw())
			}
		}
		_ = pt.Close()
	}, driver.Options{SettleWindow: settleQuiet})
	return p
}

// captureLeftover runs on the program's goroutine after the program returns. The
// replies still owed are written first, since the terminal sent them before the
// program returned, and the input's write end is closed so the read stops at the
// end of the buffered bytes instead of blocking on the open pipe.
func captureLeftover(pt *pipeterm.Session, resp *responder) ([]byte, error) {
	if resp != nil {
		resp.finish()
	}
	_ = pt.CloseInput()
	return io.ReadAll(pt.Stdin())
}

// waitDone reports whether the program returns within d. The bound is taken
// from the test's values, not its cancellation, since the test's context is done
// when cleanup runs.
func waitDone(t *testing.T, pt *pipeterm.Session, d time.Duration) bool {
	ctx, stop := context.WithTimeout(context.WithoutCancel(t.Context()), d)
	defer stop()
	_, err := pt.Wait(ctx)
	return err == nil
}

// Result waits for the command to return, and returns its value and error.
func (p *Program[T]) Result() (T, error) {
	p.t.Helper()
	p.waitReturned()
	return p.value, p.err
}

// Leftover returns the input bytes the program left unread when it returned, i.e.
// what a shell would read next. It requires Options.CaptureLeftover and waits for
// the program to return. The replies the responder still owed are written before
// the read.
func (p *Program[T]) Leftover() ([]byte, error) {
	p.t.Helper()
	require.True(p.t, p.captureLeftover, "Leftover requires Options.CaptureLeftover")
	p.waitReturned()
	return p.leftover, p.leftoverErr
}

// waitReturned waits for the command to return, failing the test if it does not
// within resultTimeout.
func (p *Program[T]) waitReturned() {
	p.t.Helper()
	ctx, stop := context.WithTimeout(p.t.Context(), resultTimeout)
	defer stop()
	if _, err := p.pt.Wait(ctx); err != nil {
		p.t.Fatalf("command did not return in %s: %v\n--- screen ---\n%s\n--- raw output ---\n%q", resultTimeout, err, p.Snapshot().Text(), p.Raw())
	}
}

// Type writes text to the program's input verbatim. Input written after the
// program has returned is dropped, as a terminal drops it once the program has
// exited, so a test may type past an early exit and check the goldens that follow.
func (p *Program[T]) Type(text string) {
	p.t.Helper()
	err := p.Driver().Type(p.t.Context(), text)
	if err == nil {
		return
	}
	// The program has returned before pipeterm reports it done: the leftover is
	// read in between, with the input closed, so returned decides.
	select {
	case <-p.returned:
		return
	default:
	}
	if _, exited, _ := p.pt.Exited(); exited {
		return
	}
	p.t.Fatalf("Type(%q): %v", text, err)
}

// WaitForReplies blocks until every query the program has written so far has been
// answered. Call it before typing when the test must not interleave keys with
// replies. It needs Options.Responder.
func (p *Program[T]) WaitForReplies() {
	p.t.Helper()
	require.NotNil(p.t, p.resp, "WaitForReplies requires Options.Responder")
	p.resp.waitAnswered(p.t)
}

// WaitForExit waits up to grace for the command to return and reports whether it
// did. It does not wait for replies the responder still owes or for the input to
// be read. It never fails, so it can wait on a key that a program may ignore.
func (p *Program[T]) WaitForExit(grace time.Duration) bool {
	p.t.Helper()
	select {
	case <-p.returned:
		return true
	case <-time.After(grace):
		return false
	}
}

// WaitForOrExit waits until the screen shows text, and reports true. It reports
// false if the program returns first, e.g. a prompt that is not supported in the
// current environment.
func (p *Program[T]) WaitForOrExit(text string) bool {
	p.t.Helper()
	_, err := p.Driver().WaitFunc(p.t.Context(), func(snap *termemu.Snapshot) bool {
		return strings.Contains(snap.Text(), text)
	}, driver.WaitOptions{})
	if _, ok := errors.AsType[driver.ProgramExitedError](err); ok {
		return false
	}
	if err != nil {
		p.t.Fatalf("WaitForOrExit(%q): %v\n--- captured raw output ---\n%s", text, err, p.Raw())
	}
	return true
}

// colorEnviron returns the environment cmdio decides color from: nil keeps the
// pinned color terminal, otherwise the rows alone decide, as the environment would
// for a real command. The process environment is left out so the goldens don't
// depend on the machine.
func colorEnviron(rows map[string]string, fromEnv bool) map[string]string {
	if !fromEnv {
		return nil
	}
	// Non-nil even for an empty Env, so cmdio reads the rows rather than the pinned
	// terminal.
	m := make(map[string]string, len(rows))
	maps.Copy(m, rows)
	return m
}

// terminalWriter returns w as cmdio sees a terminal when tty is set, and as it is
// otherwise.
func terminalWriter(w io.Writer, tty bool) io.Writer {
	if tty {
		return cmdio.FakeTTY(w)
	}
	return w
}
