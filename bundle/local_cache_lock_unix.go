//go:build unix

package bundle

import (
	"os"

	"golang.org/x/sys/unix"
)

// Closing the file releases the lock, including when a process exits mid-selection.
func lockLocalCache(file *os.File) error {
	return unix.Flock(int(file.Fd()), unix.LOCK_EX)
}
