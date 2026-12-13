package autoupdate

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"time"

	"github.com/databricks/cli/internal/build"
	"github.com/databricks/cli/libs/aitools/autoinstall"
	"github.com/databricks/cli/libs/clicompat"
	"github.com/databricks/cli/libs/env"
	"golang.org/x/mod/semver"
)

const (
	// MaxAttempts is how many failed attempts a run cycle gets before waiting
	// CheckInterval (or until a newer CLI version runs).
	MaxAttempts = 3

	// CheckInterval is how long a settled run or an exhausted retry cycle waits
	// before auto-update runs again on the same CLI version.
	CheckInterval = 24 * time.Hour

	// firstRetryDelay is the wait after the first failed attempt before the
	// next one. It doubles with each failed attempt, so the last of
	// MaxAttempts comes about 15 minutes after the first.
	firstRetryDelay = 5 * time.Minute

	// holdoutPercent is the share of machines (by holdoutBucket) that never
	// auto-install/update, so the rate can be compared with a control group.
	holdoutPercent = 10

	// versionEnv sets the CLI version auto-update sees. Acceptance tests use it
	// to simulate releases and upgrades: their binaries are development builds,
	// which never auto-update. Not a documented, user-facing setting.
	versionEnv = "DATABRICKS_AITOOLS_AUTO_INSTALL_CLI_VERSION"

	// cacheEnabledEnv mirrors libs/cache's env knob: with the cache turned off,
	// auto-update does nothing.
	cacheEnabledEnv = "DATABRICKS_CACHE_ENABLED"
)

// reason explains why checkEnvironment or checkState stopped before the remote
// gate, or why a gate-off run was skipped.
type reason string

const (
	reasonSkippedCommand   reason = "skipped_command"
	reasonOnRuntime        reason = "on_runtime"
	reasonCacheDisabled    reason = "cache_disabled"
	reasonDevelopmentBuild reason = "development_build"
	reasonRootInUserHome   reason = "root_in_user_home"
	reasonAlreadyRan       reason = "already_ran"
	reasonRetriesExhausted reason = "retries_exhausted"
	reasonRetryNotDue      reason = "retry_not_due"
	reasonNoConsent        reason = "no_consent"

	reasonSkippedCI     reason = "skipped_ci"
	reasonSkippedOptOut reason = "skipped_optout"
	reasonGateOff       reason = "gate_off"
)

type inputs struct {
	SkippedCommand bool
	OnRuntime      bool
	CacheDisabled  bool
	Version        string
	RootInUserHome bool
	State          autoinstall.State
	Now            time.Time
	CI             bool
	EnvOptOut      bool
	AgreedNow      bool
}

type stateAction int

const (
	actionSkip stateAction = iota
	actionSettle
	actionNeedsGate
)

type stateDecision struct {
	Action stateAction
	Reason reason
}

type rolloutAction int

const (
	rolloutGateOff rolloutAction = iota
	rolloutHoldout
	rolloutRun
)

// checkEnvironment runs the state-free eligibility checks that need neither
// disk I/O nor the remote gate. It returns the skip reason, or "" when the
// invocation may proceed to state checks.
func checkEnvironment(in inputs) reason {
	switch {
	case in.SkippedCommand:
		return reasonSkippedCommand
	case in.OnRuntime:
		return reasonOnRuntime
	case in.CacheDisabled:
		return reasonCacheDisabled
	case build.IsDevelopmentVersion(in.Version):
		return reasonDevelopmentBuild
	case in.RootInUserHome:
		return reasonRootInUserHome
	}
	return ""
}

