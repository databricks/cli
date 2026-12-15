package consent

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/databricks/cli/libs/log"
)

const (
	// lockFileName is the lock of a run, held while it installs or updates.
	lockFileName = "auto-install.lock"

	// stateLockFileName is the lock of the state file, held while it is read
	// and rewritten.
	stateLockFileName = "auto-install.json.lock"

	// lockRetryInterval is how often a held lock is tried again.
	lockRetryInterval = 10 * time.Millisecond
)

// TryLock claims the machine-wide auto-install lock so that concurrent CLI
// processes (agents often run several at once) do not install at the same
// time. ok is false when another process holds it or it cannot be taken; that
// run then skips auto-install. It is an OS file lock, so a process that dies
// mid-run releases it.
func TryLock(ctx context.Context) (unlock func(), ok bool) {
	unlock, err := lock(ctx, lockFileName, 0)
	if err != nil {
		log.Debugf(ctx, "auto-install: could not take the lock: %v", err)
		return nil, false
	}
	return unlock, true
}

// Lock takes the lock TryLock takes, without waiting, so that commands that
// install, update, or remove the global tools never run concurrently with an
// automatic run or with each other. It fails when another process holds it.
// Where the lock cannot be taken at all (a filesystem without locks), no run
// can take it either, so Lock returns an unlock that does nothing.
func Lock(ctx context.Context) (unlock func(), err error) {
	unlock, err = lock(ctx, lockFileName, 0)
	if err != nil && !errors.Is(err, errLockHeld) {
		log.Debugf(ctx, "Going ahead without the auto-install lock: %v", err)
		return func() {}, nil
	}
	return unlock, err
}

// lock takes the exclusive lock file name next to the state. It retries for
// up to wait, so a holder that is stopped (a suspended process, say) delays
// the caller by at most wait, then fails it. The file is never removed: a
// process that removed it could let a third one lock a new file while a
// second still holds the old.
func lock(ctx context.Context, name string, wait time.Duration) (unlock func(), err error) {
	path, err := statePath(ctx)
	if err != nil {
		return nil, err
	}
	path = filepath.Join(filepath.Dir(path), name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	deadline := time.Now().Add(wait)
	for {
		err = tryLock(f)
		if err == nil {
			return func() { _ = f.Close() }, nil
		}
		// Only a lock another process holds can come free; any other error
		// (a filesystem without locks, say) fails the same way on every try.
		if !errors.Is(err, errLockHeld) {
			_ = f.Close()
			return nil, fmt.Errorf("lock %s: %w", filepath.ToSlash(path), err)
		}
		if time.Now().After(deadline) || ctx.Err() != nil {
			_ = f.Close()
			return nil, fmt.Errorf("%s: %w", filepath.ToSlash(path), err)
		}
		time.Sleep(lockRetryInterval)
	}
}

// stateLockWait bounds the wait for the state lock. A live holder keeps it
// only to read or rewrite a small file. Tests that queue many holders raise it.
var stateLockWait = time.Second

// errLockHeld is the error of tryLockFile when another process holds the lock.
var errLockHeld = errors.New("held by another CLI process")

// tryLock is tryLockFile; tests replace it.
var tryLock = tryLockFile
