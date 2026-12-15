package installer

import (
	"context"
	"errors"
	"testing"

	"github.com/databricks/cli/libs/aitools/agents"
	"github.com/databricks/cli/libs/aitools/installer/consent"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/telemetry"
	"github.com/databricks/cli/libs/telemetry/protos"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// installerTestContext returns a context with an empty home, a telemetry
// logger, and discarded output.
func installerTestContext(t *testing.T) context.Context {
	t.Helper()
	ctx := env.WithUserHomeDir(cmdio.MockDiscard(t.Context()), t.TempDir())
	return WithInstallRecord(telemetry.WithNewLogger(ctx))
}

// consentEventsOf returns the consent events logged on ctx.
func consentEventsOf(ctx context.Context) []protos.AitoolsConsentEvent {
	var out []protos.AitoolsConsentEvent
	for _, e := range telemetry.BufferedEvents(ctx) {
		if e.AitoolsConsentEvent != nil {
			out = append(out, *e.AitoolsConsentEvent)
		}
	}
	return out
}

// skillsPlan is a plan that gives skill files to one agent.
func skillsPlan() []AgentPlanItem {
	return []AgentPlanItem{{Agent: &agents.Agent{Name: "test-agent", DisplayName: "Test Agent"}, Delivery: DeliverySkills}}
}

// fakeSkillsInstall returns Deps whose skills install calls install.
func fakeSkillsInstall(install func(ctx context.Context) error) Deps {
	return Deps{
		InstallSkills: func(ctx context.Context, _ ManifestSource, _ []*agents.Agent, _ InstallOptions) error {
			return install(ctx)
		},
	}
}

// A global install stores the consent to keep the tools up to date when it
// starts, and logs the event of the occasion its caller passes. An earlier
// opt-out stays. A project install stores no consent.
func TestInstallerRunStoresTheConsent(t *testing.T) {
	for _, tc := range []struct {
		name      string
		scope     string
		prior     consent.Status
		want      consent.Status
		wantEvent []protos.AitoolsConsentEvent
	}{
		{
			name:      "global",
			scope:     ScopeGlobal,
			want:      consent.Given,
			wantEvent: []protos.AitoolsConsentEvent{{Occasion: protos.AitoolsConsentOccasionAuthLoginQuestion, Answer: protos.AitoolsConsentAnswerConsented, Previous: protos.AitoolsStoredConsentUnknown}},
		},
		{
			name:      "global keeps an opt-out",
			scope:     ScopeGlobal,
			prior:     consent.OptedOut,
			want:      consent.OptedOut,
			wantEvent: []protos.AitoolsConsentEvent{{Occasion: protos.AitoolsConsentOccasionAuthLoginQuestion, Answer: protos.AitoolsConsentAnswerConsented, Previous: protos.AitoolsStoredConsentOptedOut}},
		},
		{
			name:  "project",
			scope: ScopeProject,
			want:  consent.Unknown,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := installerTestContext(t)
			t.Chdir(t.TempDir())
			if tc.prior != consent.Unknown {
				_, err := consent.Set(ctx, tc.prior)
				require.NoError(t, err)
			}
			var during consent.Status
			_, err := Installer{
				Plan:    skillsPlan(),
				Options: InstallOptions{Scope: tc.scope},
				Caller:  CallerAuthLogin,
				Quiet:   true,
				Deps: fakeSkillsInstall(func(ctx context.Context) error {
					s, err := consent.Load(ctx)
					require.NoError(t, err)
					during = s.Consent()
					return nil
				}),
			}.Run(ctx)
			require.NoError(t, err)

			assert.Equal(t, tc.want, during, "the consent is stored before anything is installed")
			s, err := consent.Load(ctx)
			require.NoError(t, err)
			assert.Equal(t, tc.want, s.Consent())
			assert.Equal(t, tc.wantEvent, consentEventsOf(ctx))
		})
	}
}

