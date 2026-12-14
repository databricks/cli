package cmdio

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"maps"

	tea "charm.land/bubbletea/v2"
	"github.com/databricks/cli/libs/flags"
)

// TestTerminalWidth and TestTerminalHeight are the virtual terminal
// dimensions [NewTestIO] reports to bubbletea via a synthetic WindowSizeMsg.
// They match what the cmdiotest harness expects when rendering the screen.
const (
	TestTerminalWidth  = 120
	TestTerminalHeight = 40
)

// NewTestIO returns a cmdIO with prompt support forced on regardless of
// whether in/out/err are TTYs, and a fixed terminal size pre-queued for
// bubbletea. It exists so tests can drive prompts through the real
// [RunPrompt] / [Secret] / [SelectOrdered] entry points by wiring their own
// streams; without forcing capabilities, the SupportsPrompt() gate would
// reject non-TTY streams.
//
// Tests must build their cmdIO with NewTestIO, [NewTestIOWith] or [SetupTest],
// not with [NewIO] and [FakeTTY] writers: NewIO reads the process environment
// (NO_COLOR, TERM), so its result depends on the machine or CI runner.
func NewTestIO(in io.Reader, out, err io.Writer) *cmdIO {
	return NewTestIOWith(in, out, err, TestOptions{PromptSupported: true})
}

// NewTestIOWith is NewTestIO with the streams' terminal and color status
// chosen by opts instead of forced on. It is environment-independent for the
// same reason as NewTestIO.
func NewTestIOWith(in io.Reader, out, err io.Writer, opts TestOptions) *cmdIO {
	return &cmdIO{
		capabilities:   opts.capabilities(),
		outputFormat:   flags.OutputText,
		headerTemplate: opts.HeaderTemplate,
		template:       opts.Template,
		in:             in,
		out:            out,
		err:            err,
		// Pre-queue a WindowSizeMsg. bubbletea's auto-detection (tty.go:
		// checkResize) returns early unless the err writer is an *os.File
		// that passes term.IsTerminal, which test streams rarely are.
		// Without this the standard renderer runs with width=0 and produces
		// stale cells on shrinking redraws.
		teaWindowSize: &tea.WindowSizeMsg{Width: TestTerminalWidth, Height: TestTerminalHeight},
	}
}

// testColorEnviron and testNoColorEnviron pin the environment color is
// decided from in test streams that are terminals, so results don't depend on
// the machine's CI, NO_COLOR or TERM.
var (
	testColorEnviron   = termenvEnv{"TERM": "xterm-256color"}
	testNoColorEnviron = termenvEnv{"TERM": "xterm-256color", "NO_COLOR": "1"}
)

type Test struct {
	Done context.CancelFunc

	Stdin  *bufio.Writer
	Stdout *bufio.Reader
	Stderr *bufio.Reader
}

type TestOptions struct {
	// PromptSupported makes all three streams terminals, so prompts work as
	// they do in an interactive shell. If false (default), prompting fails as
	// it would in a non-interactive environment (e.g., CI).
	PromptSupported bool
	// StdinTTY, StdoutTTY and StderrTTY make one stream a terminal, for tests
	// of what a command does when only some streams are redirected.
	StdinTTY, StdoutTTY, StderrTTY bool
	// NoColor turns color off on the terminal streams, as NO_COLOR does. It
	// applies on top of Environ too.
	NoColor bool
	// Environ, when set, decides color and TERM=dumb the way a real command
	// does, from these variables instead of a pinned color terminal. The
	// color pins use it to cover NO_COLOR, CLICOLOR, CI and TERM.
	Environ map[string]string
	// HeaderTemplate and Template are the command's text templates, as
	// cmd/root sets them from command annotations. [RenderIterator] pages
	// only when Template is set and a pager is supported.
	HeaderTemplate string
	Template       string
}

// capabilities returns the terminal capabilities opts describes.
func (o TestOptions) capabilities() Capabilities {
	environ := testColorEnviron
	if o.NoColor {
		environ = testNoColorEnviron
	}
	c := Capabilities{
		stdinIsTTY:  o.PromptSupported || o.StdinTTY,
		stdoutIsTTY: o.PromptSupported || o.StdoutTTY,
		stderrIsTTY: o.PromptSupported || o.StderrTTY,
	}
	if o.Environ != nil {
		environ = termenvEnv(maps.Clone(o.Environ))
		if o.NoColor {
			environ["NO_COLOR"] = "1"
		}
		c.dumb = o.Environ["TERM"] == "dumb"
	}
	return c.withTerminalColor(environ)
}

// SetupTest creates a cmdio context with pipes for stdin/stdout/stderr.
// This is useful for testing interactive I/O operations.
//
// By default, IsPromptSupported returns false for the test context because
// pipes are not TTYs. To test prompt logic, pass TestOptions{PromptSupported: true}.
func SetupTest(ctx context.Context, opts TestOptions) (context.Context, *Test) {
	rin, win := io.Pipe()
	rout, wout := io.Pipe()
	rerr, werr := io.Pipe()

	cmdio := &cmdIO{
		capabilities: opts.capabilities(),
		in:           rin,
		out:          wout,
		err:          werr,
		// As in NewTestIO: bubbletea can't detect the size of a pipe, and v2
		// draws nothing at width 0.
		teaWindowSize: &tea.WindowSizeMsg{Width: TestTerminalWidth, Height: TestTerminalHeight},
	}

	ctx, cancel := context.WithCancel(ctx)
	ctx = InContext(ctx, cmdio)

	// Wait for context to be done, so we can drain stdin and close the pipes.
	go func() {
		<-ctx.Done()
		rin.Close()
		wout.Close()
		werr.Close()
	}()

	return ctx, &Test{
		Done:   cancel,
		Stdin:  bufio.NewWriter(win),
		Stdout: bufio.NewReader(rout),
		Stderr: bufio.NewReader(rerr),
	}
}

// NewTestContextWithStdout creates a cmdio context that captures stdout output.
// Stderr is discarded. Use this for testing data output and results.
func NewTestContextWithStdout(ctx context.Context) (context.Context, *bytes.Buffer) {
	stdout := &bytes.Buffer{}
	cmdIO := NewIO(ctx, flags.OutputText, nil, stdout, io.Discard, "", "")
	return InContext(ctx, cmdIO), stdout
}

// NewTestContextWithStderr creates a cmdio context that captures stderr output.
// Stdout is discarded. Use this for testing diagnostics, logs, and error messages.
func NewTestContextWithStderr(ctx context.Context) (context.Context, *bytes.Buffer) {
	stderr := &bytes.Buffer{}
	cmdIO := NewIO(ctx, flags.OutputText, nil, io.Discard, stderr, "", "")
	return InContext(ctx, cmdIO), stderr
}
