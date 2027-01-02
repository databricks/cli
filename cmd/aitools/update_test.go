package aitools

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/aitools/agents"
	"github.com/databricks/cli/libs/aitools/installer"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/telemetry/protos"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func setupUpdateMock(t *testing.T) *[]installer.UpdateOptions {
	t.Helper()
	orig := updateSkillsFn
	t.Cleanup(func() { updateSkillsFn = orig })

	var calls []installer.UpdateOptions
	updateSkillsFn = func(_ context.Context, _ installer.ManifestSource, _ []*agents.Agent, opts installer.UpdateOptions) (*installer.UpdateResult, error) {
		calls = append(calls, opts)
		return &installer.UpdateResult{}, nil
	}
	return &calls
}

func resetUpdatePluginSeams(t *testing.T) {
	t.Helper()
	origUpdatePlugins := updatePluginsFn
	origInstallPlugin := updateInstallPluginForAgentFn
	origRecordPlugins := updateRecordPluginInstallsFn
	origCleanupLegacy := updateCleanupLegacyFn
	origHasManagedRawSkills := hasManagedRawSkillsForAgentFn
	t.Cleanup(func() {
		updatePluginsFn = origUpdatePlugins
		updateInstallPluginForAgentFn = origInstallPlugin
		updateRecordPluginInstallsFn = origRecordPlugins
		updateCleanupLegacyFn = origCleanupLegacy
		hasManagedRawSkillsForAgentFn = origHasManagedRawSkills
	})
}

func TestUpdateCheckPrintsNoChanges(t *testing.T) {
	noTelemetryAuth(t)
	setupTestAgents(t)
	t.Setenv("DATABRICKS_SKILLS_REF", "v0.2.6")
	setupUpdateMock(t)

	ctx, stderr := cmdio.NewTestContextWithStderr(t.Context())
	cmd := NewUpdateCmd()
	cmd.SetContext(ctx)
	cmd.SetArgs([]string{"--scope", "global", "--check"})

	require.NoError(t, cmd.Execute())
	assert.Contains(t, stderr.String(), "No changes.")
}

func TestUpdateCheckPrintsPluginState(t *testing.T) {
	for _, tc := range []struct {
		name    string
		version string
		want    string
	}{
		{name: "current", version: "0.2.6", want: "Codex CLI  databricks plugin v0.2.6 (up to date)"},
		{name: "older", version: "0.2.5", want: "Codex CLI  databricks plugin v0.2.5 (update available)"},
		// A record without a version (the last install or update could not
		// refresh the marketplace) may be behind, and `aitools update` would fix it.
		{name: "unknown", version: "", want: "Codex CLI  databricks plugin version unknown (update may be available)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := installer.PluginRecord{Marketplace: "databricks-agent-skills", Plugin: "databricks", Version: tc.version}
			testUpdateCheckPrintsPluginState(t, agents.NameCodex, rec, "", tc.want)
		})
	}
}

// For Claude Code the check shows the version Claude Code's own manifest
// records. From the shared claude-plugins-official marketplace, a version other
// than the latest release is not an update 'aitools update' can install: the
// marketplace decides it. From our own marketplace it is an update.
func TestUpdateCheckPrintsClaudeManifestState(t *testing.T) {
	const marketplaceNote = "(latest skills release v0.2.6; the claude-plugins-official marketplace decides which version Claude Code installs)"
	for _, tc := range []struct {
		name        string
		marketplace string
		manifest    string
		want        string
	}{
		{
			name:        "current",
			marketplace: "claude-plugins-official",
			manifest:    `{"plugins":{"databricks@claude-plugins-official":[{"scope":"user","version":"0.2.6"}]}}`,
			want:        "Claude Code  databricks plugin v0.2.6 (up to date)",
		},
		{
			name:        "older",
			marketplace: "claude-plugins-official",
			manifest:    `{"plugins":{"databricks@claude-plugins-official":[{"scope":"user","version":"0.2.5"}]}}`,
			want:        "Claude Code  databricks plugin v0.2.5 " + marketplaceNote,
		},
		{
			name:        "unversioned",
			marketplace: "claude-plugins-official",
			manifest:    `{"plugins":{"databricks@claude-plugins-official":[{"scope":"user"}]}}`,
			want:        "Claude Code  databricks plugin version unknown " + marketplaceNote,
		},
		{
			name:        "not in manifest",
			marketplace: "claude-plugins-official",
			manifest:    `{"plugins":{}}`,
			want:        "Claude Code  databricks plugin not installed in Claude Code",
		},
		// A record written before the marketplace was stored is from the
		// agent's current marketplace.
		{
			name:        "record without marketplace",
			marketplace: "",
			manifest:    `{"plugins":{"databricks@claude-plugins-official":[{"scope":"user","version":"0.2.5"}]}}`,
			want:        "Claude Code  databricks plugin v0.2.5 " + marketplaceNote,
		},
		{
			name:        "own marketplace older",
			marketplace: "databricks-agent-skills",
			manifest:    `{"plugins":{"databricks@databricks-agent-skills":[{"scope":"user","version":"0.2.5"}]}}`,
			want:        "Claude Code  databricks plugin v0.2.5 (update available)",
		},
		{
			name:        "own marketplace unversioned",
			marketplace: "databricks-agent-skills",
			manifest:    `{"plugins":{"databricks@databricks-agent-skills":[{"scope":"user"}]}}`,
			want:        "Claude Code  databricks plugin version unknown (update may be available)",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// The recorded version is the skills release, not what Claude Code installed.
			rec := installer.PluginRecord{Marketplace: tc.marketplace, Plugin: "databricks", Scope: "user", Version: "0.2.6"}
			testUpdateCheckPrintsPluginState(t, agents.NameClaudeCode, rec, tc.manifest, tc.want)
		})
	}
}

// testUpdateCheckPrintsPluginState records rec for the agent name in the global
// state, writes manifest as Claude Code's plugin manifest unless it is "", and
// checks that 'aitools update --check' prints want.
func testUpdateCheckPrintsPluginState(t *testing.T, name string, rec installer.PluginRecord, manifest, want string) {
	noTelemetryAuth(t)
	home := setupTestAgents(t)
	t.Setenv("DATABRICKS_SKILLS_REF", "v0.2.6")
	if manifest != "" {
		writeClaudeManifestBody(t, home, manifest)
	}

	origUpdateSkills := updateSkillsFn
	origUpdatePlugins := updatePluginsFn
	t.Cleanup(func() {
		updateSkillsFn = origUpdateSkills
		updatePluginsFn = origUpdatePlugins
	})
	updateSkillsFn = func(context.Context, installer.ManifestSource, []*agents.Agent, installer.UpdateOptions) (*installer.UpdateResult, error) {
		require.Fail(t, "pure plugin check should not update raw skills")
		return nil, nil
	}
	updatePluginsFn = func(context.Context, string, string) ([]installer.PluginUpdate, error) {
		require.Fail(t, "check mode must not run plugin update commands")
		return nil, nil
	}

	ctx, stderr := cmdio.NewTestContextWithStderr(t.Context())
	dir, err := installer.GlobalSkillsDir(ctx)
	require.NoError(t, err)
	require.NoError(t, installer.SaveState(dir, &installer.InstallState{
		SchemaVersion: 2,
		Release:       "v0.2.6",
		Plugins:       map[string]installer.PluginRecord{name: rec},
	}))

	cmd := NewUpdateCmd()
	cmd.SetContext(ctx)
	cmd.SetArgs([]string{"--scope", "global", "--check"})

	require.NoError(t, cmd.Execute())
	assert.Contains(t, stderr.String(), want)
}

