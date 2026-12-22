//go:build linux

package ptyterm_test

import (
	"os"
	"os/exec"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"unsafe"

	"github.com/databricks/cli/libs/termemu/ptyterm"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"
)

// sigset returns the set holding sigs. Val holds 32- or 64-bit words depending
// on the architecture, and signal n is bit n-1.
func sigset(sigs ...os.Signal) unix.Sigset_t {
	var set unix.Sigset_t
	width := int(unsafe.Sizeof(set.Val[0])) * 8
	for _, sig := range sigs {
		n := int(sig.(syscall.Signal)) - 1
		set.Val[n/width] |= 1 << (n % width)
	}
	return set
}

func threadMask(t testing.TB) unix.Sigset_t {
	t.Helper()
	var cur unix.Sigset_t
	require.NoError(t, unix.PthreadSigmask(unix.SIG_BLOCK, nil, &cur))
	return cur
}

// blockOnThread blocks sigs on the calling thread, which the caller holds with
// runtime.LockOSThread, until the test ends.
func blockOnThread(t testing.TB, sigs ...os.Signal) {
	t.Helper()
	set := sigset(sigs...)
	var old unix.Sigset_t
	require.NoError(t, unix.PthreadSigmask(unix.SIG_BLOCK, &set, &old))
	t.Cleanup(func() { _ = unix.PthreadSigmask(unix.SIG_SETMASK, &old, nil) })
}

// startBlocked starts cmd with sigs blocked, as a runner whose own mask blocks
// them would. Go's fork gives the child the forking thread's mask.
func startBlocked(t *testing.T, cmd *exec.Cmd, sigs []os.Signal) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	set := sigset(sigs...)
	var old unix.Sigset_t
	require.NoError(t, unix.PthreadSigmask(unix.SIG_BLOCK, &set, &old))
	defer func() { _ = unix.PthreadSigmask(unix.SIG_SETMASK, &old, nil) }()
	return cmd.Start()
}

// requireInheritedBlock fails unless sig is blocked on this thread, as
// startBlocked set it up. Without it, a runtime that stopped passing the
// forking thread's mask to the child would let the signal test pass without
// checking the mask at all.
func requireInheritedBlock(t *testing.T, sig os.Signal) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	want := sigset(sig)
	cur := threadMask(t)
	for i := range want.Val {
		require.Equal(t, want.Val[i], cur.Val[i]&want.Val[i], "helper must start with %v blocked", sig)
	}
}

// A child must start with no signal blocked even when the starting thread
// blocks signals outside childSignals (SIGWINCH here, which a TUI child needs
// after a resize), and Start must leave the thread's mask as it found it.
func TestChildStartsWithNoSignalBlocked(t *testing.T) {
	// Cleanups run last in, first out, so blockOnThread's restore runs on this
	// thread before it is unlocked. A deferred unlock would run first and let
	// the restore land on another thread.
	runtime.LockOSThread()
	t.Cleanup(runtime.UnlockOSThread)
	blockOnThread(t, syscall.SIGWINCH, syscall.SIGPIPE)
	before := threadMask(t)

	s := startSession(t, []string{"/bin/grep", "^SigBlk:", "/proc/self/status"}, ptyterm.Options{})
	assert.Equal(t, before, threadMask(t), "Start must restore the thread's mask")
	_, err := waitForExit(t, s)
	require.NoError(t, err)
	line := strings.TrimSpace(string(s.RawTail()))
	assert.Equal(t, "SigBlk:\t0000000000000000", line)
}
