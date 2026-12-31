//go:build linux

package ptyterm

import (
	"os"
	"strconv"

	"golang.org/x/sys/unix"
)

// openPair opens a PTY through /dev/ptmx, and the slave by the name the master
// reports.
func openPair() (master, slave *os.File, err error) {
	master, err = os.OpenFile("/dev/ptmx", unix.O_RDWR|unix.O_NOCTTY|unix.O_CLOEXEC, 0)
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

// slaveName unlocks the master and returns the path of its slave, /dev/pts/N.
// The kernel refuses to open a slave while its master is locked, so the unlock
// comes first.
func slaveName(master *os.File) (string, error) {
	var n uint32
	err := control(master, func(fd int) error {
		if err := unix.IoctlSetPointerInt(fd, unix.TIOCSPTLCK, 0); err != nil {
			return err
		}
		var err error
		n, err = unix.IoctlGetUint32(fd, unix.TIOCGPTN)
		return err
	})
	if err != nil {
		return "", err
	}
	return "/dev/pts/" + strconv.FormatUint(uint64(n), 10), nil
}
