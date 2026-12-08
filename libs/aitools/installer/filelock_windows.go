//go:build windows

package installer

import (
	"errors"

	"golang.org/x/sys/windows"
)

// isFileLockError reports whether err is how Windows refuses a rename or delete
// while another process has a file under the path open.
func isFileLockError(err error) bool {
	return errors.Is(err, windows.ERROR_ACCESS_DENIED) ||
		errors.Is(err, windows.ERROR_SHARING_VIOLATION) ||
		errors.Is(err, windows.ERROR_LOCK_VIOLATION)
}
