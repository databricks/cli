package cmdio

import (
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"sync"
	"sync/atomic"

	tea "charm.land/bubbletea/v2"
	"github.com/databricks/cli/libs/flags"
)

// ErrCtrlC is returned when the user cancels a TUI prompt with Ctrl+C. The
// "^C" string matches the historical wire format; goldens depend on it.
var ErrCtrlC = errors.New("^C")

// runTUI runs a tea.Program through cmdIO's tea program slot so spinners and
// pagers can't fight a prompt for the terminal. Blocks until the model quits.
func (c *cmdIO) runTUI(ctx context.Context, m tea.Model) (tea.Model, error) {
	opts := []tea.ProgramOption{
		tea.WithInput(c.in),
		tea.WithColorProfile(teaColorProfile(c.capabilities, c.capabilities.termColor && c.capabilities.stderrIsTTY)),
		// Ctrl+C is delivered as a key event so the model can return ErrCtrlC.
		tea.WithoutSignalHandler(),
	}
	// NewTestIO sets a synthetic window size because bubbletea's auto-detect
	// doesn't fire on pipe-backed streams. It must be set up front: Run
	// renders the first frame before any sent message arrives.
	opts = append(opts, teaContextOptions(ctx, c.err, c.teaWindowSize)...)
	p := NewTeaProgram(m, c.in, c.err, nil, opts...)
	c.acquireTeaProgram(p)
	defer c.releaseTeaProgram()
	return p.Run()
}

// cmdIO is the private instance, that is not supposed to be accessed
// outside of `cmdio` package. Use the public package-level functions
// to access the inner state.
//
// Stream Architecture:
//   - in:  stdin for user input (prompts, confirmations)
//   - out: stdout for data output (JSON, tables, command results)
//   - err: stderr for interactive UI (prompts, spinners, logs, diagnostics)
//
// This separation enables piping stdout while maintaining interactivity:
//
//	databricks clusters list --output json | jq  # User sees prompts, jq gets JSON
type cmdIO struct {
	capabilities   Capabilities
	outputFormat   flags.Output
	headerTemplate string
	template       string
	in             io.Reader
	out            io.Writer
	err            io.Writer

	// Bubble Tea program lifecycle management
	teaMu      sync.Mutex
	teaProgram *tea.Program
	teaDone    chan struct{}

	// teaWindowSize, when non-nil, is delivered to the tea.Program before any
	// user input is processed. Set by NewTestIO and SetupTest so pipe-backed
	// test runs receive a synthetic WindowSizeMsg; nil in production.
	teaWindowSize *tea.WindowSizeMsg

	// errWriter caches the wrapper LogString writes through; see stderrWriter.
	errWriter atomic.Pointer[stderrWrapper]

	// errMu serializes the plain writes to err (logs, diagnostics, prompts), which goroutines
	// such as the deploy's parallel resource workers issue concurrently, while err need not be
	// safe for concurrent writes. Bubble Tea programs write err directly: they need the
	// stream itself, and only one runs at a time.
	errMu sync.Mutex
}

// lockedWriter serializes writes to w with mu.
type lockedWriter struct {
	mu *sync.Mutex
	w  io.Writer
}

func (l lockedWriter) Write(b []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Write(b)
}

// lockedErr returns err with writes serialized by errMu.
func (c *cmdIO) lockedErr() io.Writer {
	return lockedWriter{mu: &c.errMu, w: c.err}
}

// stderrWrapper holds the writer stderrWriter caches. Interfaces can't be
// stored in an atomic.Pointer directly.
type stderrWrapper struct {
	w io.Writer
}

// stderrWriter returns err wrapped to match its color support. Color follows
// the stderr capability flag, as the Bubble Tea programs drawing on stderr do.
// Capabilities don't change over the cmdIO's life, so the wrapper is built on
// first use and kept. Two concurrent first callers build equivalent wrappers
// and one wins; this avoids a lock just to get the wrapper.
func (c *cmdIO) stderrWriter() io.Writer {
	if w := c.errWriter.Load(); w != nil {
		return w.w
	}
	w := &stderrWrapper{w: rendererFor(c.capabilities, c.capabilities.termColor && c.capabilities.stderrIsTTY).Writer(c.lockedErr())}
	c.errWriter.CompareAndSwap(nil, w)
	return c.errWriter.Load().w
}

func NewIO(ctx context.Context, outputFormat flags.Output, in io.Reader, out, err io.Writer, headerTemplate, template string) *cmdIO {
	// Cobra's writers may already be cmdio wrappers, from an earlier run of the
	// same command. The cmdIO keeps the raw streams so output is not rewritten twice.
	out, err = unwrapWriter(out), unwrapWriter(err)
	// Styled output written outside a Bubble Tea program needs VT processing
	// on Windows consoles. Temporary; see enableVirtualTerminalProcessing.
	for _, w := range []io.Writer{out, err} {
		if f, ok := w.(*os.File); ok {
			enableVirtualTerminalProcessing(f)
		}
	}
	return &cmdIO{
		capabilities:   newCapabilities(ctx, in, out, err),
		outputFormat:   outputFormat,
		headerTemplate: headerTemplate,
		template:       template,
		in:             in,
		out:            out,
		err:            err,
	}
}

func IsPromptSupported(ctx context.Context) bool {
	c := fromContext(ctx)
	return c.capabilities.SupportsPrompt()
}

