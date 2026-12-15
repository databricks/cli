package installer

import (
	"context"
	"encoding/json"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"

	"github.com/databricks/cli/internal/testutil"
	"github.com/databricks/cli/libs/aitools/agents"
	"github.com/databricks/cli/libs/clicompat"
	"github.com/databricks/cli/libs/skills"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// engineTestEnv gives a test of the install engine the environment that the
// tests of the aitools commands run in (see TestMain in cmd/aitools): the
// embedded compatibility manifest, and a latest-release lookup that answers
// with the release it names.
func engineTestEnv(t *testing.T) {
	t.Helper()
	t.Setenv("DATABRICKS_FORCE_EMBEDDED_COMPAT", "true")
	prev := skills.LatestSkillsReleaseRefFn
	t.Cleanup(func() { skills.LatestSkillsReleaseRefFn = prev })
	skills.LatestSkillsReleaseRefFn = embeddedSkillsRelease
}

// embeddedSkillsRelease answers the latest-release lookup with the release the
// embedded compatibility manifest names.
func embeddedSkillsRelease(context.Context) (string, error) {
	v, err := clicompat.ResolveEmbeddedAgentSkillsVersion()
	if err != nil {
		return "", err
	}
	return "v" + v, nil
}

// fakeBinsOnPath replaces PATH with a temp dir holding stub executables for the
// named agent binaries, so HasBinary detects exactly those agents.
func fakeBinsOnPath(t *testing.T, binaries ...string) {
	t.Helper()
	dir := t.TempDir()
	for _, name := range binaries {
		p := filepath.Join(dir, name)
		if runtime.GOOS == "windows" {
			p += ".exe"
		}
		require.NoError(t, os.WriteFile(p, []byte("#!/bin/sh\n"), 0o755))
	}
	t.Setenv("PATH", dir)
}

func testPluginAgent(name, display, binary string) *agents.Agent {
	spec := &agents.PluginSpec{Marketplace: "databricks-agent-skills", ID: "databricks", Source: "databricks/databricks-agent-skills"}
	a := &agents.Agent{Name: name, DisplayName: display, Binary: binary, Plugin: spec}
	if name == agents.NameClaudeCode {
		a.SupportsProjectPlugin = true
		a.SupportsProjectSkills = true
	}
	return a
}

// setupTestAgents creates config dirs for Claude and Cursor under a temp HOME.
// XDG_CONFIG_HOME must be neutralized too: OpenCode resolves its config dir
// from it, so a developer machine with a real ~/.config/opencode (or an XDG
// override pointing at one) would otherwise detect OpenCode as a third agent.
func setupTestAgents(t *testing.T) string {
	t.Helper()
	tmp := t.TempDir()
	t.Setenv("HOME", tmp)
	t.Setenv("USERPROFILE", tmp)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(tmp, ".config"))
	require.NoError(t, os.MkdirAll(filepath.Join(tmp, ".claude"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(tmp, ".cursor"), 0o755))
	return tmp
}

// isolateAgents starts the test from an empty environment with only kv set
// (testutil.SetAgentEnv), so a host CLAUDE_CONFIG_DIR, GEMINI_CLI_HOME,
// APPDATA (Windows) etc. cannot add agents to a test that builds its own temp
// HOME.
func isolateAgents(t *testing.T, kv ...string) {
	t.Helper()
	testutil.SetAgentEnv(t, kv...)
}

// stubPluginAlreadyInstalled pins whether an agent counts as already having the
// plugin; the real check reads the agent's manifest under the real HOME.
func stubPluginAlreadyInstalled(deps *Deps, installed bool) {
	deps.PluginInstalled = func(context.Context, *agents.Agent, string) bool { return installed }
}

// stubLegacyCleanup skips the raw-skill cleanup that follows a plugin install;
// the test agents have no config dir for it to inspect.
func stubLegacyCleanup(deps *Deps) {
	deps.CleanupLegacy = func(context.Context, *agents.Agent, string) error { return nil }
}

type pluginCall struct {
	agent string
	scope string
}

// setupPluginMock makes the plugin installs of deps succeed without an agent
// CLI, and returns the installs they were asked for.
func setupPluginMock(deps *Deps) *[]pluginCall {
	var calls []pluginCall
	deps.InstallPlugin = func(_ context.Context, a *agents.Agent, scope, ref string) (PluginRecord, error) {
		calls = append(calls, pluginCall{agent: a.Name, scope: scope})
		return PluginRecord{Marketplace: "databricks-agent-skills", Plugin: "databricks", Scope: scope, Version: "0.2.6"}, nil
	}
	deps.RecordPlugins = func(context.Context, string, map[string]PluginRecord, string) error { return nil }
	return &calls
}

type installCall struct {
	agents []string
	opts   InstallOptions
}

// setupInstallMock makes the skills installs of deps succeed without writing
// anything, and returns the installs they were asked for.
func setupInstallMock(deps *Deps) *[]installCall {
	var calls []installCall
	deps.InstallSkills = func(_ context.Context, _ ManifestSource, targetAgents []*agents.Agent, opts InstallOptions) error {
		names := make([]string, len(targetAgents))
		for i, a := range targetAgents {
			names[i] = a.Name
		}
		calls = append(calls, installCall{agents: names, opts: opts})
		return nil
	}
	return &calls
}

// stubSkillsAgentFailures makes the install of 34 skills succeed, except that
// each named agent is reported as getting only `got` of the 34 skills.
func stubSkillsAgentFailures(deps *Deps, got int, failing ...string) error {
	cause := &fs.PathError{Op: "mkdir", Path: "/home/user/.cursor/skills/databricks-core", Err: fs.ErrPermission}
	deps.InstallSkills = func(_ context.Context, _ ManifestSource, targets []*agents.Agent, _ InstallOptions) error {
		agentsErr := &AgentSkillsError{}
		for _, a := range targets {
			if slices.Contains(failing, a.Name) {
				agentsErr.Failures = append(agentsErr.Failures, AgentSkillsFailure{Agent: a, Skills: 34 - got, Total: 34, Err: cause})
			}
		}
		if len(agentsErr.Failures) == 0 {
			return nil
		}
		return agentsErr
	}
	return cause
}

// forbidSkillsInstall fails the test if the run reaches the real skills
// installer, which would fetch skills and write into agent config dirs.
func forbidSkillsInstall(t *testing.T, deps *Deps) {
	t.Helper()
	deps.InstallSkills = func(_ context.Context, _ ManifestSource, targets []*agents.Agent, _ InstallOptions) error {
		t.Errorf("unexpected skills install for %d agents", len(targets))
		return assert.AnError
	}
}

// writeAgentCLIPlugin writes the records `codex plugin add` and `copilot plugin
// install` leave for the databricks plugin, which the CLI's state never sees.
func writeAgentCLIPlugin(t *testing.T, home, agent string) {
	t.Helper()
	switch agent {
	case agents.NameCodex:
		require.NoError(t, os.MkdirAll(filepath.Join(home, ".codex", "plugins", "cache", "databricks-agent-skills", "databricks", "0.2.50"), 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(home, ".codex", "config.toml"), []byte("[plugins.\"databricks@databricks-agent-skills\"]\nenabled = true\n"), 0o600))
	case agents.NameCopilot:
		cache := filepath.Join(home, ".copilot", "installed-plugins", "databricks-agent-skills", "databricks")
		require.NoError(t, os.MkdirAll(cache, 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(home, ".copilot", "config.json"), []byte(`{"installedPlugins":[{"name":"databricks","marketplace":"databricks-agent-skills","cache_path":"`+filepath.ToSlash(cache)+`"}]}`), 0o600))
	default:
		t.Fatalf("no agent CLI plugin records for %s", agent)
	}
}

// writeClaudeManifestRecord writes Claude Code's installed_plugins.json under
// home with one databricks plugin record of the given scope.
func writeClaudeManifestRecord(t *testing.T, home, scope, projectPath string) {
	t.Helper()
	manifest, err := json.Marshal(map[string]any{"plugins": map[string]any{
		"databricks@claude-plugins-official": []map[string]string{{"scope": scope, "projectPath": projectPath, "version": "0.2.9"}},
	}})
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(filepath.Join(home, ".claude", "plugins"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(home, ".claude", "plugins", "installed_plugins.json"), manifest, 0o600))
}

// writeClaudeManifestBody writes body as Claude Code's installed_plugins.json
// under home.
func writeClaudeManifestBody(t *testing.T, home, body string) {
	t.Helper()
	dir := filepath.Join(home, ".claude", "plugins")
	require.NoError(t, os.MkdirAll(dir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "installed_plugins.json"), []byte(body), 0o600))
}

// dnsError is what a fetch that got no response wraps.
var dnsError = &net.OpError{Op: "dial", Net: "tcp", Err: &net.DNSError{Err: "no such host", Name: "raw.githubusercontent.com", IsNotFound: true}}
