//go:build !linux && !darwin && !windows

package cmdio

import (
	"errors"
	"os"
)

// discardInput discards what was typed at the terminal f but not read yet.
// Only the release builds' platforms implement it. Elsewhere it fails, so
// that AskCancelableAfterQuestion does not read input typed ahead.
func discardInput(*os.File) error {
	return errors.ErrUnsupported
}
