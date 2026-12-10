//go:build linux || darwin

package cmdio

import (
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/cli/libs/termemu/ptyterm"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// openTerminal returns the two ends of a new pseudo-terminal: what is written
// to the controller is typed at the terminal.
func openTerminal(t *testing.T) (controller, terminal *os.File) {
	controller, terminal, err := ptyterm.Open(80, 24)
	if err != nil {
		t.Skipf("no pseudo-terminal: %v", err)
	}
	t.Cleanup(func() {
		_ = controller.Close()
		_ = terminal.Close()
	})
	return controller, terminal
}

// waitForInput waits until a line typed at the terminal can be read.
func waitForInput(t *testing.T, terminal *os.File) {
	require.Eventually(t, func() bool {
		n, err := ptyterm.PendingInput(terminal)
		return err == nil && n > 0
	}, 5*time.Second, 10*time.Millisecond, "the typed line did not arrive")
}

func TestDiscardInput(t *testing.T) {
	controller, terminal := openTerminal(t)
	ctx := InContext(t.Context(), NewIO(t.Context(), flags.OutputText, terminal, io.Discard, io.Discard, "", ""))

	_, err := controller.WriteString("typed ahead\n")
	require.NoError(t, err)
	waitForInput(t, terminal)
	require.NoError(t, DiscardInput(ctx))

	_, err = controller.WriteString("answer\n")
	require.NoError(t, err)
	waitForInput(t, terminal)
	line, err := readLine(terminal)
	require.NoError(t, err)
	assert.Equal(t, "answer", line)
}

// waitForEcho waits until the terminal echoed s, which it does once it took
// what was typed, also a line not ended by Enter yet. The master is read on a
// goroutine: on darwin a master from ptyterm.Open is not pollable, so it has no
// read deadline to bound the wait with.
func waitForEcho(t *testing.T, controller *os.File, s string) {
	t.Helper()
	chunks := make(chan []byte)
	done := make(chan struct{})
	t.Cleanup(func() { close(done) })
	go func() {
		defer close(chunks)
		buf := make([]byte, 64)
		for {
			n, err := controller.Read(buf)
			if n > 0 {
				select {
				case chunks <- append([]byte(nil), buf[:n]...):
				case <-done:
					return
				}
			}
			if err != nil {
				return
			}
		}
	}()
	var echoed []byte
	timeout := time.After(5 * time.Second)
	for !strings.Contains(string(echoed), s) {
		select {
		case chunk, ok := <-chunks:
			if !ok {
				t.Fatalf("the terminal closed before it echoed %q", s)
			}
			echoed = append(echoed, chunk...)
		case <-timeout:
			t.Fatalf("the terminal did not echo %q; it echoed %q", s, echoed)
		}
	}
}

// A line typed without Enter is discarded too, so the Enter that ends the
// answer does not end it.
func TestDiscardInputOfAPartialLine(t *testing.T) {
	controller, terminal := openTerminal(t)
	ctx := InContext(t.Context(), NewIO(t.Context(), flags.OutputText, terminal, io.Discard, io.Discard, "", ""))

	_, err := controller.WriteString("typed ahead")
	require.NoError(t, err)
	waitForEcho(t, controller, "typed ahead")
	require.NoError(t, DiscardInput(ctx))

	_, err = controller.WriteString("answer\n")
	require.NoError(t, err)
	waitForInput(t, terminal)
	line, err := readLine(terminal)
	require.NoError(t, err)
	assert.Equal(t, "answer", line)
}

// What was typed before the question was printed does not answer it, even
// when nothing discarded it before the question.
func TestAskCancelableAfterQuestion(t *testing.T) {
	controller, terminal := openTerminal(t)
	ctx := InContext(t.Context(), NewIO(t.Context(), flags.OutputText, terminal, io.Discard, io.Discard, "", ""))
	_, err := controller.WriteString("typed ahead\n")
	require.NoError(t, err)
	waitForInput(t, terminal)

	type answer struct {
		line string
		err  error
	}
	answers := make(chan answer, 1)
	go func() {
		line, _, err := AskCancelableAfterQuestion(ctx, "Question", "")
		answers <- answer{line, err}
	}()
	// The line typed ahead is discarded once the question is printed.
	require.Eventually(t, func() bool {
		n, err := ptyterm.PendingInput(terminal)
		return err == nil && n == 0
	}, 5*time.Second, time.Millisecond)
	_, err = controller.WriteString("answer\n")
	require.NoError(t, err)

	select {
	case a := <-answers:
		require.NoError(t, a.err)
		assert.Equal(t, "answer", a.line)
	case <-time.After(5 * time.Second):
		t.Fatal("the question was not answered")
	}
}

// A pipe is not a terminal: nothing is discarded.
func TestDiscardInputOfAPipe(t *testing.T) {
	r, w, err := os.Pipe()
	require.NoError(t, err)
	t.Cleanup(func() { _ = r.Close(); _ = w.Close() })
	ctx := InContext(t.Context(), NewIO(t.Context(), flags.OutputText, r, io.Discard, io.Discard, "", ""))

	_, err = w.WriteString("typed ahead\n")
	require.NoError(t, err)
	require.NoError(t, DiscardInput(ctx))
	line, err := readLine(r)
	require.NoError(t, err)
	assert.Equal(t, "typed ahead", line)
}
