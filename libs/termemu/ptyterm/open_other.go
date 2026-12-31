//go:build unix && !linux && !darwin

package ptyterm

import "os"

// openPair is implemented only on Linux and darwin, the two systems whose PTY
// ioctls are written out in this package. Other Unix systems return
// ErrUnsupported, as Windows does.
func openPair() (master, slave *os.File, err error) {
	return nil, nil, ErrUnsupported
}
