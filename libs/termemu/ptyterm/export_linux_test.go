//go:build linux

package ptyterm

import (
	"os"

	"golang.org/x/sys/unix"
)

// BlockOnThread blocks sigs on the calling thread and returns a function that
// restores its mask. The caller holds the thread with runtime.LockOSThread.
func BlockOnThread(sigs []os.Signal) (restore func(), err error) {
	return changeThreadMask(unix.SIG_BLOCK, sigs)
}