func TestUpdateMigratesManagedRawSkillsToPlugins(t *testing.T) {
	noTelemetryAuth(t)
	setupTestAgents(t)
	fakeBinsOnPath(t, "claude", "codex", "copilot")
	t.Setenv("DATABRICKS_SKILLS_REF", "v0.2.6")
	resetUpdatePluginSeams(t)

	var rawUpdateAgents []string
	origUpdateSkills := updateSkillsFn
	t.Cleanup(func() { updateSkillsFn = origUpdateSkills })
	updateSkillsFn = func(_ context.Context, _ installer.ManifestSource, targetAgents []*agents.Agent, _ installer.UpdateOptions) (*installer.UpdateResult, error) {
		for _, a := range targetAgents {
			rawUpdateAgents = append(rawUpdateAgents, a.Name)
		}
		return &installer.UpdateResult{}, nil
	}
	updatePluginsFn = func(context.Context, string, string) ([]installer.PluginUpdate, error) {
		return nil, nil
	}

	var installed []pluginCall
	updateInstallPluginForAgentFn = func(_ context.Context, a *agents.Agent, scope, ref string) (installer.PluginRecord, error) {
		installed = append(installed, pluginCall{agent: a.Name, scope: scope})
		return installer.PluginRecord{
			Marketplace: a.Plugin.Marketplace,
			Plugin:      a.Plugin.ID,
			Scope:       scope,
			Version:     installer.DisplaySkillsVersion(ref),
		}, nil
	}

	var cleaned []string
	updateCleanupLegacyFn = func(_ context.Context, a *agents.Agent, _ string) error {
		cleaned = append(cleaned, a.Name)
		return nil
	}
	updateRecordPluginInstallsFn = func(ctx context.Context, scope string, records map[string]installer.PluginRecord, ref string) error {
		return installer.RecordPluginInstalls(ctx, scope, records, ref)
	}
	hasManagedRawSkillsForAgentFn = func(_ context.Context, a *agents.Agent, _ string) (bool, error) {
		return a.Plugin != nil, nil
	}

	ctx, stderr := cmdio.NewTestContextWithStderr(t.Context())
	dir, err := installer.GlobalSkillsDir(ctx)
	require.NoError(t, err)
	require.NoError(t, installer.SaveState(dir, &installer.InstallState{
		SchemaVersion: 2,
		Release:       "v0.2.5",
		Skills:        map[string]string{"databricks": "0.2.5"},
	}))

	cmd := NewUpdateCmd()
	cmd.SetContext(ctx)
	cmd.SetArgs([]string{"--scope", "global"})

	require.NoError(t, cmd.Execute())

	assert.Equal(t, []pluginCall{
		{agent: agents.NameClaudeCode, scope: agentScopeUser},
		{agent: agents.NameCodex, scope: agentScopeUser},
		{agent: agents.NameCopilot, scope: agentScopeUser},
	}, installed)
	assert.Equal(t, []string{agents.NameClaudeCode, agents.NameCodex, agents.NameCopilot}, cleaned)
	assert.Equal(t, []string{agents.NameCursor}, rawUpdateAgents)
	assert.Contains(t, stderr.String(), "Installing databricks plugin for Claude Code...")
	assert.Contains(t, stderr.String(), "GitHub Copilot  databricks plugin v0.2.6")

	state, err := installer.LoadState(dir)
	require.NoError(t, err)
	require.NotNil(t, state)
	assert.Contains(t, state.Plugins, agents.NameClaudeCode)
	assert.Contains(t, state.Plugins, agents.NameCodex)
	assert.Contains(t, state.Plugins, agents.NameCopilot)
}

// A pinned update that migrates agents to the plugin must not record the
// pinned release before the skills are reconciled: the skills update compares
// the recorded release with the pinned one, and would report "Already up to
// date." while skills of the release are missing.
func TestUpdatePluginMigrationLeavesTheReleaseToTheSkillsUpdate(t *testing.T) {
	ctx, dir, releaseAtSkillsUpdate := setupPinnedPluginMigration(t)
	require.NoError(t, installer.SaveState(dir, &installer.InstallState{
		SchemaVersion: 2,
		Release:       "v0.2.5",
		Skills:        map[string]string{"databricks": "0.2.5"},
	}))

	cmd := NewUpdateCmd()
	cmd.SetContext(ctx)
	cmd.SetArgs([]string{"--scope", "global"})
	require.NoError(t, cmd.Execute())

	assert.Equal(t, []string{"v0.2.5"}, *releaseAtSkillsUpdate)
	st, err := installer.LoadState(dir)
	require.NoError(t, err)
	// The plugin record is still labeled with the new release.
	assert.Equal(t, "0.2.6", st.Plugins[agents.NameClaudeCode].Version)
}

// A migration that leaves no agent on file skills skips the skills update, so
// the update records the pinned release itself. Here Claude Code migrates and
// Codex CLI has the plugin installed outside aitools.
func TestUpdatePluginMigrationWithoutFileAgentsRecordsTheRelease(t *testing.T) {
	ctx, dir, releaseAtSkillsUpdate := setupPinnedPluginMigration(t)
	home := os.Getenv("HOME")
	// Cursor is the only detected agent without a plugin.
	require.NoError(t, os.RemoveAll(filepath.Join(home, ".cursor")))
	require.NoError(t, os.MkdirAll(filepath.Join(home, ".codex"), 0o755))
	hasManagedRawSkillsForAgentFn = func(_ context.Context, a *agents.Agent, _ string) (bool, error) {
		return a.Name == agents.NameClaudeCode, nil
	}
	origAlreadyInstalled := pluginAlreadyInstalledFn
	t.Cleanup(func() { pluginAlreadyInstalledFn = origAlreadyInstalled })
	pluginAlreadyInstalledFn = func(context.Context, *agents.Agent, string) bool { return true }
	require.NoError(t, installer.SaveState(dir, &installer.InstallState{
		SchemaVersion: 2,
		Release:       "v0.2.5",
		Skills:        map[string]string{"databricks": "0.2.5"},
	}))

	cmd := NewUpdateCmd()
	cmd.SetContext(ctx)
	cmd.SetArgs([]string{"--scope", "global"})
	require.NoError(t, cmd.Execute())

	assert.Empty(t, *releaseAtSkillsUpdate)
	st, err := installer.LoadState(dir)
	require.NoError(t, err)
	assert.Equal(t, "v0.2.6", st.Release)
	assert.Equal(t, "0.2.6", st.Plugins[agents.NameClaudeCode].Version)
}

// Without recorded skills no skills update follows the migration, so the
// migration records the pinned release itself.
func TestUpdatePluginMigrationWithoutRecordedSkillsRecordsTheRelease(t *testing.T) {
	ctx, dir, releaseAtSkillsUpdate := setupPinnedPluginMigration(t)

	cmd := NewUpdateCmd()
	cmd.SetContext(ctx)
	cmd.SetArgs([]string{"--scope", "global"})
	require.NoError(t, cmd.Execute())

	assert.Empty(t, *releaseAtSkillsUpdate)
	st, err := installer.LoadState(dir)
	require.NoError(t, err)
	require.NotNil(t, st)
	assert.Equal(t, "v0.2.6", st.Release)
}

