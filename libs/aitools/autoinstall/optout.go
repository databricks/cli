package autoinstall

import (
	"context"
	"errors"
	"io/fs"
	"os"

	"github.com/databricks/cli/libs/log"
)

// StoredOptOut reports whether the state stores an opt-out, for a caller that
// only reads it on any command, such as the install hint. Unlike Load it
// creates nothing where there is no state file: taking the lock makes the
// directory and the lock file, which under sudo would be root's in the user's
// home. Where the lock file cannot be opened (a read-only home), it reads
// without the lock, as SetConsent writes then: nothing can replace the file
// there.
func StoredOptOut(ctx context.Context) (bool, error) {
	path, err := statePath(ctx)
	if err != nil {
		return false, err
	}
	if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	unlock, err := lock(ctx, stateLockFileName, stateLockWait)
	switch {
	case errors.Is(err, errLockHeld):
		return false, err
	case err != nil:
		log.Debugf(ctx, "Reading the auto-install state without its lock: %v", err)
	default:
		defer unlock()
	}
	s, err := load(ctx)
	if err != nil {
		return false, err
	}
	return s.Consent() == ConsentOptedOut, nil
}
