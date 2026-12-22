package aitools

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/databricks/cli/libs/aitools/agents"
	"github.com/databricks/cli/libs/aitools/installer"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestVersionShowsPlugin(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("HOME", tmp)
	t.Setenv("USERPROFILE", tmp)
	t.Setenv("DATABRICKS_SKILLS_REF", "v0.2.6")
	t.Chdir(tmp)

	globalDir := filepath.Join(tmp, ".databricks", "aitools", "skills")
	require.NoError(t, installer.SaveState(globalDir, &installer.InstallState{
		SchemaVersion: 2,
		Release:       "v0.2.6",
		LastUpdated:   time.Date(2026, 6, 24, 0, 0, 0, 0, time.UTC),
		Plugins: map[string]installer.PluginRecord{
			agents.NameCodex: {Marketplace: "databricks-agent-skills", Plugin: "databricks", Scope: "user", Version: "0.2.6"},
		},
	}))

	ctx, stderr := cmdio.NewTestContextWithStderr(t.Context())
	cmd := NewVersionCmd()
	cmd.SetContext(ctx)
	require.NoError(t, cmd.RunE(cmd, nil))

	assert.Contains(t, stderr.String(), "Plugin (Codex CLI, global, user scope): v0.2.6")
	assert.NotContains(t, stderr.String(), "Skills (project)")
	assert.NotContains(t, stderr.String(), "Codex CLI, project")
}

func TestVersionClarifiesLatest(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("HOME", tmp)
	t.Setenv("USERPROFILE", tmp)
	t.Setenv("DATABRICKS_SKILLS_REF", "main")
	t.Chdir(tmp)

	globalDir := filepath.Join(tmp, ".databricks", "aitools", "skills")
	require.NoError(t, installer.SaveState(globalDir, &installer.InstallState{
		SchemaVersion: 2,
		Release:       "main",
		LastUpdated:   time.Date(2026, 6, 24, 0, 0, 0, 0, time.UTC),
		Skills:        map[string]string{"databricks-sql": "0.1.0"},
		Plugins: map[string]installer.PluginRecord{
			agents.NameCodex: {Marketplace: "databricks-agent-skills", Plugin: "databricks", Scope: "user", Version: "latest"},
		},
	}))

	ctx, stderr := cmdio.NewTestContextWithStderr(t.Context())
	cmd := NewVersionCmd()
	cmd.SetContext(ctx)
	require.NoError(t, cmd.RunE(cmd, nil))

	output := stderr.String()
	assert.Contains(t, output, "Skills (global): main")
	assert.Contains(t, output, "Plugin (Codex CLI, global, user scope): latest (tracking main)")
	assert.NotContains(t, output, "Skills (project)")
	assert.NotContains(t, output, "Codex CLI, project")
}

func TestVersionShowsBothScopes(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("HOME", tmp)
	t.Setenv("USERPROFILE", tmp)
	t.Setenv("DATABRICKS_SKILLS_REF", "v0.1.0")

	// Create global state.
	globalDir := filepath.Join(tmp, ".databricks", "aitools", "skills")
	globalState := &installer.InstallState{
		SchemaVersion: 1,
		Release:       "v0.1.1",
		LastUpdated:   time.Date(2026, 3, 22, 10, 0, 0, 0, time.UTC),
		Skills: map[string]string{
			"databricks-sql":  "0.1.0",
			"databricks-jobs": "0.1.0",
		},
		Scope: installer.ScopeGlobal,
	}
	require.NoError(t, installer.SaveState(globalDir, globalState))

	// Create project state in a temp project dir and chdir to it.
	projectDir := filepath.Join(tmp, "myproject")
	require.NoError(t, os.MkdirAll(projectDir, 0o755))
	t.Chdir(projectDir)

	projectSkillsDir := filepath.Join(projectDir, ".databricks", "aitools", "skills")
	projectState := &installer.InstallState{
		SchemaVersion: 1,
		Release:       "v0.2.0",
		LastUpdated:   time.Date(2026, 3, 22, 11, 0, 0, 0, time.UTC),
		Skills: map[string]string{
			"databricks-sql":       "0.2.0",
			"databricks-jobs":      "0.2.0",
			"databricks-notebooks": "0.1.0",
		},
		Scope: installer.ScopeProject,
	}
	require.NoError(t, installer.SaveState(projectSkillsDir, projectState))

	ctx, stderr := cmdio.NewTestContextWithStderr(t.Context())
	cmd := NewVersionCmd()
	cmd.SetContext(ctx)

	err := cmd.RunE(cmd, nil)
	require.NoError(t, err)

	output := stderr.String()
	assert.Contains(t, output, "Skills (global)")
	assert.Contains(t, output, "Skills (project)")
	assert.Contains(t, output, "v0.1.1")
	assert.Contains(t, output, "v0.2.0")
	assert.Contains(t, output, "2 skills")
	assert.Contains(t, output, "3 skills")
	assert.Contains(t, output, "Last updated: 2026-03-22")
}

