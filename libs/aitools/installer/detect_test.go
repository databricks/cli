package installer

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestInstalledTools exercises the real agent registry: claude-code reads its
// authoritative manifest (installed_plugins.json), while agents without a
// verified manifest reader (e.g. codex, copilot) fall back to the CLI install
// state. HOME is redirected to a temp dir so both signals resolve there.
func TestInstalledTools(t *testing.T) {
	tests := []struct {
		name string
		// claudeManifestVersion, when set, is written to claude-code's manifest.
		claudeManifestVersion string
		// globalPlugins / projectPlugins map agent -> recorded state version.
		globalPlugins  map[string]string
		projectPlugins map[string]string
		// genieCodeCLISkills, when set, are staged under ~/.genie/databricks-skills.
		genieCodeCLISkills []string
		want               []string
	}{
		{
			name: "none installed",
			want: nil,
		},
		{
			// Direct-from-marketplace install: claude-code version from manifest.
			name:                  "claude manifest version",
			claudeManifestVersion: "0.2.9",
			want:                  []string{"claude-code_0.2.9"},
		},
		{
			// codex has no verified manifest reader, so it uses the state version.
			name:          "state fallback for codex",
			globalPlugins: map[string]string{"codex": "0.2.7"},
			want:          []string{"codex_0.2.7"},
		},
		{
			// Manifest wins over state for claude-code when both are present.
			name:                  "manifest overrides state",
			claudeManifestVersion: "0.2.9",
			globalPlugins:         map[string]string{"claude-code": "0.2.5"},
			want:                  []string{"claude-code_0.2.9"},
		},
		{
			// Project scope wins over global in the state fallback.
			name:           "project state overrides global",
			globalPlugins:  map[string]string{"codex": "0.2.5"},
			projectPlugins: map[string]string{"codex": "0.2.7"},
			want:           []string{"codex_0.2.7"},
		},
		{
			// A record without a version (its last update ran from a marketplace
			// copy that could not be refreshed) yields no token.
			name:          "state without version omitted",
			globalPlugins: map[string]string{"codex": ""},
			want:          nil,
		},
		{
			// A project record without a version does not hide the global one.
			name:           "project state without version keeps global",
			globalPlugins:  map[string]string{"codex": "0.2.7"},
			projectPlugins: map[string]string{"codex": ""},
			want:           []string{"codex_0.2.7"},
		},
		{
			// Manifest (claude) and state (codex) contribute; output is sorted.
			name:                  "mixed sources sorted",
			claudeManifestVersion: "0.2.9",
			globalPlugins:         map[string]string{"codex": "0.2.8"},
			want:                  []string{"claude-code_0.2.9", "codex_0.2.8"},
		},
		{
			// Genie Code CLI's skills sort in with the plugin tokens.
			name:                  "genie code cli sorted with plugins",
			claudeManifestVersion: "0.2.9",
			globalPlugins:         map[string]string{"codex": "0.2.8"},
			genieCodeCLISkills:    []string{"0.2.75"},
			want:                  []string{"claude-code_0.2.9", "codex_0.2.8", "genie-code-cli_0.2.75"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			tmp := t.TempDir()
			t.Setenv("HOME", tmp)
			t.Setenv("USERPROFILE", tmp)
			// Fresh cwd so project-scope state does not leak from the package dir.
			t.Chdir(t.TempDir())

			if tc.claudeManifestVersion != "" {
				writeClaudeManifest(t, filepath.Join(tmp, ".claude"), tc.claudeManifestVersion)
			}
			savePluginState(t, GlobalSkillsDir, tc.globalPlugins)
			savePluginState(t, ProjectSkillsDir, tc.projectPlugins)
			for _, v := range tc.genieCodeCLISkills {
				require.NoError(t, os.MkdirAll(filepath.Join(tmp, ".genie", "databricks-skills", v), 0o755))
			}

			assert.Equal(t, tc.want, InstalledTools(t.Context()))
		})
	}
}

