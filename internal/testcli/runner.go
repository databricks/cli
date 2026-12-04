package testcli

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"strings"
	"sync"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/databricks/cli/cmd"
	"github.com/databricks/cli/internal/testutil"
	"github.com/databricks/cli/libs/cmdio"
)

// Helper for running the root command in the background.
// It ensures that the background goroutine terminates upon
// test completion through canceling the command context.
type Runner struct {
	testutil.TestingT

	args   []string
	stdout lockedBuffer
	stderr lockedBuffer
	stdinR *io.PipeReader
	stdinW *io.PipeWriter

	ctx context.Context

	errch <-chan error

	Verbose bool
}

// lockedBuffer is written by the goroutines draining a background command's
// output while the test reads it from WaitForTextPrinted.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func (r *Runner) WaitForTextPrinted(text string, timeout time.Duration) {
	r.eventually(func() bool {
		currentStdout := r.stdout.String()
		return strings.Contains(currentStdout, text)
	}, timeout, 50*time.Millisecond)
}

func (r *Runner) WithStdin() {
	reader, writer := io.Pipe()
	r.stdinR = reader
	r.stdinW = writer
}

func (r *Runner) CloseStdin() {
	if r.stdinW == nil {
		panic("no standard input configured")
	}
	r.stdinW.Close()
}

func (r *Runner) SendText(text string) {
	if r.stdinW == nil {
		panic("no standard input configured")
	}
	_, err := r.stdinW.Write([]byte(text + "\n"))
	if err != nil {
		panic("Failed to write to t.stdinW")
	}
}

func (r *Runner) RunBackground() {
	stdoutR, stdoutW := io.Pipe()
	stderrR, stderrW := io.Pipe()

	cli := cmd.New(r.ctx)
	cli.SetOut(stdoutW)
	cli.SetErr(stderrW)
	if r.stdinW != nil {
		cli.SetIn(r.stdinR)
	}

	errch := make(chan error)
	ctx, cancel := context.WithCancel(r.ctx)

	// Drain both pipes until EOF so the command never blocks on a write.
	var wg sync.WaitGroup
	wg.Go(func() { _, _ = io.Copy(&r.stdout, stdoutR) })
	wg.Go(func() { _, _ = io.Copy(&r.stderr, stderrR) })

	// Run command in background.
	go func() {
		err := cli.Execute(ctx, r.args)
		if err != nil {
			if r.Verbose {
				r.Logf("Error running command: %s", err)
			}
		}

		// Close pipes to signal EOF.
		stdoutW.Close()
		stderrW.Close()

		// Wait for the drain goroutines to finish now that
		// the pipes they're reading from have closed.
		wg.Wait()

		if out := r.stdout.String(); out != "" {
			scanner := bufio.NewScanner(strings.NewReader(out))
			for scanner.Scan() {
				if r.Verbose {
					r.Logf("[databricks stdout]: %s", scanner.Text())
				}
			}
		}

		if out := r.stderr.String(); out != "" {
			scanner := bufio.NewScanner(strings.NewReader(out))
			for scanner.Scan() {
				if r.Verbose {
					r.Logf("[databricks stderr]: %s", scanner.Text())
				}
			}
		}

		// Make caller aware of error.
		errch <- err
		close(errch)
	}()

	// Ensure command terminates upon test completion (success or failure).
	r.Cleanup(func() {
		// Signal termination of command.
		cancel()
		// Wait for goroutine to finish.
		<-errch
	})

	r.errch = errch
}

func (r *Runner) Run() (bytes.Buffer, bytes.Buffer, error) {
	r.Helper()
	var stdout, stderr bytes.Buffer

	cli := cmd.New(r.ctx)
	cli.SetOut(&stdout)
	cli.SetErr(&stderr)

	if r.Verbose {
		r.Logf("  args: %s", strings.Join(r.args, ", "))
	}

	err := cli.Execute(r.ctx, r.args)
	if err != nil {
		if r.Verbose {
			r.Logf(" error: %s", err)
		}
	}

	if stdout.Len() > 0 {
		// Make a copy of the buffer such that it remains "unread".
		scanner := bufio.NewScanner(bytes.NewBuffer(stdout.Bytes()))
		for scanner.Scan() {
			if r.Verbose {
				r.Logf("stdout: %s", scanner.Text())
			}
		}
	}

	if stderr.Len() > 0 {
		// Make a copy of the buffer such that it remains "unread".
		scanner := bufio.NewScanner(bytes.NewBuffer(stderr.Bytes()))
		for scanner.Scan() {
			if r.Verbose {
				r.Logf("stderr: %s", scanner.Text())
			}
		}
	}

	return stdout, stderr, err
}

// Like [require.Eventually] but errors if the underlying command has failed.
func (r *Runner) eventually(condition func() bool, waitFor, tick time.Duration, msgAndArgs ...any) {
	r.Helper()
	ch := make(chan bool, 1)

	timer := time.NewTimer(waitFor)
	defer timer.Stop()

	ticker := time.NewTicker(tick)
	defer ticker.Stop()

	// Ensure all the goroutines created by this function are cleaned up.
	// If we do not have this check it is possible that multiple goroutines are created,
	// one of them returns and the test terminates. In that scenario if any of the other
	// goroutines use the *testing.T interface, the resulting panic will bring down the
	// entire test runner.
	var wg sync.WaitGroup
	defer wg.Wait()

	// Closed when this function returns to release any condition goroutine still
	// blocked sending into the size-1 [ch]. Without it, a timeout leaves in-flight
	// senders stuck forever and the deferred [wg.Wait] deadlocks. The defer order
	// matters: [close] runs before [wg.Wait] (defers run last-in-first-out).
	done := make(chan struct{})
	defer close(done)

	// Kick off condition check immediately.
	wg.Go(func() {
		select {
		case ch <- condition():
		case <-done:
		}
	})

	for tick := ticker.C; ; {
		select {
		case err := <-r.errch:
			require.Fail(r, "Command failed", err)
			return
		case <-timer.C:
			require.Fail(r, "Condition never satisfied", msgAndArgs...)
			return
		case <-tick:
			tick = nil
			wg.Go(func() {
				select {
				case ch <- condition():
				case <-done:
				}
			})
		case v := <-ch:
			if v {
				return
			}
			tick = ticker.C
		}
	}
}

func (r *Runner) RunAndExpectOutput(heredoc string) {
	r.Helper()
	stdout, _, err := r.Run()
	require.NoError(r, err)
	require.Equal(r, cmdio.Heredoc(heredoc), strings.TrimSpace(stdout.String()))
}

func (r *Runner) RunAndParseJSON(v any) {
	r.Helper()
	stdout, _, err := r.Run()
	require.NoError(r, err)
	err = json.Unmarshal(stdout.Bytes(), &v)
	require.NoError(r, err)
}

func NewRunner(t testutil.TestingT, ctx context.Context, args ...string) *Runner {
	return &Runner{
		TestingT: t,

		ctx:     ctx,
		args:    args,
		Verbose: true,
	}
}
