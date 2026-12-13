package autoupdate

import (
	"testing"
	"time"

	"github.com/databricks/cli/libs/aitools/autoinstall"
	"github.com/stretchr/testify/assert"
)

func TestCheckState(t *testing.T) {
	t.Parallel()
	base := inputs{
		State:   autoinstall.State{Consented: true},
		Version: "1.30.0",
		Now:     time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC),
	}
	skip := func(r reason) stateDecision { return stateDecision{Action: actionSkip, Reason: r} }
	settle := func(r reason) stateDecision { return stateDecision{Action: actionSettle, Reason: r} }
	needsGate := stateDecision{Action: actionNeedsGate}

	tests := []struct {
		name   string
		modify func(in *inputs)
		want   stateDecision
	}{
		{name: "eligible", modify: func(in *inputs) {}, want: needsGate},
		{name: "skipped command", modify: func(in *inputs) { in.SkippedCommand = true }, want: skip(reasonSkippedCommand)},
		{name: "Databricks Runtime", modify: func(in *inputs) { in.OnRuntime = true }, want: skip(reasonOnRuntime)},
		{name: "cache disabled", modify: func(in *inputs) { in.CacheDisabled = true }, want: skip(reasonCacheDisabled)},
		{name: "development build", modify: func(in *inputs) { in.Version = "1.31.0-dev+abcdef123456" }, want: skip(reasonDevelopmentBuild)},
		{name: "snapshot build", modify: func(in *inputs) { in.Version = "1.30.1-dev+abcdef1" }, want: skip(reasonDevelopmentBuild)},
		{name: "root in a user's home", modify: func(in *inputs) { in.RootInUserHome = true }, want: skip(reasonRootInUserHome)},
		{name: "root in a user's home before the state", modify: func(in *inputs) {
			in.RootInUserHome = true
			in.State = autoinstall.State{Consented: true, LastVersion: "1.30.0", Attempts: MaxAttempts}
			in.CI = true
		}, want: skip(reasonRootInUserHome)},
		{name: "same version, settled within cooldown", modify: func(in *inputs) {
			in.State.LastVersion = "1.30.0"
			in.State.LastRun = in.Now.Add(-CheckInterval + time.Second)
		}, want: skip(reasonAlreadyRan)},
		{name: "same version, settled cooldown elapsed", modify: func(in *inputs) {
			in.State.LastVersion = "1.30.0"
			in.State.LastRun = in.Now.Add(-CheckInterval)
		}, want: needsGate},
		{name: "same version, settled without last run (legacy state)", modify: func(in *inputs) {
			in.State.LastVersion = "1.30.0"
		}, want: needsGate},
		{name: "same version, settled in the future", modify: func(in *inputs) {
			in.State.LastVersion = "1.30.0"
			in.State.LastRun = in.Now.Add(time.Minute)
		}, want: needsGate},
		{name: "same version, settled before the user agreed", modify: func(in *inputs) {
			in.State.LastVersion = "1.30.0"
			in.State.LastRun = in.Now
			in.AgreedNow = true
		}, want: needsGate},
		{name: "older CLI after a newer one ran, the user agreed", modify: func(in *inputs) {
			in.State.LastVersion = "1.31.0"
			in.State.LastRun = in.Now.Add(-2 * CheckInterval)
			in.AgreedNow = true
		}, want: skip(reasonAlreadyRan)},
		{name: "same version, failed before", modify: func(in *inputs) {
			in.State = autoinstall.State{Consented: true, LastVersion: "1.30.0", Attempts: MaxAttempts - 1}
		}, want: needsGate},
		{name: "same version, retries exhausted within cooldown", modify: func(in *inputs) {
			in.State = autoinstall.State{Consented: true, LastVersion: "1.30.0", Attempts: MaxAttempts, LastAttempt: in.Now.Add(-CheckInterval + time.Second)}
		}, want: skip(reasonRetriesExhausted)},
		{name: "same version, retries exhausted cooldown elapsed", modify: func(in *inputs) {
			in.State = autoinstall.State{Consented: true, LastVersion: "1.30.0", Attempts: MaxAttempts, LastAttempt: in.Now.Add(-CheckInterval)}
		}, want: needsGate},
		{name: "same version, gate lookup failed within cooldown", modify: func(in *inputs) {
			in.State = autoinstall.State{Consented: true, LastVersion: "1.30.0", Attempts: MaxAttempts, LastRun: in.Now.Add(-CheckInterval + time.Second)}
		}, want: skip(reasonRetriesExhausted)},
		{name: "same version, gate lookup failed cooldown elapsed", modify: func(in *inputs) {
			in.State = autoinstall.State{Consented: true, LastVersion: "1.30.0", Attempts: MaxAttempts, LastRun: in.Now.Add(-CheckInterval)}
		}, want: needsGate},
		{name: "same version, failed just now", modify: func(in *inputs) {
			in.State = autoinstall.State{Consented: true, LastVersion: "1.30.0", Attempts: 1, LastAttempt: in.Now}
		}, want: skip(reasonRetryNotDue)},
		{name: "same version, retry due", modify: func(in *inputs) {
			in.State = autoinstall.State{Consented: true, LastVersion: "1.30.0", Attempts: 1, LastAttempt: in.Now.Add(-firstRetryDelay)}
		}, want: needsGate},
		{name: "same version, gate lookup failed before the user agreed", modify: func(in *inputs) {
			in.State = autoinstall.State{Consented: true, LastVersion: "1.30.0", Attempts: MaxAttempts, LastRun: in.Now}
			in.AgreedNow = true
		}, want: needsGate},
		{name: "same version, retries exhausted before the user agreed", modify: func(in *inputs) {
			in.State = autoinstall.State{Consented: true, LastVersion: "1.30.0", Attempts: MaxAttempts, LastAttempt: in.Now.Add(-time.Hour)}
			in.AgreedNow = true
		}, want: skip(reasonRetriesExhausted)},
		{name: "same version, retries exhausted while waiting", modify: func(in *inputs) {
			in.State = autoinstall.State{Consented: true, LastVersion: "1.30.0", Attempts: MaxAttempts, LastAttempt: in.Now}
		}, want: skip(reasonRetriesExhausted)},
		{name: "CI before the retry wait", modify: func(in *inputs) {
			in.State = autoinstall.State{Consented: true, LastVersion: "1.30.0", Attempts: 1, LastAttempt: in.Now}
			in.CI = true
		}, want: settle(reasonSkippedCI)},
		{name: "opt-out before the retry wait", modify: func(in *inputs) {
			in.State = autoinstall.State{LastVersion: "1.30.0", Attempts: 1, LastAttempt: in.Now, OptedOut: true}
		}, want: settle(reasonSkippedOptOut)},
		{name: "new version while the old one waits", modify: func(in *inputs) {
			in.State = autoinstall.State{Consented: true, LastVersion: "1.29.0", Attempts: 1, LastAttempt: in.Now}
		}, want: needsGate},
		{name: "new version after retries exhausted", modify: func(in *inputs) {
			in.State = autoinstall.State{Consented: true, LastVersion: "1.29.0", Attempts: MaxAttempts, LastAttempt: in.Now}
		}, want: needsGate},
		{name: "older CLI after a newer one ran", modify: func(in *inputs) {
			in.State.LastVersion = "1.31.0"
			in.State.LastRun = in.Now.Add(-2 * CheckInterval)
		}, want: skip(reasonAlreadyRan)},
		{name: "older CLI while a newer one retries", modify: func(in *inputs) { in.State = autoinstall.State{Consented: true, LastVersion: "1.31.0", Attempts: 2} }, want: skip(reasonAlreadyRan)},
		{name: "newer CLI after an older one ran", modify: func(in *inputs) {
			in.State.LastVersion = "1.29.5"
			in.State.LastRun = in.Now
		}, want: needsGate},
		{name: "CI", modify: func(in *inputs) { in.CI = true }, want: settle(reasonSkippedCI)},
		{name: "CI before the opt-out", modify: func(in *inputs) { in.CI = true; in.EnvOptOut = true }, want: settle(reasonSkippedCI)},
		{name: "env opt-out", modify: func(in *inputs) { in.EnvOptOut = true }, want: settle(reasonSkippedOptOut)},
		{name: "persisted opt-out", modify: func(in *inputs) { in.State = autoinstall.State{OptedOut: true} }, want: settle(reasonSkippedOptOut)},
		{name: "env opt-out over a stored consent", modify: func(in *inputs) { in.EnvOptOut = true }, want: settle(reasonSkippedOptOut)},
		{name: "unknown consent", modify: func(in *inputs) { in.State = autoinstall.State{} }, want: skip(reasonNoConsent)},
		{name: "unknown consent on a retry", modify: func(in *inputs) { in.State = autoinstall.State{LastVersion: "1.30.0", Attempts: MaxAttempts - 1} }, want: skip(reasonNoConsent)},
		{name: "CI before the consent", modify: func(in *inputs) { in.State = autoinstall.State{}; in.CI = true }, want: settle(reasonSkippedCI)},
		{name: "env opt-out before the consent", modify: func(in *inputs) { in.State = autoinstall.State{}; in.EnvOptOut = true }, want: settle(reasonSkippedOptOut)},
		{name: "consent before the retry wait", modify: func(in *inputs) {
			in.State = autoinstall.State{LastVersion: "1.30.0", Attempts: 1, LastAttempt: in.Now}
		}, want: skip(reasonNoConsent)},
		{name: "settled version before the consent", modify: func(in *inputs) { in.State = autoinstall.State{LastVersion: "1.30.0", LastRun: in.Now} }, want: skip(reasonAlreadyRan)},
		{name: "skipped command before everything", modify: func(in *inputs) {
			in.SkippedCommand = true
			in.OnRuntime = true
			in.CacheDisabled = true
			in.CI = true
		}, want: skip(reasonSkippedCommand)},
		{name: "settled version before CI", modify: func(in *inputs) { in.State.LastVersion = "1.30.0"; in.State.LastRun = in.Now; in.CI = true }, want: skip(reasonAlreadyRan)},
		{name: "settled CI stays settled after cooldown", modify: func(in *inputs) {
			in.State.LastVersion = "1.30.0"
			in.State.LastRun = in.Now.Add(-2 * CheckInterval)
			in.CI = true
		}, want: skip(reasonAlreadyRan)},
		{name: "settled opt-out stays settled after cooldown", modify: func(in *inputs) {
			in.State = autoinstall.State{LastVersion: "1.30.0", LastRun: in.Now.Add(-2 * CheckInterval), OptedOut: true}
		}, want: skip(reasonAlreadyRan)},
		{name: "settled env opt-out stays settled after cooldown", modify: func(in *inputs) {
			in.State.LastVersion = "1.30.0"
			in.State.LastRun = in.Now.Add(-2 * CheckInterval)
			in.EnvOptOut = true
		}, want: skip(reasonAlreadyRan)},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			in := base
			tc.modify(&in)
			assert.Equal(t, tc.want, checkState(in))
		})
	}
}

