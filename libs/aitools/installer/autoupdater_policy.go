package installer

import (
	"time"

	"github.com/databricks/cli/libs/aitools/installer/consent"
	"golang.org/x/mod/semver"
)

const (
	// maxAttempts is how many failed attempts a run cycle gets before waiting
	// checkInterval (or until a newer CLI version runs). A source that stays
	// broken costs one bounded wait (see defaultInstallTimeout) per attempt.
	maxAttempts = 3

	// checkInterval is how long a settled run or an exhausted retry cycle waits
	// before auto-install runs again on the same CLI version.
	checkInterval = 24 * time.Hour

	// firstRetryDelay is the wait after the first failed attempt before the
	// next one. It doubles with each failed attempt, so the last of
	// maxAttempts comes about 15 minutes after the first.
	firstRetryDelay = 5 * time.Minute
)

// reason explains why checkEnvironment or checkState stopped before the remote
// gate, or why a gate-off run was skipped.
type reason string

const (
	// Not due: the run records and reports nothing.
	reasonRootInUserHome   reason = "root_in_user_home"
	reasonAlreadyRan       reason = "already_ran"
	reasonRetriesExhausted reason = "retries_exhausted"
	reasonRetryNotDue      reason = "retry_not_due"
	// The user never agreed to installing the tools. The version is left
	// unsettled, so the first run after the user agrees installs.
	reasonNoConsent reason = "no_consent"

	// Settle the version without installing. All but reasonGateOff are
	// reported: the feature is not launched while the gate is off.
	reasonSkippedCI     reason = "skipped_ci"
	reasonSkippedOptOut reason = "skipped_optout"
	reasonGateOff       reason = "gate_off"
)

// inputs is everything checkEnvironment and checkState depend on.
type inputs struct {
	Environment

	// State is the persisted state: last version, attempts and the user's
	// consent.
	State consent.State

	// Now is the time of the run.
	Now time.Time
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
	return reason(in.Ineligible())
}

// checkState evaluates environment, persisted state, consent, and retry backoff
// without looking up the remote gate or holdout. The checks run from cheapest
// to most expensive. Every skip reason precedes the gate except the holdout:
// the holdout arm only exists once the feature is on (see checkRollout).
func checkState(in inputs) stateDecision {
	if r := checkEnvironment(in); r != "" {
		return stateDecision{Action: actionSkip, Reason: r}
	}
	switch {
	case inCycle(in.State, in.Version, in.Now) && in.State.Attempts >= maxAttempts:
		return stateDecision{Action: actionSkip, Reason: reasonRetriesExhausted}
	case in.State.LastVersion == in.Version && in.State.Attempts == 0 && (inCycle(in.State, in.Version, in.Now) || in.CI || in.OptedOut || in.State.Consent() == consent.OptedOut):
		return stateDecision{Action: actionSkip, Reason: reasonAlreadyRan}
	// A newer CLI already ran here, e.g. an IDE ships its own older CLI next
	// to the user's: alternating between the two must not run on every
	// command.
	case in.State.LastVersion != "" && semver.Compare("v"+in.Version, "v"+in.State.LastVersion) < 0:
		return stateDecision{Action: actionSkip, Reason: reasonAlreadyRan}
	case in.CI:
		return stateDecision{Action: actionSettle, Reason: reasonSkippedCI}
	case in.OptedOut, in.State.Consent() == consent.OptedOut:
		return stateDecision{Action: actionSettle, Reason: reasonSkippedOptOut}
	// Without the user's yes nothing is installed. CI and the opt-out come
	// first, so they settle the version and are reported whatever the consent.
	case in.State.Consent() == consent.Unknown:
		return stateDecision{Action: actionSkip, Reason: reasonNoConsent}
	// A source or agent CLI that stays broken would otherwise make every
	// following command wait for a failing attempt. The wait is for the
	// install only: CI and the opt-out settle the version during it.
	// Attempts > 0 is load-bearing: retryDue shifts by Attempts-1, which
	// panics when negative.
	case inCycle(in.State, in.Version, in.Now) && in.State.Attempts > 0 && !retryDue(in.State, in.Now):
		return stateDecision{Action: actionSkip, Reason: reasonRetryNotDue}
	}
	return stateDecision{Action: actionNeedsGate}
}

// checkRollout evaluates the remote gate and the holdout once checkState
// returned actionNeedsGate. The gate is checked before the holdout because the
// holdout arm only exists once the feature is on.
func checkRollout(gateOn, inHoldout bool) rolloutAction {
	if !gateOn {
		return rolloutGateOff
	}
	if inHoldout {
		return rolloutHoldout
	}
	return rolloutRun
}

// inCycle reports whether s records an active or settled cycle for version
// whose daily cooldown has not elapsed at now.
func inCycle(s consent.State, version string, now time.Time) bool {
	return s.LastVersion == version && !waited(lastActivity(s), now, checkInterval)
}

// lastActivity returns when the last failed attempt or settled run occurred.
func lastActivity(s consent.State) time.Time {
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
func retryDue(s consent.State, now time.Time) bool {
	return waited(s.LastAttempt, now, firstRetryDelay<<(s.Attempts-1))
}