func TestVersionAlwaysLabelsScope(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("HOME", tmp)
	t.Setenv("USERPROFILE", tmp)
	t.Setenv("DATABRICKS_SKILLS_REF", "v0.1.0")

	// Create only global state.
	globalDir := filepath.Join(tmp, ".databricks", "aitools", "skills")
	globalState := &installer.InstallState{
		SchemaVersion: 1,
		Release:       "v0.1.0",
		LastUpdated:   time.Date(2026, 3, 22, 10, 0, 0, 0, time.UTC),
		Skills: map[string]string{
			"databricks-sql": "0.1.0",
		},
	}
	require.NoError(t, installer.SaveState(globalDir, globalState))

	// Chdir to a project without skills.
	projectDir := filepath.Join(tmp, "myproject")
	require.NoError(t, os.MkdirAll(projectDir, 0o755))
	t.Chdir(projectDir)

	ctx, stderr := cmdio.NewTestContextWithStderr(t.Context())
	cmd := NewVersionCmd()
	cmd.SetContext(ctx)

	err := cmd.RunE(cmd, nil)
	require.NoError(t, err)

	output := stderr.String()
	// The scope is always labeled, even when only one scope is installed, so it
	// is unambiguous where skills/plugins live.
	assert.Contains(t, output, "Skills (global): v0.1.0")
	assert.NotContains(t, output, "Skills (project)")
}

// TestVersionMCPOnlyStateReportsNothingInstalled checks that a state file holding only MCP records
// is reported as having no skills or plugins.
func TestVersionMCPOnlyStateReportsNothingInstalled(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("HOME", tmp)
	t.Setenv("USERPROFILE", tmp)
	t.Chdir(tmp)

	globalDir := filepath.Join(tmp, ".databricks", "aitools", "skills")
	require.NoError(t, installer.SaveMCPState(globalDir, &installer.MCPState{Servers: []installer.MCPEntry{{Name: "github-logfood"}}}))

	ctx, stderr := cmdio.NewTestContextWithStderr(t.Context())
	cmd := NewVersionCmd()
	cmd.SetContext(ctx)
	require.NoError(t, cmd.RunE(cmd, nil))

	assert.Contains(t, stderr.String(), "No Databricks skills or plugins installed.")
	assert.NotContains(t, stderr.String(), "Databricks skills and plugins:")
}

// runVersion runs `databricks aitools version` and returns its output.
func runVersion(t *testing.T) string {
	t.Helper()
	ctx, stderr := cmdio.NewTestContextWithStderr(t.Context())
	cmd := NewVersionCmd()
	cmd.SetContext(ctx)
	require.NoError(t, cmd.RunE(cmd, nil))
	return stderr.String()
}

// A plugin installed with the agent's own CLI (`claude plugin install`) has no
// install state, and is still reported.
func TestVersionShowsPluginInstalledOutsideAitools(t *testing.T) {
	isolateAgents(t)
	tmp := t.TempDir()
	t.Setenv("HOME", tmp)
	t.Setenv("USERPROFILE", tmp)
	t.Chdir(tmp)
	writeClaudeManifest(t, tmp, "user", "")

	output := runVersion(t)
	assert.Contains(t, output, "Plugin (Claude Code, global, installed outside aitools): v0.2.9")
	assert.NotContains(t, output, "No Databricks skills or plugins installed.")
}