func TestCheckEnvironment(t *testing.T) {
	t.Parallel()
	base := inputs{Version: "1.30.0"}
	assert.Empty(t, checkEnvironment(base))

	in := base
	in.RootInUserHome = true
	assert.Equal(t, reasonRootInUserHome, checkEnvironment(in))
}

func TestCheckRollout(t *testing.T) {
	t.Parallel()
	assert.Equal(t, rolloutGateOff, checkRollout(false, 99))
	assert.Equal(t, rolloutGateOff, checkRollout(false, 0), "gate off hides the holdout")
	assert.Equal(t, rolloutHoldout, checkRollout(true, 0), "first bucket is holdout")
	assert.Equal(t, rolloutHoldout, checkRollout(true, holdoutPercent-1))
	assert.Equal(t, rolloutRun, checkRollout(true, holdoutPercent))
	assert.Equal(t, rolloutRun, checkRollout(true, 99), "last bucket is treatment")
}

func TestRetryDue(t *testing.T) {
	t.Parallel()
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
			t.Parallel()
			s := autoinstall.State{Attempts: tc.attempts, LastAttempt: last}
			assert.Equal(t, tc.want, retryDue(s, last.Add(tc.since)))
		})
	}

	assert.True(t, retryDue(autoinstall.State{Attempts: 3}, last))
}

