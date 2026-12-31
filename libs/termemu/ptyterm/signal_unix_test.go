//go:build unix

package ptyterm_test

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"os/signal"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/databricks/cli/libs/termemu/ptyterm"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A command started in the background from a non-interactive shell begins with
// INT and QUIT ignored, and an ignored disposition survives exec. The helper
// below is started with the same signals ignored, so Start must give its child
// the defaults anyway. The list is wider than what a shell sets, so a change
// that resets only some of them is caught. On Linux the helper is also started
// with them blocked, since a blocked signal survives exec too; its Go runtime
// unblocks all but SIGPIPE at startup, so SIGPIPE is the case that checks the
// mask. The SIGPIPE disposition is checked only where cat leaves SIGPIPE alone,
// as GNU cat and the macOS cat do: a Rust-built cat sets SIGPIPE itself at
// startup, whatever it inherited (see startCat).
var inheritedIgnored = []os.Signal{syscall.SIGINT, syscall.SIGQUIT, syscall.SIGHUP, syscall.SIGTERM, syscall.SIGPIPE}

// signalHelperEnv selects the scenario that TestSignalHelper runs in the child
// test process.
const signalHelperEnv = "PTYTERM_SIGNAL_HELPER"

func TestChildStartsWithDefaultSignals(t *testing.T) {
	for _, scenario := range []string{"signal", "ctrl-c", "concurrent"} {
		t.Run(scenario, func(t *testing.T) {
			cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestSignalHelper$")
			cmd.Env = append(os.Environ(), signalHelperEnv+"="+scenario)
			var out bytes.Buffer
			cmd.Stdout = &out
			cmd.Stderr = &out
			require.NoError(t, startBlocked(t, cmd, inheritedIgnored))
			require.NoError(t, cmd.Wait(), "helper output:\n%s", out.String())
		})
	}
}

// TestSignalHelper is not a test on its own: it runs only in the child process
// that TestChildStartsWithDefaultSignals starts, and skips otherwise.
func TestSignalHelper(t *testing.T) {
	scenario := os.Getenv(signalHelperEnv)
	if scenario == "" {
		t.Skip("run by TestChildStartsWithDefaultSignals")
	}
	requireInheritedBlock(t, syscall.SIGPIPE)
	signal.Ignore(inheritedIgnored...)

	switch scenario {
	case "signal":
		// Each signal is sent to the child's pid alone, so the child must die of
		// that signal, not of a leftover ignore.
		for _, sig := range inheritedIgnored {
			s := startCat(t)
			require.NoError(t, s.Signal(sig))
			assertDiedOf(t, s, sig)
		}
	case "ctrl-c":
		// In cooked mode the line discipline turns 0x03 into SIGINT for the
		// foreground group, which is the child's group.
		s := startCat(t)
		_, err := s.Write([]byte{0x03})
		require.NoError(t, err)
		assertDiedOf(t, s, syscall.SIGINT)
	case "concurrent":
		// Starts that overlap must not undo each other's signal setup: a start
		// that reads SIGINT as ignored while another start has just stopped
		// handling it would restore the ignore, and its child would inherit it.
		// Every child must still die of SIGINT.
		// The race needs overlapping starts, not many rounds: without signalMu this
		// fails within these twenty.
		for range 20 {
			var wg sync.WaitGroup
			for range 16 {
				wg.Go(func() { sigintChildDies(t) })
			}
			wg.Wait()
		}
	default:
		t.Fatalf("unknown scenario %q", scenario)
	}

	// Start must leave this process as it found it. Each signal is sent to
	// the process itself; an ignored one does nothing, while a default one
	// would end the helper before the test reports.
	for _, sig := range inheritedIgnored {
		require.NoError(t, syscall.Kill(os.Getpid(), sig.(syscall.Signal)))
	}
}

// sigintChildDies starts a cat, interrupts it, and reports a failure unless it
// ended of SIGINT. It reports with Error rather than require, since it runs on
// its own goroutine.
func sigintChildDies(t *testing.T) {
	s, err := ptyterm.Start(t.Context(), []string{"/bin/cat"}, ptyterm.Options{})
	if err != nil {
		t.Error(err)
		return
	}
	defer func() { _ = s.Close() }()
	if err := s.Signal(syscall.SIGINT); err != nil {
		t.Error(err)
		return
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	status, err := s.Wait(ctx)
	if err != nil {
		t.Errorf("cat must end, not keep running with SIGINT ignored: %v", err)
		return
	}
	if status.Signal != syscall.SIGINT {
		t.Errorf("cat ended with %v, want SIGINT", status)
	}
}

// startCat starts a cat and returns once it echoes a line back. A cat can still
// be setting up its signals right after exec: a Rust-built cat starts with
// SIGPIPE ignored and resets it in main, so a SIGPIPE sent in that window is
// dropped. The terminal echoes the line itself; the second copy is cat's own
// output, so cat is in its read loop by then.
func startCat(t *testing.T) *ptyterm.Session {
	t.Helper()
	s, err := ptyterm.Start(t.Context(), []string{"/bin/cat"}, ptyterm.Options{})
	require.NoError(t, err)
	t.Cleanup(func() { _ = s.Close() })
	const line = "ready"
	_, err = s.Write([]byte(line + "\n"))
	require.NoError(t, err)
	waitForText(t, s, line+"\n"+line)
	return s
}

func assertDiedOf(t *testing.T, s *ptyterm.Session, sig os.Signal) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	status, err := s.Wait(ctx)
	require.NoError(t, err, "cat must end, not keep running with %v ignored", sig)
	assert.Equal(t, sig, status.Signal)
}