// setupPinnedPluginMigration pins the skills release to v0.2.6 and stubs the
// plugin seams so that every agent with a plugin migrates to it, recording the
// migration in the real state. It returns the global skills directory and the
// recorded release each skills update saw.
func setupPinnedPluginMigration(t *testing.T) (context.Context, string, *[]string) {
	t.Helper()
	noTelemetryAuth(t)
	setupTestAgents(t)
	fakeBinsOnPath(t, "claude", "codex", "copilot")
	t.Setenv("DATABRICKS_SKILLS_REF", "v0.2.6")
	resetUpdatePluginSeams(t)

	ctx := cmdio.MockDiscard(t.Context())
	dir, err := installer.GlobalSkillsDir(ctx)
	require.NoError(t, err)

	var releaseAtSkillsUpdate []string
	origUpdateSkills := updateSkillsFn
	t.Cleanup(func() { updateSkillsFn = origUpdateSkills })
	updateSkillsFn = func(context.Context, installer.ManifestSource, []*agents.Agent, installer.UpdateOptions) (*installer.UpdateResult, error) {
		st, err := installer.LoadState(dir)
		require.NoError(t, err)
		releaseAtSkillsUpdate = append(releaseAtSkillsUpdate, st.Release)
		return &installer.UpdateResult{}, nil
	}
	updatePluginsFn = func(context.Context, string, string) ([]installer.PluginUpdate, error) {
		return nil, nil
	}
	updateInstallPluginForAgentFn = func(_ context.Context, a *agents.Agent, scope, ref string) (installer.PluginRecord, error) {
		return installer.PluginRecord{Marketplace: a.Plugin.Marketplace, Plugin: a.Plugin.ID, Scope: scope, Version: installer.DisplaySkillsVersion(ref)}, nil
	}
	updateCleanupLegacyFn = func(context.Context, *agents.Agent, string) error { return nil }
	updateRecordPluginInstallsFn = installer.RecordPluginInstalls
	hasManagedRawSkillsForAgentFn = func(_ context.Context, a *agents.Agent, _ string) (bool, error) {
		return a.Plugin != nil, nil
	}
	return ctx, dir, &releaseAtSkillsUpdate
}

func TestUpdateKeepsRawSkillsWhenPluginMigrationStateWriteFails(t *testing.T) {
	noTelemetryAuth(t)
	setupTestAgents(t)
	fakeBinsOnPath(t, "claude", "codex", "copilot")
	t.Setenv("DATABRICKS_SKILLS_REF", "v0.2.6")
	resetUpdatePluginSeams(t)

	origUpdateSkills := updateSkillsFn
	t.Cleanup(func() { updateSkillsFn = origUpdateSkills })
	updateSkillsFn = func(context.Context, installer.ManifestSource, []*agents.Agent, installer.UpdateOptions) (*installer.UpdateResult, error) {
		require.Fail(t, "raw skill update should not continue after migration state write fails")
		return nil, nil
	}
	updatePluginsFn = func(context.Context, string, string) ([]installer.PluginUpdate, error) {
		return nil, nil
	}

	var installed []string
	updateInstallPluginForAgentFn = func(_ context.Context, a *agents.Agent, scope, ref string) (installer.PluginRecord, error) {
		installed = append(installed, a.Name)
		return installer.PluginRecord{
			Marketplace: a.Plugin.Marketplace,
			Plugin:      a.Plugin.ID,
			Scope:       scope,
			Version:     installer.DisplaySkillsVersion(ref),
		}, nil
	}

	var cleaned []string
	updateCleanupLegacyFn = func(_ context.Context, a *agents.Agent, _ string) error {
		cleaned = append(cleaned, a.Name)
		return nil
	}
	updateRecordPluginInstallsFn = func(context.Context, string, map[string]installer.PluginRecord, string) error {
		return errors.New("state write failed")
	}
	hasManagedRawSkillsForAgentFn = func(_ context.Context, a *agents.Agent, _ string) (bool, error) {
		return a.Plugin != nil, nil
	}

	ctx := cmdio.MockDiscard(t.Context())
	dir, err := installer.GlobalSkillsDir(ctx)
	require.NoError(t, err)
	require.NoError(t, installer.SaveState(dir, &installer.InstallState{
		SchemaVersion: 2,
		Release:       "v0.2.5",
		Skills:        map[string]string{"databricks": "0.2.5"},
	}))

	cmd := NewUpdateCmd()
	cmd.SetContext(ctx)
	cmd.SetArgs([]string{"--scope", "global"})

	err = cmd.Execute()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "state write failed")
	assert.Equal(t, []string{agents.NameClaudeCode, agents.NameCodex, agents.NameCopilot}, installed)
	assert.Empty(t, cleaned)

	state, err := installer.LoadState(dir)
	require.NoError(t, err)
	require.NotNil(t, state)
	assert.Empty(t, state.Plugins)
	assert.Equal(t, map[string]string{"databricks": "0.2.5"}, state.Skills)
}

func TestUpdateCheckPrintsPluginMigrationPlan(t *testing.T) {
	noTelemetryAuth(t)
	setupTestAgents(t)
	fakeBinsOnPath(t, "claude", "codex", "copilot")
	t.Setenv("DATABRICKS_SKILLS_REF", "v0.2.6")
	resetUpdatePluginSeams(t)
	setupUpdateMock(t)

	updatePluginsFn = func(context.Context, string, string) ([]installer.PluginUpdate, error) {
		require.Fail(t, "check mode must not run plugin update commands")
		return nil, nil
	}
	updateInstallPluginForAgentFn = func(context.Context, *agents.Agent, string, string) (installer.PluginRecord, error) {
		require.Fail(t, "check mode must not install plugins")
		return installer.PluginRecord{}, nil
	}
	updateRecordPluginInstallsFn = func(context.Context, string, map[string]installer.PluginRecord, string) error {
		require.Fail(t, "check mode must not record plugin installs")
		return nil
	}
	updateCleanupLegacyFn = func(context.Context, *agents.Agent, string) error {
		require.Fail(t, "check mode must not clean up legacy skills")
		return nil
	}
	hasManagedRawSkillsForAgentFn = func(_ context.Context, a *agents.Agent, _ string) (bool, error) {
		return a.Plugin != nil, nil
	}

	ctx, stderr := cmdio.NewTestContextWithStderr(t.Context())
	dir, err := installer.GlobalSkillsDir(ctx)
	require.NoError(t, err)
	require.NoError(t, installer.SaveState(dir, &installer.InstallState{
		SchemaVersion: 2,
		Release:       "v0.2.5",
		Skills:        map[string]string{"databricks": "0.2.5"},
	}))

	cmd := NewUpdateCmd()
	cmd.SetContext(ctx)
	cmd.SetArgs([]string{"--scope", "global", "--check"})

	require.NoError(t, cmd.Execute())
	assert.Contains(t, stderr.String(), "Claude Code  would migrate raw skills to databricks plugin")
	assert.Contains(t, stderr.String(), "Codex CLI  would migrate raw skills to databricks plugin")
	assert.Contains(t, stderr.String(), "GitHub Copilot  would migrate raw skills to databricks plugin")
	assert.NotContains(t, stderr.String(), "No changes.")
}

