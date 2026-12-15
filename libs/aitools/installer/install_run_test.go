package installer

import (
	"context"
	"errors"
	"os"
	"path/filepath"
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

// A global install of `databricks aitools install` stores the consent to keep
// the tools up to date once it set an agent up, and logs the event of the
// install occasion. An earlier opt-out stays. A global install that set no
// agent up, a project install and the install after a "yes" at login, whose
// question stores the consent, store none.
func TestInstallerRunStoresTheConsent(t *testing.T) {
	for _, tc := range []struct {
		name       string
		caller     Caller
		scope      string
		prior      consent.Status
		installErr error
		want       consent.Status
		wantEvent  []protos.AitoolsConsentEvent
	}{
		{
			name:      "global",
			caller:    CallerInstallCommand,
			scope:     ScopeGlobal,
			want:      consent.Given,
			wantEvent: []protos.AitoolsConsentEvent{{Occasion: protos.AitoolsConsentOccasionInstall, Answer: protos.AitoolsConsentAnswerConsented, Previous: protos.AitoolsStoredConsentUnknown}},
		},
		{
			// The install occasion logs only a change of the stored consent.
			name:   "global keeps an opt-out",
			caller: CallerInstallCommand,
			scope:  ScopeGlobal,
			prior:  consent.OptedOut,
			want:   consent.OptedOut,
		},
		{
			name:       "global that set no agent up",
			caller:     CallerInstallCommand,
			scope:      ScopeGlobal,
			installErr: errors.New("disk full"),
			want:       consent.Unknown,
		},
		{
			name:   "project",
			caller: CallerInstallCommand,
			scope:  ScopeProject,
			want:   consent.Unknown,
		},
		{
			name:   "auth login",
			caller: CallerAuthLogin,
			scope:  ScopeGlobal,
			want:   consent.Unknown,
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
				Caller:  tc.caller,
				Quiet:   true,
				Deps: fakeSkillsInstall(func(ctx context.Context) error {
					s, err := consent.Load(ctx)
					require.NoError(t, err)
					during = s.Consent()
					return tc.installErr
				}),
			}.Run(ctx)
			assert.Equal(t, tc.installErr != nil, err != nil, "Run() = %v", err)

			assert.Equal(t, tc.prior, during, "the consent is stored once the install set an agent up")
			s, err := consent.Load(ctx)
			require.NoError(t, err)
			assert.Equal(t, tc.want, s.Consent())
			assert.Equal(t, tc.wantEvent, consentEventsOf(ctx))
		})
	}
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

// A first install is recorded as in progress while it runs, and until every
// planned agent got its tools, so that the auto-updater finishes one that
// failed.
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
			dir, err := GlobalSkillsDir(ctx)
			require.NoError(t, err)
			var during consent.State
			res, err := GlobalPlan{Dir: dir, Plan: skillsPlan()}.FirstInstaller(CallerAuthLogin, fakeSkillsInstall(func(ctx context.Context) error {
				var err error
				during, err = consent.Load(ctx)
				require.NoError(t, err)
				return tc.installErr
			})).Run(ctx)
			assert.Equal(t, tc.installErr != nil, err != nil, "Run() = %v", err)

			assert.True(t, during.Installing, "recorded as in progress while it runs")
			assert.Equal(t, tc.wantUnfinished, res.Unfinished)
			s, err := consent.Load(ctx)
			require.NoError(t, err)
			assert.Equal(t, tc.wantUnfinished, s.Installing)
		})
	}
}

// A first install that cannot record itself in progress installs nothing and
// logs no install event: a later run could not tell the skills it left from
// the user's own.
func TestInstallerRunInstallsNothingWhenAFirstInstallCannotBeRecorded(t *testing.T) {
	ctx := installerTestContext(t)
	home, err := env.UserHomeDir(ctx)
	require.NoError(t, err)
	// A directory where the lock of the state belongs: no state can be written.
	require.NoError(t, os.MkdirAll(filepath.Join(home, ".databricks", "aitools", "auto-install.json.lock"), 0o755))
	dir, err := GlobalSkillsDir(ctx)
	require.NoError(t, err)

	res, err := GlobalPlan{Dir: dir, Plan: skillsPlan()}.FirstInstaller(CallerAuthLogin, fakeSkillsInstall(func(context.Context) error {
		t.Error("installed without recording the install")
		return nil
	})).Run(ctx)

	assert.Error(t, err)
	assert.Empty(t, res.Outcomes)
	assert.Empty(t, telemetry.BufferedEvents(ctx))
}

// An install that GlobalPlan.FirstInstaller did not make records no first
// install.
func TestInstallerRunRecordsNoFirstInstallOfTheInstallCommand(t *testing.T) {
	ctx := installerTestContext(t)

	res, err := Installer{
		Plan:    skillsPlan(),
		Options: InstallOptions{Scope: ScopeGlobal},
		Caller:  CallerInstallCommand,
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
			// The question of the login logs the consent.
			name:   "auth login",
			caller: CallerAuthLogin,
			want:   events{Triggers: []protos.AitoolsInstallTrigger{protos.AitoolsInstallTriggerAutoFirstRun}},
		},
		{
			// apps init logs no install event, and its question logs the
			// consent.
			name:   "apps init",
			caller: CallerAppsInit,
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

// A global install records in its execution that it ran; a project install
// does not.
func TestInstallerRunRecordsAGlobalInstallInItsExecution(t *testing.T) {
	for _, tc := range []struct {
		name  string
		scope string
		want  bool
	}{
		{name: "global install", scope: ScopeGlobal, want: true},
		{name: "project install", scope: ScopeProject, want: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := installerTestContext(t)
			t.Chdir(t.TempDir())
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

// Ctrl+C during a first install whose executePlan returned nil still marks the
// install as unfinished with COMMAND_INTERRUPTED, keeping consent.State.Installing.
func TestInstallerRunConvertsCanceledContextToInterrupted(t *testing.T) {
	ctx := installerTestContext(t)
	dir, err := GlobalSkillsDir(ctx)
	require.NoError(t, err)
	canceled, cancel := context.WithCancel(ctx)

	plan := GlobalPlan{
		Dir:  dir,
		Plan: skillsPlan(),
	}
	run := plan.FirstInstaller(CallerAuthLogin, fakeSkillsInstall(func(context.Context) error {
		cancel()
		return nil
	}))
	res, err := run.Run(canceled)
	require.Error(t, err)
	assert.Equal(t, protos.AitoolsErrorCategoryCommandInterrupted, ErrorCategory(err))
	assert.True(t, res.Unfinished)
	s, err := consent.Load(ctx)
	require.NoError(t, err)
	assert.True(t, s.Installing)
}