// DiscardInput discards what was typed at the stdin terminal but not read
// yet, so that a prompt asked after a long-running command reads only what is
// typed after the question.
func DiscardInput(ctx context.Context) error {
	c := fromContext(ctx)
	f, ok := c.in.(*os.File)
	if !ok || !c.capabilities.stdinIsTTY {
		return nil
	}
	return discardInput(f)
}

// IsInputTTY reports whether stdin is a terminal, so that a user can type
// input into the command. Unlike IsPromptSupported, it does not depend on
// stderr or TERM=dumb, which only matter for rendering prompts, and it accepts
// MSYS2 pty pipes, which carry line input but not keystrokes.
func IsInputTTY(ctx context.Context) bool {
	c := fromContext(ctx)
	return c.capabilities.stdinIsTTY
}

// IsPagerSupported reports whether stdin, stdout, and stderr are all interactive
// terminals. This is the requirement for a full-screen or navigable output
// program: unlike IsPromptSupported it also checks stdout, so it returns false
// when stdout is piped or redirected.
func IsPagerSupported(ctx context.Context) bool {
	c := fromContext(ctx)
	return c.capabilities.SupportsPager()
}

// HasTerminal reports whether stdin, stdout or stderr is a terminal. Unlike
// GetInteractiveMode it ignores TERM=dumb.
func HasTerminal(ctx context.Context) bool {
	c := fromContext(ctx)
	return c.capabilities.stdinIsTTY || c.capabilities.stdoutIsTTY || c.capabilities.stderrIsTTY
}

// SupportsColor returns true if the given writer supports colored output.
func SupportsColor(ctx context.Context, w io.Writer) bool {
	c := fromContext(ctx)
	return c.capabilities.SupportsColor(w)
}

// GetInteractiveMode returns the interactive mode based on terminal capabilities.
// Returns one of: InteractiveModeFull, InteractiveModeOutputOnly, or InteractiveModeNone.
func GetInteractiveMode(ctx context.Context) InteractiveMode {
	c := fromContext(ctx)
	return c.capabilities.InteractiveMode()
}

// NewSpinner creates a new spinner for displaying progress indicators.
// The returned spinner should be closed when done to release resources.
//
// Example:
//
//	sp := cmdio.NewSpinner(ctx)
//	defer sp.Close()
//	for i := range 100 {
//		sp.Update(fmt.Sprintf("processing item %d", i))
//		time.Sleep(100 * time.Millisecond)
//	}
//
// The spinner automatically degrades in non-interactive terminals (no output).
// Context cancellation will automatically close the spinner.
func NewSpinner(ctx context.Context, opts ...SpinnerOption) *spinner {
	c := fromContext(ctx)
	return c.NewSpinner(ctx, opts...)
}

type cmdIOType int

var cmdIOKey cmdIOType

func InContext(ctx context.Context, io *cmdIO) context.Context {
	return context.WithValue(ctx, cmdIOKey, io)
}

// HasIO reports whether a cmdIO is set on this context. Commands can assume it
// is (the root command's PersistentPreRunE installs it), but code that can run
// before or without that hook (e.g. cobra resolves --help and bare invocations
// before running hooks) must check first to avoid the panic in fromContext.
func HasIO(ctx context.Context) bool {
	_, ok := ctx.Value(cmdIOKey).(*cmdIO)
	return ok
}

func fromContext(ctx context.Context) *cmdIO {
	io, ok := ctx.Value(cmdIOKey).(*cmdIO)
	if !ok {
		panic("no cmdIO found in the context. Please report it as an issue")
	}
	return io
}

// Mocks the context with a cmdio object that discards all output.
func MockDiscard(ctx context.Context) context.Context {
	return InContext(ctx, &cmdIO{
		capabilities: Capabilities{
			stdinIsTTY:  false,
			stdoutIsTTY: false,
			stderrIsTTY: false,
		},
		outputFormat: flags.OutputText,
		in:           io.NopCloser(strings.NewReader("")),
		out:          io.Discard,
		err:          io.Discard,
	})
}

// acquireTeaProgram waits for any existing tea.Program to finish, then registers the new one.
// This ensures only one tea.Program runs at a time (e.g., sequential spinners).
func (c *cmdIO) acquireTeaProgram(p *tea.Program) {
	c.teaMu.Lock()
	defer c.teaMu.Unlock()

	// Wait for existing program to finish
	// Receive with teaMu released: releaseTeaProgram locks teaMu to close
	// teaDone, so waiting while holding it would deadlock. Loop because another
	// acquirer may register a new program before the lock is reacquired.
	for c.teaDone != nil {
		done := c.teaDone
		c.teaMu.Unlock()
		<-done
		c.teaMu.Lock()
	}

	// Register new program
	c.teaProgram = p
	c.teaDone = make(chan struct{})
}

// releaseTeaProgram signals that the current tea.Program has finished.
func (c *cmdIO) releaseTeaProgram() {
	c.teaMu.Lock()
	defer c.teaMu.Unlock()

	if c.teaDone != nil {
		close(c.teaDone)
		c.teaDone = nil
	}
	c.teaProgram = nil
}

// Wait blocks until any active tea.Program finishes.
// This should be called before command termination to ensure terminal state is restored.
func Wait(ctx context.Context) {
	c := fromContext(ctx)
	c.teaMu.Lock()
	done := c.teaDone
	c.teaMu.Unlock()

	if done != nil {
		<-done
	}
}
