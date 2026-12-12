//go:build linux || darwin

package ptyterm

import (
	"os"

	"golang.org/x/sys/unix"
)

// pendingBytes runs the ioctl req on tty, which reports the bytes typed that the
// program has not read. It works on the descriptor through SyscallConn, since
// File.Fd would switch a non-blocking file to blocking mode.
func pendingBytes(tty *os.File, req uint) (int, error) {
	raw, err := tty.SyscallConn()
	if err != nil {
		return 0, err
	}
	var n int
	var ioctlErr error
	if err := raw.Control(func(fd uintptr) {
		n, ioctlErr = unix.IoctlGetInt(int(fd), req)
	}); err != nil {
		return 0, err
	}
	return n, ioctlErr
}
