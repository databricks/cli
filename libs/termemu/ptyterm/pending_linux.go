//go:build linux

package ptyterm

import (
	"os"

	"golang.org/x/sys/unix"
)

// PendingInput returns the number of bytes typed at tty that the program has
// not read yet.
func PendingInput(tty *os.File) (int, error) {
	return pendingBytes(tty, unix.TIOCINQ)
}