func TestUpdateDoesNotMigratePluginAgentWithoutManagedRawSkills(t *testing.T) {
	noTelemetryAuth(t)
	setupTestAgents(t)
	t.Setenv("DATABRICKS_SKILLS_REF", "v0.2.6")
	resetUpdatePluginSeams(t)

	var rawUpdateAgents []string
	origUpdateSkills := updateSkillsFn
	t.Cleanup(func() { updateSkillsFn = origUpdateSkills })
	updateSkillsFn = func(_ context.Context, _ installer.ManifestSource, targetAgents []*agents.Agent, _ installer.UpdateOptions) (*installer.UpdateResult, error) {
		for _, a := range targetAgents {
			rawUpdateAgents = append(rawUpdateAgents, a.Name)
		}
		return &installer.UpdateResult{}, nil
	}
	updatePluginsFn = func(context.Context, string, string) ([]installer.PluginUpdate, error) {
		return nil, nil
	}
	updateInstallPluginForAgentFn = func(context.Context, *agents.Agent, string, string) (installer.PluginRecord, error) {
		require.Fail(t, "must not migrate without managed raw skills")
		return installer.PluginRecord{}, nil
	}
	updateRecordPluginInstallsFn = func(context.Context, string, map[string]installer.PluginRecord, string) error {
		require.Fail(t, "must not record plugin installs without migration")
		return nil
	}
	updateCleanupLegacyFn = func(context.Context, *agents.Agent, string) error {
		require.Fail(t, "must not clean up without migration")
		return nil
	}
	hasManagedRawSkillsForAgentFn = func(context.Context, *agents.Agent, string) (bool, error) {
		return false, nil
	}

	ctx := cmdio.MockDiscard(t.Context())
	dir, err := installer.GlobalSkillsDir(ctx)
	require.NoError(t, err)
	require.NoError(t, installer.SaveState(dir, &installer.InstallState{
		SchemaVersion: 2,
		Release:       "v0.2.5",
		Skills:        map[string]string{"databricks": "0.2.5"},
	}))

	cmd := NewUpdateCmd()
	cmd.SetContext(ctx)
	cmd.SetArgs([]string{"--scope", "global"})

	require.NoError(t, cmd.Execute())
	assert.Equal(t, []string{agents.NameClaudeCode, agents.NameCursor}, rawUpdateAgents)
}

// An agent that has the plugin, which no install recorded, and no skill files
// of ours gets none from update: they would show every skill twice. One with
// skill files of ours keeps them up to date.
func TestUpdateLeavesOutPluginAgentsWithoutManagedRawSkills(t *testing.T) {
	noTelemetryAuth(t)
	setupTestAgents(t)
	t.Setenv("DATABRICKS_SKILLS_REF", "v0.2.6")
	// No agent CLI on PATH, so the agent's skill files are not migrated to
	// the plugin.
	fakeBinsOnPath(t)
	resetUpdatePluginSeams(t)
	stubPluginAlreadyInstalled(t, true)

	var rawUpdateAgents []string
	origUpdateSkills := updateSkillsFn
	t.Cleanup(func() { updateSkillsFn = origUpdateSkills })
	updateSkillsFn = func(_ context.Context, _ installer.ManifestSource, targetAgents []*agents.Agent, _ installer.UpdateOptions) (*installer.UpdateResult, error) {
		for _, a := range targetAgents {
			rawUpdateAgents = append(rawUpdateAgents, a.Name)
		}
		return &installer.UpdateResult{}, nil
	}
	updatePluginsFn = func(context.Context, string, string) ([]installer.PluginUpdate, error) {
		return nil, nil
	}
	updateInstallPluginForAgentFn = func(context.Context, *agents.Agent, string, string) (installer.PluginRecord, error) {
		require.Fail(t, "must not migrate without the agent's CLI")
		return installer.PluginRecord{}, nil
	}
	updateCleanupLegacyFn = func(context.Context, *agents.Agent, string) error {
		require.Fail(t, "must not clean up skill files the agent does not have")
		return nil
	}
	managedRawSkills := false
	hasManagedRawSkillsForAgentFn = func(context.Context, *agents.Agent, string) (bool, error) {
		return managedRawSkills, nil
	}

	ctx := cmdio.MockDiscard(t.Context())
	dir, err := installer.GlobalSkillsDir(ctx)
	require.NoError(t, err)
	require.NoError(t, installer.SaveState(dir, &installer.InstallState{
		SchemaVersion: 2,
		Release:       "v0.2.5",
		Skills:        map[string]string{"databricks": "0.2.5"},
	}))
	update := func() {
		t.Helper()
		rawUpdateAgents = nil
		cmd := NewUpdateCmd()
		cmd.SetContext(ctx)
		cmd.SetArgs([]string{"--scope", "global"})
		require.NoError(t, cmd.Execute())
	}

	update()
	assert.Equal(t, []string{agents.NameCursor}, rawUpdateAgents)

	managedRawSkills = true
	update()
	assert.Equal(t, []string{agents.NameClaudeCode, agents.NameCursor}, rawUpdateAgents)
}

// Raw skills the user chose with install --skills-only stay raw skills: update
// neither plans nor runs their migration to the plugin, and refreshes them.
func TestUpdateKeepsSkillsOnlyAgentsOnRawSkills(t *testing.T) {
	tests := []struct {
		name string
		// edited: Claude Code's copied skill was edited, so it has no skill
		// files that count as ours, and the user has since installed the
		// plugin through Claude itself.
		edited bool
	}{
		{
			name: "unedited copy",
		},
		{
			name:   "edited copy with the plugin installed later",
			edited: true,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			noTelemetryAuth(t)
			setupTestAgents(t)
			fakeBinsOnPath(t, "claude")
			t.Setenv("DATABRICKS_SKILLS_REF", "v0.2.6")
			resetUpdatePluginSeams(t)

			var rawUpdateAgents []string
			origUpdateSkills := updateSkillsFn
			t.Cleanup(func() { updateSkillsFn = origUpdateSkills })
			updateSkillsFn = func(_ context.Context, _ installer.ManifestSource, targetAgents []*agents.Agent, opts installer.UpdateOptions) (*installer.UpdateResult, error) {
				if !opts.Check {
					for _, a := range targetAgents {
						rawUpdateAgents = append(rawUpdateAgents, a.Name)
					}
				}
				return &installer.UpdateResult{}, nil
			}
			updatePluginsFn = func(context.Context, string, string) ([]installer.PluginUpdate, error) {
				return nil, nil
			}
			updateInstallPluginForAgentFn = func(context.Context, *agents.Agent, string, string) (installer.PluginRecord, error) {
				require.Fail(t, "must not migrate an agent the user put on raw skills")
				return installer.PluginRecord{}, nil
			}
			updateRecordPluginInstallsFn = func(context.Context, string, map[string]installer.PluginRecord, string) error {
				require.Fail(t, "must not record plugin installs without migration")
				return nil
			}
			updateCleanupLegacyFn = func(context.Context, *agents.Agent, string) error {
				require.Fail(t, "must not clean up the raw skills the user chose")
				return nil
			}
			hasManagedRawSkillsForAgentFn = func(_ context.Context, a *agents.Agent, _ string) (bool, error) {
				return a.Plugin != nil && !tc.edited, nil
			}
			stubPluginAlreadyInstalled(t, tc.edited)

			ctx, stderr := cmdio.NewTestContextWithStderr(t.Context())
			dir, err := installer.GlobalSkillsDir(ctx)
			require.NoError(t, err)
			require.NoError(t, installer.SaveState(dir, &installer.InstallState{
				SchemaVersion:    2,
				Release:          "v0.2.5",
				Skills:           map[string]string{"databricks": "0.2.5"},
				SkillsOnlyAgents: []string{agents.NameClaudeCode},
			}))

			check := NewUpdateCmd()
			check.SetContext(ctx)
			check.SetArgs([]string{"--scope", "global", "--check"})
			require.NoError(t, check.Execute())
			assert.NotContains(t, stderr.String(), "would migrate")

			update := NewUpdateCmd()
			update.SetContext(ctx)
			update.SetArgs([]string{"--scope", "global"})
			require.NoError(t, update.Execute())
			assert.Equal(t, []string{agents.NameClaudeCode, agents.NameCursor}, rawUpdateAgents)
		})
	}
}

