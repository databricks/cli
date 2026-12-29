package installer

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/databricks/cli/internal/testutil"
	"github.com/databricks/databricks-sdk-go/useragent"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestWithAiToolsInUserAgent is an end-to-end test of the top-level call tree:
// it drives WithAiToolsInUserAgent against a prepared environment (HOME, plugin
// manifests, and CLI install state) and asserts the resulting user-agent string.
func TestWithAiToolsInUserAgent(t *testing.T) {
	tests := []struct {
		name string
		// claudeManifestVersion, when set, is written to claude-code's manifest.
		claudeManifestVersion string
		// globalPlugins maps agent -> version recorded in the CLI install state.
		globalPlugins  map[string]string
		wantContains   []string
		wantNotContain []string
	}{
		{
			name:           "nothing installed adds no pair",
			wantNotContain: []string{"aitools/"},
		},
		{
			name:                  "version from the tool's own manifest",
			claudeManifestVersion: "0.2.9",
			wantContains:          []string{"aitools/claude-code_0.2.9"},
		},
		{
			name:           "version from the CLI install state",
			globalPlugins:  map[string]string{"codex": "0.2.7"},
			wantContains:   []string{"aitools/codex_0.2.7"},
			wantNotContain: []string{"aitools/claude-code"},
		},
		{
			name:                  "a pair per installed tool",
			claudeManifestVersion: "0.2.9",
			globalPlugins:         map[string]string{"codex": "0.2.8"},
			wantContains:          []string{"aitools/claude-code_0.2.9", "aitools/codex_0.2.8"},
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

			ua := useragent.FromContext(WithAiToolsInUserAgent(t.Context()))
			for _, want := range tc.wantContains {
				assert.Contains(t, ua, want)
			}
			for _, notWant := range tc.wantNotContain {
				assert.NotContains(t, ua, notWant)
			}
		})
	}
}

// TestWithAiDevKitInUserAgent drives WithAiDevKitInUserAgent against a prepared
// HOME containing (or lacking) an ai-dev-kit version marker and asserts the
// resulting user-agent string.
func TestWithAiDevKitInUserAgent(t *testing.T) {
	tests := []struct {
		name string
		// marker, when set, is written to ~/.ai-dev-kit/version.
		marker         string
		wantContains   []string
		wantNotContain []string
	}{
		{
			name:           "not installed adds no pair",
			wantNotContain: []string{"aidevkit/"},
		},
		{
			name:         "version from the marker",
			marker:       "1.2.3\n",
			wantContains: []string{"aidevkit/1.2.3"},
		},
		{
			name:         "installed but unversioned reports unknown",
			marker:       "\n",
			wantContains: []string{"aidevkit/unknown"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			t.Setenv("USERPROFILE", home)
			// Fresh cwd so a project-scope marker never leaks from the package dir.
			t.Chdir(t.TempDir())

			if tc.marker != "" {
				writeAiDevKitMarker(t, home, tc.marker)
			}

			ua := useragent.FromContext(WithAiDevKitInUserAgent(t.Context()))
			for _, want := range tc.wantContains {
				assert.Contains(t, ua, want)
			}
			for _, notWant := range tc.wantNotContain {
				assert.NotContains(t, ua, notWant)
			}
		})
	}
}