func TestEligible(t *testing.T) {
	t.Parallel()
	base := inputs{Version: "1.30.0", Now: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)}
	tests := []struct {
		name   string
		modify func(in *inputs)
		want   bool
	}{
		{name: "eligible", modify: func(in *inputs) {}, want: true},
		{name: "skipped command", modify: func(in *inputs) { in.SkippedCommand = true }},
		{name: "Databricks Runtime", modify: func(in *inputs) { in.OnRuntime = true }},
		{name: "cache disabled", modify: func(in *inputs) { in.CacheDisabled = true }},
		{name: "development build", modify: func(in *inputs) { in.Version = "1.30.0-dev+abcdef123456" }},
		{name: "root in a user's home", modify: func(in *inputs) { in.RootInUserHome = true }},
		{name: "CI", modify: func(in *inputs) { in.CI = true }},
		{name: "opt-out in the environment", modify: func(in *inputs) { in.EnvOptOut = true }},
		{name: "stored consent", modify: func(in *inputs) { in.State.Consented = true }, want: true},
		{name: "stored opt-out", modify: func(in *inputs) { in.State.OptedOut = true }, want: true},
		{name: "settled version", modify: func(in *inputs) { in.State.LastVersion = "1.30.0" }, want: true},
		{name: "newer version ran", modify: func(in *inputs) { in.State.LastVersion = "1.31.0" }, want: true},
		{name: "retries used up", modify: func(in *inputs) { in.State = autoinstall.State{LastVersion: "1.30.0", Attempts: MaxAttempts} }, want: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			in := base
			tc.modify(&in)
			assert.Equal(t, tc.want, eligible(in))
		})
	}
}
