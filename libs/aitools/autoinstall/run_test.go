package autoinstall

import (
	"errors"
	"os"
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

func TestRecordKeepsConcurrentOptOut(t *testing.T) {
	ctx := env.WithUserHomeDir(t.Context(), t.TempDir())

	// The 21 writers take the lock one at a time, and on a slow runner each
	// holds it long enough that the last ones would give up after the
	// default wait.
	orig := stateLockWait
	t.Cleanup(func() { stateLockWait = orig })
	stateLockWait = time.Minute

	// Without the state lock, a Record that read the state before the opt-out
	// was saved would write opted_out=false back.
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() { assert.NoError(t, Record(ctx, "1.30.0", 1, "machine", time.Now())) })
	}
	wg.Go(func() {
		_, err := SetConsent(ctx, ConsentOptedOut)
		assert.NoError(t, err)
	})
	wg.Wait()

	s, err := Load(ctx)
	require.NoError(t, err)
	assert.True(t, s.OptedOut)
	assert.Equal(t, "1.30.0", s.LastVersion)
}

func TestSaveIDKeepsTheFirstID(t *testing.T) {
	ctx := env.WithUserHomeDir(t.Context(), t.TempDir())

	id, err := SaveID(ctx, "first")
	require.NoError(t, err)
	assert.Equal(t, "first", id)
	id, err = SaveID(ctx, "second")
	require.NoError(t, err)
	assert.Equal(t, "first", id, "the stored ID is returned")

	s, err := Load(ctx)
	require.NoError(t, err)
	assert.Equal(t, State{ID: "first"}, s, "the version is not settled")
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
	_, err := SetConsent(ctx, ConsentOptedOut)
	require.NoError(t, err)

	s, err := load(ctx)
	require.NoError(t, err)
	assert.True(t, s.OptedOut)

	// A lock another process holds is waited for, not skipped.
	tryLock = func(*os.File) error { return errLockHeld }
	_, err = SetConsent(ctx, ConsentGiven)
	assert.ErrorIs(t, err, errLockHeld)
}

func TestRecordClearsInstallingWhenSettled(t *testing.T) {
	ctx := env.WithUserHomeDir(t.Context(), t.TempDir())

	require.NoError(t, MarkInstalling(ctx, []string{"claude-code"}))
	require.NoError(t, SaveInstallStateDigest(ctx, "digest"))
	// A failed attempt leaves the marker for the next run.
	require.NoError(t, Record(ctx, "1.30.0", 1, "machine", time.Now()))
	s, err := Load(ctx)
	require.NoError(t, err)
	assert.True(t, s.Installing)
	assert.Equal(t, []string{"claude-code"}, s.PluginAgents)
	assert.Equal(t, "digest", s.InstallStateDigest)

	require.NoError(t, Record(ctx, "1.30.0", 0, "machine", time.Now()))
	s, err = Load(ctx)
	require.NoError(t, err)
	assert.False(t, s.Installing)
	assert.Empty(t, s.PluginAgents)
	assert.Empty(t, s.InstallStateDigest)
}

func TestRecordUnfinishedSettlesAndKeepsInstalling(t *testing.T) {
	ctx := env.WithUserHomeDir(t.Context(), t.TempDir())
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

	require.NoError(t, MarkInstalling(ctx, []string{"claude-code"}))
	require.NoError(t, SaveInstallStateDigest(ctx, "digest"))
	require.NoError(t, Record(ctx, "1.30.0", 1, "machine", at))
	require.NoError(t, RecordUnfinished(ctx, "1.30.0", "machine", at))
	s, err := Load(ctx)
	require.NoError(t, err)
	assert.Equal(t, State{LastVersion: "1.30.0", LastRun: at, Installing: true, PluginAgents: []string{"claude-code"}, InstallStateDigest: "digest", ID: "machine"}, s)
}

func TestRecordStoresTheLastFailedAttempt(t *testing.T) {
	ctx := env.WithUserHomeDir(t.Context(), t.TempDir())
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.FixedZone("UTC+2", 2*60*60))

	require.NoError(t, Record(ctx, "1.30.0", 2, "machine", at))
	s, err := Load(ctx)
	require.NoError(t, err)
	assert.Equal(t, at.UTC(), s.LastAttempt)

	require.NoError(t, Record(ctx, "1.30.0", 0, "machine", at))
	s, err = Load(ctx)
	require.NoError(t, err)
	assert.Equal(t, State{LastVersion: "1.30.0", LastRun: at.UTC(), ID: "machine"}, s, "a settled version clears last attempt and records last run")
}

