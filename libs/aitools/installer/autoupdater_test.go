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
	"github.com/databricks/cli/libs/process"
	"github.com/databricks/cli/libs/telemetry"
	"github.com/databricks/cli/libs/telemetry/protos"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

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

	assert.Nil(t, u.Run(ctx))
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
	_, err := consent.Set(ctx, consent.Given)
	require.NoError(t, err)
	execution := WithInstallRecord(ctx)
	_, err = Installer{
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
	assert.Nil(t, u.Run(execution))
	assert.Equal(t, 0, lookups, "the run after the install looked the gate up")

	// The next command is an execution of its own.
	assert.Nil(t, u.Run(WithInstallRecord(ctx)))
	assert.Equal(t, 1, lookups, "the run after the next command did not look the gate up")
}

// A run catches Ctrl+C, a request to terminate and the terminal closing only
// while it looks the gate up and while it installs or updates; the rest of the
// run, also a run that stops before the gate lookup, catches nothing.
func TestRunCatchesSignalsOnlyAroundTheGateLookupAndTheInstall(t *testing.T) {
	for _, tc := range []struct {
		name      string
		consented bool
		installed bool
		want      []string
	}{
		{
			name: "without consent",
		},
		{
			name:      "first install",
			consented: true,
			want:      []string{"catch", "gate lookup", "stop", "catch", "install", "stop"},
		},
		{
			name:      "update",
			consented: true,
			installed: true,
			want:      []string{"catch", "gate lookup", "stop", "catch", "update", "stop"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			testutil.SetAgentEnv(t)
			home := t.TempDir()
			require.NoError(t, os.MkdirAll(filepath.Join(home, ".cursor"), 0o755))
			ctx := env.WithUserHomeDir(t.Context(), home)
			ctx = env.Set(ctx, "DATABRICKS_AITOOLS_AUTO_INSTALL_CLI_VERSION", "1.30.0")
			ctx = dbr.MockRuntime(ctx, dbr.Environment{})
			ctx = telemetry.WithNewLogger(cmdio.MockDiscard(ctx))
			require.NoError(t, consent.UpdateState(ctx, func(s *consent.State) {
				s.ID = "treatment-machine"
				s.Consented = tc.consented
			}))
			if tc.installed {
				globalDir, err := GlobalSkillsDir(ctx)
				require.NoError(t, err)
				require.NoError(t, SaveState(globalDir, &InstallState{SchemaVersion: CurrentSchemaVersion, Release: "v0.1.0", Skills: map[string]string{"databricks-sql": "0.1.0"}}))
			}

			var steps []string
			step := func(name string) { steps = append(steps, name) }
			u := AutoUpdater{
				Now: func() time.Time { return time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC) },
				GateOn: func(context.Context, string) (bool, error) {
					step("gate lookup")
					return true, nil
				},
				NotifyInterrupt: func(ctx context.Context, sigs ...os.Signal) (context.Context, func() os.Signal) {
					assert.Equal(t, process.InterruptSignals(), sigs)
					step("catch")
					return ctx, func() os.Signal {
						step("stop")
						return nil
					}
				},
				Deps: Deps{
					InstallSkills: func(context.Context, ManifestSource, []*agents.Agent, InstallOptions) error {
						step("install")
						return nil
					},
					UpdateSkills: func(context.Context, ManifestSource, []*agents.Agent, UpdateOptions) (*UpdateResult, error) {
						step("update")
						return &UpdateResult{}, nil
					},
				},
			}

			assert.Nil(t, u.Run(ctx))
			assert.Equal(t, tc.want, steps)
		})
	}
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
	assert.NotPanics(t, func() { assert.Nil(t, u.Run(ctx)) })

	unlock, ok := consent.TryLock(ctx)
	require.True(t, ok, "auto-install.lock must be released after panic in gateLocked")
	unlock()
}
