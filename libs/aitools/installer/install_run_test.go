package installer

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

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
			assert.Equal(t, protos.AitoolsErrorCategoryUncategorized, e.AitoolsInstallEvent.ErrorCategory)
		}
	}
	assert.Equal(t, 1, installEvents)

	// CallerAuthLogin logs no install event when the run lock is held.
	loginCtx := installerTestContext(t)
	loginUnlock, ok := consent.TryLock(loginCtx)
	require.True(t, ok)
	t.Cleanup(loginUnlock)
	_, err = Installer{
		Plan:    skillsPlan(),
		Options: InstallOptions{Scope: ScopeGlobal},
		Caller:  CallerAuthLogin,
		Quiet:   true,
		Deps: fakeSkillsInstall(func(context.Context) error {
			t.Error("login installed while another process holds the run lock")
			return nil
		}),
	}.Run(loginCtx)
	assert.ErrorIs(t, err, ErrRunLocked)
	for _, e := range telemetry.BufferedEvents(loginCtx) {
		assert.Nil(t, e.AitoolsInstallEvent)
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

// A first install whose record cannot be written still installs: it runs
// unrecorded, and logs its install event.
func TestInstallerRunInstallsUnrecordedWhenTheStateCannotBeWritten(t *testing.T) {
	ctx := installerTestContext(t)
	home, err := env.UserHomeDir(ctx)
	require.NoError(t, err)
	// A directory where the lock of the state belongs: no state can be read
	// or written.
	require.NoError(t, os.MkdirAll(filepath.Join(home, ".databricks", "aitools", "auto-install.json.lock"), 0o755))
	installed := false

	res, err := Installer{
		Plan:    skillsPlan(),
		Options: InstallOptions{Scope: ScopeGlobal},
		Caller:  CallerAuthLogin,
		Quiet:   true,
		Deps: fakeSkillsInstall(func(context.Context) error {
			installed = true
			return nil
		}),
	}.Run(ctx)

	require.NoError(t, err)
	assert.True(t, installed)
	assert.False(t, res.Unfinished)
	var installEvents int
	for _, e := range telemetry.BufferedEvents(ctx) {
		if e.AitoolsInstallEvent != nil {
			installEvents++
		}
	}
	assert.Equal(t, 1, installEvents)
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

// A global install records in its execution that it ran, also when the run
// lock stops it; a project install does not.
func TestInstallerRunRecordsAGlobalInstallInItsExecution(t *testing.T) {
	for _, tc := range []struct {
		name   string
		scope  string
		locked bool
		want   bool
	}{
		{name: "global install", scope: ScopeGlobal, want: true},
		{name: "global install stopped by the run lock", scope: ScopeGlobal, locked: true, want: true},
		{name: "project install", scope: ScopeProject, want: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := installerTestContext(t)
			t.Chdir(t.TempDir())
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

// Question occasions (auth login, apps init) still log their consent event with
// previous=UNKNOWN when saving auto-install.json fails; CallerInstallCommand
// does not.
func TestInstallerRunLogsQuestionConsentEventWhenStateUnreadable(t *testing.T) {
	for _, tc := range []struct {
		name      string
		caller    Caller
		wantEvent bool
		wantOcc   protos.AitoolsConsentOccasion
	}{
		{name: "auth login", caller: CallerAuthLogin, wantEvent: true, wantOcc: protos.AitoolsConsentOccasionAuthLoginQuestion},
		{name: "apps init", caller: CallerAppsInit, wantEvent: true, wantOcc: protos.AitoolsConsentOccasionAppsInitQuestion},
		{name: "install command", caller: CallerInstallCommand, wantEvent: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := installerTestContext(t)
			home, err := env.UserHomeDir(ctx)
			require.NoError(t, err)
			stateDir := filepath.Join(home, ".databricks", "aitools")
			require.NoError(t, os.MkdirAll(stateDir, 0o755))
			require.NoError(t, os.WriteFile(filepath.Join(stateDir, "auto-install.json"), []byte("{not json"), 0o600))

			_, err = Installer{
				Caller:  tc.caller,
				Plan:    skillsPlan(),
				Options: InstallOptions{Scope: ScopeGlobal},
				Quiet:   true,
				Deps:    fakeSkillsInstall(func(context.Context) error { return nil }),
			}.Run(ctx)
			require.NoError(t, err)

			var got []*protos.AitoolsConsentEvent
			for _, ev := range telemetry.BufferedEvents(ctx) {
				if ev.AitoolsConsentEvent != nil {
					got = append(got, ev.AitoolsConsentEvent)
				}
			}
			if !tc.wantEvent {
				assert.Empty(t, got)
				return
			}
			require.Len(t, got, 1)
			assert.Equal(t, tc.wantOcc, got[0].Occasion)
			assert.Equal(t, protos.AitoolsConsentAnswerConsented, got[0].Answer)
			assert.Equal(t, protos.AitoolsStoredConsentUnknown, got[0].Previous)
		})
	}
}

// A global `aitools install` whose plan is only skips stores no consent.
func TestInstallerRunSkipsConsentForSkipOnlyInstallCommandPlan(t *testing.T) {
	ctx := installerTestContext(t)
	skipPlan := []AgentPlanItem{{
		Agent:             agents.ByName(agents.NameClaudeCode),
		Delivery:          DeliverySkip,
		Reason:            "already has the databricks plugin",
		SkipErrorCategory: protos.AitoolsErrorCategoryUncategorized,
		Explicit:          true,
	}}
	_, err := Installer{
		Caller:  CallerInstallCommand,
		Plan:    skipPlan,
		Options: InstallOptions{Scope: ScopeGlobal},
		Quiet:   true,
		Deps:    fakeSkillsInstall(func(context.Context) error { return nil }),
	}.Run(ctx)
	require.Error(t, err)

	s, err := consent.Load(ctx)
	require.NoError(t, err)
	assert.Equal(t, consent.Unknown, s.Consent())
	for _, ev := range telemetry.BufferedEvents(ctx) {
		assert.Nil(t, ev.AitoolsConsentEvent)
	}
}

// A refusal when another agent only kept a plugin it already had (OutcomeKept)
// and nothing was newly installed or saved clears Installing, so a later CLI
// version does not mistake user-placed skills for an unfinished install.
func TestInstallerRunRefusalWithOnlyKeptPluginClearsInstalling(t *testing.T) {
	ctx := installerTestContext(t)
	claude := agents.ByName(agents.NameClaudeCode)
	cursor := agents.ByName(agents.NameCursor)
	plan := []AgentPlanItem{
		{
			Agent:             claude,
			Delivery:          DeliverySkip,
			Reason:            "already has the databricks plugin",
			SkipErrorCategory: protos.AitoolsErrorCategoryUncategorized,
			PluginRemoval:     "remove plugin",
		},
		{
			Agent:    cursor,
			Delivery: DeliverySkills,
		},
	}
	res, err := Installer{
		Caller:  CallerAuthLogin,
		Plan:    plan,
		Options: InstallOptions{Scope: ScopeGlobal, KeepHandPlacedSkills: true},
		Quiet:   true,
		Deps: fakeSkillsInstall(func(context.Context) error {
			return &RefusedError{Err: errors.New("hand-placed skill")}
		}),
	}.Run(ctx)
	require.Error(t, err)
	assert.False(t, res.Unfinished)
	s, err := consent.Load(ctx)
	require.NoError(t, err)
	assert.False(t, s.Installing)
}

// Finishing a narrowed partial global install (--agents and/or --skills) stays
// within the agents and skills that the original command requested instead of
// widening to every detected agent and every skill.
func TestInstallerRunFinishPreservesNarrowedAgentsAndSkills(t *testing.T) {
	ctx := installerTestContext(t)
	home, err := env.UserHomeDir(ctx)
	require.NoError(t, err)
	// Three detected agents on disk; the user asked only for cursor and opencode.
	require.NoError(t, os.MkdirAll(filepath.Join(home, ".cursor"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(home, ".gemini", "antigravity"), 0o755))
	opencode := agents.ByName(agents.NameOpenCode)
	ocDir, err := opencode.ConfigDir(ctx)
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(ocDir, 0o755))

	cursor := agents.ByName(agents.NameCursor)
	plan := []AgentPlanItem{
		{Agent: cursor, Delivery: DeliverySkills, Explicit: true},
		{Agent: opencode, Delivery: DeliverySkills, Explicit: true},
	}
	res, err := Installer{
		Caller:  CallerInstallCommand,
		Plan:    plan,
		Options: InstallOptions{Scope: ScopeGlobal, SpecificSkills: []string{"databricks-a"}},
		Rerun:   InstallInvocation{Scope: ScopeGlobal, Agents: "cursor,opencode"},
		Quiet:   true,
		Deps: fakeSkillsInstall(func(context.Context) error {
			return errors.New("network failure")
		}),
	}.Run(ctx)
	require.Error(t, err)
	assert.True(t, res.Unfinished)

	s, err := consent.Load(ctx)
	require.NoError(t, err)
	assert.True(t, s.Installing)
	assert.Equal(t, []string{agents.NameCursor, agents.NameOpenCode}, s.InstallAgents)
	assert.Equal(t, []string{"databricks-a"}, s.InstallSkills)

	// PlanGlobal finishing the install plans ONLY cursor and opencode (not
	// Antigravity) and preserves SpecificSkills.
	gp, err := PlanGlobal(ctx, Deps{}, s, false)
	require.NoError(t, err)
	var plannedNames []string
	for _, it := range gp.Plan {
		plannedNames = append(plannedNames, it.Agent.Name)
	}
	assert.Equal(t, []string{agents.NameCursor, agents.NameOpenCode}, plannedNames)
	assert.Equal(t, []string{"databricks-a"}, gp.SpecificSkills)

	var gotSkills []string
	_, err = gp.FirstInstaller(callerAutoUpdater, Deps{
		InstallSkills: func(_ context.Context, _ ManifestSource, targetAgents []*agents.Agent, opts InstallOptions) error {
			var gotAgents []string
			for _, a := range targetAgents {
				gotAgents = append(gotAgents, a.Name)
			}
			assert.Equal(t, []string{agents.NameCursor, agents.NameOpenCode}, gotAgents)
			gotSkills = opts.SpecificSkills
			return nil
		},
	}).install(ctx)
	require.NoError(t, err)
	assert.Equal(t, []string{"databricks-a"}, gotSkills)

	// Once finished, all in-progress fields are cleared.
	s, err = consent.Load(ctx)
	require.NoError(t, err)
	assert.False(t, s.Installing)
	assert.Empty(t, s.InstallAgents)
	assert.Empty(t, s.InstallSkills)
}

// A context deadline exceeded (e.g. auto-updater timeout) is not a signal: an
// install that succeeded right as its deadline expired stays succeeded instead
// of turning into COMMAND_INTERRUPTED and Unfinished=true.
func TestInstallerRunDoesNotConvertDeadlineExceededToInterrupted(t *testing.T) {
	ctx := installerTestContext(t)
	dir, err := GlobalSkillsDir(ctx)
	require.NoError(t, err)
	timedOut, cancel := context.WithDeadline(ctx, time.Now().Add(-time.Second))
	defer cancel()
	require.ErrorIs(t, timedOut.Err(), context.DeadlineExceeded)

	plan := GlobalPlan{Dir: dir, Plan: skillsPlan()}
	res, err := plan.FirstInstaller(CallerAuthLogin, fakeSkillsInstall(func(context.Context) error {
		return nil
	})).Run(timedOut)
	require.NoError(t, err)
	assert.False(t, res.Unfinished)
	s, err := consent.Load(ctx)
	require.NoError(t, err)
	assert.False(t, s.Installing)
}