// TestRecordSkippedStartsNoCooldown checks that a run CI or an opt-out skipped
// after the consent settles the version for those runs, but lets the next
// eligible run install, and that it keeps the cooldown of a failed attempt.
func TestRecordSkippedStartsNoCooldown(t *testing.T) {
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	for _, tc := range []struct {
		name       string
		state      State
		want       State
		wantReason Reason
	}{
		{
			name:       "after the consent",
			state:      State{ID: "machine", Consented: true},
			want:       State{ID: "machine", Consented: true, LastVersion: "1.30.0"},
			wantReason: ReasonRun,
		},
		{
			name:       "after a failed attempt",
			state:      State{ID: "machine", Consented: true, LastVersion: "1.30.0", Attempts: 1, LastAttempt: now},
			want:       State{ID: "machine", Consented: true, LastVersion: "1.30.0", LastRun: now},
			wantReason: ReasonAlreadyRan,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := env.WithUserHomeDir(t.Context(), t.TempDir())
			require.NoError(t, save(ctx, tc.state))
			require.NoError(t, RecordSkipped(ctx, "1.30.0", "machine"))
			s, err := Load(ctx)
			require.NoError(t, err)
			assert.Equal(t, tc.want, s)
			in := Inputs{State: s, Version: "1.30.0", Now: now.Add(time.Minute), GateOn: true, Bucket: HoldoutPercent}
			assert.Equal(t, tc.wantReason, Decide(in))
			in.CI = true
			assert.Equal(t, ReasonAlreadyRan, Decide(in), "CI stays settled")
		})
	}
}

func TestRecordGateFailure(t *testing.T) {
	ctx := env.WithUserHomeDir(t.Context(), t.TempDir())
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.FixedZone("UTC+2", 2*60*60))

	require.NoError(t, RecordGateFailure(ctx, "1.30.0", "machine", at))
	s, err := Load(ctx)
	require.NoError(t, err)
	assert.Equal(t, State{LastVersion: "1.30.0", Attempts: MaxAttempts, LastRun: at.UTC(), ID: "machine"}, s)
	assert.True(t, s.gateLookupFailed("1.30.0"))
}

func TestNextAttempt(t *testing.T) {
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	recent := now.Add(-time.Hour)
	stale := now.Add(-CheckInterval)

	assert.Equal(t, 1, NextAttempt(State{}, "1.30.0", now))
	assert.Equal(t, 1, NextAttempt(State{LastVersion: "1.29.0", Attempts: 2, LastAttempt: recent}, "1.30.0", now))
	assert.Equal(t, 3, NextAttempt(State{LastVersion: "1.30.0", Attempts: 2, LastAttempt: recent}, "1.30.0", now))
	// A clock stepped back still advances the attempt count.
	assert.Equal(t, 2, NextAttempt(State{LastVersion: "1.30.0", Attempts: 1, LastAttempt: now.Add(time.Hour)}, "1.30.0", now))
	// A failed gate lookup or exhausted retry cycle starts over at 1.
	assert.Equal(t, 1, NextAttempt(State{LastVersion: "1.30.0", Attempts: MaxAttempts, LastRun: recent}, "1.30.0", now))
	assert.Equal(t, 1, NextAttempt(State{LastVersion: "1.30.0", Attempts: MaxAttempts, LastAttempt: recent}, "1.30.0", now))
	// Once CheckInterval passes, an incomplete retry cycle also resets to 1.
	assert.Equal(t, 1, NextAttempt(State{LastVersion: "1.30.0", Attempts: MaxAttempts, LastAttempt: stale}, "1.30.0", now))
	assert.Equal(t, 1, NextAttempt(State{LastVersion: "1.30.0", Attempts: 2, LastAttempt: stale}, "1.30.0", now))
}

func TestChildEnvCarriesTheRefusal(t *testing.T) {
	t.Cleanup(ResetDeclined)

	environ := []string{"HOME=/home/user"}
	assert.Equal(t, environ, ChildEnv(environ))

	// A CLI child started after a "no" must not install either, even when
	// the opt-out could not be stored.
	declined.Store(true)
	assert.Equal(t, []string{"HOME=/home/user", EnvVar + "=false"}, ChildEnv(environ))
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

func TestStartAttemptStopsAtAnOptOut(t *testing.T) {
	ctx := env.WithUserHomeDir(t.Context(), t.TempDir())
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

	started, err := StartAttempt(ctx, "1.30.0", 1, "machine", at)
	require.NoError(t, err)
	assert.True(t, started)
	s, err := Load(ctx)
	require.NoError(t, err)
	assert.Equal(t, State{LastVersion: "1.30.0", Attempts: 1, LastAttempt: at, ID: "machine"}, s)

	_, err = SetConsent(ctx, ConsentOptedOut)
	require.NoError(t, err)
	started, err = StartAttempt(ctx, "1.30.0", 2, "machine", at)
	require.NoError(t, err)
	assert.False(t, started)
	s, err = Load(ctx)
	require.NoError(t, err)
	assert.Equal(t, State{LastVersion: "1.30.0", Attempts: 1, LastAttempt: at, OptedOut: true, ID: "machine"}, s, "the attempt is not counted")
}
