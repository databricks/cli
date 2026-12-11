//go:build darwin

package ptyterm

import (
	"bytes"
	"errors"
	"os"
	"unsafe"

	"golang.org/x/sys/unix"
)

// ptsNameLen is the size of the buffer TIOCPTYGNAME writes the slave name into.
// The request number encodes it: (0x40807453 >> 16) & 0x1fff is 128.
const ptsNameLen = 128

// openPair opens a PTY through /dev/ptmx, and the slave by the name the master
// reports.
func openPair() (master, slave *os.File, err error) {
	master, err = os.OpenFile("/dev/ptmx", unix.O_RDWR|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, nil, err
	}
	name, err := slaveName(master)
	if err != nil {
		_ = master.Close()
		return nil, nil, err
	}
	slave, err = os.OpenFile(name, unix.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		_ = master.Close()
		return nil, nil, err
	}
	return master, slave, nil
}

// slaveName grants and unlocks the slave, then returns its path. Darwin has no
// x/sys helper for TIOCPTYGNAME, which fills a buffer, so the ioctl is issued
// with a raw syscall the way creack/pty does it.
func slaveName(master *os.File) (string, error) {
	var buf [ptsNameLen]byte
	err := control(master, func(fd int) error {
		if err := unix.IoctlSetInt(fd, unix.TIOCPTYGRANT, 0); err != nil {
			return err
		}
		if err := unix.IoctlSetInt(fd, unix.TIOCPTYUNLK, 0); err != nil {
			return err
		}
		if _, _, errno := unix.Syscall(unix.SYS_IOCTL, uintptr(fd), unix.TIOCPTYGNAME, uintptr(unsafe.Pointer(&buf[0]))); errno != 0 {
			return errno
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	i := bytes.IndexByte(buf[:], 0)
	if i < 0 {
		return "", errors.New("ptyterm: TIOCPTYGNAME name is not NUL-terminated")
	}
	return string(buf[:i]), nil
}
