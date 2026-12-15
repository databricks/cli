package autoinstall

import (
	"testing"
	"time"

	"github.com/databricks/cli/libs/aitools/installer/consent"
	"github.com/stretchr/testify/assert"
)

func TestDecide(t *testing.T) {
	// eligible is a run of a released version never seen before on a machine
	// whose user agreed, with the gate on, in the treatment arm.
	eligible := Inputs{
		State:   consent.State{Consented: true},
		Version: "1.30.0",
		Now:     time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC),
		GateOn:  true,
		Bucket:  HoldoutPercent,
	}
	tests := []struct {
		name   string
		modify func(in *Inputs)
		want   Reason
	}{
		{name: "eligible", modify: func(in *Inputs) {}, want: ReasonRun},

		{name: "skipped command", modify: func(in *Inputs) { in.SkippedCommand = true }, want: ReasonSkippedCommand},
		{name: "Databricks Runtime", modify: func(in *Inputs) { in.OnRuntime = true }, want: ReasonOnRuntime},

		{name: "cache disabled", modify: func(in *Inputs) { in.CacheDisabled = true }, want: ReasonCacheDisabled},
		{name: "development build", modify: func(in *Inputs) { in.Version = "1.31.0-dev+abcdef123456" }, want: ReasonDevelopmentBuild},
		{name: "snapshot build", modify: func(in *Inputs) { in.Version = "1.30.1-dev+abcdef1" }, want: ReasonDevelopmentBuild},
		{name: "root in a user's home", modify: func(in *Inputs) { in.RootInUserHome = true }, want: ReasonRootInUserHome},
		{name: "root in a user's home before the state", modify: func(in *Inputs) {
			in.RootInUserHome = true
			in.State = consent.State{Consented: true, LastVersion: "1.30.0", Attempts: MaxAttempts}
			in.CI = true
		}, want: ReasonRootInUserHome},

		{name: "same version, settled within cooldown", modify: func(in *Inputs) {
			in.State.LastVersion = "1.30.0"
			in.State.LastRun = in.Now.Add(-CheckInterval + time.Second)
		}, want: ReasonAlreadyRan},
		{name: "same version, settled cooldown elapsed", modify: func(in *Inputs) {
			in.State.LastVersion = "1.30.0"
			in.State.LastRun = in.Now.Add(-CheckInterval)
		}, want: ReasonRun},
		{name: "same version, settled without last run (legacy state)", modify: func(in *Inputs) {
			in.State.LastVersion = "1.30.0"
		}, want: ReasonRun},
		{name: "same version, settled in the future", modify: func(in *Inputs) {
			in.State.LastVersion = "1.30.0"
			in.State.LastRun = in.Now.Add(time.Minute)
		}, want: ReasonRun},
		{name: "same version, settled before the user agreed", modify: func(in *Inputs) {
			in.State.LastVersion = "1.30.0"
			in.State.LastRun = in.Now
			in.AgreedNow = true
		}, want: ReasonRun},
		{name: "older CLI after a newer one ran, the user agreed", modify: func(in *Inputs) {
			in.State.LastVersion = "1.31.0"
			in.State.LastRun = in.Now.Add(-2 * CheckInterval)
			in.AgreedNow = true
		}, want: ReasonAlreadyRan},
		{name: "same version, failed before", modify: func(in *Inputs) {
			in.State = consent.State{Consented: true, LastVersion: "1.30.0", Attempts: MaxAttempts - 1}
		}, want: ReasonRun},
		{name: "same version, last attempt left", modify: func(in *Inputs) {
			in.State = consent.State{Consented: true, LastVersion: "1.30.0", Attempts: MaxAttempts - 1}
		}, want: ReasonRun},
		{name: "same version, retries exhausted within cooldown", modify: func(in *Inputs) {
			in.State = consent.State{Consented: true, LastVersion: "1.30.0", Attempts: MaxAttempts, LastAttempt: in.Now.Add(-CheckInterval + time.Second)}
		}, want: ReasonRetriesExhausted},
		{name: "same version, retries exhausted cooldown elapsed", modify: func(in *Inputs) {
			in.State = consent.State{Consented: true, LastVersion: "1.30.0", Attempts: MaxAttempts, LastAttempt: in.Now.Add(-CheckInterval)}
		}, want: ReasonRun},
		{name: "same version, gate lookup failed within cooldown", modify: func(in *Inputs) {
			in.State = consent.State{Consented: true, LastVersion: "1.30.0", Attempts: MaxAttempts, LastRun: in.Now.Add(-CheckInterval + time.Second)}
		}, want: ReasonRetriesExhausted},
		{name: "same version, gate lookup failed cooldown elapsed", modify: func(in *Inputs) {
			in.State = consent.State{Consented: true, LastVersion: "1.30.0", Attempts: MaxAttempts, LastRun: in.Now.Add(-CheckInterval)}
		}, want: ReasonRun},
		{name: "same version, failed just now", modify: func(in *Inputs) {
			in.State = consent.State{Consented: true, LastVersion: "1.30.0", Attempts: 1, LastAttempt: in.Now}
		}, want: ReasonRetryNotDue},
		{name: "same version, retry due", modify: func(in *Inputs) {
			in.State = consent.State{Consented: true, LastVersion: "1.30.0", Attempts: 1, LastAttempt: in.Now.Add(-firstRetryDelay)}
		}, want: ReasonRun},
		{name: "same version, gate lookup failed before the user agreed", modify: func(in *Inputs) {
			in.State = consent.State{Consented: true, LastVersion: "1.30.0", Attempts: MaxAttempts, LastRun: in.Now}
			in.AgreedNow = true
		}, want: ReasonRun},
		{name: "same version, retries exhausted before the user agreed", modify: func(in *Inputs) {
			in.State = consent.State{Consented: true, LastVersion: "1.30.0", Attempts: MaxAttempts, LastAttempt: in.Now.Add(-time.Hour)}
			in.AgreedNow = true
		}, want: ReasonRetriesExhausted},
		{name: "same version, retries exhausted while waiting", modify: func(in *Inputs) {
			in.State = consent.State{Consented: true, LastVersion: "1.30.0", Attempts: MaxAttempts, LastAttempt: in.Now}
		}, want: ReasonRetriesExhausted},
		{name: "CI before the retry wait", modify: func(in *Inputs) {
			in.State = consent.State{Consented: true, LastVersion: "1.30.0", Attempts: 1, LastAttempt: in.Now}
			in.CI = true
		}, want: ReasonSkippedCI},
		{name: "opt-out before the retry wait", modify: func(in *Inputs) {
			in.State = consent.State{LastVersion: "1.30.0", Attempts: 1, LastAttempt: in.Now, OptedOut: true}
		}, want: ReasonSkippedOptOut},
		{name: "retry wait before the gate", modify: func(in *Inputs) {
			in.State = consent.State{Consented: true, LastVersion: "1.30.0", Attempts: 1, LastAttempt: in.Now}
			in.GateOn = false
		}, want: ReasonRetryNotDue},
		{name: "new version while the old one waits", modify: func(in *Inputs) {
			in.State = consent.State{Consented: true, LastVersion: "1.29.0", Attempts: 1, LastAttempt: in.Now}
		}, want: ReasonRun},
		{name: "new version after retries exhausted", modify: func(in *Inputs) {
			in.State = consent.State{Consented: true, LastVersion: "1.29.0", Attempts: MaxAttempts, LastAttempt: in.Now}
		}, want: ReasonRun},
		{name: "older CLI after a newer one ran", modify: func(in *Inputs) {
			in.State.LastVersion = "1.31.0"
			in.State.LastRun = in.Now.Add(-2 * CheckInterval)
		}, want: ReasonAlreadyRan},
		{name: "older CLI while a newer one retries", modify: func(in *Inputs) { in.State = consent.State{Consented: true, LastVersion: "1.31.0", Attempts: 2} }, want: ReasonAlreadyRan},
		{name: "newer CLI after an older one ran", modify: func(in *Inputs) {
			in.State.LastVersion = "1.29.5"
			in.State.LastRun = in.Now
		}, want: ReasonRun},

		{name: "CI", modify: func(in *Inputs) { in.CI = true }, want: ReasonSkippedCI},
		{name: "CI before the opt-out", modify: func(in *Inputs) { in.CI = true; in.EnvOptOut = true }, want: ReasonSkippedCI},
		{name: "env opt-out", modify: func(in *Inputs) { in.EnvOptOut = true }, want: ReasonSkippedOptOut},
		{name: "persisted opt-out", modify: func(in *Inputs) { in.State = consent.State{OptedOut: true} }, want: ReasonSkippedOptOut},
		{name: "env opt-out over a stored consent", modify: func(in *Inputs) { in.EnvOptOut = true }, want: ReasonSkippedOptOut},
		{name: "opt-out before the gate", modify: func(in *Inputs) { in.State = consent.State{OptedOut: true}; in.GateOn = false }, want: ReasonSkippedOptOut},

		{name: "unknown consent", modify: func(in *Inputs) { in.State = consent.State{} }, want: ReasonNoConsent},
		{name: "unknown consent on a retry", modify: func(in *Inputs) { in.State = consent.State{LastVersion: "1.30.0", Attempts: MaxAttempts - 1} }, want: ReasonNoConsent},
		{name: "CI before the consent", modify: func(in *Inputs) { in.State = consent.State{}; in.CI = true }, want: ReasonSkippedCI},
		{name: "env opt-out before the consent", modify: func(in *Inputs) { in.State = consent.State{}; in.EnvOptOut = true }, want: ReasonSkippedOptOut},
		{name: "consent before the retry wait", modify: func(in *Inputs) {
			in.State = consent.State{LastVersion: "1.30.0", Attempts: 1, LastAttempt: in.Now}
		}, want: ReasonNoConsent},
		{name: "consent before the gate", modify: func(in *Inputs) { in.State = consent.State{}; in.GateOn = false }, want: ReasonNoConsent},
		{name: "consent before the holdout", modify: func(in *Inputs) { in.State = consent.State{}; in.Bucket = 0 }, want: ReasonNoConsent},
		{name: "settled version before the consent", modify: func(in *Inputs) { in.State = consent.State{LastVersion: "1.30.0", LastRun: in.Now} }, want: ReasonAlreadyRan},
		{name: "gate off", modify: func(in *Inputs) { in.GateOn = false }, want: ReasonGateOff},
		{name: "gate off hides the holdout", modify: func(in *Inputs) { in.GateOn = false; in.Bucket = 0 }, want: ReasonGateOff},
		{name: "holdout", modify: func(in *Inputs) { in.Bucket = HoldoutPercent - 1 }, want: ReasonSkippedHoldout},
		{name: "first bucket is holdout", modify: func(in *Inputs) { in.Bucket = 0 }, want: ReasonSkippedHoldout},
		{name: "last bucket is treatment", modify: func(in *Inputs) { in.Bucket = 99 }, want: ReasonRun},

		{name: "skipped command before everything", modify: func(in *Inputs) {
			in.SkippedCommand = true
			in.OnRuntime = true
			in.CacheDisabled = true
			in.CI = true
		}, want: ReasonSkippedCommand},
		{name: "settled version before CI", modify: func(in *Inputs) { in.State.LastVersion = "1.30.0"; in.State.LastRun = in.Now; in.CI = true }, want: ReasonAlreadyRan},
		{name: "settled CI stays settled after cooldown", modify: func(in *Inputs) {
			in.State.LastVersion = "1.30.0"
			in.State.LastRun = in.Now.Add(-2 * CheckInterval)
			in.CI = true
		}, want: ReasonAlreadyRan},
		{name: "settled opt-out stays settled after cooldown", modify: func(in *Inputs) {
			in.State = consent.State{LastVersion: "1.30.0", LastRun: in.Now.Add(-2 * CheckInterval), OptedOut: true}
		}, want: ReasonAlreadyRan},
		{name: "settled env opt-out stays settled after cooldown", modify: func(in *Inputs) {
			in.State.LastVersion = "1.30.0"
			in.State.LastRun = in.Now.Add(-2 * CheckInterval)
			in.EnvOptOut = true
		}, want: ReasonAlreadyRan},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			in := eligible
			tc.modify(&in)
			assert.Equal(t, tc.want, Decide(in))
		})
	}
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
			s := consent.State{Attempts: tc.attempts, LastAttempt: last}
			assert.Equal(t, tc.want, retryDue(s, last.Add(tc.since)))
		})
	}

	// A state an older CLI wrote has no last attempt.
	assert.True(t, retryDue(consent.State{Attempts: 3}, last))
}