// TestInstalledPluginAgents counts a plugin as installed whether or not its
// version is known, so `databricks version --check` does not suggest installing
// Databricks tooling to a user who has the plugin.
func TestInstalledPluginAgents(t *testing.T) {
	tests := []struct {
		name                  string
		claudeManifestVersion string
		globalPlugins         map[string]string
		projectPlugins        map[string]string
		want                  []string
	}{
		{
			name: "none installed",
			want: nil,
		},
		{
			name:          "state with version",
			globalPlugins: map[string]string{"codex": "0.2.7"},
			want:          []string{"codex"},
		},
		{
			name:           "state without version",
			projectPlugins: map[string]string{"codex": ""},
			want:           []string{"codex"},
		},
		{
			name:                  "manifest and state sorted",
			claudeManifestVersion: "0.2.9",
			globalPlugins:         map[string]string{"codex": ""},
			want:                  []string{"claude-code", "codex"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			tmp := t.TempDir()
			t.Setenv("HOME", tmp)
			t.Setenv("USERPROFILE", tmp)
			t.Chdir(t.TempDir())

			if tc.claudeManifestVersion != "" {
				writeClaudeManifest(t, filepath.Join(tmp, ".claude"), tc.claudeManifestVersion)
			}
			savePluginState(t, GlobalSkillsDir, tc.globalPlugins)
			savePluginState(t, ProjectSkillsDir, tc.projectPlugins)

			assert.Equal(t, tc.want, InstalledPluginAgents(t.Context()))
		})
	}
}

// writeClaudeManifest writes a Claude installed_plugins.json recording the
// databricks plugin at the given version under configDir.
func writeClaudeManifest(t *testing.T, configDir, version string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Join(configDir, "plugins"), 0o755))
	body := `{"version":2,"plugins":{"databricks@claude-plugins-official":[{"version":"` + version + `"}]}}`
	require.NoError(t, os.WriteFile(filepath.Join(configDir, "plugins", "installed_plugins.json"), []byte(body), 0o644))
}

// savePluginState writes an install state recording a databricks plugin version
// for each agent into the directory returned by dirFn. It is a no-op when the
// map is empty, so a scope with no plugin installs leaves no state file.
func savePluginState(t *testing.T, dirFn func(context.Context) (string, error), versions map[string]string) {
	t.Helper()
	if len(versions) == 0 {
		return
	}
	plugins := make(map[string]PluginRecord, len(versions))
	for name, v := range versions {
		plugins[name] = PluginRecord{Plugin: "databricks", Version: v}
	}
	dir, err := dirFn(t.Context())
	require.NoError(t, err)
	require.NoError(t, SaveState(dir, &InstallState{
		SchemaVersion: CurrentSchemaVersion,
		Plugins:       plugins,
	}))
}

// TestUnrecordedPlugins reports a plugin the agent's own manifest shows only
// when the install state of the CLI scope of its record does not record a
// plugin for the agent.
func TestUnrecordedPlugins(t *testing.T) {
	tests := []struct {
		name           string
		projectRecord  bool
		globalPlugins  map[string]string
		projectPlugins map[string]string
		want           []string
	}{
		{"not recorded", false, nil, nil, []string{"claude-code global 0.2.9"}},
		{"recorded in state", false, map[string]string{"claude-code": "0.2.5"}, nil, nil},
		{"project record", true, nil, nil, []string{"claude-code project 0.3.0"}},
		{"project record recorded in project state", true, nil, map[string]string{"claude-code": "0.3.0"}, nil},
		{"project record with global recorded", true, map[string]string{"claude-code": "0.2.5"}, nil, []string{"claude-code project 0.3.0"}},
		{"global record with project recorded", false, nil, map[string]string{"claude-code": "0.2.5"}, []string{"claude-code global 0.2.9"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			tmp := t.TempDir()
			t.Setenv("HOME", tmp)
			t.Setenv("USERPROFILE", tmp)
			project := t.TempDir()
			t.Chdir(project)
			configDir := filepath.Join(tmp, ".claude")
			writeClaudeManifest(t, configDir, "0.2.9")
			if tc.projectRecord {
				cwd, err := os.Getwd()
				require.NoError(t, err)
				body := `{"version":2,"plugins":{"databricks@claude-plugins-official":[{"scope":"project","projectPath":` + strconv.Quote(cwd) + `,"version":"0.3.0"}]}}`
				require.NoError(t, os.WriteFile(filepath.Join(configDir, "plugins", "installed_plugins.json"), []byte(body), 0o644))
			}
			savePluginState(t, GlobalSkillsDir, tc.globalPlugins)
			savePluginState(t, ProjectSkillsDir, tc.projectPlugins)

			var got []string
			for _, p := range UnrecordedPlugins(t.Context()) {
				got = append(got, p.Agent.Name+" "+p.Scope+" "+p.Version)
			}
			assert.Equal(t, tc.want, got)
		})
	}
}