// A global install fails at once while another process holds the run lock.
// It still stores the consent, and logs the install event of the failure.
func TestInstallerRunFailsAtOnceWhileTheRunLockIsHeld(t *testing.T) {
	ctx := installerTestContext(t)
	unlock, ok := consent.TryLock(ctx)
	require.True(t, ok)
	t.Cleanup(unlock)

	_, err := Installer{
		Plan:    skillsPlan(),
		Options: InstallOptions{Scope: ScopeGlobal},
		Caller:  CallerInstallCommand,
		Quiet:   true,
		Deps: fakeSkillsInstall(func(context.Context) error {
			t.Error("installed while another process holds the run lock")
			return nil
		}),
	}.Run(ctx)

	assert.ErrorIs(t, err, ErrRunLocked)
	s, err := consent.Load(ctx)
	require.NoError(t, err)
	assert.Equal(t, consent.Given, s.Consent())
	var installEvents int
	for _, e := range telemetry.BufferedEvents(ctx) {
		if e.AitoolsInstallEvent != nil {
			installEvents++
			assert.NotEqual(t, protos.AitoolsErrorCategoryUnspecified, e.AitoolsInstallEvent.ErrorCategory)
		}
	}
	assert.Equal(t, 1, installEvents)
}

// Run rejects an install without its caller, and a scope it does not know.
func TestInstallerRunNeedsACallerAndAScope(t *testing.T) {
	ctx := installerTestContext(t)
	deps := fakeSkillsInstall(func(context.Context) error {
		t.Error("installed")
		return nil
	})

	_, err := Installer{Plan: skillsPlan(), Options: InstallOptions{Scope: ScopeGlobal}, Deps: deps}.Run(ctx)
	assert.Error(t, err)
	_, err = Installer{Plan: skillsPlan(), Options: InstallOptions{Scope: ScopeProject}, Deps: deps}.Run(ctx)
	assert.Error(t, err)
	_, err = Installer{Plan: skillsPlan(), Caller: CallerInstallCommand, Deps: deps}.Run(ctx)
	assert.Error(t, err)
}

// A global install on a machine without a global installation is recorded as
// in progress while it runs, and until every planned agent got its tools, so
// that the auto-updater finishes one that failed.
func TestInstallerRunRecordsAFirstInstall(t *testing.T) {
	for _, tc := range []struct {
		name           string
		installErr     error
		wantUnfinished bool
	}{
		{name: "done"},
		{name: "failed", installErr: errors.New("disk full"), wantUnfinished: true},
		// Refused before it saved anything: nothing is left to finish.
		{name: "refused", installErr: &RefusedError{Err: errors.New("kept the skill")}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := installerTestContext(t)
			var during consent.State
			res, err := Installer{
				Plan:    skillsPlan(),
				Options: InstallOptions{Scope: ScopeGlobal},
				Caller:  CallerAppsInit,
				Quiet:   true,
				Deps: fakeSkillsInstall(func(ctx context.Context) error {
					var err error
					during, err = consent.Load(ctx)
					require.NoError(t, err)
					return tc.installErr
				}),
			}.Run(ctx)
			assert.Equal(t, tc.installErr != nil, err != nil, "Run() = %v", err)

			assert.True(t, during.Installing, "recorded as in progress while it runs")
			assert.Equal(t, tc.wantUnfinished, res.Unfinished)
			s, err := consent.Load(ctx)
			require.NoError(t, err)
			assert.Equal(t, tc.wantUnfinished, s.Installing)
		})
	}
}

// A global install on a machine with a global installation records no first
// install.
func TestInstallerRunRecordsNoFirstInstallOverAnInstallation(t *testing.T) {
	ctx := installerTestContext(t)
	dir, err := GlobalSkillsDir(ctx)
	require.NoError(t, err)
	require.NoError(t, SaveState(dir, &InstallState{SchemaVersion: CurrentSchemaVersion, Skills: map[string]string{"databricks-sql": "0.1.0"}}))

	res, err := Installer{
		Plan:    skillsPlan(),
		Options: InstallOptions{Scope: ScopeGlobal},
		Caller:  CallerAppsInit,
		Quiet:   true,
		Deps:    fakeSkillsInstall(func(context.Context) error { return errors.New("disk full") }),
	}.Run(ctx)
	assert.Error(t, err)

	assert.False(t, res.Unfinished)
	s, err := consent.Load(ctx)
	require.NoError(t, err)
	assert.False(t, s.Installing)
}

