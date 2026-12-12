package autoinstall

import (
	"time"

	"github.com/databricks/cli/internal/build"
	"golang.org/x/mod/semver"
)

const (
	// MaxAttempts is how many failed attempts a run cycle gets before waiting
	// CheckInterval (or until a newer CLI version runs). A source that stays
	// broken costs one bounded wait (see installTimeout in cmd/aitools) per
	// attempt.
	MaxAttempts = 3

	// CheckInterval is how long a settled run or an exhausted retry cycle waits
	// before auto-install runs again on the same CLI version.
	CheckInterval = 24 * time.Hour

	// firstRetryDelay is the wait after the first failed attempt before the
	// next one. It doubles with each failed attempt, so the last of
	// MaxAttempts comes about 15 minutes after the first.
	firstRetryDelay = 5 * time.Minute

	// HoldoutPercent is the share of machines (by Bucket) that never
	// auto-install, so the install rate can be compared with a control group.
	HoldoutPercent = 10
)

// Reason explains why CheckEnvironment or CheckState stopped before the remote
// gate, or why a gate-off run was skipped.
type Reason string

const (
	// Not due: the run records and reports nothing.
	ReasonSkippedCommand   Reason = "skipped_command"
	ReasonOnRuntime        Reason = "on_runtime"
	ReasonCacheDisabled    Reason = "cache_disabled"
	ReasonDevelopmentBuild Reason = "development_build"
	ReasonRootInUserHome   Reason = "root_in_user_home"
	ReasonAlreadyRan       Reason = "already_ran"
	ReasonRetriesExhausted Reason = "retries_exhausted"
	ReasonRetryNotDue      Reason = "retry_not_due"
	// The user never agreed to installing the tools. The version is left
	// unsettled, so the first run after the user agrees installs.
	ReasonNoConsent Reason = "no_consent"

	// Settle the version without installing. ReasonGateOff is not reported
	// because the feature is not launched while the gate is off.
	ReasonSkippedCI     Reason = "skipped_ci"
	ReasonSkippedOptOut Reason = "skipped_optout"
	ReasonGateOff       Reason = "gate_off"
)

// Inputs holds the environment and persisted-state inputs for CheckEnvironment
// and CheckState.
type Inputs struct {
	// SkippedCommand is set for a command that never triggers auto-install.
	SkippedCommand bool

	// OnRuntime is set on Databricks Runtime, where the home directory does
	// not outlive the cluster and the CLI version is the platform's.
	OnRuntime bool

	// CacheDisabled is DATABRICKS_CACHE_ENABLED=false.
	CacheDisabled bool

	// Version is the running CLI version.
	Version string

	// RootInUserHome is set when the CLI runs as root in a home directory
	// that another user owns (see RootInUserHome).
	RootInUserHome bool

	// State is the persisted state: last version, attempts and the user's
	// consent.
	State State

	// Now is the time of the run.
	Now time.Time

	// CI is set when the CLI runs in continuous integration.
	CI bool

	// EnvOptOut is DATABRICKS_AITOOLS_AUTO_INSTALL=false, or a "no" earlier in
	// this process (see Declined).
	EnvOptOut bool

	// AgreedNow is set when the user agreed earlier in this process, at the
	// question at login. A run that settled Version, or failed to look the
	// gate up for it, before the user agreed installed nothing, so it does not
	// stop the install the user is waiting for.
	AgreedNow bool
}

// StateAction is what CheckState concluded before the remote gate and holdout
// are evaluated.
type StateAction int

const (
	// ActionSkip means the run is not due and records nothing.
	ActionSkip StateAction = iota
	// ActionSettle means the run settles the version without looking up the
	// remote gate (CI or opt-out).
	ActionSettle
	// ActionNeedsGate means environment, persisted state, consent, and retry
	// backoff all allow running; the caller must resolve the remote gate and
	// pass the result to CheckRollout.
	ActionNeedsGate
)

// StateDecision is the result of evaluating environment, persisted state,
// consent, and retry timing without the remote gate or holdout.
type StateDecision struct {
	Action StateAction
	// Reason explains ActionSkip or ActionSettle; empty for ActionNeedsGate.
	Reason Reason
}

// RolloutAction is what CheckRollout concluded once the remote gate is known.
type RolloutAction int

const (
	// RolloutGateOff means the remote compatibility gate is off for this version.
	RolloutGateOff RolloutAction = iota
	// RolloutHoldout means the machine falls in the holdout control group.
	RolloutHoldout
	// RolloutRun means the run is in treatment with the gate on and may execute.
	RolloutRun
)

// CheckEnvironment runs the state-free eligibility checks that need neither
// disk I/O nor the remote gate. It returns the skip reason, or "" when the
// invocation may proceed to state checks.
func CheckEnvironment(in Inputs) Reason {
	switch {
	case in.SkippedCommand:
		return ReasonSkippedCommand
	case in.OnRuntime:
		return ReasonOnRuntime
	case in.CacheDisabled:
		return ReasonCacheDisabled
	// Development and snapshot builds change version with every commit, so
	// they would trigger on every build.
	case build.IsDevelopmentVersion(in.Version):
		return ReasonDevelopmentBuild
	// Root under sudo with HOME kept would leave files the user cannot
	// change in the user's home.
	case in.RootInUserHome:
		return ReasonRootInUserHome
	}
	return ""
}

