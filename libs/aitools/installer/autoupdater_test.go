package installer

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/databricks/cli/internal/testutil"
	"github.com/databricks/cli/libs/aitools/agents"
	"github.com/databricks/cli/libs/aitools/installer/consent"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/dbr"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/telemetry"
	"github.com/databricks/cli/libs/telemetry/protos"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRunCanceledContextStopsBeforeActing(t *testing.T) {
	// Run skips in CI, and useragent.CiCdProvider reads CI markers such as
	// GITHUB_ACTIONS from the process environment, which ctx cannot override.
	testutil.SetAgentEnv(t)
	newCtx := func(t *testing.T) context.Context {
		t.Helper()
		home := t.TempDir()
		require.NoError(t, os.MkdirAll(filepath.Join(home, ".cursor"), 0o755))
		ctx := env.WithUserHomeDir(t.Context(), home)
		ctx = env.Set(ctx, "DATABRICKS_AITOOLS_AUTO_INSTALL_CLI_VERSION", "1.30.0")
		ctx = dbr.MockRuntime(ctx, dbr.Environment{})
		ctx = telemetry.WithNewLogger(cmdio.MockDiscard(ctx))
		_, err := consent.Set(ctx, consent.Given)
		require.NoError(t, err)
		return ctx
	}

	t.Run("already canceled before Run starts", func(t *testing.T) {
		ctx := newCtx(t)
		canceled, cancel := context.WithCancel(ctx)
		cancel()
		gateCalled := false
		u := AutoUpdater{
			Now: func() time.Time { return time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC) },
			GateOn: func(context.Context, string) (bool, error) {
				gateCalled = true
				return true, nil
			},
		}
		err := u.Run(canceled)
		assert.ErrorIs(t, err, errInterrupted)
		assert.False(t, gateCalled)
		s, err := consent.Load(ctx)
		require.NoError(t, err)
		assert.Equal(t, consent.State{Consented: true}, s, "pre-canceled run must not mutate state")
		assert.Empty(t, telemetry.BufferedEvents(ctx))
	})

	t.Run("canceled during pre-lock checks before taking the run lock", func(t *testing.T) {
		ctx := newCtx(t)
		runCtx, cancel := context.WithCancel(ctx)
		defer cancel()
		gateCalled := false
		u := AutoUpdater{
			Now: func() time.Time { return time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC) },
			RootInUserHome: func(context.Context) bool {
				// Cancel during environment checks, before TryLock.
				cancel()
				return false
			},
			GateOn: func(context.Context, string) (bool, error) {
				gateCalled = true
				return true, nil
			},
		}
		err := u.Run(runCtx)
		assert.ErrorIs(t, err, errInterrupted)
		assert.False(t, gateCalled)
		s, err := consent.Load(ctx)
		require.NoError(t, err)
		assert.Equal(t, consent.State{Consented: true}, s, "canceled run must not create an ID or mutate state")
		// Lock file was never even created because TryLock was not reached.
		home, err := env.UserHomeDir(ctx)
		require.NoError(t, err)
		assert.NoFileExists(t, filepath.Join(home, ".databricks", "aitools", "auto-install.lock"))
	})

	t.Run("canceled during check before counting an attempt", func(t *testing.T) {
		ctx := newCtx(t)
		home, err := env.UserHomeDir(ctx)
		require.NoError(t, err)
		// Add a plugin-capable agent so PlanGlobal calls Deps.PluginInstalled
		// during gate's pre-check (1st call) and again inside check() right
		// before startAttempt (2nd call).
		require.NoError(t, os.MkdirAll(filepath.Join(home, ".claude"), 0o755))
		runCtx, cancel := context.WithCancel(ctx)
		defer cancel()
		installCalled := false
		pluginChecks := 0
		u := AutoUpdater{
			Now: func() time.Time { return time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC) },
			// Ensure deterministic treatment bucket so gate proceeds to check().
			NewID:  func() string { return "treatment-machine" },
			GateOn: func(context.Context, string) (bool, error) { return true, nil },
			Deps: Deps{
				PluginInstalled: func(context.Context, *agents.Agent, string) bool {
					pluginChecks++
					if pluginChecks == 2 {
						cancel()
					}
					return false
				},
				InstallSkills: func(context.Context, ManifestSource, []*agents.Agent, InstallOptions) error {
					installCalled = true
					return nil
				},
			},
		}
		err = u.Run(runCtx)
		assert.ErrorIs(t, err, errInterrupted)
		assert.Equal(t, 2, pluginChecks, "must cancel inside check() before startAttempt")
		assert.False(t, installCalled)
		s, err := consent.Load(ctx)
		require.NoError(t, err)
		assert.Equal(t, 0, s.Attempts, "canceled run must not count an attempt")
		assert.Empty(t, s.LastVersion)
		assert.Empty(t, telemetry.BufferedEvents(ctx))
	})
}