// A plugin recorded in the install state is reported once, from the state.
func TestVersionDoesNotRepeatRecordedPlugin(t *testing.T) {
	isolateAgents(t)
	tmp := t.TempDir()
	t.Setenv("HOME", tmp)
	t.Setenv("USERPROFILE", tmp)
	t.Chdir(tmp)
	writeClaudeManifest(t, tmp, "user", "")

	globalDir := filepath.Join(tmp, ".databricks", "aitools", "skills")
	require.NoError(t, installer.SaveState(globalDir, &installer.InstallState{
		SchemaVersion: 2,
		Release:       "v0.2.9",
		LastUpdated:   time.Date(2026, 6, 24, 0, 0, 0, 0, time.UTC),
		Plugins: map[string]installer.PluginRecord{
			"claude-code": {Marketplace: "claude-plugins-official", Plugin: "databricks", Scope: "user", Version: "0.2.9"},
		},
	}))

	output := runVersion(t)
	assert.Contains(t, output, "Plugin (Claude Code, global, user scope): v0.2.9")
	assert.NotContains(t, output, "installed outside aitools")
}

// A project-scope plugin of another project does not apply here.
func TestVersionIgnoresPluginOfAnotherProject(t *testing.T) {
	isolateAgents(t)
	tmp := t.TempDir()
	t.Setenv("HOME", tmp)
	t.Setenv("USERPROFILE", tmp)
	t.Chdir(tmp)
	writeClaudeManifest(t, tmp, "project", t.TempDir())

	assert.Contains(t, runVersion(t), "No Databricks skills or plugins installed.")
}

// A plugin installed outside aitools is listed after the skills in the state.
func TestVersionShowsSkillsAndPluginInstalledOutsideAitools(t *testing.T) {
	isolateAgents(t)
	tmp := t.TempDir()
	t.Setenv("HOME", tmp)
	t.Setenv("USERPROFILE", tmp)
	t.Setenv("DATABRICKS_SKILLS_REF", "v0.1.0")
	t.Chdir(tmp)
	writeClaudeManifest(t, tmp, "user", "")

	globalDir := filepath.Join(tmp, ".databricks", "aitools", "skills")
	require.NoError(t, installer.SaveState(globalDir, &installer.InstallState{
		SchemaVersion: 1,
		Release:       "v0.1.0",
		LastUpdated:   time.Date(2026, 3, 22, 10, 0, 0, 0, time.UTC),
		Skills:        map[string]string{"databricks-sql": "0.1.0"},
	}))

	output := runVersion(t)
	assert.Contains(t, output, "Skills (global): v0.1.0")
	assert.Contains(t, output, "Plugin (Claude Code, global, installed outside aitools): v0.2.9")
}

// Codex records no plugin version, so its plugin shows without one.
func TestVersionShowsCodexPluginInstalledOutsideAitools(t *testing.T) {
	isolateAgents(t)
	tmp := t.TempDir()
	t.Setenv("HOME", tmp)
	t.Setenv("USERPROFILE", tmp)
	t.Chdir(tmp)
	codexHome := filepath.Join(tmp, ".codex")
	require.NoError(t, os.MkdirAll(filepath.Join(codexHome, "plugins", "cache", "databricks-agent-skills", "databricks", "0.2.50"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(codexHome, "config.toml"), []byte("[plugins.\"databricks@databricks-agent-skills\"]\nenabled = true\n"), 0o600))

	assert.Contains(t, runVersion(t), "Plugin (Codex CLI, global, installed outside aitools): version unknown")
}

// A project-scope plugin of the current project is labeled with the project
// scope.
func TestVersionShowsProjectPluginInstalledOutsideAitools(t *testing.T) {
	isolateAgents(t)
	tmp := t.TempDir()
	t.Setenv("HOME", tmp)
	t.Setenv("USERPROFILE", tmp)
	t.Chdir(tmp)
	cwd, err := os.Getwd()
	require.NoError(t, err)
	writeClaudeManifest(t, tmp, "project", cwd)

	assert.Contains(t, runVersion(t), "Plugin (Claude Code, project, installed outside aitools): v0.2.9")
}

// writeClaudeManifestBody writes body as Claude Code's installed_plugins.json
// under home.
func writeClaudeManifestBody(t *testing.T, home, body string) {
	t.Helper()
	dir := filepath.Join(home, ".claude", "plugins")
	require.NoError(t, os.MkdirAll(dir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "installed_plugins.json"), []byte(body), 0o600))
}

