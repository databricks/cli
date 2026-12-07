//go:build !linux && !darwin && !dragonfly && !freebsd && !netbsd && !openbsd && !windows

package cmdio

import (
	"errors"
	"os"
)

// discardInput discards what was typed at the terminal f but not read yet.
// It is not implemented here, so it fails: AskCancelableAfterQuestion then
// returns the error instead of reading input typed ahead.
func discardInput(*os.File) error {
	return errors.ErrUnsupported
}
