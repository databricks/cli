//go:build unix && !linux && !darwin

package ptyterm

import "os"

// PendingInput is implemented only where the cmdio input-discard tests run,
// Linux and Darwin. Elsewhere it fails rather than reporting zero bytes, which
// would make a test pass without checking anything.
func PendingInput(tty *os.File) (int, error) {
	return 0, ErrUnsupported
}