// Each scope's record is matched with the manifest record of the same native
// scope, so a global record shows its own version next to a newer project one.
func TestVersionMatchesManifestRecordPerScope(t *testing.T) {
	tmp := setupTestAgents(t)
	t.Setenv("DATABRICKS_SKILLS_REF", "v0.2.62")
	project, err := filepath.EvalSymlinks(tmp)
	require.NoError(t, err)
	project = filepath.Join(project, "project")
	require.NoError(t, os.MkdirAll(project, 0o755))
	t.Chdir(project)

	manifest, err := json.Marshal(map[string]any{"version": 2, "plugins": map[string]any{
		"databricks@claude-plugins-official": []map[string]string{
			{"scope": "user", "version": "0.2.28"},
			{"scope": "project", "projectPath": project, "version": "0.2.62"},
		},
	}})
	require.NoError(t, err)
	writeClaudeManifestBody(t, tmp, string(manifest))
	for dir, scope := range map[string]string{
		filepath.Join(tmp, ".databricks", "aitools", "skills"):     "user",
		filepath.Join(project, ".databricks", "aitools", "skills"): "project",
	} {
		require.NoError(t, installer.SaveState(dir, &installer.InstallState{
			SchemaVersion: 2,
			Release:       "v0.2.62",
			LastUpdated:   time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC),
			Plugins: map[string]installer.PluginRecord{
				agents.NameClaudeCode: {Marketplace: "claude-plugins-official", Plugin: "databricks", Scope: scope, Version: "0.2.62"},
			},
		}))
	}

	ctx, stderr := cmdio.NewTestContextWithStderr(t.Context())
	cmd := NewVersionCmd()
	cmd.SetContext(ctx)
	require.NoError(t, cmd.RunE(cmd, nil))
	assert.Contains(t, stderr.String(), "Plugin (Claude Code, global, user scope): v0.2.28")
	assert.Contains(t, stderr.String(), "Plugin (Claude Code, project, project scope): v0.2.62")
}

// In a project nested in another project, both projects' records from the same
// marketplace apply in cwd. The project state is the one in cwd, so the version
// shown for its record is the one Claude Code records for cwd's own project,
// for both 'aitools version' and 'update --check'.
func TestVersionAndCheckMatchProjectRecordOfNestedProject(t *testing.T) {
	tmp := setupTestAgents(t)
	noTelemetryAuth(t)
	t.Setenv("DATABRICKS_SKILLS_REF", "v0.2.62")
	outer, err := filepath.EvalSymlinks(tmp)
	require.NoError(t, err)
	outer = filepath.Join(outer, "outer")
	inner := filepath.Join(outer, "inner")
	require.NoError(t, os.MkdirAll(inner, 0o755))
	t.Chdir(inner)

	manifest, err := json.Marshal(map[string]any{"version": 2, "plugins": map[string]any{
		"databricks@claude-plugins-official": []map[string]string{
			{"scope": "project", "projectPath": outer, "version": "0.2.28"},
			{"scope": "project", "projectPath": inner, "version": "0.2.62"},
		},
	}})
	require.NoError(t, err)
	writeClaudeManifestBody(t, tmp, string(manifest))
	require.NoError(t, installer.SaveState(filepath.Join(inner, ".databricks", "aitools", "skills"), &installer.InstallState{
		SchemaVersion: 2,
		Release:       "v0.2.62",
		LastUpdated:   time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC),
		Plugins: map[string]installer.PluginRecord{
			agents.NameClaudeCode: {Marketplace: "claude-plugins-official", Plugin: "databricks", Scope: "project", Version: "0.2.62"},
		},
	}))

	ctx, stderr := cmdio.NewTestContextWithStderr(t.Context())
	cmd := NewVersionCmd()
	cmd.SetContext(ctx)
	require.NoError(t, cmd.RunE(cmd, nil))
	assert.Contains(t, stderr.String(), "Plugin (Claude Code, project, project scope): v0.2.62")
	assert.NotContains(t, stderr.String(), "v0.2.28")

	ctx, stderr = cmdio.NewTestContextWithStderr(t.Context())
	cmd = NewUpdateCmd()
	cmd.SetContext(ctx)
	cmd.SetArgs([]string{"--scope", "project", "--check"})
	require.NoError(t, cmd.Execute())
	assert.Contains(t, stderr.String(), "Claude Code  databricks plugin v0.2.62 (up to date)")
	assert.NotContains(t, stderr.String(), "v0.2.28")
}

