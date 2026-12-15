package installer

import (
	"bytes"
	"context"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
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

// ourPlugin is a record of the databricks plugin installed from the Databricks
// marketplace at version.
func ourPlugin(version string) PluginRecord {
	return PluginRecord{Marketplace: "databricks-agent-skills", Plugin: "databricks", Scope: "user", Version: version}
}

// pluginUpdates is what updatePlugins did: the release lookups, the agents
// whose plugin it updated through their CLI, the agents it reported as
// updated, and the plugin versions the install state records after it.
type pluginUpdates struct {
	Lookups  int
	Calls    []string
	Updated  []string
	Versions map[string]string
}

// The update after a command updates only the out-of-date plugins of the
// Databricks marketplace whose agent has its CLI on PATH and still has the
// plugin, and records each one as `databricks aitools update` does. The latest
// release is v0.3.0.
func TestUpdatePlugins(t *testing.T) {
	codexFailure := &BlockedError{Agent: agents.NameCodex, Reason: ReasonInstallFailed, Detail: "network unreachable"}
	claudeOfficial := PluginRecord{Marketplace: "claude-plugins-official", Plugin: "databricks", Scope: "user", Version: "0.2.6"}
	tests := []struct {
		name    string
		plugins map[string]PluginRecord
		// bins are the agent CLIs on PATH.
		bins []string
		// removed are the agents whose own records no longer show the plugin.
		removed     []string
		unstoppable bool
		lookupErr   error
		updateErrs  map[string]error
		refreshErrs map[string]error
		want        pluginUpdates
		// wantCategory is the telemetry category of the failure, if any.
		wantCategory protos.AitoolsErrorCategory
	}{
		{
			name:    "outdated plugins of the Databricks marketplace, not Claude Code's from Anthropic's",
			plugins: map[string]PluginRecord{agents.NameCodex: ourPlugin("0.2.6"), agents.NameCopilot: ourPlugin("0.2.6"), agents.NameClaudeCode: claudeOfficial},
			bins:    []string{"codex", "copilot", "claude"},
			want: pluginUpdates{
				Lookups:  1,
				Calls:    []string{agents.NameCodex, agents.NameCopilot},
				Updated:  []string{"Codex CLI", "GitHub Copilot"},
				Versions: map[string]string{agents.NameCodex: "0.3.0", agents.NameCopilot: "0.3.0", agents.NameClaudeCode: "0.2.6"},
			},
		},
		{
			name:    "a plugin at the latest release is left alone, one of unknown version is updated",
			plugins: map[string]PluginRecord{agents.NameCodex: ourPlugin("0.3.0"), agents.NameCopilot: ourPlugin("")},
			bins:    []string{"codex", "copilot"},
			want: pluginUpdates{
				Lookups:  1,
				Calls:    []string{agents.NameCopilot},
				Updated:  []string{"GitHub Copilot"},
				Versions: map[string]string{agents.NameCodex: "0.3.0", agents.NameCopilot: "0.3.0"},
			},
		},
		{
			name:    "an agent whose CLI is not on PATH",
			plugins: map[string]PluginRecord{agents.NameCodex: ourPlugin("0.2.6"), agents.NameCopilot: ourPlugin("0.2.6")},
			bins:    []string{"copilot"},
			want: pluginUpdates{
				Lookups:  1,
				Calls:    []string{agents.NameCopilot},
				Updated:  []string{"GitHub Copilot"},
				Versions: map[string]string{agents.NameCodex: "0.2.6", agents.NameCopilot: "0.3.0"},
			},
		},
		{
			name:    "a plugin removed with the agent's own CLI is not added back",
			plugins: map[string]PluginRecord{agents.NameCodex: ourPlugin("0.2.6"), agents.NameCopilot: ourPlugin("0.2.6")},
			bins:    []string{"codex", "copilot"},
			removed: []string{agents.NameCodex},
			want: pluginUpdates{
				Lookups:  1,
				Calls:    []string{agents.NameCopilot},
				Updated:  []string{"GitHub Copilot"},
				Versions: map[string]string{agents.NameCodex: "0.2.6", agents.NameCopilot: "0.3.0"},
			},
		},
		{
			name: "a record of another marketplace or another plugin is left alone",
			plugins: map[string]PluginRecord{
				agents.NameCodex:   {Marketplace: "other", Plugin: "databricks", Version: "0.2.6"},
				agents.NameCopilot: {Marketplace: "databricks-agent-skills", Plugin: "other", Version: "0.2.6"},
			},
			bins: []string{"codex", "copilot"},
			want: pluginUpdates{
				Versions: map[string]string{agents.NameCodex: "0.2.6", agents.NameCopilot: "0.2.6"},
			},
		},
		{
			// Only the development builds of June 2026 recorded Claude
			// Code's plugin from the Databricks marketplace.
			name:    "nothing to update looks no release up, also for Claude Code's plugin from the Databricks marketplace",
			plugins: map[string]PluginRecord{agents.NameClaudeCode: ourPlugin("0.2.6"), "future-agent": ourPlugin("0.2.6")},
			bins:    []string{"claude"},
			want: pluginUpdates{
				Versions: map[string]string{agents.NameClaudeCode: "0.2.6", "future-agent": "0.2.6"},
			},
		},
		{
			name:        "agent CLIs that cannot be stopped are not run",
			plugins:     map[string]PluginRecord{agents.NameCodex: ourPlugin("0.2.6")},
			bins:        []string{"codex"},
			unstoppable: true,
			want: pluginUpdates{
				Versions: map[string]string{agents.NameCodex: "0.2.6"},
			},
		},
		{
			name:      "the latest release cannot be looked up",
			plugins:   map[string]PluginRecord{agents.NameCodex: ourPlugin("0.2.6")},
			bins:      []string{"codex"},
			lookupErr: errors.New("no route to host"),
			want: pluginUpdates{
				Lookups:  1,
				Versions: map[string]string{agents.NameCodex: "0.2.6"},
			},
		},
		{
			name:       "a failed update does not stop the next one",
			plugins:    map[string]PluginRecord{agents.NameCodex: ourPlugin("0.2.6"), agents.NameCopilot: ourPlugin("0.2.6")},
			bins:       []string{"codex", "copilot"},
			updateErrs: map[string]error{agents.NameCodex: codexFailure},
			want: pluginUpdates{
				Lookups:  1,
				Calls:    []string{agents.NameCodex, agents.NameCopilot},
				Updated:  []string{"GitHub Copilot"},
				Versions: map[string]string{agents.NameCodex: "0.2.6", agents.NameCopilot: "0.3.0"},
			},
			wantCategory: protos.AitoolsErrorCategoryPluginInstallFailed,
		},
		{
			// The update ran from the local copy of the marketplace, so its
			// version is unknown, and the retry updates it again.
			name:        "an update after a failed marketplace refresh fails",
			plugins:     map[string]PluginRecord{agents.NameCodex: ourPlugin("0.2.6")},
			bins:        []string{"codex"},
			refreshErrs: map[string]error{agents.NameCodex: errors.New("could not reach github.com")},
			want: pluginUpdates{
				Lookups:  1,
				Calls:    []string{agents.NameCodex},
				Versions: map[string]string{agents.NameCodex: ""},
			},
			wantCategory: protos.AitoolsErrorCategoryPluginInstallFailed,
		},
		{
			name:        "a marketplace refresh that timed out",
			plugins:     map[string]PluginRecord{agents.NameCodex: ourPlugin("0.2.6")},
			bins:        []string{"codex"},
			refreshErrs: map[string]error{agents.NameCodex: &agentCmdTimeoutError{timeout: time.Minute, err: errors.New("signal: killed")}},
			want: pluginUpdates{
				Lookups:  1,
				Calls:    []string{agents.NameCodex},
				Versions: map[string]string{agents.NameCodex: ""},
			},
			wantCategory: protos.AitoolsErrorCategoryPluginCLITimeout,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			testutil.SetAgentEnv(t)
			fakeBinsOnPath(t, tc.bins...)
			ctx := env.WithUserHomeDir(cmdio.MockDiscard(t.Context()), t.TempDir())
			dir, err := GlobalSkillsDir(ctx)
			require.NoError(t, err)
			require.NoError(t, SaveState(dir, &InstallState{SchemaVersion: CurrentSchemaVersion, Release: "v0.2.6", Skills: map[string]string{}, Plugins: tc.plugins}))

			var got pluginUpdates
			u := AutoUpdater{
				AgentCLIsStoppable: func() bool { return !tc.unstoppable },
				Deps: Deps{
					ResolveRelease: func(context.Context, ...string) (Release, error) {
						got.Lookups++
						return Release{Ref: "v0.3.0", LookupErr: tc.lookupErr}, nil
					},
					PluginInstalled: func(_ context.Context, a *agents.Agent, _ string) bool {
						return !slices.Contains(tc.removed, a.Name)
					},
					UpdatePlugin: func(_ context.Context, a *agents.Agent, _ PluginRecord) (error, error) {
						got.Calls = append(got.Calls, a.Name)
						return tc.refreshErrs[a.Name], tc.updateErrs[a.Name]
					},
				},
			}.resolve()

			got.Updated, err = u.updatePlugins(ctx, dir)
			if tc.wantCategory == "" {
				assert.NoError(t, err)
			} else {
				assert.Equal(t, tc.wantCategory, ErrorCategory(err), "updatePlugins() error = %v", err)
			}
			state, err := LoadState(dir)
			require.NoError(t, err)
			got.Versions = map[string]string{}
			for name, rec := range state.Plugins {
				got.Versions[name] = rec.Version
			}
			assert.Equal(t, tc.want, got)
		})
	}
}

