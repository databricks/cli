package cmdiotest

import (
	"context"
	"io"
	"runtime"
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
	// closeTimeout bounds how long the command may take to return once its input
	// is closed and its context canceled, and resultTimeout how long Result waits
	// for it. Neither bound is a deadline on the command's own work.
	closeTimeout  = 5 * time.Second
	resultTimeout = 10 * time.Second
)

// Program is a cmdio call running on a pipeterm terminal. Its screen is driven
// through termtest, and its result comes back through Result.
type Program[T any] struct {
	*termtest.Session
	t  *testing.T
	pt *pipeterm.Terminal
	// value and err are written by the command before it returns, so they are
	// read only after the terminal reports completion, which follows the return.
	value T
	err   error
}

// StartOnPipeterm runs fn with cmdio on a pipeterm terminal, as a command runs on
// one: input comes from the program's stdin, and the screen is a fake terminal on
// stderr, so cmdio decides color and prompts as it does on a terminal. Stdout is
// discarded. The variables that bubbletea reads for its terminal queries are cleared,
// since the process's values would change the goldens.
//
// The command's context is canceled at cleanup. Cleanup then closes the input and
// fails the test if the command has not returned within closeTimeout, so a command
// that ignores its context or its input cannot pass silently.
func StartOnPipeterm[T any](t *testing.T, fn func(ctx context.Context) (T, error)) *Program[T] {
	t.Helper()
	// Off Windows the screen maps a line feed to CR LF, as a terminal does in cooked
	// mode. bubbletea does not, on Windows, when its input is a pipe.
	var screenOpts []termemu.ScreenOption
	if runtime.GOOS != "windows" {
		screenOpts = append(screenOpts, termemu.WithLFMapping())
	}
	pt, err := pipeterm.New(cmdio.TestTerminalWidth, cmdio.TestTerminalHeight, screenOpts...)
	require.NoError(t, err, "open input pipe")

	p := &Program[T]{t: t, pt: pt}
	ctx, cancel := context.WithCancel(t.Context())
	for _, k := range []string{"SSH_TTY", "WT_SESSION", "TERM_PROGRAM"} {
		ctx = env.Set(ctx, k, "") //nolint:fatcontext // one value per variable, set once before the run
	}
	pt.Run(func() error {
		cio := cmdio.NewTestIOWith(pt.Stdin(), io.Discard, cmdio.FakeTTY(pt.Output()), cmdio.TestOptions{PromptSupported: true})
		p.value, p.err = fn(cmdio.InContext(ctx, cio))
		return p.err
	})
	p.Session = termtest.New(t, pt, pt.Raw, func() {
		// Closing the input first lets the command see end of input, which is what a
		// command that has finished with its prompts expects. Cancellation is only for
		// a command that does not return on its input.
		_ = pt.CloseInput()
		if !waitReturned(t, pt, closeTimeout) {
			cancel()
			if !waitReturned(t, pt, closeTimeout) {
				t.Errorf("command did not return within %s of its input closing and its context being canceled; raw output:\n%s", 2*closeTimeout, pt.Raw())
			}
		}
		_ = pt.Close()
	}, driver.Options{})
	return p
}

// waitReturned reports whether the program returns within d. The bound is taken
// from the test's values, not its cancellation, since the test's context is done
// when cleanup runs.
func waitReturned(t *testing.T, pt *pipeterm.Terminal, d time.Duration) bool {
	ctx, stop := context.WithTimeout(context.WithoutCancel(t.Context()), d)
	defer stop()
	_, err := pt.Wait(ctx)
	return err == nil
}

// Result waits for the command to return, and returns its value and error.
func (p *Program[T]) Result() (T, error) {
	p.t.Helper()
	ctx, stop := context.WithTimeout(p.t.Context(), resultTimeout)
	defer stop()
	if _, err := p.pt.Wait(ctx); err != nil {
		p.t.Fatalf("command did not return in %s\n--- screen ---\n%s", resultTimeout, p.Snapshot().Text())
		var zero T
		return zero, err
	}
	return p.value, p.err
}
