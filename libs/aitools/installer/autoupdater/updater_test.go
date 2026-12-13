package autoupdater

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/databricks/cli/internal/testutil"
	"github.com/databricks/cli/libs/aitools/agents"
	"github.com/databricks/cli/libs/aitools/installer"
	"github.com/databricks/cli/libs/aitools/installer/consent"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/dbr"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/telemetry"
	"github.com/databricks/cli/libs/telemetry/protos"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRunCanceledContextBeforeGateDoesNotMutateState(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(home, ".cursor"), 0o755))
	ctx := env.WithUserHomeDir(t.Context(), home)
	ctx = env.Set(ctx, "DATABRICKS_AITOOLS_AUTO_INSTALL_CLI_VERSION", "1.30.0")
	ctx = dbr.MockRuntime(ctx, dbr.Environment{})
	ctx = telemetry.WithNewLogger(cmdio.MockDiscard(ctx))

	_, err := consent.Set(ctx, consent.Given)
	require.NoError(t, err)

	// Case 1: already canceled before Run starts.
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	gateCalled := false
	u := New(nil, Options{
		Now: func() time.Time { return time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC) },
		GateOn: func(context.Context, string) (bool, error) {
			gateCalled = true
			return true, nil
		},
	})
	err = u.Run(canceled)
	assert.ErrorIs(t, err, errInterrupted)
	assert.False(t, gateCalled)
	s, err := consent.Load(ctx)
	require.NoError(t, err)
	assert.Equal(t, consent.State{Consented: true}, s, "pre-canceled run must not mutate state")
	assert.Empty(t, telemetry.BufferedEvents(ctx))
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

	globalDir, err := installer.GlobalSkillsDir(ctx)
	require.NoError(t, err)
	require.NoError(t, installer.SaveState(globalDir, &installer.InstallState{
		SchemaVersion: installer.CurrentSchemaVersion,
		Release:       "v0.1.0",
		Skills:        map[string]string{"databricks-sql": "0.1.0"},
		Plugins:       map[string]installer.PluginRecord{agents.NameClaudeCode: {Version: "0.1.0"}},
	}))
	require.NoError(t, consent.UpdateState(ctx, func(s *consent.State) {
		s.ID = "treatment-machine"
	}))

	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	var gotOpts installer.UpdateOptions
	u := New(nil, Options{
		Now:    func() time.Time { return at },
		GateOn: func(context.Context, string) (bool, error) { return true, nil },
		UpdateSkills: func(_ context.Context, _ installer.ManifestSource, _ []*agents.Agent, opts installer.UpdateOptions) (*installer.UpdateResult, error) {
			gotOpts = opts
			require.NoError(t, installer.SaveState(globalDir, &installer.InstallState{
				SchemaVersion: installer.CurrentSchemaVersion,
				Release:       "v0.2.0",
				Skills:        map[string]string{"databricks-sql": "0.2.0"},
				Plugins:       map[string]installer.PluginRecord{agents.NameClaudeCode: {Version: "0.1.0"}},
			}))
			return &installer.UpdateResult{}, nil
		},
	})

	require.NoError(t, u.Run(ctx))
	assert.Equal(t, installer.UpdateOptions{Scope: installer.ScopeGlobal, KeepModified: true, NoDowngrade: true}, gotOpts)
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

// A first install that ran in this process, such as the one after a "yes" at
// `auth login`, is as fresh as it gets, and one that failed was just reported:
// the run after the same command does nothing.
func TestRunDoesNothingAfterAFirstInstallInThisProcess(t *testing.T) {
	testutil.SetAgentEnv(t)
	t.Cleanup(installer.ResetFirstInstallStarted)
	home := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(home, ".cursor"), 0o755))
	ctx := env.WithUserHomeDir(t.Context(), home)
	ctx = env.Set(ctx, "DATABRICKS_AITOOLS_AUTO_INSTALL_CLI_VERSION", "1.30.0")
	ctx = dbr.MockRuntime(ctx, dbr.Environment{})
	ctx = telemetry.WithNewLogger(cmdio.MockDiscard(ctx))
	_, err := consent.Set(ctx, consent.Given)
	require.NoError(t, err)
	require.NoError(t, installer.MarkInstalling(ctx, nil))

	u := New(nil, Options{GateOn: func(context.Context, string) (bool, error) {
		t.Error("the gate was looked up")
		return true, nil
	}})
	require.NoError(t, u.Run(ctx))

	s, err := consent.Load(ctx)
	require.NoError(t, err)
	assert.Equal(t, consent.State{Consented: true, Installing: true}, s)
	assert.Empty(t, telemetry.BufferedEvents(ctx))
}