// pluginUpdateHome is a machine whose user consented, with Cursor's skills and
// a global installation of skills 0.1.0 that records the plugins of Codex CLI
// and GitHub Copilot at 0.2.6; both CLIs are on PATH. It returns the context
// of a run there, its stderr and the global skills directory.
func pluginUpdateHome(t *testing.T) (context.Context, *bytes.Buffer, string) {
	t.Helper()
	// Run skips in CI, and useragent.CiCdProvider reads CI markers such as
	// GITHUB_ACTIONS from the process environment, which ctx cannot override.
	testutil.SetAgentEnv(t)
	fakeBinsOnPath(t, "codex", "copilot")
	home := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(home, ".cursor", "skills", "databricks-sql"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(home, ".cursor", "skills", "databricks-sql", "SKILL.md"), []byte("v1"), 0o644))
	ctx := env.WithUserHomeDir(t.Context(), home)
	ctx = env.Set(ctx, "DATABRICKS_AITOOLS_AUTO_INSTALL_CLI_VERSION", "1.30.0")
	ctx = dbr.MockRuntime(ctx, dbr.Environment{})
	ctx, stderr := cmdio.NewTestContextWithStderr(ctx)
	ctx = telemetry.WithNewLogger(ctx)
	dir, err := GlobalSkillsDir(ctx)
	require.NoError(t, err)
	require.NoError(t, SaveState(dir, &InstallState{
		SchemaVersion: CurrentSchemaVersion,
		Release:       "v0.1.0",
		Skills:        map[string]string{"databricks-sql": "0.1.0"},
		Plugins:       map[string]PluginRecord{agents.NameCodex: ourPlugin("0.2.6"), agents.NameCopilot: ourPlugin("0.2.6")},
	}))
	require.NoError(t, consent.UpdateState(ctx, func(s *consent.State) {
		s.ID = "treatment-machine"
		s.Consented = true
	}))
	return ctx, stderr, dir
}

