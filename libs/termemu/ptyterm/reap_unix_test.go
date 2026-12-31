//go:build unix

package ptyterm

import (
	"context"
	"os"
	"os/exec"
	"os/signal"
	"syscall"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Wait reports a context error when the cancel's KILL succeeded on a child that
// had exited, so the error must not hide the child's exit. The cases name each
// error that Wait can return alongside a child that was reaped.
func TestWaitErrForKeepsExitAndReportsOnlyRealFailures(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want error
	}{
		{name: "clean wait", err: nil, want: nil},
		{name: "child exited with a status", err: &exec.ExitError{}, want: nil},
		{name: "cancel on a child that exited 0", err: context.Canceled, want: nil},
		{name: "deadline on a child that exited 0", err: context.DeadlineExceeded, want: nil},
		{name: "child could not be waited for", err: syscall.ECHILD, want: syscall.ECHILD},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			assert.Equal(t, c.want, waitErrFor(c.err))
		})
	}
}

// autoReapHelperEnv selects the helper run by TestWaitReportsErrorWhenChildIsAutoReaped.
const autoReapHelperEnv = "PTYTERM_AUTOREAP_HELPER"

// With SIGCHLD ignored the kernel reaps the child itself, so Wait fails with ECHILD
// and leaves no ProcessState. That must come back as Wait's error, not as a panic
// in the reap goroutine, which would end the process. The test process cannot ignore
// SIGCHLD for itself, so the scenario runs in a child process.
func TestWaitReportsErrorWhenChildIsAutoReaped(t *testing.T) {
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestAutoReapHelper$")
	cmd.Env = append(os.Environ(), autoReapHelperEnv+"=1")
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, "helper output:\n%s", out)
}

// TestAutoReapHelper runs only in the process started above.
func TestAutoReapHelper(t *testing.T) {
	if os.Getenv(autoReapHelperEnv) == "" {
		t.Skip("run by TestWaitReportsErrorWhenChildIsAutoReaped")
	}
	signal.Ignore(syscall.SIGCHLD)
	s, err := Start(t.Context(), []string{"/bin/sh", "-c", "exit 0"}, Options{})
	require.NoError(t, err)
	_, err = s.Wait(t.Context())
	require.ErrorIs(t, err, syscall.ECHILD)
	require.NoError(t, s.Close())
}
