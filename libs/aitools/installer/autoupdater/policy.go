package autoupdater

import (
	"time"

	"github.com/databricks/cli/libs/aitools/installer"
	"github.com/databricks/cli/libs/aitools/installer/consent"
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
)

// reason explains why checkEnvironment or checkState stopped before the remote
// gate, or why a gate-off run was skipped.
type reason string

const (
	reasonSkippedCommand   reason = "skipped_command"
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
	installer.Environment
	SkippedCommand bool
	State          consent.State
	Now            time.Time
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
	if in.SkippedCommand {
		return reasonSkippedCommand
	}
	return reason(in.Ineligible())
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
	case in.State.LastVersion == in.Version && in.State.Attempts == 0 && !in.AgreedNow && (inCycle(in.State, in.Version, in.Now) || in.CI || in.OptedOut || in.State.Consent() == consent.OptedOut):
		return stateDecision{Action: actionSkip, Reason: reasonAlreadyRan}
	case in.State.LastVersion != "" && semver.Compare("v"+in.Version, "v"+in.State.LastVersion) < 0:
		return stateDecision{Action: actionSkip, Reason: reasonAlreadyRan}
	case in.CI:
		return stateDecision{Action: actionSettle, Reason: reasonSkippedCI}
	case in.OptedOut, in.State.Consent() == consent.OptedOut:
		return stateDecision{Action: actionSettle, Reason: reasonSkippedOptOut}
	case in.State.Consent() == consent.Unknown:
		return stateDecision{Action: actionSkip, Reason: reasonNoConsent}
	// Attempts > 0 is load-bearing: with AgreedNow, a settled cycle
	// (Attempts == 0) gets past reasonAlreadyRan, and retryDue shifts by
	// Attempts-1, which panics when negative.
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

// eligible reports whether a run with in may auto-update at all, ignoring
// in.State, the gate, and the holdout.
func eligible(in inputs) bool {
	in.State = consent.State{}
	return checkState(in).Reason == reasonNoConsent
}

func inCycle(s consent.State, version string, now time.Time) bool {
	return s.LastVersion == version && !waited(lastActivity(s), now, CheckInterval)
}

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

func retryDue(s consent.State, now time.Time) bool {
	return waited(s.LastAttempt, now, firstRetryDelay<<(s.Attempts-1))
}

func gateLookupFailed(s consent.State, version string) bool {
	return s.LastVersion == version && s.Attempts >= MaxAttempts && s.LastAttempt.IsZero()
}