// checkState evaluates environment, persisted state, consent, and retry backoff
// without looking up the remote gate or holdout.
func checkState(in inputs) stateDecision {
	if r := checkEnvironment(in); r != "" {
		return stateDecision{Action: actionSkip, Reason: r}
	}
	switch {
	case inCycle(in.State, in.Version, in.Now) && in.State.Attempts >= MaxAttempts && (!in.AgreedNow || !gateLookupFailed(in.State, in.Version)):
		return stateDecision{Action: actionSkip, Reason: reasonRetriesExhausted}
	case in.State.LastVersion == in.Version && in.State.Attempts == 0 && !in.AgreedNow && (inCycle(in.State, in.Version, in.Now) || in.CI || in.EnvOptOut || in.State.Consent() == autoinstall.ConsentOptedOut):
		return stateDecision{Action: actionSkip, Reason: reasonAlreadyRan}
	case in.State.LastVersion != "" && semver.Compare("v"+in.Version, "v"+in.State.LastVersion) < 0:
		return stateDecision{Action: actionSkip, Reason: reasonAlreadyRan}
	case in.CI:
		return stateDecision{Action: actionSettle, Reason: reasonSkippedCI}
	case in.EnvOptOut, in.State.Consent() == autoinstall.ConsentOptedOut:
		return stateDecision{Action: actionSettle, Reason: reasonSkippedOptOut}
	case in.State.Consent() == autoinstall.ConsentUnknown:
		return stateDecision{Action: actionSkip, Reason: reasonNoConsent}
	// Attempts > 0 is load-bearing: with AgreedNow, a settled cycle
	// (Attempts == 0) gets past reasonAlreadyRan, and retryDue shifts by
	// Attempts-1, which panics when negative.
	case inCycle(in.State, in.Version, in.Now) && in.State.Attempts > 0 && !retryDue(in.State, in.Now):
		return stateDecision{Action: actionSkip, Reason: reasonRetryNotDue}
	}
	return stateDecision{Action: actionNeedsGate}
}

// checkRollout evaluates the remote gate and holdout bucket once checkState
// returned actionNeedsGate. The gate is checked before the holdout because the
// holdout arm only exists once the feature is on.
func checkRollout(gateOn bool, b int) rolloutAction {
	if !gateOn {
		return rolloutGateOff
	}
	if inHoldout(b) {
		return rolloutHoldout
	}
	return rolloutRun
}

// eligible reports whether a run with in may auto-update at all, ignoring
// in.State, the gate, and the holdout.
func eligible(in inputs) bool {
	in.State = autoinstall.State{}
	return checkState(in).Reason == reasonNoConsent
}

func inCycle(s autoinstall.State, version string, now time.Time) bool {
	return s.LastVersion == version && !waited(lastActivity(s), now, CheckInterval)
}

func lastActivity(s autoinstall.State) time.Time {
	if !s.LastAttempt.IsZero() {
		return s.LastAttempt
	}
	return s.LastRun
}

// waited reports whether at least d has passed since ref at now. A zero ref
// (a state written by an older CLI) is due because now.Sub(time.Time{})
// saturates at ~292 years. A ref in the future (the clock was set back) is
// due, so the wait does not stretch until the clock catches up.
func waited(ref, now time.Time, d time.Duration) bool {
	since := now.Sub(ref)
	return since < 0 || since >= d
}

func retryDue(s autoinstall.State, now time.Time) bool {
	return waited(s.LastAttempt, now, firstRetryDelay<<(s.Attempts-1))
}

func gateLookupFailed(s autoinstall.State, version string) bool {
	return s.LastVersion == version && s.Attempts >= MaxAttempts && s.LastAttempt.IsZero()
}

func cliVersion(ctx context.Context) string {
	if v := env.Get(ctx, versionEnv); v != "" {
		return v
	}
	return build.GetInfo().Version
}

func cacheDisabled(ctx context.Context) bool {
	enabled, ok := env.GetBool(ctx, cacheEnabledEnv)
	return ok && !enabled
}

// GateOn reports whether the compatibility manifest turns auto-install on for
// version. It fails when the manifest could not be fetched: the gate is then
// unknown, not off.
func GateOn(ctx context.Context, version string) (bool, error) {
	return clicompat.ResolveAutoInstall(ctx, version)
}

// NewID returns a random per-machine identifier for State.ID.
func NewID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func holdoutBucket(id string) int {
	sum := sha256.Sum256([]byte("aitools-auto-install:" + id))
	return int(binary.BigEndian.Uint64(sum[:8]) % 100)
}

func inHoldout(b int) bool {
	return b < holdoutPercent
}

func machineInHoldout(id string) bool {
	return inHoldout(holdoutBucket(id))
}
