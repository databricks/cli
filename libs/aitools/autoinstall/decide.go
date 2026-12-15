// Package autoinstall decides when the CLI installs and updates Databricks AI
// tools automatically (at most once a day, or on the first run of a new CLI
// version), and records each run in the state of
// libs/aitools/installer/consent.
package autoinstall

import (
	"time"

	"github.com/databricks/cli/internal/build"
	"github.com/databricks/cli/libs/aitools/installer/consent"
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

// Reason is what Decide concluded. The reasons that are reported are also the
// outcome values of the auto-install telemetry event.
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

	// Settle the version without installing. All but ReasonGateOff are
	// reported: the feature is not launched while the gate is off.
	ReasonSkippedCI      Reason = "skipped_ci"
	ReasonSkippedOptOut  Reason = "skipped_optout"
	ReasonGateOff        Reason = "gate_off"
	ReasonSkippedHoldout Reason = "skipped_holdout"

	// Install, or update an existing installation.
	ReasonRun Reason = "run"
)

// Due reports whether the run acts on the decision: it installs, or it
// settles the version. A run that is not due changes nothing.
func (r Reason) Due() bool {
	switch r {
	case ReasonSkippedCommand, ReasonOnRuntime, ReasonCacheDisabled, ReasonDevelopmentBuild, ReasonRootInUserHome, ReasonAlreadyRan, ReasonRetriesExhausted, ReasonRetryNotDue, ReasonNoConsent:
		return false
	case ReasonSkippedCI, ReasonSkippedOptOut, ReasonGateOff, ReasonSkippedHoldout, ReasonRun:
		return true
	}
	return true
}

// Inputs is everything Decide depends on.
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
	State consent.State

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

	// GateOn is the remote gate for Version.
	GateOn bool

	// Bucket is the machine's stable holdout bucket, in [0, 100).
	Bucket int
}

// Decide returns whether this run should install, settle the version, or do
// nothing. The checks run from cheapest to most expensive, so callers can
// leave GateOn false and look the gate up only when Decide returns
// ReasonGateOff. Every skip reason precedes the gate except the holdout:
// the holdout arm only exists once the feature is on.
func Decide(in Inputs) Reason {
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
	case inCycle(in.State, in.Version, in.Now) && in.State.Attempts >= MaxAttempts && (!in.AgreedNow || !gateLookupFailed(in.State, in.Version)):
		return ReasonRetriesExhausted
	case in.State.LastVersion == in.Version && in.State.Attempts == 0 && !in.AgreedNow && (inCycle(in.State, in.Version, in.Now) || in.CI || in.EnvOptOut || in.State.Consent() == consent.OptedOut):
		return ReasonAlreadyRan
	// A newer CLI already ran here, e.g. an IDE ships its own older CLI next
	// to the user's: alternating between the two must not run on every
	// command.
	case in.State.LastVersion != "" && semver.Compare("v"+in.Version, "v"+in.State.LastVersion) < 0:
		return ReasonAlreadyRan
	case in.CI:
		return ReasonSkippedCI
	case in.EnvOptOut, in.State.Consent() == consent.OptedOut:
		return ReasonSkippedOptOut
	// Without the user's yes nothing is installed. CI and the opt-out come
	// first, so they settle the version and are reported whatever the consent.
	case in.State.Consent() == consent.Unknown:
		return ReasonNoConsent
	// A source or agent CLI that stays broken would otherwise make every
	// following command wait for a failing attempt. The wait is for the
	// install only: CI and the opt-out settle the version during it.
	// Attempts > 0 is load-bearing: with AgreedNow, a settled version
	// (Attempts == 0) gets past ReasonAlreadyRan, and retryDue shifts by
	// Attempts-1, which panics when negative.
	case inCycle(in.State, in.Version, in.Now) && in.State.Attempts > 0 && !retryDue(in.State, in.Now):
		return ReasonRetryNotDue
	case !in.GateOn:
		return ReasonGateOff
	case InHoldout(in.Bucket):
		return ReasonSkippedHoldout
	}
	return ReasonRun
}

// inCycle reports whether s records an active or settled cycle for version
// whose daily cooldown has not elapsed at now.
func inCycle(s consent.State, version string, now time.Time) bool {
	return s.LastVersion == version && !waited(lastActivity(s), now, CheckInterval)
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

// gateLookupFailed reports whether s records a run for version whose gate
// lookup failed: it used up the attempts of version without starting an
// install, so it has no State.LastAttempt.
func gateLookupFailed(s consent.State, version string) bool {
	return s.LastVersion == version && s.Attempts >= MaxAttempts && s.LastAttempt.IsZero()
}

// Eligible reports whether a run with in may auto-install at all: neither the
// command, Databricks Runtime, a turned off cache, a development build, root
// in another user's home, CI nor an opt-out in the environment rules it out.
// It ignores in.State, the gate and the holdout.
func Eligible(in Inputs) bool {
	// Without a state, Decide stops at the first of these checks that rules
	// the run out, or else at the consent that nobody gave.
	in.State = consent.State{}
	return Decide(in) == ReasonNoConsent
}

// InHoldout reports whether a machine in bucket belongs to the holdout.
func InHoldout(bucket int) bool {
	return bucket < HoldoutPercent
}
