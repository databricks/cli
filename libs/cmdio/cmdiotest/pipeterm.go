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
	"github.com/databricks/cli/libs/termemu/pipeterm"
	"github.com/databricks/cli/libs/termemu/termtest"
	"github.com/stretchr/testify/require"
)

const (
	// closeTimeout bounds how long the command may take to return once its input
	// is closed, and resultTimeout how long Result waits for it.
	closeTimeout  = 5 * time.Second
	resultTimeout = 10 * time.Second
)

// Program is a cmdio call running on a pipeterm terminal. Its screen is driven
// through termtest, and its result comes back through Result.
type Program[T any] struct {
	*termtest.Session
	t *testing.T
	// done is closed after value and err are set, before the command returns.
	done  chan struct{}
	value T
	err   error
}

// StartOnPipeterm runs fn with cmdio on a pipeterm terminal, as a command runs on
// one: input comes from the program's stdin, and the screen is a fake terminal on
// stderr, so cmdio decides color and prompts as it does on a terminal. Stdout is
// discarded. The variables that bubbletea reads for its terminal queries are cleared,
// since the process's values would change the goldens.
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

	p := &Program[T]{t: t, done: make(chan struct{})}
	ctx := t.Context()
	for _, k := range []string{"SSH_TTY", "WT_SESSION", "TERM_PROGRAM"} {
		ctx = env.Set(ctx, k, "") //nolint:fatcontext // one value per variable, set once before the run
	}
	pt.Run(func() error {
		cio := cmdio.NewTestIOWith(pt.Stdin(), io.Discard, cmdio.FakeTTY(pt.Output()), cmdio.TestOptions{PromptSupported: true})
		p.value, p.err = fn(cmdio.InContext(ctx, cio))
		close(p.done)
		return p.err
	})
	p.Session = termtest.New(t, pt, pt.Raw, func() {
		_ = pt.CloseInput()
		select {
		case <-p.done:
		case <-time.After(closeTimeout):
			t.Logf("command did not return in %s; raw output:\n%s", closeTimeout, pt.Raw())
		}
		_ = pt.Close()
	})
	return p
}

// Result waits for the command to return, and returns its value and error.
func (p *Program[T]) Result() (T, error) {
	p.t.Helper()
	select {
	case <-p.done:
		return p.value, p.err
	case <-time.After(resultTimeout):
		p.t.Fatalf("command did not return in %s\n--- screen ---\n%s", resultTimeout, p.Snapshot().Text())
		var zero T
		return zero, nil
	}
}
