//go:build linux

package ptyterm_test

import (
	"os"
	"os/exec"
	"runtime"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

// startBlocked starts cmd with sigs blocked, as a runner whose own mask blocks
// them would. Go's fork gives the child the forking thread's mask.
func startBlocked(cmd *exec.Cmd, sigs []os.Signal) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	var set, old unix.Sigset_t
	// Val holds 32- or 64-bit words depending on the architecture. Signal n
	// is bit n-1.
	width := int(unsafe.Sizeof(set.Val[0])) * 8
	for _, sig := range sigs {
		n := int(sig.(syscall.Signal)) - 1
		set.Val[n/width] |= 1 << (n % width)
	}
	if err := unix.PthreadSigmask(unix.SIG_BLOCK, &set, &old); err != nil {
		return err
	}
	defer func() { _ = unix.PthreadSigmask(unix.SIG_SETMASK, &old, nil) }()
	return cmd.Start()
}
