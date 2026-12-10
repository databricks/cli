//go:build unix

package ptyterm

import (
	"errors"
	"os"
	"os/exec"
	"os/signal"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// windowHelperEnv selects the scenario that TestWithDefaultSignalsHelper runs in
// the child test process.
const windowHelperEnv = "PTYTERM_WINDOW_HELPER"

// A SIGTERM that reaches the harness while it starts a child must not be
// discarded. A harness with the default disposition must die of it, as it would
// have without the start. The signal is sent from inside start, so it arrives in
// the window deterministically; the start is run in a child process, since the
// test would otherwise die of the signal itself.
func TestWithDefaultSignalsDefaultDispositionDiesOfWindowSignal(t *testing.T) {
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestWithDefaultSignalsHelper$")
	cmd.Env = append(os.Environ(), windowHelperEnv+"=default")
	out, err := cmd.CombinedOutput()
	exitErr, ok := errors.AsType[*exec.ExitError](err)
	require.True(t, ok, "the harness must die of SIGTERM, not exit; output:\n%s", out)
	ws, ok := exitErr.Sys().(syscall.WaitStatus)
	require.True(t, ok)
	assert.True(t, ws.Signaled())
	assert.Equal(t, syscall.SIGTERM, ws.Signal(), "output:\n%s", out)
}

// A parent that ignores SIGTERM keeps ignoring it: the signal sent during start is
// caught for the window and dropped, as the restored ignore drops it.
func TestWithDefaultSignalsKeepsParentIgnoreAfterWindow(t *testing.T) {
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestWithDefaultSignalsHelper$")
	cmd.Env = append(os.Environ(), windowHelperEnv+"=ignored")
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, "helper output:\n%s", out)
}

// A parent that installed its own SIGTERM handler gets the signal sent during
// the window exactly once: start must not re-send it.
func TestWithDefaultSignalsHandlerReceivesSignalFromWindow(t *testing.T) {
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestWithDefaultSignalsHelper$")
	cmd.Env = append(os.Environ(), windowHelperEnv+"=handler")
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, "helper output:\n%s", out)
}

// A handler that unregisters after its first receipt takes the signal once and
// the harness lives on. Nothing is re-sent after the window, so the signal cannot
// reach a default disposition the handler has already left.
func TestWithDefaultSignalsHandlerUnregisteredInWindowKeepsRunning(t *testing.T) {
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestWithDefaultSignalsHelper$")
	cmd.Env = append(os.Environ(), windowHelperEnv+"=unregister")
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, "helper output:\n%s", out)
}

// TestWithDefaultSignalsHelper runs only in the child processes started above.
func TestWithDefaultSignalsHelper(t *testing.T) {
	scenario := os.Getenv(windowHelperEnv)
	if scenario == "" {
		t.Skip("run by TestWithDefaultSignalsDefaultDispositionDiesOfWindowSignal")
	}
	var handled chan os.Signal
	switch scenario {
	case "handler":
		handled = make(chan os.Signal, 1)
		signal.Notify(handled, syscall.SIGTERM)
	case "unregister":
		handled = make(chan os.Signal, 1)
		signal.Notify(handled, syscall.SIGTERM)
	case "ignored":
		signal.Ignore(syscall.SIGTERM)
	}

	err := withDefaultSignals(func() error {
		if err := syscall.Kill(os.Getpid(), syscall.SIGTERM); err != nil {
			return err
		}
		if scenario == "unregister" {
			// The handler takes the signal and then unregisters, as a handler that
			// begins a graceful shutdown does, before the window closes.
			select {
			case <-handled:
			case <-time.After(5 * time.Second):
				return errors.New("the handler did not receive the SIGTERM sent during start")
			}
			signal.Stop(handled)
		}
		return nil
	})
	require.NoError(t, err)

	// The default action for a signal sent to the process's own PID can land after
	// the kill returns, on another thread. The bounded sleep lets it end the helper;
	// only surviving the whole wait is a failure, so no fixed-timing assumption
	// decides the result.
	switch scenario {
	case "default":
		time.Sleep(5 * time.Second)
		t.Fatal("the harness survived a SIGTERM sent during start")
	case "unregister":
		// The handler took the signal inside start, and nothing else is due.
		return
	case "ignored":
		return
	}
	select {
	case <-handled:
	case <-time.After(5 * time.Second):
		t.Fatal("the handler did not receive the SIGTERM sent during start")
	}
}
