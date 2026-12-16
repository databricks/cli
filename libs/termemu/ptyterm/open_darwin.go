//go:build darwin

package ptyterm

import (
	"bytes"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

// ptsNameLen is the size of the buffer TIOCPTYGNAME writes the slave name into.
// The request number encodes it: (0x40807453 >> 16) & 0x1fff is 128.
const ptsNameLen = 128

// errRedriveOpen is XNU's kernel-private EREDRIVEOPEN. ptmx_clone picks a free
// minor, and the lock is released before ptmx_get_ioctl reserves it, so two
// opens of /dev/ptmx can pick the same minor and one fails with this errno.
// Another open picks a free minor again, so the race costs a retry, not a
// failed Start. Opens from this process are serialized (ptmxOpenMu), so the
// retry is for races with other processes, such as parallel test binaries.
// https://github.com/apple-oss-distributions/xnu/blob/main/bsd/sys/errno.h
// https://github.com/apple-oss-distributions/xnu/blob/main/bsd/kern/tty_ptmx.c
const errRedriveOpen = unix.Errno(^uintptr(5)) // -6

// ptmxOpenAttempts bounds the opens tried while they fail with errRedriveOpen.
// Each lost race means another open took a slot, so this many in a row would
// take a pile-up of concurrent opens far beyond what tests start.
const ptmxOpenAttempts = 10

// ptmxOpenMu keeps this process's opens of /dev/ptmx from racing each other.
var ptmxOpenMu sync.Mutex

// openPair opens a PTY through /dev/ptmx, and the slave by the name the master
// reports.
func openPair() (master, slave *os.File, err error) {
	master, err = openMaster(openPtmx)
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

func openPtmx() (*os.File, error) {
	ptmxOpenMu.Lock()
	defer ptmxOpenMu.Unlock()
	return os.OpenFile("/dev/ptmx", unix.O_RDWR|unix.O_CLOEXEC, 0)
}

// openMaster calls open again while it fails with errRedriveOpen. The pause is
// random and grows with each attempt, so that opens that collided do not wake
// up together and collide again.
func openMaster(open func() (*os.File, error)) (*os.File, error) {
	for attempt := 1; ; attempt++ {
		f, err := open()
		if !errors.Is(err, errRedriveOpen) {
			return f, err
		}
		if attempt == ptmxOpenAttempts {
			return nil, fmt.Errorf("ptyterm: %d opens of /dev/ptmx lost the kernel's slot race: %w", ptmxOpenAttempts, err)
		}
		time.Sleep(rand.N(time.Duration(attempt) * time.Millisecond))
	}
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