func TestRunUpdatesExistingGlobalInstall(t *testing.T) {
	// Run skips in CI, and useragent.CiCdProvider reads CI markers such as
	// GITHUB_ACTIONS from the process environment, which ctx cannot override.
	testutil.SetAgentEnv(t)
	home := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(home, ".cursor", "skills", "databricks-sql"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(home, ".cursor", "skills", "databricks-sql", "SKILL.md"), []byte("v1"), 0o644))

	ctx := env.WithUserHomeDir(t.Context(), home)
	ctx = env.Set(ctx, "DATABRICKS_AITOOLS_AUTO_INSTALL_CLI_VERSION", "1.30.0")
	ctx = dbr.MockRuntime(ctx, dbr.Environment{})
	ctx, stderr := cmdio.NewTestContextWithStderr(ctx)
	ctx = telemetry.WithNewLogger(ctx)

	globalDir, err := GlobalSkillsDir(ctx)
	require.NoError(t, err)
	require.NoError(t, SaveState(globalDir, &InstallState{
		SchemaVersion: CurrentSchemaVersion,
		Release:       "v0.1.0",
		Skills:        map[string]string{"databricks-sql": "0.1.0"},
		Plugins:       map[string]PluginRecord{agents.NameClaudeCode: {Version: "0.1.0"}},
	}))
	require.NoError(t, consent.UpdateState(ctx, func(s *consent.State) {
		s.ID = "treatment-machine"
	}))

	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	var gotOpts UpdateOptions
	u := AutoUpdater{
		Now:    func() time.Time { return at },
		GateOn: func(context.Context, string) (bool, error) { return true, nil },
		Deps: Deps{
			UpdateSkills: func(_ context.Context, _ ManifestSource, _ []*agents.Agent, opts UpdateOptions) (*UpdateResult, error) {
				gotOpts = opts
				require.NoError(t, SaveState(globalDir, &InstallState{
					SchemaVersion: CurrentSchemaVersion,
					Release:       "v0.2.0",
					Skills:        map[string]string{"databricks-sql": "0.2.0"},
					Plugins:       map[string]PluginRecord{agents.NameClaudeCode: {Version: "0.1.0"}},
				}))
				return &UpdateResult{}, nil
			},
		},
	}

	require.NoError(t, u.Run(ctx))
	assert.Equal(t, UpdateOptions{Scope: ScopeGlobal, KeepModified: true, NoDowngrade: true}, gotOpts)
	assert.Contains(t, stderr.String(), "Updated Databricks AI tools for Cursor.")

	s, err := consent.Load(ctx)
	require.NoError(t, err)
	assert.Equal(t, consent.State{
		LastVersion: "1.30.0",
		LastRun:     at,
		Consented:   true,
		ID:          "treatment-machine",
	}, s)

	var outcomes []protos.AitoolsAutoInstallOutcome
	var consentOccasions []protos.AitoolsConsentOccasion
	for _, ev := range telemetry.BufferedEvents(ctx) {
		if ev.AitoolsAutoInstallEvent != nil {
			outcomes = append(outcomes, ev.AitoolsAutoInstallEvent.Outcome)
		}
		if ev.AitoolsConsentEvent != nil {
			consentOccasions = append(consentOccasions, ev.AitoolsConsentEvent.Occasion)
		}
	}
	assert.Equal(t, []protos.AitoolsConsentOccasion{protos.AitoolsConsentOccasionExistingInstall}, consentOccasions)
	assert.Equal(t, []protos.AitoolsAutoInstallOutcome{protos.AitoolsAutoInstallOutcomeInstalled}, outcomes)
}