// unrecordedPluginsIn returns UnrecordedPlugins as "<agent> <scope> <version>"
// lines.
func unrecordedPluginsIn(t *testing.T) []string {
	t.Helper()
	var got []string
	for _, p := range UnrecordedPlugins(t.Context()) {
		got = append(got, p.Agent.Name+" "+p.Scope+" "+p.Version)
	}
	return got
}

// writeClaudeRecords writes a Claude installed_plugins.json with the given
// databricks@claude-plugins-official records under configDir.
func writeClaudeRecords(t *testing.T, configDir, records string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Join(configDir, "plugins"), 0o755))
	body := `{"version":2,"plugins":{"databricks@claude-plugins-official":[` + records + `]}}`
	require.NoError(t, os.WriteFile(filepath.Join(configDir, "plugins", "installed_plugins.json"), []byte(body), 0o644))
}

// A plugin the state records from another marketplace is not the one the
// agent's records show.
func TestUnrecordedPluginsMatchesMarketplace(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("HOME", tmp)
	t.Setenv("USERPROFILE", tmp)
	t.Chdir(t.TempDir())
	writeClaudeManifest(t, filepath.Join(tmp, ".claude"), "0.2.9")
	dir, err := GlobalSkillsDir(t.Context())
	require.NoError(t, err)
	require.NoError(t, SaveState(dir, &InstallState{
		SchemaVersion: CurrentSchemaVersion,
		Plugins:       map[string]PluginRecord{"claude-code": {Marketplace: "databricks-agent-skills", Plugin: "databricks"}},
	}))

	assert.Equal(t, []string{"claude-code global 0.2.9"}, unrecordedPluginsIn(t))
}

// From a directory under a project, a project record is recorded by the
// install state of the project it names.
func TestUnrecordedPluginsChecksStateOfRecordProject(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("HOME", tmp)
	t.Setenv("USERPROFILE", tmp)
	project := t.TempDir()
	sub := filepath.Join(project, "sub")
	require.NoError(t, os.Mkdir(sub, 0o755))
	t.Chdir(sub)
	writeClaudeRecords(t, filepath.Join(tmp, ".claude"), `{"scope":"project","projectPath":`+strconv.Quote(project)+`,"version":"0.3.0"}`)
	require.NoError(t, SaveState(projectSkillsDirAt(project), &InstallState{
		SchemaVersion: CurrentSchemaVersion,
		Scope:         ScopeProject,
		Plugins:       map[string]PluginRecord{"claude-code": {Plugin: "databricks"}},
	}))

	assert.Empty(t, unrecordedPluginsIn(t))
}

// In the home directory both scopes share one state file, which records only
// the scope it names.
func TestUnrecordedPluginsSplitsHomeDirState(t *testing.T) {
	tests := []struct {
		name  string
		scope string
		want  []string
	}{
		{"global state", ScopeGlobal, []string{"claude-code project 0.3.0"}},
		{"legacy state without scope", "", []string{"claude-code project 0.3.0"}},
		{"project state", ScopeProject, []string{"claude-code global 0.2.9"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			tmp := t.TempDir()
			t.Setenv("HOME", tmp)
			t.Setenv("USERPROFILE", tmp)
			t.Chdir(tmp)
			writeClaudeRecords(t, filepath.Join(tmp, ".claude"), `{"scope":"user","version":"0.2.9"},{"scope":"project","projectPath":`+strconv.Quote(tmp)+`,"version":"0.3.0"}`)
			dir, err := GlobalSkillsDir(t.Context())
			require.NoError(t, err)
			require.NoError(t, SaveState(dir, &InstallState{
				SchemaVersion: CurrentSchemaVersion,
				Scope:         tc.scope,
				Plugins:       map[string]PluginRecord{"claude-code": {Plugin: "databricks"}},
			}))

			assert.Equal(t, tc.want, unrecordedPluginsIn(t))
		})
	}
}
