package autoinstall

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"time"

	"github.com/databricks/cli/internal/build"
	"github.com/databricks/cli/libs/aitools/installer/consent"
	"github.com/databricks/cli/libs/clicompat"
	"github.com/databricks/cli/libs/env"
)

const (
	// versionEnv sets the CLI version auto-install sees. Acceptance tests use
	// it to simulate releases and upgrades: their binaries are development
	// builds, which never auto-install. Not a documented, user-facing setting.
	versionEnv = "DATABRICKS_AITOOLS_AUTO_INSTALL_CLI_VERSION"

	// cacheEnabledEnv mirrors libs/cache's env knob: with the cache turned
	// off, auto-install does nothing.
	cacheEnabledEnv = "DATABRICKS_CACHE_ENABLED"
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
func NextAttempt(prior consent.State, version string, now time.Time) int {
	if prior.LastVersion != version || prior.Attempts >= MaxAttempts {
		return 1
	}
	// Check forward elapsed time directly rather than waited so a clock
	// stepped back still advances the attempt count instead of looping at 1.
	if at := lastActivity(prior); !at.IsZero() && now.Sub(at) >= CheckInterval {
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
	return consent.UpdateState(ctx, func(s *consent.State) { record(s, version, attempts, id, now) })
}

// StartAttempt records attempt as Record does, unless the state is opted out
// by then, and reports whether it did. A run counts the attempt right before
// it installs, so an opt-out stored after the run read the state (during the
// gate lookup, say) still stops it.
func StartAttempt(ctx context.Context, version string, attempt int, id string, now time.Time) (started bool, err error) {
	err = consent.UpdateState(ctx, func(s *consent.State) {
		if s.OptedOut {
			return
		}
		record(s, version, attempt, id, now)
		started = true
	})
	return started, err
}

// record is the change of Record.
func record(s *consent.State, version string, attempts int, id string, now time.Time) {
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
// up the day's retry budget without starting an attempt, so no automatic run
// looks the gate up again until CheckInterval has passed.
func RecordGateFailure(ctx context.Context, version, id string, now time.Time) error {
	return consent.UpdateState(ctx, func(s *consent.State) {
		record(s, version, MaxAttempts, id, time.Time{})
		s.LastRun = now.UTC()
	})
}

// RecordUnfinished settles version at now as Record does with attempts 0, but
// keeps State.Installing, State.PluginAgents and State.InstallStateDigest: the
// first install was refused the skills, so an agent did not get its tools, and
// a later run finishes the install.
func RecordUnfinished(ctx context.Context, version, id string, now time.Time) error {
	return consent.UpdateState(ctx, func(s *consent.State) {
		installing, pluginAgents, digest := s.Installing, s.PluginAgents, s.InstallStateDigest
		record(s, version, 0, id, now)
		s.Installing, s.PluginAgents, s.InstallStateDigest = installing, pluginAgents, digest
	})
}

// MarkInstalling sets State.Installing before a first install starts, and
// State.PluginAgents to pluginAgents: the agents that the install after a yes
// at login gives their plugin, or that a run finishing it leaves for it.
func MarkInstalling(ctx context.Context, pluginAgents []string) error {
	return consent.UpdateState(ctx, func(s *consent.State) {
		s.Installing = true
		s.PluginAgents = pluginAgents
	})
}

// ClearInstalling clears State.Installing, State.PluginAgents and
// State.InstallStateDigest once the install after a yes at login finished,
// without settling a version: that install is no run of auto-install.
func ClearInstalling(ctx context.Context) error {
	return consent.UpdateState(ctx, func(s *consent.State) {
		s.Installing = false
		s.PluginAgents = nil
		s.InstallStateDigest = ""
	})
}

// SaveInstallStateDigest sets State.InstallStateDigest before a first install
// runs an agent CLI, and after a first install that did not finish.
func SaveInstallStateDigest(ctx context.Context, digest string) error {
	return consent.UpdateState(ctx, func(s *consent.State) { s.InstallStateDigest = digest })
}
