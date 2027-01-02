package autoinstall

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/databricks/cli/internal/build"
	"github.com/databricks/cli/libs/clicompat"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/log"
)

const (
	// versionEnv sets the CLI version auto-install sees. Acceptance tests use
	// it to simulate releases and upgrades: their binaries are development
	// builds, which never auto-install. Not a documented, user-facing setting.
	versionEnv = "DATABRICKS_AITOOLS_AUTO_INSTALL_CLI_VERSION"

	// cacheEnabledEnv mirrors libs/cache's env knob: with the cache turned
	// off, auto-install does nothing.
	cacheEnabledEnv = "DATABRICKS_CACHE_ENABLED"

	// lockFileName is the lock of a run, held while it installs.
	lockFileName = "auto-install.lock"

	// stateLockFileName is the lock of the state file, held while it is read
	// and rewritten.
	stateLockFileName = "auto-install.json.lock"

	// mcpLockFileName is the lock of `aitools mcp add` and `aitools mcp
	// remove`, held while one of them runs.
	mcpLockFileName = "mcp.lock"

	// lockRetryInterval is how often a held lock is tried again.
	lockRetryInterval = 10 * time.Millisecond
)

// Version returns the CLI version auto-install runs for.
func Version(ctx context.Context) string {
	if v := env.Get(ctx, versionEnv); v != "" {
		return v
	}
	return build.GetInfo().Version
}

// CacheDisabled reports whether DATABRICKS_CACHE_ENABLED turns the CLI's cache
// off.
func CacheDisabled(ctx context.Context) bool {
	enabled, ok := env.GetBool(ctx, cacheEnabledEnv)
	return ok && !enabled
}

// GateOn reports whether the compatibility manifest turns auto-install on for
// version. It fails when the manifest could not be fetched: the gate is then
// unknown, not off.
func GateOn(ctx context.Context, version string) (bool, error) {
	return clicompat.ResolveAutoInstall(ctx, version)
}

// NextAttempt returns the number of the attempt a run for version makes after
// prior: 1 for a version the state has not failed for, after retries were
// exhausted or a gate lookup failed, or once CheckInterval has passed since
// the last attempt.
func NextAttempt(prior State, version string, now time.Time) int {
	if prior.LastVersion != version || prior.Attempts >= MaxAttempts {
		return 1
	}
	// Check forward elapsed time directly rather than waited so a clock
	// stepped back still advances the attempt count instead of looping at 1.
	if at := prior.lastActivity(); !at.IsZero() && now.Sub(at) >= CheckInterval {
		return 1
	}
	return prior.Attempts + 1
}

// NewID returns a random machine identifier for State.ID.
func NewID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// Bucket maps a machine identifier to its stable holdout bucket in [0, 100).
func Bucket(id string) int {
	sum := sha256.Sum256([]byte("aitools-auto-install:" + id))
	return int(binary.BigEndian.Uint64(sum[:8]) % 100)
}

// Record stores the outcome of a run for version: attempts is 0 when the
// cycle is settled (storing now in LastRun), or the number of failed attempts
// so far (storing now in LastAttempt). It re-reads the state and changes only
// the fields a run owns, so an opt-out stored while the run was installing is
// kept.
func Record(ctx context.Context, version string, attempts int, id string, now time.Time) error {
	return updateState(ctx, func(s *State) { record(s, version, attempts, id, now) })
}

// StartAttempt records attempt as Record does, unless the state is opted out
// by then, and reports whether it did. A run counts the attempt right before
// it installs, so an opt-out stored after the run read the state (during the
// gate lookup, say) still stops it.
func StartAttempt(ctx context.Context, version string, attempt int, id string, now time.Time) (started bool, err error) {
	err = updateState(ctx, func(s *State) {
		if s.OptedOut {
			return
		}
		record(s, version, attempt, id, now)
		started = true
	})
	return started, err
}

// record is the change of Record.
func record(s *State, version string, attempts int, id string, now time.Time) {
	s.LastVersion = version
	s.Attempts = attempts
	if attempts == 0 {
		s.Installing = false
		s.PluginAgents = nil
		s.InstallStateDigest = ""
		s.LastAttempt = time.Time{}
		s.LastRun = now.UTC()
	} else {
		s.LastAttempt = now.UTC()
	}
	if s.ID == "" {
		s.ID = id
	}
}

// RecordGateFailure records a failed gate lookup for version at now. It uses
// up the day's retry budget without setting LastAttempt, so an explicit "yes"
// at login still retries immediately while other runs wait CheckInterval.
func RecordGateFailure(ctx context.Context, version, id string, now time.Time) error {
	return updateState(ctx, func(s *State) {
		record(s, version, MaxAttempts, id, time.Time{})
		s.LastRun = now.UTC()
	})
}

// RecordUnfinished settles version at now as Record does with attempts 0, but
// keeps State.Installing, State.PluginAgents and State.InstallStateDigest: the
// first install was refused the skills, so an agent did not get its tools, and
// a later run finishes the install.
func RecordUnfinished(ctx context.Context, version, id string, now time.Time) error {
	return updateState(ctx, func(s *State) {
		installing, pluginAgents, digest := s.Installing, s.PluginAgents, s.InstallStateDigest
		record(s, version, 0, id, now)
		s.Installing, s.PluginAgents, s.InstallStateDigest = installing, pluginAgents, digest
	})
}

// MarkInstalling sets State.Installing before a first install starts, and
// State.PluginAgents to pluginAgents: the agents that the install after a yes
// at login gives their plugin, or that a run finishing it leaves for it.
func MarkInstalling(ctx context.Context, pluginAgents []string) error {
	return updateState(ctx, func(s *State) {
		s.Installing = true
		s.PluginAgents = pluginAgents
	})
}

// SaveInstallStateDigest sets State.InstallStateDigest before a first install
// runs an agent CLI, and after a first install that did not finish.
func SaveInstallStateDigest(ctx context.Context, digest string) error {
	return updateState(ctx, func(s *State) { s.InstallStateDigest = digest })
}

// SaveID stores id as the machine identifier unless one is stored already,
// without settling a version, and returns the stored identifier. Runs that
// draw an ID save it before using it, so concurrent runs agree on the
// machine's holdout bucket.
func SaveID(ctx context.Context, id string) (string, error) {
	err := updateState(ctx, func(s *State) {
		if s.ID == "" {
			s.ID = id
		}
		id = s.ID
	})
	return id, err
}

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

// Lock takes the lock TryLock takes, without waiting, so that a command that
// removes what a run installs (a global uninstall) never runs while a run
// installs. It fails when a run holds it. Where the lock cannot be taken at
// all (a filesystem without locks), no run can take it either, so Lock
// returns an unlock that does nothing.
func Lock(ctx context.Context) (unlock func(), err error) {
	return lockNow(ctx, lockFileName)
}

// LockMCP takes the machine-wide lock of `aitools mcp add` and `aitools mcp
// remove`, without waiting, so that one of them never plans or writes agent
// configs and install records while another does. It fails when another one
// holds it. As for Lock, where the lock cannot be taken at all it returns an
// unlock that does nothing.
func LockMCP(ctx context.Context) (unlock func(), err error) {
	return lockNow(ctx, mcpLockFileName)
}

// lockNow takes the lock file name without waiting. It fails only when
// another process holds the lock; any other failure is logged, and the caller
// goes ahead without the lock.
func lockNow(ctx context.Context, name string) (unlock func(), err error) {
	unlock, err = lock(ctx, name, 0)
	if err != nil && !errors.Is(err, errLockHeld) {
		log.Debugf(ctx, "Going ahead without the %s lock: %v", name, err)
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