func TestReasonDue(t *testing.T) {
	notDue := []Reason{ReasonSkippedCommand, ReasonOnRuntime, ReasonCacheDisabled, ReasonDevelopmentBuild, ReasonRootInUserHome, ReasonAlreadyRan, ReasonRetriesExhausted, ReasonRetryNotDue, ReasonNoConsent}
	due := []Reason{ReasonSkippedCI, ReasonSkippedOptOut, ReasonGateOff, ReasonSkippedHoldout, ReasonRun}
	for _, r := range notDue {
		assert.False(t, r.Due(), r)
	}
	for _, r := range due {
		assert.True(t, r.Due(), r)
	}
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
		// The state, the gate and the holdout do not matter.
		{name: "stored consent", modify: func(in *Inputs) { in.State.Consented = true }, want: true},
		{name: "stored opt-out", modify: func(in *Inputs) { in.State.OptedOut = true }, want: true},
		{name: "settled version", modify: func(in *Inputs) { in.State.LastVersion = "1.30.0" }, want: true},
		{name: "newer version ran", modify: func(in *Inputs) { in.State.LastVersion = "1.31.0" }, want: true},
		{name: "retries used up", modify: func(in *Inputs) { in.State = consent.State{LastVersion: "1.30.0", Attempts: MaxAttempts} }, want: true},
		{name: "gate on", modify: func(in *Inputs) { in.GateOn = true }, want: true},
		{name: "holdout", modify: func(in *Inputs) { in.Bucket = 0 }, want: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			in := base
			tc.modify(&in)
			assert.Equal(t, tc.want, Eligible(in))
		})
	}
}
