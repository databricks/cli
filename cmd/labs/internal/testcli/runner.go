// Package testcli runs the CLI in-process from cmd/labs tests, so a debugger
// can step through the command. It imports the whole CLI, so only tests
// import it.
package testcli

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/databricks/cli/cmd"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/stretchr/testify/require"
)

type Runner struct {
	t    *testing.T
	ctx  context.Context
	args []string

	// Set by RunBackground.
	stdout lockedBuffer
	stderr lockedBuffer
	stdinW *io.PipeWriter
	done   chan struct{}
}

// lockedBuffer is written by a background command while the test reads it
// from WaitForTextPrinted.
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

func NewRunner(t *testing.T, ctx context.Context, args ...string) *Runner {
	return &Runner{t: t, ctx: ctx, args: args}
}

func (r *Runner) Run() (bytes.Buffer, bytes.Buffer, error) {
	var stdout, stderr bytes.Buffer
	cli := cmd.New(r.ctx)
	cli.SetOut(&stdout)
	cli.SetErr(&stderr)
	err := cli.Execute(r.ctx, r.args)
	return stdout, stderr, err
}

func (r *Runner) RunAndExpectOutput(heredoc string) {
	r.t.Helper()
	stdout, stderr, err := r.Run()
	require.NoError(r.t, err, "stderr: %s", stderr.String())
	require.Equal(r.t, cmdio.Heredoc(heredoc), strings.TrimSpace(stdout.String()))
}

func (r *Runner) RunAndParseJSON(v any) {
	r.t.Helper()
	stdout, stderr, err := r.Run()
	require.NoError(r.t, err, "stderr: %s", stderr.String())
	require.NoError(r.t, json.Unmarshal(stdout.Bytes(), v))
}

// RunBackground starts the command with its stdin fed by SendText. At test
// end it closes stdin, cancels the command and waits for it to return, so the
// goroutine never outlives the test.
func (r *Runner) RunBackground() {
	stdinR, stdinW := io.Pipe()
	r.stdinW = stdinW
	r.done = make(chan struct{})

	cli := cmd.New(r.ctx)
	cli.SetOut(&r.stdout)
	cli.SetErr(&r.stderr)
	cli.SetIn(stdinR)

	ctx, cancel := context.WithCancel(r.ctx)
	go func() {
		defer close(r.done)
		_ = cli.Execute(ctx, r.args)
	}()

	r.t.Cleanup(func() {
		stdinW.Close()
		cancel()
		<-r.done
	})
}

// WaitForTextPrinted fails the test unless the background command prints text
// to stdout within timeout.
func (r *Runner) WaitForTextPrinted(text string, timeout time.Duration) {
	r.t.Helper()
	require.Eventually(r.t, func() bool {
		return strings.Contains(r.stdout.String(), text)
	}, timeout, 50*time.Millisecond, "command did not print %q\nstdout: %s\nstderr: %s", text, &r.stdout, &r.stderr)
}

func (r *Runner) SendText(text string) {
	_, err := r.stdinW.Write([]byte(text + "\n"))
	require.NoError(r.t, err)
}
