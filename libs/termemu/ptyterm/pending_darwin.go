//go:build darwin

package ptyterm

import (
	"os"
)

// fionread is FIONREAD from <sys/filio.h>. golang.org/x/sys/unix does not
// export it for Darwin, and the value is _IOR('f', 127, int).
const fionread = 0x4004667f

// PendingInput returns the number of bytes typed at tty that the program has
// not read yet.
func PendingInput(tty *os.File) (int, error) {
	return pendingBytes(tty, fionread)
}
