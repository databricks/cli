package fakeworkspace

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/databricks/cli/libs/env"
)

// LockFileName is the file in a session's directory that the command using the fake locks.
const LockFileName = "lock"

// errLockHeld is returned by tryLockFile when another process holds the lock.
var errLockHeld = errors.New("lock held by another process")

// How long Open waits for another command to release a fake, and how often it tries.
// Tests shorten them.
var (
	lockTimeout      = 10 * time.Second
	lockPollInterval = 100 * time.Millisecond
)

// dirLock is an exclusive lock on a session's directory, held for the length of a command.
// The operating system releases it when the process exits, so a process that crashed leaves
// at most an unlocked file behind, which the next command locks again.
type dirLock struct {
	f *os.File
}

// writeGitIgnore makes sure <root>/.databricks/.gitignore exists, so that git does not list
// the fake's files. It writes what libs/sync.WriteGitIgnore writes, which a command outside the
// bundle phases never calls; libs/sync cannot be imported here without an import cycle.
func writeGitIgnore(root string) error {
	dir := filepath.Join(root, ".databricks")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(dir, ".gitignore"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if errors.Is(err, fs.ErrExist) {
		return nil
	}
	if err != nil {
		return err
	}
	_, err = f.WriteString("*\n")
	return errors.Join(err, f.Close())
}

func acquireDirLock(ctx context.Context, dir string) (*dirLock, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	path := filepath.Join(dir, LockFileName)
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, err
	}

	err = waitForLock(ctx, f)
	if err == nil {
		return &dirLock{f: f}, nil
	}
	_ = f.Close()
	if errors.Is(err, errLockHeld) {
		if env.Get(ctx, HostEnvVar) != "" {
			return nil, fmt.Errorf("another command, likely the one that started this one, is using the fake workspace in %s: a command that a bundle script or build starts cannot use the fake workspace while the bundle command runs", dir)
		}
		return nil, fmt.Errorf("another command is using the fake workspace in %s; wait for it to finish and try again", dir)
	}
	return nil, fmt.Errorf("locking the fake workspace in %s: %w", dir, err)
}

func waitForLock(ctx context.Context, f *os.File) error {
	deadline := time.Now().Add(lockTimeout)
	for {
		err := tryLockFile(f)
		if !errors.Is(err, errLockHeld) || !time.Now().Before(deadline) {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(lockPollInterval):
		}
	}
}

// release unlocks the directory. Closing the file releases the lock.
func (l *dirLock) release() error {
	return l.f.Close()
}