func TestUpdateNoPruneFlag(t *testing.T) {
	noTelemetryAuth(t)
	setupTestAgents(t)
	calls := setupUpdateMock(t)

	ctx := cmdio.MockDiscard(t.Context())
	cmd := NewUpdateCmd()
	cmd.SetContext(ctx)
	cmd.SetArgs([]string{"--scope", "global", "--no-prune"})

	require.NoError(t, cmd.Execute())
	require.Len(t, *calls, 1)
	assert.True(t, (*calls)[0].NoPrune)
}

func TestUpdateScopeFlag(t *testing.T) {
	noTelemetryAuth(t)
	tests := []struct {
		name       string
		args       []string
		wantScopes []string
		wantErr    string
	}{
		// scope=project requires installed project state and is covered via TestParseScopeFlag
		// (cmd/aitools/scope_test.go) and TestResolveScopeForUpdateProjectFlagWithState. Here
		// we cover the no-state paths and the failure modes specific to the Cobra wiring.
		{name: "scope global", args: []string{"--scope", "global"}, wantScopes: []string{installer.ScopeGlobal}},
		{name: "scope both with no installs falls through to global", args: []string{"--scope", "both"}, wantScopes: []string{installer.ScopeGlobal}},
		{name: "scope invalid value", args: []string{"--scope", "all"}, wantErr: `invalid --scope "all"`},
		{name: "scope conflicts with legacy project", args: []string{"--scope", "global", "--project"}, wantErr: "cannot use --scope with --project or --global"},
		// Legacy `--project --global` is the supported "update both scopes" path
		// (preserved until the deprecated flags are removed). Without state, it
		// falls through to global per TestResolveScopeForUpdateBothFlagsNeitherInstalled.
		{name: "legacy both flags fall through to global without state", args: []string{"--project", "--global"}, wantScopes: []string{installer.ScopeGlobal}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setupTestAgents(t)
			calls := setupUpdateMock(t)

			ctx := cmdio.MockDiscard(t.Context())
			cmd := NewUpdateCmd()
			cmd.SetContext(ctx)
			cmd.SetArgs(tt.args)
			cmd.SilenceErrors = true
			cmd.SilenceUsage = true

			err := cmd.Execute()
			if tt.wantErr != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tt.wantErr)
				return
			}
			require.NoError(t, err)
			require.Len(t, *calls, len(tt.wantScopes))
			for i, scope := range tt.wantScopes {
				assert.Equal(t, scope, (*calls)[i].Scope)
			}
		})
	}
}