// pluginUpdateDeps are the operations of an update to the skills release
// v0.3.0 whose skill update records the skills at skills and whose plugin
// update calls update.
func pluginUpdateDeps(t *testing.T, dir, skills string, update func(ctx context.Context, a *agents.Agent) error) Deps {
	return Deps{
		UpdateSkills: func(context.Context, ManifestSource, []*agents.Agent, UpdateOptions) (*UpdateResult, error) {
			state, err := LoadState(dir)
			require.NoError(t, err)
			state.Skills = map[string]string{"databricks-sql": skills}
			require.NoError(t, SaveState(dir, state))
			return &UpdateResult{}, nil
		},
		ResolveRelease:  func(context.Context, ...string) (Release, error) { return Release{Ref: "v0.3.0"}, nil },
		PluginInstalled: func(context.Context, *agents.Agent, string) bool { return true },
		UpdatePlugin: func(ctx context.Context, a *agents.Agent, _ PluginRecord) (error, error) {
			return nil, update(ctx, a)
		},
	}
}

// recordedVersions returns the skill and plugin versions that the install
// state in dir records.
func recordedVersions(t *testing.T, dir string) map[string]string {
	t.Helper()
	state, err := LoadState(dir)
	require.NoError(t, err)
	versions := maps.Clone(state.Skills)
	for name, rec := range state.Plugins {
		versions[name] = rec.Version
	}
	return versions
}

func autoInstallEvents(ctx context.Context) []protos.AitoolsAutoInstallEvent {
	var events []protos.AitoolsAutoInstallEvent
	for _, e := range telemetry.BufferedEvents(ctx) {
		if e.AitoolsAutoInstallEvent != nil {
			events = append(events, *e.AitoolsAutoInstallEvent)
		}
	}
	return events
}

