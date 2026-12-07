//go:build windows

package ptyterm

import (
	"os"
)

// Open is not implemented on Windows until the ConPTY phase.
func Open(cols, rows int) (master, slave *os.File, err error) {
	return nil, nil, ErrUnsupported
}

// PendingInput is not implemented on Windows until the ConPTY phase.
func PendingInput(tty *os.File) (int, error) {
	return 0, ErrUnsupported
}