// A plugin the CLI recorded but Claude Code's own manifest no longer has (e.g.
// removed with 'claude plugin uninstall') is shown as not installed.
func TestVersionClaudePluginMissingFromManifest(t *testing.T) {
	tmp := setupTestAgents(t)
	t.Setenv("DATABRICKS_SKILLS_REF", "v0.2.62")
	t.Chdir(tmp)

	writeClaudeManifestBody(t, tmp, `{"plugins":{}}`)
	globalDir := filepath.Join(tmp, ".databricks", "aitools", "skills")
	require.NoError(t, installer.SaveState(globalDir, &installer.InstallState{
		SchemaVersion: 2,
		Release:       "v0.2.62",
		LastUpdated:   time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC),
		Plugins: map[string]installer.PluginRecord{
			agents.NameClaudeCode: {Marketplace: "claude-plugins-official", Plugin: "databricks", Scope: "user", Version: "0.2.62"},
		},
	}))

	ctx, stderr := cmdio.NewTestContextWithStderr(t.Context())
	cmd := NewVersionCmd()
	cmd.SetContext(ctx)
	require.NoError(t, cmd.RunE(cmd, nil))
	assert.Contains(t, stderr.String(), "Plugin (Claude Code, global, user scope): not installed in Claude Code")
}

// In the home directory the project state is the global one: it is shown once,
// as global, and not again as a project record whose project Claude Code has no
// install for.
func TestVersionInHomeShowsGlobalStateOnce(t *testing.T) {
	tmp := setupTestAgents(t)
	t.Setenv("DATABRICKS_SKILLS_REF", "v0.2.62")
	t.Chdir(tmp)

	writeClaudeManifestBody(t, tmp, `{"plugins":{"databricks@claude-plugins-official":[{"scope":"user","version":"0.2.28"}]}}`)
	require.NoError(t, installer.SaveState(filepath.Join(tmp, ".databricks", "aitools", "skills"), &installer.InstallState{
		SchemaVersion: 2,
		Release:       "v0.2.62",
		LastUpdated:   time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC),
		Plugins: map[string]installer.PluginRecord{
			agents.NameClaudeCode: {Marketplace: "claude-plugins-official", Plugin: "databricks", Scope: "user", Version: "0.2.62"},
		},
	}))

	ctx, stderr := cmdio.NewTestContextWithStderr(t.Context())
	cmd := NewVersionCmd()
	cmd.SetContext(ctx)
	require.NoError(t, cmd.RunE(cmd, nil))
	assert.Contains(t, stderr.String(), "Plugin (Claude Code, global, user scope): v0.2.28")
	assert.NotContains(t, stderr.String(), "project")
	assert.NotContains(t, stderr.String(), "not installed in Claude Code")
}

func TestVersionHomeDirRespectsRecordedProjectScope(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("HOME", tmp)
	t.Setenv("USERPROFILE", tmp)
	t.Setenv("DATABRICKS_SKILLS_REF", "v0.1.0")
	t.Chdir(tmp)

	globalDir := filepath.Join(tmp, ".databricks", "aitools", "skills")
	require.NoError(t, installer.SaveState(globalDir, &installer.InstallState{
		SchemaVersion: 1,
		Release:       "v0.1.0",
		LastUpdated:   time.Date(2026, 3, 22, 10, 0, 0, 0, time.UTC),
		Skills:        map[string]string{"databricks-sql": "0.1.0"},
		Scope:         installer.ScopeProject,
	}))

	ctx, stderr := cmdio.NewTestContextWithStderr(t.Context())
	cmd := NewVersionCmd()
	cmd.SetContext(ctx)
	require.NoError(t, cmd.RunE(cmd, nil))

	output := stderr.String()
	assert.Contains(t, output, "Skills (project): v0.1.0")
	assert.NotContains(t, output, "Skills (global)")
}