// A failed plugin update keeps the skill update, which the run still reports,
// and fails the attempt: the retry, once the retry delay has passed, updates
// the plugin that is still out of date and settles the version.
func TestRunRetriesAFailedPluginUpdate(t *testing.T) {
	ctx, stderr, dir := pluginUpdateHome(t)
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	copilotFailure := &BlockedError{Agent: agents.NameCopilot, Reason: ReasonInstallFailed, Detail: "network unreachable"}
	var calls []string
	failCopilot := true
	run := func(at time.Time) error {
		return AutoUpdater{
			Now:                func() time.Time { return at },
			GateOn:             func(context.Context, string) (bool, error) { return true, nil },
			AgentCLIsStoppable: func() bool { return true },
			Deps: pluginUpdateDeps(t, dir, "0.2.0", func(_ context.Context, a *agents.Agent) error {
				calls = append(calls, a.Name)
				if failCopilot && a.Name == agents.NameCopilot {
					return copilotFailure
				}
				return nil
			}),
		}.Run(ctx)
	}

	require.ErrorIs(t, run(at), copilotFailure)
	assert.Equal(t, "Updated Databricks AI tools for Cursor, Codex CLI. "+autoInstallNoticeCommands+"\n", stderr.String())
	assert.Equal(t, map[string]string{"databricks-sql": "0.2.0", agents.NameCodex: "0.3.0", agents.NameCopilot: "0.2.6"}, recordedVersions(t, dir))
	s, err := consent.Load(ctx)
	require.NoError(t, err)
	assert.Equal(t, consent.State{LastVersion: "1.30.0", Attempts: 1, LastAttempt: at, Consented: true, ID: "treatment-machine"}, s)

	stderr.Reset()
	failCopilot = false
	// The first retry waits 5 minutes.
	retry := at.Add(5 * time.Minute)
	require.NoError(t, run(retry))
	assert.Equal(t, "Updated Databricks AI tools for GitHub Copilot. "+autoInstallNoticeCommands+"\n", stderr.String())
	assert.Equal(t, map[string]string{"databricks-sql": "0.2.0", agents.NameCodex: "0.3.0", agents.NameCopilot: "0.3.0"}, recordedVersions(t, dir))
	s, err = consent.Load(ctx)
	require.NoError(t, err)
	assert.Equal(t, consent.State{LastVersion: "1.30.0", LastRun: retry, Consented: true, ID: "treatment-machine"}, s)

	assert.Equal(t, []string{agents.NameCodex, agents.NameCopilot, agents.NameCopilot}, calls)
	assert.Equal(t, []protos.AitoolsAutoInstallEvent{
		{Outcome: protos.AitoolsAutoInstallOutcomeFailed, HoldoutArm: protos.AitoolsHoldoutArmTreatment, ErrorCategory: protos.AitoolsErrorCategoryPluginInstallFailed, FromRelease: "0.1.0"},
		{Outcome: protos.AitoolsAutoInstallOutcomeInstalled, HoldoutArm: protos.AitoolsHoldoutArmTreatment, FromRelease: "0.1.0", ToRelease: "0.1.0"},
	}, autoInstallEvents(ctx))
}

// Ctrl+C during a plugin update stops the run before the next agent CLI
// starts. The plugin updated before it stays recorded, and the attempt is
// counted, so a later run updates the rest.
func TestRunStopsBetweenPluginUpdatesWhenInterrupted(t *testing.T) {
	ctx, stderr, dir := pluginUpdateHome(t)
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	ctx, interrupt := context.WithCancel(ctx)
	defer interrupt()
	var calls []string
	err := AutoUpdater{
		Now:                func() time.Time { return at },
		GateOn:             func(context.Context, string) (bool, error) { return true, nil },
		AgentCLIsStoppable: func() bool { return true },
		Deps: pluginUpdateDeps(t, dir, "0.1.0", func(_ context.Context, a *agents.Agent) error {
			calls = append(calls, a.Name)
			// Ctrl+C arrives while Codex CLI updates its plugin.
			interrupt()
			return nil
		}),
	}.Run(ctx)

	assert.ErrorIs(t, err, errInterrupted)
	assert.Equal(t, []string{agents.NameCodex}, calls)
	assert.Empty(t, stderr.String())
	assert.Equal(t, map[string]string{"databricks-sql": "0.1.0", agents.NameCodex: "0.3.0", agents.NameCopilot: "0.2.6"}, recordedVersions(t, dir))
	s, err := consent.Load(ctx)
	require.NoError(t, err)
	assert.Equal(t, consent.State{LastVersion: "1.30.0", Attempts: 1, LastAttempt: at, Consented: true, ID: "treatment-machine"}, s)
	assert.Equal(t, []protos.AitoolsAutoInstallEvent{
		{Outcome: protos.AitoolsAutoInstallOutcomeFailed, HoldoutArm: protos.AitoolsHoldoutArmTreatment, ErrorCategory: protos.AitoolsErrorCategoryCommandInterrupted, FromRelease: "0.1.0"},
	}, autoInstallEvents(ctx))
}