// The run after a command that ran a global install, such as the one after a
// "yes" at `auth login`, does nothing: the install is as fresh as it gets, and
// one that failed was just reported. The next command repairs it.
func TestRunDoesNothingAfterAGlobalInstallInTheSameExecution(t *testing.T) {
	testutil.SetAgentEnv(t)
	home := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(home, ".cursor"), 0o755))
	ctx := env.WithUserHomeDir(t.Context(), home)
	ctx = env.Set(ctx, "DATABRICKS_AITOOLS_AUTO_INSTALL_CLI_VERSION", "1.30.0")
	ctx = dbr.MockRuntime(ctx, dbr.Environment{})
	ctx = telemetry.WithNewLogger(cmdio.MockDiscard(ctx))
	execution := WithInstallRecord(ctx)
	_, err := Installer{
		Caller:  CallerAuthLogin,
		Plan:    skillsPlan(),
		Options: InstallOptions{Scope: ScopeGlobal},
		Quiet:   true,
		Deps:    fakeSkillsInstall(func(context.Context) error { return errors.New("disk full") }),
	}.Run(execution)
	require.Error(t, err)

	lookups := 0
	u := AutoUpdater{GateOn: func(context.Context, string) (bool, error) {
		lookups++
		return false, nil
	}}
	require.NoError(t, u.Run(execution))
	assert.Equal(t, 0, lookups, "the run after the install looked the gate up")

	// The next command is an execution of its own.
	require.NoError(t, u.Run(WithInstallRecord(ctx)))
	assert.Equal(t, 1, lookups, "the run after the next command did not look the gate up")
}

// A run that showed its progress line and gave no agent new tools ends the
// line with the outcome, so the line never stays open.
func TestClosingNotice(t *testing.T) {
	first := GlobalPlan{}
	update := GlobalPlan{Installed: &InstallState{}}

	assert.Equal(t, "Databricks AI tools were not installed; a later command tries again.", closingNotice(first, true))
	assert.Equal(t, "Databricks AI tools were not installed; a later command tries again.", closingNotice(first, false), "a first install that was refused installed nothing")
	assert.Equal(t, "Databricks AI tools were not updated; a later command tries again.", closingNotice(update, true))
	assert.Equal(t, "Databricks AI tools are up to date.", closingNotice(update, false))
}

func TestReleaseForTelemetry(t *testing.T) {
	for _, tc := range []struct{ ref, want string }{
		{"v0.3.0", "0.3.0"},
		{"0.3.0", "0.3.0"},
		{"", ""},
		{"test-ref", ""},
		{"main", ""},
		{"v0.3", ""},
		{"v1.0.0-rc1", ""},
		{"v1.0.0+meta", ""},
	} {
		assert.Equal(t, tc.want, releaseForTelemetry(tc.ref), tc.ref)
	}
}

// A panic inside gateLocked after taking the run lock is recovered and still
// releases auto-install.lock, so later CLI runs are not locked out.
func TestRunReleasesLockOnPanicInGateLocked(t *testing.T) {
	testutil.SetAgentEnv(t)
	home := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(home, ".cursor"), 0o755))
	ctx := env.WithUserHomeDir(t.Context(), home)
	ctx = env.Set(ctx, "DATABRICKS_AITOOLS_AUTO_INSTALL_CLI_VERSION", "1.30.0")
	ctx = dbr.MockRuntime(ctx, dbr.Environment{})
	ctx = telemetry.WithNewLogger(cmdio.MockDiscard(ctx))
	_, err := consent.Set(ctx, consent.Given)
	require.NoError(t, err)

	u := AutoUpdater{
		Now: func() time.Time { return time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC) },
		GateOn: func(context.Context, string) (bool, error) {
			panic("boom inside gateLocked")
		},
	}
	assert.NotPanics(t, func() { assert.ErrorContains(t, u.Run(ctx), "panic: boom inside gateLocked") })

	unlock, ok := consent.TryLock(ctx)
	require.True(t, ok, "auto-install.lock must be released after panic in gateLocked")
	unlock()
}