// TestWithCallingAgentToolingInUserAgent checks that the segment reflects only
// the calling agent's own tooling: a plugin installed for Claude Code does not
// make Codex count as installed.
func TestWithCallingAgentToolingInUserAgent(t *testing.T) {
	tests := []struct {
		name     string
		agentEnv []string
		claude   string // claude-code manifest version, when set
		plugins  map[string]string
		state    string // raw global install state, when set
		skill    string // skill dir to create, relative to HOME, when set
		// codexPlugin installs the plugin in Codex's own home.
		codexPlugin bool
		want        string // "" means no aitools-agent segment
	}{
		{name: "no calling agent", claude: "0.2.9", want: ""},
		{name: "agent the CLI cannot install into", agentEnv: []string{"WINDSURF_AGENT", "1"}, want: ""},
		{name: "free-text agent", agentEnv: []string{"AGENT", "my-tool"}, want: ""},
		{name: "claude with its plugin", agentEnv: []string{"CLAUDECODE", "1"}, claude: "0.2.9", want: "aitools-agent/plugin"},
		{name: "codex without tooling while claude has it", agentEnv: []string{"CODEX_CI", "1"}, claude: "0.2.9", want: "aitools-agent/none"},
		{
			name:        "codex with its plugin in its own home",
			agentEnv:    []string{"CODEX_CI", "1"},
			codexPlugin: true,
			want:        "aitools-agent/plugin",
		},
		{
			name:     "codex with a recorded plugin its own home does not have",
			agentEnv: []string{"CODEX_CI", "1"},
			plugins:  map[string]string{"codex": "0.2.8"},
			want:     "aitools-agent/none",
		},
		{name: "codex while the CLI state records only claude's plugin", agentEnv: []string{"CODEX_CI", "1"}, plugins: map[string]string{"claude-code": "0.2.8"}, want: "aitools-agent/none"},
		{name: "codex with a corrupt CLI state", agentEnv: []string{"CODEX_CI", "1"}, state: "{not json", want: "aitools-agent/none"},
		{name: "claude with only a stale CLI record", agentEnv: []string{"CLAUDECODE", "1"}, plugins: map[string]string{"claude-code": "0.2.8"}, want: "aitools-agent/none"},
		{name: "claude with only skills", agentEnv: []string{"CLAUDECODE", "1"}, skill: filepath.Join(".claude", "skills", "databricks-apps"), want: "aitools-agent/skills"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			testutil.SetAgentEnv(t, tc.agentEnv...)
			tmp := t.TempDir()
			cwd := t.TempDir()
			t.Setenv("HOME", tmp)
			t.Setenv("USERPROFILE", tmp)
			// A .git in cwd keeps the project lookup out of the host's directories.
			require.NoError(t, os.Mkdir(filepath.Join(cwd, ".git"), 0o755))
			t.Chdir(cwd)
			if tc.claude != "" {
				writeClaudeManifest(t, filepath.Join(tmp, ".claude"), tc.claude)
			}
			savePluginState(t, GlobalSkillsDir, tc.plugins)
			if tc.state != "" {
				dir, err := GlobalSkillsDir(t.Context())
				require.NoError(t, err)
				require.NoError(t, os.MkdirAll(dir, 0o755))
				require.NoError(t, os.WriteFile(filepath.Join(dir, stateFileName), []byte(tc.state), 0o600))
			}
			if tc.skill != "" {
				require.NoError(t, os.MkdirAll(filepath.Join(tmp, tc.skill), 0o755))
			}
			t.Setenv("CODEX_HOME", "")
			if tc.codexPlugin {
				codexHome := filepath.Join(tmp, ".codex")
				require.NoError(t, os.MkdirAll(filepath.Join(codexHome, "plugins", "cache", "databricks-agent-skills", "databricks", "0.2.8"), 0o755))
				require.NoError(t, os.WriteFile(filepath.Join(codexHome, "config.toml"), []byte("[plugins.\"databricks@databricks-agent-skills\"]\n"), 0o600))
			}

			ua := useragent.FromContext(WithCallingAgentToolingInUserAgent(t.Context()))
			if tc.want == "" {
				assert.NotContains(t, ua, "aitools-agent/")
				return
			}
			assert.Contains(t, ua, tc.want)
		})
	}
}