// The caller of an install decides the consent event and the install event
// that the install logs.
func TestInstallerRunLogsTheEventsOfItsCaller(t *testing.T) {
	type events struct {
		Consents []protos.AitoolsConsentOccasion
		Triggers []protos.AitoolsInstallTrigger
	}
	for _, tc := range []struct {
		name   string
		caller Caller
		want   events
	}{
		{
			name:   "aitools install",
			caller: CallerInstallCommand,
			want:   events{Consents: []protos.AitoolsConsentOccasion{protos.AitoolsConsentOccasionInstall}, Triggers: []protos.AitoolsInstallTrigger{""}},
		},
		{
			name:   "auth login",
			caller: CallerAuthLogin,
			want:   events{Consents: []protos.AitoolsConsentOccasion{protos.AitoolsConsentOccasionAuthLoginQuestion}, Triggers: []protos.AitoolsInstallTrigger{protos.AitoolsInstallTriggerAutoFirstRun}},
		},
		{
			// apps init logs no install event.
			name:   "apps init",
			caller: CallerAppsInit,
			want:   events{Consents: []protos.AitoolsConsentOccasion{protos.AitoolsConsentOccasionAppsInitQuestion}},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := installerTestContext(t)
			_, err := Installer{
				Caller:  tc.caller,
				Plan:    skillsPlan(),
				Options: InstallOptions{Scope: ScopeGlobal},
				Quiet:   true,
				Deps:    fakeSkillsInstall(func(context.Context) error { return nil }),
			}.Run(ctx)
			require.NoError(t, err)

			var got events
			for _, e := range telemetry.BufferedEvents(ctx) {
				if e.AitoolsConsentEvent != nil {
					got.Consents = append(got.Consents, e.AitoolsConsentEvent.Occasion)
				}
				if e.AitoolsInstallEvent != nil {
					got.Triggers = append(got.Triggers, e.AitoolsInstallEvent.Trigger)
				}
			}
			assert.Equal(t, tc.want, got)
		})
	}
}

// A global install, first or not, records in its execution that it ran, also
// when the run lock stops it; a project install does not.
func TestInstallerRunRecordsAGlobalInstallInItsExecution(t *testing.T) {
	for _, tc := range []struct {
		name      string
		scope     string
		installed bool
		locked    bool
		want      bool
	}{
		{name: "first global install", scope: ScopeGlobal, want: true},
		{name: "global install over an installation", scope: ScopeGlobal, installed: true, want: true},
		{name: "global install stopped by the run lock", scope: ScopeGlobal, locked: true, want: true},
		{name: "project install", scope: ScopeProject, want: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := installerTestContext(t)
			t.Chdir(t.TempDir())
			if tc.installed {
				dir, err := GlobalSkillsDir(ctx)
				require.NoError(t, err)
				require.NoError(t, SaveState(dir, &InstallState{SchemaVersion: CurrentSchemaVersion, Skills: map[string]string{"databricks-sql": "0.1.0"}}))
			}
			if tc.locked {
				unlock, ok := consent.TryLock(ctx)
				require.True(t, ok)
				t.Cleanup(unlock)
			}
			_, _ = Installer{
				Caller:  CallerInstallCommand,
				Plan:    skillsPlan(),
				Options: InstallOptions{Scope: tc.scope},
				Quiet:   true,
				Deps:    fakeSkillsInstall(func(context.Context) error { return nil }),
			}.Run(ctx)

			assert.Equal(t, tc.want, globalInstallRan(ctx))
		})
	}
}
