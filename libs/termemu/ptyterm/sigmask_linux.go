//go:build linux

package ptyterm

import "golang.org/x/sys/unix"

// clearThreadMask unblocks every signal on the calling thread and returns a
// function that restores the thread's mask. The caller holds the thread with
// runtime.LockOSThread until it restores.
func clearThreadMask() (restore func(), err error) {
	var empty, old unix.Sigset_t
	if err := unix.PthreadSigmask(unix.SIG_SETMASK, &empty, &old); err != nil {
		return nil, err
	}
	return func() { _ = unix.PthreadSigmask(unix.SIG_SETMASK, &old, nil) }, nil
}
