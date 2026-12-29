package consent

import (
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/databricks/cli/libs/env"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTryLockExcludesOtherRuns(t *testing.T) {
	ctx := env.WithUserHomeDir(t.Context(), t.TempDir())

	unlock, ok := TryLock(ctx)
	require.True(t, ok)
	_, ok = TryLock(ctx)
	assert.False(t, ok, "a second run must not take a held lock")

	unlock()
	unlock, ok = TryLock(ctx)
	require.True(t, ok, "a released lock can be taken again")
	unlock()
}

func TestUpdateStateKeepsConcurrentOptOut(t *testing.T) {
	ctx := env.WithUserHomeDir(t.Context(), t.TempDir())

	// The 21 writers take the lock one at a time, and on a slow runner each
	// holds it long enough that the last ones would give up after the
	// default wait.
	orig := stateLockWait
	t.Cleanup(func() { stateLockWait = orig })
	stateLockWait = time.Minute

	// Without the state lock, an UpdateState that read the state before the
	// opt-out was saved would write opted_out=false back.
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			assert.NoError(t, UpdateState(ctx, func(s *State) {
				s.LastVersion = "1.30.0"
				s.Attempts = 1
				s.ID = "machine"
			}))
		})
	}
	wg.Go(func() {
		_, err := Set(ctx, OptedOut)
		assert.NoError(t, err)
	})
	wg.Wait()

	s, err := Load(ctx)
	require.NoError(t, err)
	assert.True(t, s.OptedOut)
	assert.Equal(t, "1.30.0", s.LastVersion)
}

func TestLoadWaitsForStateLock(t *testing.T) {
	ctx := env.WithUserHomeDir(t.Context(), t.TempDir())

	// A writer holds the state lock while it replaces the file, which fails on
	// Windows while another process has the file open.
	unlock, err := lock(ctx, stateLockFileName, 0)
	require.NoError(t, err)
	done := make(chan struct{})
	go func() {
		_, err := Load(ctx)
		assert.NoError(t, err)
		close(done)
	}()
	select {
	case <-done:
		t.Fatal("Load read the state while the state lock was held")
	case <-time.After(100 * time.Millisecond):
	}
	unlock()
	<-done
}

func TestLoadFailsWhenStateLockStaysHeld(t *testing.T) {
	ctx := env.WithUserHomeDir(t.Context(), t.TempDir())

	// A stopped holder must not block every later command.
	unlock, err := lock(ctx, stateLockFileName, 0)
	require.NoError(t, err)
	defer unlock()
	start := time.Now()
	_, err = Load(ctx)
	assert.ErrorIs(t, err, errLockHeld)
	assert.Less(t, time.Since(start), stateLockWait+2*time.Second)
}

func TestLockReturnsOtherErrorsAtOnce(t *testing.T) {
	ctx := env.WithUserHomeDir(t.Context(), t.TempDir())

	// A filesystem without locks fails every try, so it is not retried.
	errNoLocks := errors.New("no locks here")
	orig := tryLock
	t.Cleanup(func() { tryLock = orig })
	tries := 0
	tryLock = func(*os.File) error {
		tries++
		return errNoLocks
	}
	_, err := lock(ctx, stateLockFileName, stateLockWait)
	assert.ErrorIs(t, err, errNoLocks)
	assert.Equal(t, 1, tries)
}

func TestSetConsentWithoutLocks(t *testing.T) {
	ctx := env.WithUserHomeDir(t.Context(), t.TempDir())

	// An explicit opt-out must work where the filesystem has no locks.
	orig := tryLock
	t.Cleanup(func() { tryLock = orig })
	tryLock = func(*os.File) error { return errors.New("no locks here") }
	_, err := Set(ctx, OptedOut)
	require.NoError(t, err)

	s, err := load(ctx)
	require.NoError(t, err)
	assert.True(t, s.OptedOut)

	// A lock another process holds is waited for, not skipped.
	tryLock = func(*os.File) error { return errLockHeld }
	_, err = Set(ctx, Given)
	assert.ErrorIs(t, err, errLockHeld)
}

func TestChildEnvCarriesTheRefusal(t *testing.T) {
	home := t.TempDir()
	// Make storing the opt-out fail (a file where .databricks would be created).
	require.NoError(t, os.WriteFile(filepath.Join(home, ".databricks"), []byte("not a dir"), 0o600))
	ctx := WithDeclineRecord(env.WithUserHomeDir(t.Context(), home))
	environ := []string{"HOME=/home/user"}
	assert.Equal(t, environ, ChildEnv(ctx, environ))

	// A CLI child started after a "no" must not install either, even when
	// the opt-out could not be stored.
	_, err := Decline(ctx)
	require.Error(t, err)
	assert.Equal(t, []string{"HOME=/home/user", EnvVar + "=false"}, ChildEnv(ctx, environ))

	// Another execution has a record of its own.
	assert.Equal(t, environ, ChildEnv(WithDeclineRecord(ctx), environ))
}

func TestLockExcludesRuns(t *testing.T) {
	ctx := env.WithUserHomeDir(t.Context(), t.TempDir())

	// A run holds the lock: Lock fails at once instead of waiting.
	release, ok := TryLock(ctx)
	require.True(t, ok)
	_, err := Lock(ctx)
	assert.ErrorIs(t, err, errLockHeld)
	release()

	unlock, err := Lock(ctx)
	require.NoError(t, err)
	_, ok = TryLock(ctx)
	assert.False(t, ok, "a run must not start while Lock holds the lock")
	unlock()
}

func TestLockWithoutLocks(t *testing.T) {
	ctx := env.WithUserHomeDir(t.Context(), t.TempDir())

	// No run can take the lock there, so the command goes ahead.
	orig := tryLock
	t.Cleanup(func() { tryLock = orig })
	tryLock = func(*os.File) error { return errors.New("no locks here") }
	unlock, err := Lock(ctx)
	require.NoError(t, err)
	unlock()
}
