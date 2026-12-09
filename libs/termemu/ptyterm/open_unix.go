//go:build unix

package ptyterm

import (
	"os"

	"golang.org/x/sys/unix"
)

// Open returns a new pseudo-terminal of cols by rows cells as its two ends.
// Bytes written to master arrive as input on slave, and output written to
// slave can be read from master. The caller closes both files.
func Open(cols, rows int) (master, slave *os.File, err error) {
	if err := checkSize(cols, rows); err != nil {
		return nil, nil, err
	}
	master, slave, err = openPair()
	if err != nil {
		return nil, nil, err
	}
	if err := resize(master, cols, rows); err != nil {
		_ = master.Close()
		_ = slave.Close()
		return nil, nil, err
	}
	return master, slave, nil
}

// resize sets the window size of the PTY that master is an end of. The size
// must already be within checkSize.
func resize(master *os.File, cols, rows int) error {
	ws := &unix.Winsize{Row: uint16(rows), Col: uint16(cols)}
	return control(master, func(fd int) error {
		return unix.IoctlSetWinsize(fd, unix.TIOCSWINSZ, ws)
	})
}

// control runs fn on f's descriptor. It goes through SyscallConn because
// File.Fd switches a non-blocking file to blocking mode.
func control(f *os.File, fn func(fd int) error) error {
	raw, err := f.SyscallConn()
	if err != nil {
		return err
	}
	var fnErr error
	if err := raw.Control(func(fd uintptr) { fnErr = fn(int(fd)) }); err != nil {
		return err
	}
	return fnErr
}