func TestUpdateProjectIncludesProjectSkillAgents(t *testing.T) {
	noTelemetryAuth(t)
	setupTestAgents(t)
	t.Setenv("DATABRICKS_SKILLS_REF", "v0.2.6")
	projectRoot := t.TempDir()
	t.Chdir(projectRoot)
	// Skills-only agents read project skills from their project config dirs; a
	// home-based detection would miss these, so update must use DetectProjectInstalled.
	require.NoError(t, os.MkdirAll(filepath.Join(projectRoot, ".pi", "skills", "databricks-core"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(projectRoot, ".gemini", "skills", "databricks-core"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(projectRoot, ".goose", "skills", "databricks-core"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(projectRoot, ".kiro", "skills", "databricks-core"), 0o755))

	ctx := cmdio.MockDiscard(t.Context())
	dir, err := installer.ProjectSkillsDir(ctx)
	require.NoError(t, err)
	require.NoError(t, installer.SaveState(dir, &installer.InstallState{
		SchemaVersion: 2,
		Release:       "v0.2.5",
		Scope:         installer.ScopeProject,
		Skills:        map[string]string{"databricks-core": "0.2.5"},
	}))

	origUpdateSkills := updateSkillsFn
	origUpdatePlugins := updatePluginsFn
	t.Cleanup(func() {
		updateSkillsFn = origUpdateSkills
		updatePluginsFn = origUpdatePlugins
	})
	var names []string
	updateSkillsFn = func(_ context.Context, _ installer.ManifestSource, targetAgents []*agents.Agent, _ installer.UpdateOptions) (*installer.UpdateResult, error) {
		for _, agent := range targetAgents {
			names = append(names, agent.Name)
		}
		return &installer.UpdateResult{}, nil
	}
	updatePluginsFn = func(context.Context, string, string) ([]installer.PluginUpdate, error) { return nil, nil }

	cmd := NewUpdateCmd()
	cmd.SetContext(ctx)
	cmd.SetArgs([]string{"--scope", "project"})
	require.NoError(t, cmd.Execute())
	assert.Contains(t, names, agents.NamePi)
	assert.Contains(t, names, agents.NameGemini)
	assert.Contains(t, names, agents.NameGoose)
	assert.Contains(t, names, agents.NameKiro)
}

// A default project install skips Codex, whose plugin is user-only, so Codex
// gets project skill files only from an explicit --skills-only install. A
// project update refreshes them where that install put them, and does not add
// them to a project that never gave Codex any, even though Codex reads project
// skills and is detected on the machine. .agents/skills is shared with other
// tools, so a databricks skill dir the CLI did not write there does not count.
func TestUpdateProjectAddsCodexOnlyWithItsProjectSkills(t *testing.T) {
	for _, tc := range []struct {
		name          string
		codexSkills   string // "", "foreign" (a plain dir) or "ours" (a symlink into the canonical dir)
		skillsOnly    bool
		wantCodexSeen bool
	}{
		{name: "no codex project skills"},
		{name: "another tool's skill in .agents/skills", codexSkills: "foreign"},
		{name: "codex project skills", codexSkills: "ours", wantCodexSeen: true},
		{name: "codex recorded as skills-only", skillsOnly: true, wantCodexSeen: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			noTelemetryAuth(t)
			home := setupTestAgents(t)
			require.NoError(t, os.MkdirAll(filepath.Join(home, ".codex"), 0o755))
			fakeBinsOnPath(t, "codex")
			t.Setenv("DATABRICKS_SKILLS_REF", "v0.2.6")
			resetUpdatePluginSeams(t)
			projectRoot := t.TempDir()
			t.Chdir(projectRoot)

			ctx := cmdio.MockDiscard(t.Context())
			dir, err := installer.ProjectSkillsDir(ctx)
			require.NoError(t, err)
			state := &installer.InstallState{
				SchemaVersion: 2,
				Release:       "v0.2.5",
				Scope:         installer.ScopeProject,
				Skills:        map[string]string{"databricks-core": "0.2.5"},
			}
			if tc.skillsOnly {
				state.SkillsOnlyAgents = []string{agents.NameCodex}
			}
			require.NoError(t, installer.SaveState(dir, state))

			codexDir := filepath.Join(projectRoot, ".agents", "skills")
			switch tc.codexSkills {
			case "foreign":
				require.NoError(t, os.MkdirAll(filepath.Join(codexDir, "databricks-core"), 0o755))
			case "ours":
				canonical := filepath.Join(dir, "databricks-core")
				require.NoError(t, os.MkdirAll(canonical, 0o755))
				require.NoError(t, os.MkdirAll(codexDir, 0o755))
				require.NoError(t, os.Symlink(canonical, filepath.Join(codexDir, "databricks-core")))
			}

			origUpdateSkills := updateSkillsFn
			t.Cleanup(func() { updateSkillsFn = origUpdateSkills })
			var names []string
			updateSkillsFn = func(_ context.Context, _ installer.ManifestSource, targetAgents []*agents.Agent, _ installer.UpdateOptions) (*installer.UpdateResult, error) {
				for _, agent := range targetAgents {
					names = append(names, agent.Name)
				}
				return &installer.UpdateResult{}, nil
			}
			updatePluginsFn = func(context.Context, string, string) ([]installer.PluginUpdate, error) { return nil, nil }
			hasManagedRawSkillsForAgentFn = func(context.Context, *agents.Agent, string) (bool, error) { return false, nil }

			cmd := NewUpdateCmd()
			cmd.SetContext(ctx)
			cmd.SetArgs([]string{"--scope", "project"})
			require.NoError(t, cmd.Execute())
			assert.Contains(t, names, agents.NameClaudeCode)
			assert.Equal(t, tc.wantCodexSeen, slices.Contains(names, agents.NameCodex), "agents: %v", names)
		})
	}
}

// projectUpdateAgents drops only a user-only-plugin agent that reads project
// skills (Codex) and has none the CLI wrote. Agents without project skills
// (Copilot) stay, so UpdateSkills names them when it skips them, and every
// other agent with project skills is added.
func TestProjectUpdateAgentsKeepsOtherAgents(t *testing.T) {
	project := t.TempDir()
	baseDir := filepath.Join(project, ".databricks", "aitools", "skills")
	claude := agents.ByName(agents.NameClaudeCode)
	cursor := agents.ByName(agents.NameCursor)
	codex := agents.ByName(agents.NameCodex)
	copilot := agents.ByName(agents.NameCopilot)
	pi := agents.ByName(agents.NamePi)
	installed := []*agents.Agent{claude, cursor, codex, copilot}
	state := &installer.InstallState{}

	assert.Equal(t, []*agents.Agent{claude, cursor, copilot}, projectUpdateAgents(installed, project, baseDir, state))
	// The detected list is not modified.
	assert.Equal(t, []*agents.Agent{claude, cursor, codex, copilot}, installed)

	canonical := filepath.Join(baseDir, "databricks-core")
	require.NoError(t, os.MkdirAll(canonical, 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(project, ".agents", "skills"), 0o755))
	require.NoError(t, os.Symlink(canonical, filepath.Join(project, ".agents", "skills", "databricks-core")))
	require.NoError(t, os.MkdirAll(filepath.Join(project, ".pi", "skills", "databricks-core"), 0o755))
	assert.Equal(t, []*agents.Agent{claude, cursor, codex, copilot, pi}, projectUpdateAgents(installed, project, baseDir, state))
}

func TestHasKnownPluginRecord(t *testing.T) {
	assert.False(t, hasKnownPluginRecord(&installer.InstallState{}))
	assert.False(t, hasKnownPluginRecord(&installer.InstallState{Plugins: map[string]installer.PluginRecord{"aider": {}}}))
	assert.True(t, hasKnownPluginRecord(&installer.InstallState{Plugins: map[string]installer.PluginRecord{"aider": {}, agents.NameCodex: {}}}))
}

// A plugin agent whose CLI is not on PATH keeps the raw skills install gave it,
// so update does not try, and fail, to migrate it to the plugin on every run.
func TestPluginMigrationCandidatesNeedTheCLI(t *testing.T) {
	setupTestAgents(t)
	fakeBinsOnPath(t, "codex")
	resetUpdatePluginSeams(t)
	hasManagedRawSkillsForAgentFn = func(context.Context, *agents.Agent, string) (bool, error) { return true, nil }

	candidates, err := pluginMigrationCandidatesForScope(t.Context(), installer.ScopeGlobal, nil)
	require.NoError(t, err)
	var names []string
	for _, c := range candidates {
		names = append(names, c.agent.Name)
	}
	assert.Equal(t, []string{agents.NameCodex}, names)
}

// Only the agents the user put on raw skills with install --skills-only stay
// there; other raw skills (an older CLI, a missing agent CLI) still migrate.
func TestPluginMigrationCandidatesSkipSkillsOnlyAgents(t *testing.T) {
	setupTestAgents(t)
	fakeBinsOnPath(t, "claude", "codex", "copilot")
	resetUpdatePluginSeams(t)
	hasManagedRawSkillsForAgentFn = func(context.Context, *agents.Agent, string) (bool, error) { return true, nil }

	state := &installer.InstallState{SkillsOnlyAgents: []string{agents.NameClaudeCode, agents.NameCodex}}
	candidates, err := pluginMigrationCandidatesForScope(t.Context(), installer.ScopeGlobal, state)
	require.NoError(t, err)
	var names []string
	for _, c := range candidates {
		names = append(names, c.agent.Name)
	}
	assert.Equal(t, []string{agents.NameCopilot}, names)
}

// Install keeps a plugin installed with Claude Code's own CLI without recording
// it, so update must not write the raw skills back next to it. A project's
// skill files are shared, so at project scope only a project-scope plugin of
// this project excludes the agent; a personal (user or local) plugin does not.
func TestExcludePluginAgentsReadsTheAgentsManifest(t *testing.T) {
	isolateAgents(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	project, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	t.Chdir(project)
	claude := agents.ByName(agents.NameClaudeCode)
	cursor := agents.ByName(agents.NameCursor)
	all := []*agents.Agent{claude, cursor}
	fileAgents, manifestPlugins := excludePluginAgents(t.Context(), installer.ScopeGlobal, all, nil)
	assert.Equal(t, all, fileAgents)
	assert.Empty(t, manifestPlugins)

	cases := []struct {
		scope, projectPath string
		wantGlobal         bool
		wantProject        bool
	}{
		{scope: "user", wantGlobal: true},
		{scope: "local", projectPath: project},
		{scope: "project", projectPath: project, wantProject: true},
	}
	for _, tc := range cases {
		writeClaudeManifest(t, home, tc.scope, tc.projectPath)
		for _, c := range []struct {
			cliScope string
			want     bool
		}{{installer.ScopeGlobal, tc.wantGlobal}, {installer.ScopeProject, tc.wantProject}} {
			fileAgents, manifestPlugins := excludePluginAgents(t.Context(), c.cliScope, all, nil)
			if c.want {
				assert.Equal(t, []*agents.Agent{cursor}, fileAgents, "%s plugin, %s update", tc.scope, c.cliScope)
				assert.Equal(t, []*agents.Agent{claude}, manifestPlugins, "%s plugin, %s update", tc.scope, c.cliScope)
			} else {
				assert.Equal(t, all, fileAgents, "%s plugin, %s update", tc.scope, c.cliScope)
				assert.Empty(t, manifestPlugins, "%s plugin, %s update", tc.scope, c.cliScope)
			}
		}
	}

	// With the CLI on PATH, raw skills next to the plugin are the user's choice
	// (install --skills-only), so they are refreshed and not removed.
	writeClaudeManifest(t, home, "user", "")
	fakeBinsOnPath(t, "claude")
	fileAgents, manifestPlugins = excludePluginAgents(t.Context(), installer.ScopeGlobal, all, nil)
	assert.Equal(t, all, fileAgents)
	assert.Empty(t, manifestPlugins)

	// A recorded plugin is excluded too, without a manifest reader.
	state := &installer.InstallState{Plugins: map[string]installer.PluginRecord{agents.NameCursor: {}}}
	fileAgents, _ = excludePluginAgents(t.Context(), installer.ScopeGlobal, all, state)
	assert.Equal(t, []*agents.Agent{claude}, fileAgents)
}

// Install keeps a Codex or Copilot plugin installed with the agent's own CLI
// when that CLI is missing, so update must not write the raw skills back next
// to it, and removes the ones an earlier install left. The plugin is the
// user's own, so it does not exclude the agent from a project update.
func TestExcludePluginAgentsReadsTheAgentsConfig(t *testing.T) {
	for _, name := range []string{agents.NameCodex, agents.NameCopilot} {
		t.Run(name, func(t *testing.T) {
			isolateAgents(t)
			home := t.TempDir()
			t.Setenv("HOME", home)
			t.Setenv("USERPROFILE", home)
			t.Chdir(t.TempDir())
			a := agents.ByName(name)
			cursor := agents.ByName(agents.NameCursor)
			all := []*agents.Agent{a, cursor}
			writeAgentCLIPlugin(t, home, name)

			fakeBinsOnPath(t)
			fileAgents, manifestPlugins := excludePluginAgents(t.Context(), installer.ScopeGlobal, all, nil)
			assert.Equal(t, []*agents.Agent{cursor}, fileAgents)
			assert.Equal(t, []*agents.Agent{a}, manifestPlugins)

			fileAgents, manifestPlugins = excludePluginAgents(t.Context(), installer.ScopeProject, all, nil)
			assert.Equal(t, all, fileAgents)
			assert.Empty(t, manifestPlugins)

			// With the CLI on PATH, raw skills next to the plugin are the
			// user's choice, as for Claude Code.
			fakeBinsOnPath(t, a.Binary)
			fileAgents, manifestPlugins = excludePluginAgents(t.Context(), installer.ScopeGlobal, all, nil)
			assert.Equal(t, all, fileAgents)
			assert.Empty(t, manifestPlugins)
		})
	}
}

// A project whose only project-capable agent has a project-scope plugin of its
// own has no agent to reconcile file skills for. The update used to fail with
// "no agents support project-scoped skills"; it now skips the reconcile and
// removes the raw skills an earlier install gave that agent.
func TestUpdateProjectScopeSkipsWhenOnlyPluginAgentsRemain(t *testing.T) {
	noTelemetryAuth(t)
	home := setupTestAgents(t)
	fakeBinsOnPath(t)
	t.Setenv("DATABRICKS_SKILLS_REF", "v0.2.6")
	resetUpdatePluginSeams(t)
	project, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	t.Chdir(project)
	writeClaudeManifest(t, home, "project", project)

	origUpdateSkills := updateSkillsFn
	t.Cleanup(func() { updateSkillsFn = origUpdateSkills })
	updateSkillsFn = func(context.Context, installer.ManifestSource, []*agents.Agent, installer.UpdateOptions) (*installer.UpdateResult, error) {
		require.Fail(t, "no agent is left to reconcile file skills for")
		return nil, nil
	}
	updatePluginsFn = func(context.Context, string, string) ([]installer.PluginUpdate, error) { return nil, nil }
	var cleaned []string
	updateCleanupLegacyFn = func(_ context.Context, a *agents.Agent, scope string) error {
		cleaned = append(cleaned, a.Name+" "+scope)
		return nil
	}

	ctx := cmdio.MockDiscard(t.Context())
	dir, err := installer.ProjectSkillsDir(ctx)
	require.NoError(t, err)
	require.NoError(t, installer.SaveState(dir, &installer.InstallState{
		SchemaVersion: 2,
		Release:       "v0.2.5",
		Skills:        map[string]string{"databricks": "0.2.5"},
	}))

	cmd := NewUpdateCmd()
	cmd.SetContext(ctx)
	cmd.SetArgs([]string{"--scope", "project"})
	require.NoError(t, cmd.Execute())
	assert.Equal(t, []string{agents.NameClaudeCode + " project"}, cleaned)
}

// Without install state the reconcile still runs when every detected agent has
// the plugin and no CLI, so update keeps telling the user to run install
// instead of exiting 0 having done nothing.
func TestUpdateWithoutStateKeepsTheInstallGuidance(t *testing.T) {
	noTelemetryAuth(t)
	isolateAgents(t)
	// isolateAgents clears TestMain's DATABRICKS_FORCE_EMBEDDED_COMPAT; pin
	// the ref so update does not fetch the compatibility manifest.
	t.Setenv("DATABRICKS_SKILLS_REF", "v0.2.6")
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	fakeBinsOnPath(t)
	t.Chdir(t.TempDir())
	resetUpdatePluginSeams(t)
	writeClaudeManifest(t, home, "user", "")
	updateCleanupLegacyFn = func(context.Context, *agents.Agent, string) error { return nil }

	ctx := cmdio.MockDiscard(t.Context())
	cmd := NewUpdateCmd()
	cmd.SetContext(ctx)
	cmd.SetArgs(nil)
	err := cmd.Execute()
	require.ErrorIs(t, err, installer.ErrNothingInstalled)
}

// TestUpdateMCPOnlyStateReachesSkillsUpdate checks that a state file holding only MCP records still
// runs the skills update, which reports that nothing is installed.
func TestUpdateMCPOnlyStateReachesSkillsUpdate(t *testing.T) {
	home := setupTestAgents(t)
	t.Setenv("DATABRICKS_SKILLS_REF", "v0.2.6")
	calls := setupUpdateMock(t)

	globalDir := filepath.Join(home, ".databricks", "aitools", "skills")
	require.NoError(t, installer.SaveMCPState(globalDir, &installer.MCPState{Servers: []installer.MCPEntry{{Name: "github-logfood"}}}))

	ctx, _ := cmdio.NewTestContextWithStderr(t.Context())
	cmd := NewUpdateCmd()
	cmd.SetContext(ctx)
	cmd.SetArgs([]string{"--scope", "global", "--check"})
	require.NoError(t, cmd.Execute())
	assert.Len(t, *calls, 1)
}

// The plugin check names its status for each recorded version, including when
// the latest release could not be resolved.
func TestPrintPluginCheckResults(t *testing.T) {
	setupTestAgents(t)
	state := &installer.InstallState{Plugins: map[string]installer.PluginRecord{
		agents.NameCodex: {Plugin: "databricks", Version: "0.2.56"},
	}}
	for _, tc := range []struct {
		name   string
		latest string
		want   string
	}{
		{name: "up to date", latest: "0.2.56", want: "(up to date)"},
		{name: "newer release", latest: "0.2.57", want: "(update available)"},
		{name: "latest release unknown", latest: "", want: "(latest release unknown)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, stderr := cmdio.NewTestContextWithStderr(t.Context())
			printPluginCheckResults(ctx, installer.ScopeGlobal, state, tc.latest)
			assert.Contains(t, stderr.String(), "databricks plugin v0.2.56 "+tc.want)
		})
	}
}

// Without the latest release, a Claude Code plugin shows the version its own
// manifest records and that the latest release is unknown.
func TestPrintPluginCheckResultsClaudeLatestUnknown(t *testing.T) {
	home := setupTestAgents(t)
	writeClaudeManifestBody(t, home, `{"plugins":{"databricks@claude-plugins-official":[{"scope":"user","version":"0.2.28"}]}}`)
	state := &installer.InstallState{Plugins: map[string]installer.PluginRecord{
		agents.NameClaudeCode: {Marketplace: "claude-plugins-official", Plugin: "databricks", Scope: "user", Version: "0.2.56"},
	}}
	ctx, stderr := cmdio.NewTestContextWithStderr(t.Context())
	printPluginCheckResults(ctx, installer.ScopeGlobal, state, "")
	assert.Contains(t, stderr.String(), "Claude Code  databricks plugin v0.2.28 (latest release unknown)")
}

// Each scope's plugin records are labeled with the release resolved against
// that scope, so a compatibility pin older than both keeps each at its own.
func TestUpdateResolvesThePluginReleasePerScope(t *testing.T) {
	noTelemetryAuth(t)
	setupTestAgents(t)
	fakeBinsOnPath(t)
	t.Chdir(t.TempDir())
	resetUpdatePluginSeams(t)

	origResolve := updateResolveReleaseFn
	t.Cleanup(func() { updateResolveReleaseFn = origResolve })
	releases := map[string]string{installer.ScopeGlobal: "v0.9.0", installer.ScopeProject: "v0.5.0"}
	updateResolveReleaseFn = func(_ context.Context, scopes ...string) (installer.Release, error) {
		require.Len(t, scopes, 1, "the release is resolved against one scope at a time")
		return installer.Release{Ref: releases[scopes[0]]}, nil
	}
	updated := map[string]string{}
	updatePluginsFn = func(_ context.Context, scope, ref string) ([]installer.PluginUpdate, error) {
		updated[scope] = ref
		return nil, nil
	}

	ctx := cmdio.MockDiscard(t.Context())
	for scope, dirFn := range map[string]func(context.Context) (string, error){
		installer.ScopeGlobal:  installer.GlobalSkillsDir,
		installer.ScopeProject: installer.ProjectSkillsDir,
	} {
		dir, err := dirFn(ctx)
		require.NoError(t, err)
		require.NoError(t, installer.SaveState(dir, &installer.InstallState{
			SchemaVersion: 2,
			Release:       releases[scope],
			Plugins: map[string]installer.PluginRecord{
				agents.NameClaudeCode: {Marketplace: "claude-plugins-official", Plugin: "databricks", Version: installer.DisplaySkillsVersion(releases[scope])},
			},
		}))
	}

	cmd := NewUpdateCmd()
	cmd.SetContext(ctx)
	cmd.SetArgs([]string{"--scope", "both"})
	require.NoError(t, cmd.Execute())
	assert.Equal(t, releases, updated)
}

func TestRunUpdateAutoInstallFromHomeWithProjectState(t *testing.T) {
	noTelemetryAuth(t)
	home := setupTestAgents(t)
	t.Chdir(home)
	resetUpdatePluginSeams(t)

	calls := setupUpdateMock(t)
	globalDir := filepath.Join(home, ".databricks", "aitools", "skills")
	installProjectState(t, globalDir)

	ctx := context.WithValue(cmdio.MockDiscard(t.Context()), funnelKey{}, &commandFunnel{command: protos.AitoolsCommandUpdate})
	ctx = context.WithValue(ctx, telemetryAuthKey{}, &root.TelemetryAuth{})
	require.NoError(t, runUpdate(ctx, updateFlags{scope: installer.ScopeGlobal, keepModified: true, autoInstall: true}))
	require.Len(t, *calls, 1)
	assert.Equal(t, installer.ScopeGlobal, (*calls)[0].Scope)
}

// A check reports a plugin installed with the agent's own CLI instead of
// failing because no install state records anything.
func TestUpdateCheckReportsPluginInstalledOutsideAitools(t *testing.T) {
	noTelemetryAuth(t)
	isolateAgents(t)
	t.Setenv("DATABRICKS_SKILLS_REF", "v0.2.28")
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	fakeBinsOnPath(t)
	t.Chdir(t.TempDir())
	writeClaudeManifest(t, home, "user", "")

	ctx, stderr := cmdio.NewTestContextWithStderr(t.Context())
	cmd := NewUpdateCmd()
	cmd.SetContext(ctx)
	cmd.SetArgs([]string{"--check"})
	require.NoError(t, cmd.Execute())
	assert.Contains(t, stderr.String(), "Claude Code  databricks plugin v0.2.9 (installed outside aitools)")
}

// Without --check, a plugin installed outside aitools is not something update
// acts on, so update still says nothing is installed.
func TestUpdateWithoutCheckIgnoresPluginInstalledOutsideAitools(t *testing.T) {
	noTelemetryAuth(t)
	isolateAgents(t)
	t.Setenv("DATABRICKS_SKILLS_REF", "v0.2.28")
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	fakeBinsOnPath(t)
	t.Chdir(t.TempDir())
	resetUpdatePluginSeams(t)
	writeClaudeManifest(t, home, "user", "")
	updateCleanupLegacyFn = func(context.Context, *agents.Agent, string) error { return nil }

	ctx := cmdio.MockDiscard(t.Context())
	cmd := NewUpdateCmd()
	cmd.SetContext(ctx)
	cmd.SetArgs(nil)
	require.ErrorIs(t, cmd.Execute(), installer.ErrNothingInstalled)
}

// A check reports a plugin installed outside aitools only for the scope it is
// installed in, and that scope counts as installed when selected.
func TestUpdateCheckScopesPluginInstalledOutsideAitools(t *testing.T) {
	tests := []struct {
		name          string
		pluginScope   string
		args          []string
		wantErr       bool
		wantReporting bool
	}{
		{"user plugin, global scope", "user", []string{"--check", "--scope=global"}, false, true},
		{"user plugin, project scope", "user", []string{"--check", "--scope=project"}, true, false},
		{"project plugin, project scope", "project", []string{"--check", "--scope=project"}, false, true},
		{"project plugin, global scope", "project", []string{"--check", "--scope=global"}, true, false},
		{"project plugin, detected scope", "project", []string{"--check"}, false, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			noTelemetryAuth(t)
			isolateAgents(t)
			t.Setenv("DATABRICKS_SKILLS_REF", "v0.2.28")
			home := t.TempDir()
			t.Setenv("HOME", home)
			t.Setenv("USERPROFILE", home)
			t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
			fakeBinsOnPath(t)
			t.Chdir(t.TempDir())
			projectPath := ""
			if tc.pluginScope == "project" {
				cwd, err := os.Getwd()
				require.NoError(t, err)
				projectPath = cwd
			}
			writeClaudeManifest(t, home, tc.pluginScope, projectPath)

			ctx, stderr := cmdio.NewTestContextWithStderr(t.Context())
			cmd := NewUpdateCmd()
			cmd.SetContext(ctx)
			cmd.SetArgs(tc.args)
			err := cmd.Execute()
			if tc.wantErr {
				assert.ErrorIs(t, err, installer.ErrNothingInstalled)
			} else {
				assert.NoError(t, err)
			}
			line := "Claude Code  databricks plugin v0.2.9 (installed outside aitools)"
			if tc.wantReporting {
				assert.Contains(t, stderr.String(), line)
			} else {
				assert.NotContains(t, stderr.String(), line)
			}
		})
	}
}
