package installer

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/databricks/cli/libs/aitools/agents"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Install keeps a Codex or Copilot plugin installed with the agent's own CLI
// when that CLI is missing, so update must not write the raw skills back next
// to it, and removes the ones an earlier install left. The plugin is the
// user's own, so it does not exclude the agent from a project update.
func TestExcludePluginAgentsReadsTheAgentsConfig(t *testing.T) {
	engineTestEnv(t)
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
			fileAgents, manifestPlugins := excludePluginAgents(t.Context(), ScopeGlobal, all, nil)
			assert.Equal(t, []*agents.Agent{cursor}, fileAgents)
			assert.Equal(t, []*agents.Agent{a}, manifestPlugins)

			fileAgents, manifestPlugins = excludePluginAgents(t.Context(), ScopeProject, all, nil)
			assert.Equal(t, all, fileAgents)
			assert.Empty(t, manifestPlugins)

			// With the CLI on PATH, raw skills next to the plugin are the
			// user's choice, as for Claude Code.
			fakeBinsOnPath(t, a.Binary)
			fileAgents, manifestPlugins = excludePluginAgents(t.Context(), ScopeGlobal, all, nil)
			assert.Equal(t, all, fileAgents)
			assert.Empty(t, manifestPlugins)
		})
	}
}

// Install keeps a plugin installed with Claude Code's own CLI without recording
// it, so update must not write the raw skills back next to it. A project's
// skill files are shared, so at project scope only a project-scope plugin of
// this project excludes the agent; a personal (user or local) plugin does not.
func TestExcludePluginAgentsReadsTheAgentsManifest(t *testing.T) {
	engineTestEnv(t)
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
	fileAgents, manifestPlugins := excludePluginAgents(t.Context(), ScopeGlobal, all, nil)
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
		writeClaudeManifestRecord(t, home, tc.scope, tc.projectPath)
		for _, c := range []struct {
			cliScope string
			want     bool
		}{{ScopeGlobal, tc.wantGlobal}, {ScopeProject, tc.wantProject}} {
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
	writeClaudeManifestRecord(t, home, "user", "")
	fakeBinsOnPath(t, "claude")
	fileAgents, manifestPlugins = excludePluginAgents(t.Context(), ScopeGlobal, all, nil)
	assert.Equal(t, all, fileAgents)
	assert.Empty(t, manifestPlugins)

	// A recorded plugin is excluded too, without a manifest reader.
	state := &InstallState{Plugins: map[string]PluginRecord{agents.NameCursor: {}}}
	fileAgents, _ = excludePluginAgents(t.Context(), ScopeGlobal, all, state)
	assert.Equal(t, []*agents.Agent{claude}, fileAgents)
}

func TestHasKnownPluginRecord(t *testing.T) {
	engineTestEnv(t)
	assert.False(t, hasKnownPluginRecord(&InstallState{}))
	assert.False(t, hasKnownPluginRecord(&InstallState{Plugins: map[string]PluginRecord{"aider": {}}}))
	assert.True(t, hasKnownPluginRecord(&InstallState{Plugins: map[string]PluginRecord{"aider": {}, agents.NameCodex: {}}}))
}

// A plugin agent whose CLI is not on PATH keeps the raw skills install gave it,
// so update does not try, and fail, to migrate it to the plugin on every run.
func TestPluginMigrationCandidatesNeedTheCLI(t *testing.T) {
	engineTestEnv(t)
	var deps Deps
	setupTestAgents(t)
	fakeBinsOnPath(t, "codex")
	deps.HasManagedRawSkills = func(context.Context, *agents.Agent, string) (bool, error) { return true, nil }

	candidates, err := pluginMigrationCandidatesForScope(t.Context(), deps, ScopeGlobal, nil)
	require.NoError(t, err)
	var names []string
	for _, c := range candidates {
		names = append(names, c.Agent.Name)
	}
	assert.Equal(t, []string{agents.NameCodex}, names)
}

// Only the agents the user put on raw skills with install --skills-only stay
// there; other raw skills (an older CLI, a missing agent CLI) still migrate.
func TestPluginMigrationCandidatesSkipSkillsOnlyAgents(t *testing.T) {
	engineTestEnv(t)
	var deps Deps
	setupTestAgents(t)
	fakeBinsOnPath(t, "claude", "codex", "copilot")
	deps.HasManagedRawSkills = func(context.Context, *agents.Agent, string) (bool, error) { return true, nil }

	state := &InstallState{SkillsOnlyAgents: []string{agents.NameClaudeCode, agents.NameCodex}}
	candidates, err := pluginMigrationCandidatesForScope(t.Context(), deps, ScopeGlobal, state)
	require.NoError(t, err)
	var names []string
	for _, c := range candidates {
		names = append(names, c.Agent.Name)
	}
	assert.Equal(t, []string{agents.NameCopilot}, names)
}

// The plugin check names its status for each recorded version, including when
// the latest release could not be resolved.
func TestPrintPluginCheckResults(t *testing.T) {
	engineTestEnv(t)
	setupTestAgents(t)
	state := &InstallState{Plugins: map[string]PluginRecord{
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
			printPluginCheckResults(ctx, ScopeGlobal, state, tc.latest)
			assert.Contains(t, stderr.String(), "databricks plugin v0.2.56 "+tc.want)
		})
	}
}

// Without the latest release, a Claude Code plugin shows the version its own
// manifest records and that the latest release is unknown.
func TestPrintPluginCheckResultsClaudeLatestUnknown(t *testing.T) {
	engineTestEnv(t)
	home := setupTestAgents(t)
	writeClaudeManifestBody(t, home, `{"plugins":{"databricks@claude-plugins-official":[{"scope":"user","version":"0.2.28"}]}}`)
	state := &InstallState{Plugins: map[string]PluginRecord{
		agents.NameClaudeCode: {Marketplace: "claude-plugins-official", Plugin: "databricks", Scope: "user", Version: "0.2.56"},
	}}
	ctx, stderr := cmdio.NewTestContextWithStderr(t.Context())
	printPluginCheckResults(ctx, ScopeGlobal, state, "")
	assert.Contains(t, stderr.String(), "Claude Code  databricks plugin v0.2.28 (latest release unknown)")
}

// projectUpdateAgents drops only a user-only-plugin agent that reads project
// skills (Codex) and has none the CLI wrote. Agents without project skills
// (Copilot) stay, so UpdateSkills names them when it skips them, and every
// other agent with project skills is added.
func TestProjectUpdateAgentsKeepsOtherAgents(t *testing.T) {
	engineTestEnv(t)
	project := t.TempDir()
	baseDir := filepath.Join(project, ".databricks", "aitools", "skills")
	claude := agents.ByName(agents.NameClaudeCode)
	cursor := agents.ByName(agents.NameCursor)
	codex := agents.ByName(agents.NameCodex)
	copilot := agents.ByName(agents.NameCopilot)
	pi := agents.ByName(agents.NamePi)
	installed := []*agents.Agent{claude, cursor, codex, copilot}
	state := &InstallState{}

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