// CheckState evaluates environment, persisted state, consent, and retry backoff
// without looking up the remote gate or holdout.
func CheckState(in Inputs) StateDecision {
	if reason := CheckEnvironment(in); reason != "" {
		return StateDecision{Action: ActionSkip, Reason: reason}
	}
	switch {
	case in.State.inCycle(in.Version, in.Now) && in.State.Attempts >= MaxAttempts && (!in.AgreedNow || !in.State.gateLookupFailed(in.Version)):
		return StateDecision{Action: ActionSkip, Reason: ReasonRetriesExhausted}
	case in.State.LastVersion == in.Version && in.State.Attempts == 0 && !in.AgreedNow && (in.State.inCycle(in.Version, in.Now) || in.CI || in.EnvOptOut || in.State.Consent() == ConsentOptedOut):
		return StateDecision{Action: ActionSkip, Reason: ReasonAlreadyRan}
	// A newer CLI already ran here, e.g. an IDE ships its own older CLI next
	// to the user's: alternating between the two must not run on every
	// command.
	case in.State.LastVersion != "" && semver.Compare("v"+in.Version, "v"+in.State.LastVersion) < 0:
		return StateDecision{Action: ActionSkip, Reason: ReasonAlreadyRan}
	case in.CI:
		return StateDecision{Action: ActionSettle, Reason: ReasonSkippedCI}
	case in.EnvOptOut, in.State.Consent() == ConsentOptedOut:
		return StateDecision{Action: ActionSettle, Reason: ReasonSkippedOptOut}
	// Without the user's yes nothing is installed. CI and the opt-out come
	// first, so they settle the version and are reported whatever the consent.
	case in.State.Consent() == ConsentUnknown:
		return StateDecision{Action: ActionSkip, Reason: ReasonNoConsent}
	// A source or agent CLI that stays broken would otherwise make every
	// following command wait for a failing attempt. The wait is for the
	// install only: CI and the opt-out settle the version during it.
	// Attempts > 0 is load-bearing: with AgreedNow, a settled version
	// (Attempts == 0) gets past ReasonAlreadyRan, and retryDue shifts by
	// Attempts-1, which panics when negative.
	case in.State.inCycle(in.Version, in.Now) && in.State.Attempts > 0 && !retryDue(in.State, in.Now):
		return StateDecision{Action: ActionSkip, Reason: ReasonRetryNotDue}
	}
	return StateDecision{Action: ActionNeedsGate}
}

// CheckRollout evaluates the remote gate and holdout bucket once CheckState
// returned ActionNeedsGate. The gate is checked before the holdout because the
// holdout arm only exists once the feature is on.
func CheckRollout(gateOn bool, bucket int) RolloutAction {
	if !gateOn {
		return RolloutGateOff
	}
	if InHoldout(bucket) {
		return RolloutHoldout
	}
	return RolloutRun
}

// inCycle reports whether s records an active or settled cycle for version
// whose daily cooldown has not elapsed at now.
func (s State) inCycle(version string, now time.Time) bool {
	return s.LastVersion == version && !waited(s.lastActivity(), now, CheckInterval)
}

// lastActivity returns when the last failed attempt or settled run occurred.
func (s State) lastActivity() time.Time {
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

// retryDue reports whether the wait after the failed attempts of s is over at
// now: firstRetryDelay after the first, doubling with each one after it.
func retryDue(s State, now time.Time) bool {
	return waited(s.LastAttempt, now, firstRetryDelay<<(s.Attempts-1))
}

// gateLookupFailed reports whether s records a run for version whose gate
// lookup failed: it used up the attempts of version without starting an
// install, so it has no State.LastAttempt.
func (s State) gateLookupFailed(version string) bool {
	return s.LastVersion == version && s.Attempts >= MaxAttempts && s.LastAttempt.IsZero()
}

// Eligible reports whether a run with in may auto-install at all: neither the
// command, Databricks Runtime, a turned off cache, a development build, root
// in another user's home, CI nor an opt-out in the environment rules it out.
// It ignores in.State, the gate and the holdout.
func Eligible(in Inputs) bool {
	// Without a state, CheckState stops at the first check that rules the run
	// out, or else at the consent that nobody gave.
	in.State = State{}
	return CheckState(in).Reason == ReasonNoConsent
}

// InHoldout reports whether a machine in bucket belongs to the holdout.
func InHoldout(bucket int) bool {
	return bucket < HoldoutPercent
}

// MachineInHoldout reports whether a machine with identifier id belongs to the
// holdout.
func MachineInHoldout(id string) bool {
	return InHoldout(Bucket(id))
}
