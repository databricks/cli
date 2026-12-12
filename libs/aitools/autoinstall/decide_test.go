package autoinstall

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestCheckState(t *testing.T) {
	// eligible is a run of a released version never seen before on a machine
	// whose user agreed.
	eligible := Inputs{
		State:   State{Consented: true},
		Version: "1.30.0",
		Now:     time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC),
	}
	skip := func(r Reason) StateDecision { return StateDecision{Action: ActionSkip, Reason: r} }
	settle := func(r Reason) StateDecision { return StateDecision{Action: ActionSettle, Reason: r} }
	needsGate := StateDecision{Action: ActionNeedsGate}

	tests := []struct {
		name   string
		modify func(in *Inputs)
		want   StateDecision
	}{
		{name: "eligible", modify: func(in *Inputs) {}, want: needsGate},

		{name: "skipped command", modify: func(in *Inputs) { in.SkippedCommand = true }, want: skip(ReasonSkippedCommand)},
		{name: "Databricks Runtime", modify: func(in *Inputs) { in.OnRuntime = true }, want: skip(ReasonOnRuntime)},

		{name: "cache disabled", modify: func(in *Inputs) { in.CacheDisabled = true }, want: skip(ReasonCacheDisabled)},
		{name: "development build", modify: func(in *Inputs) { in.Version = "1.31.0-dev+abcdef123456" }, want: skip(ReasonDevelopmentBuild)},
		{name: "snapshot build", modify: func(in *Inputs) { in.Version = "1.30.1-dev+abcdef1" }, want: skip(ReasonDevelopmentBuild)},
		{name: "root in a user's home", modify: func(in *Inputs) { in.RootInUserHome = true }, want: skip(ReasonRootInUserHome)},
		{name: "root in a user's home before the state", modify: func(in *Inputs) {
			in.RootInUserHome = true
			in.State = State{Consented: true, LastVersion: "1.30.0", Attempts: MaxAttempts}
			in.CI = true
		}, want: skip(ReasonRootInUserHome)},

		{name: "same version, settled within cooldown", modify: func(in *Inputs) {
			in.State.LastVersion = "1.30.0"
			in.State.LastRun = in.Now.Add(-CheckInterval + time.Second)
		}, want: skip(ReasonAlreadyRan)},
		{name: "same version, settled cooldown elapsed", modify: func(in *Inputs) {
			in.State.LastVersion = "1.30.0"
			in.State.LastRun = in.Now.Add(-CheckInterval)
		}, want: needsGate},
		{name: "same version, settled without last run (legacy state)", modify: func(in *Inputs) {
			in.State.LastVersion = "1.30.0"
		}, want: needsGate},
		{name: "same version, settled in the future", modify: func(in *Inputs) {
			in.State.LastVersion = "1.30.0"
			in.State.LastRun = in.Now.Add(time.Minute)
		}, want: needsGate},
		{name: "same version, settled before the user agreed", modify: func(in *Inputs) {
			in.State.LastVersion = "1.30.0"
			in.State.LastRun = in.Now
			in.AgreedNow = true
		}, want: needsGate},
		{name: "older CLI after a newer one ran, the user agreed", modify: func(in *Inputs) {
			in.State.LastVersion = "1.31.0"
			in.State.LastRun = in.Now.Add(-2 * CheckInterval)
			in.AgreedNow = true
		}, want: skip(ReasonAlreadyRan)},
		{name: "same version, failed before", modify: func(in *Inputs) { in.State = State{Consented: true, LastVersion: "1.30.0", Attempts: MaxAttempts - 1} }, want: needsGate},
		{name: "same version, last attempt left", modify: func(in *Inputs) { in.State = State{Consented: true, LastVersion: "1.30.0", Attempts: MaxAttempts - 1} }, want: needsGate},
		{name: "same version, retries exhausted within cooldown", modify: func(in *Inputs) {
			in.State = State{Consented: true, LastVersion: "1.30.0", Attempts: MaxAttempts, LastAttempt: in.Now.Add(-CheckInterval + time.Second)}
		}, want: skip(ReasonRetriesExhausted)},
		{name: "same version, retries exhausted cooldown elapsed", modify: func(in *Inputs) {
			in.State = State{Consented: true, LastVersion: "1.30.0", Attempts: MaxAttempts, LastAttempt: in.Now.Add(-CheckInterval)}
		}, want: needsGate},
		{name: "same version, gate lookup failed within cooldown", modify: func(in *Inputs) {
			in.State = State{Consented: true, LastVersion: "1.30.0", Attempts: MaxAttempts, LastRun: in.Now.Add(-CheckInterval + time.Second)}
		}, want: skip(ReasonRetriesExhausted)},
		{name: "same version, gate lookup failed cooldown elapsed", modify: func(in *Inputs) {
			in.State = State{Consented: true, LastVersion: "1.30.0", Attempts: MaxAttempts, LastRun: in.Now.Add(-CheckInterval)}
		}, want: needsGate},
		{name: "same version, failed just now", modify: func(in *Inputs) {
			in.State = State{Consented: true, LastVersion: "1.30.0", Attempts: 1, LastAttempt: in.Now}
		}, want: skip(ReasonRetryNotDue)},
		{name: "same version, retry due", modify: func(in *Inputs) {
			in.State = State{Consented: true, LastVersion: "1.30.0", Attempts: 1, LastAttempt: in.Now.Add(-firstRetryDelay)}
		}, want: needsGate},
		{name: "same version, gate lookup failed before the user agreed", modify: func(in *Inputs) {
			in.State = State{Consented: true, LastVersion: "1.30.0", Attempts: MaxAttempts, LastRun: in.Now}
			in.AgreedNow = true
		}, want: needsGate},
		{name: "same version, retries exhausted before the user agreed", modify: func(in *Inputs) {
			in.State = State{Consented: true, LastVersion: "1.30.0", Attempts: MaxAttempts, LastAttempt: in.Now.Add(-time.Hour)}
			in.AgreedNow = true
		}, want: skip(ReasonRetriesExhausted)},
		{name: "same version, retries exhausted while waiting", modify: func(in *Inputs) {
			in.State = State{Consented: true, LastVersion: "1.30.0", Attempts: MaxAttempts, LastAttempt: in.Now}
		}, want: skip(ReasonRetriesExhausted)},
		{name: "CI before the retry wait", modify: func(in *Inputs) {
			in.State = State{Consented: true, LastVersion: "1.30.0", Attempts: 1, LastAttempt: in.Now}
			in.CI = true
		}, want: settle(ReasonSkippedCI)},
		{name: "opt-out before the retry wait", modify: func(in *Inputs) {
			in.State = State{LastVersion: "1.30.0", Attempts: 1, LastAttempt: in.Now, OptedOut: true}
		}, want: settle(ReasonSkippedOptOut)},
		{name: "new version while the old one waits", modify: func(in *Inputs) {
			in.State = State{Consented: true, LastVersion: "1.29.0", Attempts: 1, LastAttempt: in.Now}
		}, want: needsGate},
		{name: "new version after retries exhausted", modify: func(in *Inputs) {
			in.State = State{Consented: true, LastVersion: "1.29.0", Attempts: MaxAttempts, LastAttempt: in.Now}
		}, want: needsGate},
		{name: "older CLI after a newer one ran", modify: func(in *Inputs) {
			in.State.LastVersion = "1.31.0"
			in.State.LastRun = in.Now.Add(-2 * CheckInterval)
		}, want: skip(ReasonAlreadyRan)},
		{name: "older CLI while a newer one retries", modify: func(in *Inputs) { in.State = State{Consented: true, LastVersion: "1.31.0", Attempts: 2} }, want: skip(ReasonAlreadyRan)},
		{name: "newer CLI after an older one ran", modify: func(in *Inputs) {
			in.State.LastVersion = "1.29.5"
			in.State.LastRun = in.Now
		}, want: needsGate},

		{name: "CI", modify: func(in *Inputs) { in.CI = true }, want: settle(ReasonSkippedCI)},
		{name: "CI before the opt-out", modify: func(in *Inputs) { in.CI = true; in.EnvOptOut = true }, want: settle(ReasonSkippedCI)},
		{name: "env opt-out", modify: func(in *Inputs) { in.EnvOptOut = true }, want: settle(ReasonSkippedOptOut)},
		{name: "persisted opt-out", modify: func(in *Inputs) { in.State = State{OptedOut: true} }, want: settle(ReasonSkippedOptOut)},
		{name: "env opt-out over a stored consent", modify: func(in *Inputs) { in.EnvOptOut = true }, want: settle(ReasonSkippedOptOut)},

		{name: "unknown consent", modify: func(in *Inputs) { in.State = State{} }, want: skip(ReasonNoConsent)},
		{name: "unknown consent on a retry", modify: func(in *Inputs) { in.State = State{LastVersion: "1.30.0", Attempts: MaxAttempts - 1} }, want: skip(ReasonNoConsent)},
		{name: "CI before the consent", modify: func(in *Inputs) { in.State = State{}; in.CI = true }, want: settle(ReasonSkippedCI)},
		{name: "env opt-out before the consent", modify: func(in *Inputs) { in.State = State{}; in.EnvOptOut = true }, want: settle(ReasonSkippedOptOut)},
		{name: "consent before the retry wait", modify: func(in *Inputs) {
			in.State = State{LastVersion: "1.30.0", Attempts: 1, LastAttempt: in.Now}
		}, want: skip(ReasonNoConsent)},
		{name: "settled version before the consent", modify: func(in *Inputs) { in.State = State{LastVersion: "1.30.0", LastRun: in.Now} }, want: skip(ReasonAlreadyRan)},

		{name: "skipped command before everything", modify: func(in *Inputs) {
			in.SkippedCommand = true
			in.OnRuntime = true
			in.CacheDisabled = true
			in.CI = true
		}, want: skip(ReasonSkippedCommand)},
		{name: "settled version before CI", modify: func(in *Inputs) { in.State.LastVersion = "1.30.0"; in.State.LastRun = in.Now; in.CI = true }, want: skip(ReasonAlreadyRan)},
		{name: "settled CI stays settled after cooldown", modify: func(in *Inputs) {
			in.State.LastVersion = "1.30.0"
			in.State.LastRun = in.Now.Add(-2 * CheckInterval)
			in.CI = true
		}, want: skip(ReasonAlreadyRan)},
		{name: "settled opt-out stays settled after cooldown", modify: func(in *Inputs) {
			in.State = State{LastVersion: "1.30.0", LastRun: in.Now.Add(-2 * CheckInterval), OptedOut: true}
		}, want: skip(ReasonAlreadyRan)},
		{name: "settled env opt-out stays settled after cooldown", modify: func(in *Inputs) {
			in.State.LastVersion = "1.30.0"
			in.State.LastRun = in.Now.Add(-2 * CheckInterval)
			in.EnvOptOut = true
		}, want: skip(ReasonAlreadyRan)},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			in := eligible
			tc.modify(&in)
			assert.Equal(t, tc.want, CheckState(in))
		})
	}
}

