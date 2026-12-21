//go:build linux

package ptyterm

import (
	"os"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

// unblockOnThread unblocks sigs on the calling thread and returns a function
// that restores the thread's mask. The caller holds the thread with
// runtime.LockOSThread until it restores.
func unblockOnThread(sigs []os.Signal) (restore func(), err error) {
	return changeThreadMask(unix.SIG_UNBLOCK, sigs)
}

func changeThreadMask(how int, sigs []os.Signal) (restore func(), err error) {
	var set, old unix.Sigset_t
	// Val holds 32- or 64-bit words depending on the architecture. Signal n
	// is bit n-1.
	width := int(unsafe.Sizeof(set.Val[0])) * 8
	for _, sig := range sigs {
		n := int(sig.(syscall.Signal)) - 1
		set.Val[n/width] |= 1 << (n % width)
	}
	if err := unix.PthreadSigmask(how, &set, &old); err != nil {
		return nil, err
	}
	return func() { _ = unix.PthreadSigmask(unix.SIG_SETMASK, &old, nil) }, nil
}