// TestCallingAgentSkillsReleaseInUserAgent checks that an agent loading raw
// skills reports the release their file records in the install state give
// where it found them, and "unknown" when no state there records one or the
// skills there are not ones that install wrote.
func TestCallingAgentSkillsReleaseInUserAgent(t *testing.T) {
	// The skill file the CLI writes, and the files record for it that makes
	// the agent's copy one the install wrote.
	const skillContent = "# Databricks Apps\n"
	// files returns the files record of the skill, fetched from origin.
	files := func(origin string) string {
		return fmt.Sprintf(`"files":{"databricks-apps/SKILL.md":{"sha256":%q,"origin":%q}}`, sha(skillContent), origin)
	}
	state070 := `{"schema_version":3,"release":"v0.2.70","skills":{"databricks-apps":"0.2.70"},` + files("v0.2.70") + `}`
	state068 := `{"schema_version":3,"release":"v0.2.68","skills":{"databricks-apps":"0.2.68"},` + files("v0.2.68") + `}`
	// Claude Code's skill dir, relative to HOME or to the repository root.
	skill := filepath.Join(".claude", "skills", "databricks-apps")
	tests := []struct {
		name string
		// agentEnv replaces Claude Code's variable, when set.
		agentEnv []string
		claude   string // claude-code manifest version, when set
		// globalSkill and projectSkill create the skill dir in HOME and in the
		// repository root, as a copy of the skill the CLI writes.
		globalSkill  bool
		projectSkill bool
		// handPlaced writes other content to the skill dirs, so they are not
		// the install's copies.
		handPlaced bool
		// linked makes the global skill dir a symlink into the global skills
		// dir, as install does where it can.
		linked bool
		// editLinked edits the linked skill's file in the global skills dir
		// after install; danglingLink removes that skill dir and places another
		// skill by hand next to the link.
		editLinked   bool
		danglingLink bool
		// globalState and projectState are raw install states, written to the
		// global skills dir and the repository root's project skills dir.
		globalState  string
		projectState string
		subdir       string // directory to run in, relative to the repository root
		want         string // the full segment; "" means no aitools-skills segment
	}{
		{name: "global skills", globalSkill: true, globalState: state070, want: "aitools-agent/skills aitools-skills/0.2.70"},
		{name: "global skills linked into the install", globalSkill: true, linked: true, globalState: state070, want: "aitools-skills/0.2.70"},
		{name: "project skills use the project state", projectSkill: true, projectState: state068, globalState: state070, want: "aitools-skills/0.2.68"},
		{name: "global skills come before project skills", globalSkill: true, projectSkill: true, globalState: state070, projectState: state068, want: "aitools-skills/0.2.70"},
		{name: "project skills at the repository root, CLI in a subdirectory", projectSkill: true, projectState: state068, subdir: filepath.Join("jobs", "src"), want: "aitools-skills/0.2.68"},
		{name: "skills without an install state", globalSkill: true, want: "aitools-skills/unknown"},
		{name: "skills placed by hand next to an install state", globalSkill: true, handPlaced: true, globalState: state070, want: "aitools-skills/unknown"},
		{name: "project skills placed by hand next to a project install state", projectSkill: true, handPlaced: true, projectState: state068, want: "aitools-skills/unknown"},
		{name: "legacy state without a release", globalSkill: true, globalState: `{"schema_version":1,"skills":{"databricks-apps":"0.1.0"}}`, want: "aitools-skills/unknown"},
		{
			name:        "state with only plugins records their release, not the skills'",
			globalSkill: true,
			globalState: `{"schema_version":3,"release":"v0.2.70","skills":{},"plugins":{"codex":{"plugin":"databricks","version":"0.2.70"}}}`,
			want:        "aitools-skills/unknown",
		},
		{name: "linked skill edited after install", globalSkill: true, linked: true, editLinked: true, globalState: state070, want: "aitools-skills/unknown"},
		{name: "dangling link next to a hand-placed skill", globalSkill: true, linked: true, danglingLink: true, globalState: state070, want: "aitools-skills/unknown"},
		{
			name:        "a later plugin install does not raise the release",
			globalSkill: true,
			globalState: `{"schema_version":3,"release":"v0.2.80","skills":{"databricks-apps":"0.2.70"},` + files("v0.2.70") + `,"plugins":{"codex":{"plugin":"databricks","version":"0.2.80"}}}`,
			want:        "aitools-skills/0.2.70",
		},
		{
			name:        "a newer skill installed for another agent does not raise the release",
			globalSkill: true,
			globalState: fmt.Sprintf(`{"schema_version":3,"release":"v0.2.75","skills":{"databricks-apps":"0.2.70","databricks-jobs":"0.2.75"},"files":{"databricks-apps/SKILL.md":{"sha256":%q,"origin":"v0.2.70"},"databricks-jobs/SKILL.md":{"sha256":%q,"origin":"v0.2.75"}}}`, sha(skillContent), sha("# Databricks Jobs\n")),
			want:        "aitools-skills/0.2.70",
		},
		{name: "skill files without a release origin", globalSkill: true, globalState: `{"schema_version":3,"release":"v0.2.70","skills":{"databricks-apps":"0.2.70"},"files":{"databricks-apps/SKILL.md":{"sha256":"` + sha(skillContent) + `"}}}`, want: "aitools-skills/unknown"},
		{name: "skill files from a ref that is not a semver", globalSkill: true, globalState: `{"schema_version":3,"release":"feature/x","skills":{"databricks-apps":"0.2.70"},` + files("feature/x") + `}`, want: "aitools-skills/unknown"},
		{name: "prerelease", globalSkill: true, globalState: `{"schema_version":3,"release":"v0.3.0-rc.1","skills":{"databricks-apps":"0.3.0-rc.1"},` + files("v0.3.0-rc.1") + `}`, want: "aitools-skills/0.3.0-rc.1"},
		{name: "corrupt state", globalSkill: true, globalState: "{not json", want: "aitools-skills/unknown"},
		{name: "plugin", claude: "0.2.9", globalSkill: true, globalState: state070},
		{name: "no tooling", globalState: state070},
		{name: "no calling agent", agentEnv: []string{}, globalSkill: true, globalState: state070},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			agentEnv := []string{"CLAUDECODE", "1"}
			if tc.agentEnv != nil {
				agentEnv = tc.agentEnv
			}
			testutil.SetAgentEnv(t, agentEnv...)
			home := t.TempDir()
			repo := t.TempDir()
			t.Setenv("HOME", home)
			t.Setenv("USERPROFILE", home)
			t.Setenv("CODEX_HOME", "")
			// A .git in the repository keeps the project lookup out of the host's directories.
			require.NoError(t, os.Mkdir(filepath.Join(repo, ".git"), 0o755))
			globalDir, err := GlobalSkillsDir(t.Context())
			require.NoError(t, err)
			if tc.claude != "" {
				writeClaudeManifest(t, filepath.Join(home, ".claude"), tc.claude)
			}
			content := skillContent
			if tc.handPlaced {
				content = "# My own apps skill\n"
			}
			if tc.globalSkill && tc.linked {
				writeSkillFile(t, filepath.Join(globalDir, "databricks-apps"), content)
				require.NoError(t, os.MkdirAll(filepath.Join(home, ".claude", "skills"), 0o755))
				if err := os.Symlink(filepath.Join(globalDir, "databricks-apps"), filepath.Join(home, skill)); err != nil {
					t.Skipf("cannot create a symlink: %v", err)
				}
				if tc.editLinked {
					writeSkillFile(t, filepath.Join(globalDir, "databricks-apps"), "# Edited\n")
				}
				if tc.danglingLink {
					require.NoError(t, os.RemoveAll(filepath.Join(globalDir, "databricks-apps")))
					writeSkillFile(t, filepath.Join(home, ".claude", "skills", "databricks-jobs"), "# My own jobs skill\n")
				}
			} else if tc.globalSkill {
				writeSkillFile(t, filepath.Join(home, skill), content)
			}
			if tc.projectSkill {
				writeSkillFile(t, filepath.Join(repo, skill), content)
			}
			if tc.globalState != "" {
				writeRawState(t, globalDir, tc.globalState)
			}
			if tc.projectState != "" {
				writeRawState(t, projectSkillsDirAt(repo), tc.projectState)
			}
			cwd := filepath.Join(repo, tc.subdir)
			require.NoError(t, os.MkdirAll(cwd, 0o755))
			t.Chdir(cwd)

			ua := useragent.FromContext(WithCallingAgentToolingInUserAgent(t.Context()))
			if tc.want == "" {
				assert.NotContains(t, ua, "aitools-skills/")
				return
			}
			assert.Contains(t, ua, tc.want)
		})
	}
}

// writeSkillFile writes content as SKILL.md in the skill dir dir.
func writeSkillFile(t *testing.T, dir, content string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(dir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(content), 0o644))
}

// writeRawState writes body as the install state file in dir.
func writeRawState(t *testing.T, dir, body string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(dir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, stateFileName), []byte(body), 0o600))
}