func TestCheckEnvironment(t *testing.T) {
	base := Inputs{Version: "1.30.0"}
	assert.Empty(t, CheckEnvironment(base))

	in := base
	in.RootInUserHome = true
	assert.Equal(t, ReasonRootInUserHome, CheckEnvironment(in))
}

func TestCheckRollout(t *testing.T) {
	assert.Equal(t, RolloutGateOff, CheckRollout(false, 99))
	assert.Equal(t, RolloutGateOff, CheckRollout(false, 0), "gate off hides the holdout")
	assert.Equal(t, RolloutHoldout, CheckRollout(true, 0), "first bucket is holdout")
	assert.Equal(t, RolloutHoldout, CheckRollout(true, HoldoutPercent-1))
	assert.Equal(t, RolloutRun, CheckRollout(true, HoldoutPercent))
	assert.Equal(t, RolloutRun, CheckRollout(true, 99), "last bucket is treatment")
}

func TestRetryDue(t *testing.T) {
	last := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	tests := []struct {
		name     string
		attempts int
		since    time.Duration
		want     bool
	}{
		{name: "right after the first", attempts: 1, since: 0, want: false},
		{name: "before the first wait ends", attempts: 1, since: 5*time.Minute - time.Second, want: false},
		{name: "after the first wait", attempts: 1, since: 5 * time.Minute, want: true},
		{name: "the second wait doubles", attempts: 2, since: 10*time.Minute - time.Second, want: false},
		{name: "after the second wait", attempts: 2, since: 10 * time.Minute, want: true},
		{name: "the last wait", attempts: MaxAttempts - 1, since: 5 * time.Minute << (MaxAttempts - 2), want: true},
		{name: "before the last wait ends", attempts: MaxAttempts - 1, since: 5*time.Minute<<(MaxAttempts-2) - time.Second, want: false},
		{name: "last attempt in the future", attempts: 1, since: -time.Second, want: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s := State{Attempts: tc.attempts, LastAttempt: last}
			assert.Equal(t, tc.want, retryDue(s, last.Add(tc.since)))
		})
	}

	// A state an older CLI wrote has no last attempt.
	assert.True(t, retryDue(State{Attempts: 3}, last))
}

func TestEligible(t *testing.T) {
	// A run of a released version on a machine whose user never answered.
	base := Inputs{Version: "1.30.0", Now: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)}
	tests := []struct {
		name   string
		modify func(in *Inputs)
		want   bool
	}{
		{name: "eligible", modify: func(in *Inputs) {}, want: true},
		{name: "skipped command", modify: func(in *Inputs) { in.SkippedCommand = true }},
		{name: "Databricks Runtime", modify: func(in *Inputs) { in.OnRuntime = true }},
		{name: "cache disabled", modify: func(in *Inputs) { in.CacheDisabled = true }},
		{name: "development build", modify: func(in *Inputs) { in.Version = "1.30.0-dev+abcdef123456" }},
		{name: "root in a user's home", modify: func(in *Inputs) { in.RootInUserHome = true }},
		{name: "CI", modify: func(in *Inputs) { in.CI = true }},
		{name: "opt-out in the environment", modify: func(in *Inputs) { in.EnvOptOut = true }},
		// Persisted state does not matter.
		{name: "stored consent", modify: func(in *Inputs) { in.State.Consented = true }, want: true},
		{name: "stored opt-out", modify: func(in *Inputs) { in.State.OptedOut = true }, want: true},
		{name: "settled version", modify: func(in *Inputs) { in.State.LastVersion = "1.30.0" }, want: true},
		{name: "newer version ran", modify: func(in *Inputs) { in.State.LastVersion = "1.31.0" }, want: true},
		{name: "retries used up", modify: func(in *Inputs) { in.State = State{LastVersion: "1.30.0", Attempts: MaxAttempts} }, want: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			in := base
			tc.modify(&in)
			assert.Equal(t, tc.want, Eligible(in))
		})
	}
}
