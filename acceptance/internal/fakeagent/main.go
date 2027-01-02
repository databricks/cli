// Command fakeagent stands in for the claude, codex, gemini and copilot CLIs in the aitools acceptance tests. The
// harness builds it once per run and copies it under each agent's name, and a test puts those on PATH, so no test runs
// a CLI from the host.
//
// Run as an agent, it appends its argv to the file named by $FAKE_AGENT_LOG and fails, as a CLI does for a command it
// does not have. No aitools command needs an agent CLI to succeed in these tests, so a test that runs one fails too.
// The exception is Claude Code's plugin commands when a test sets $FAKE_CLAUDE_PLUGIN_VERSION (see claudePlugin).
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/databricks/cli/libs/aitools/agents"
	"github.com/databricks/cli/libs/env"
)

func main() {
	ctx := context.Background()
	program := strings.TrimSuffix(strings.ToLower(filepath.Base(os.Args[0])), ".exe")
	args := os.Args[1:]
	if err := logArgv(ctx, append([]string{program}, args...)); err != nil {
		fail(err)
	}
	if version := env.Get(ctx, "FAKE_CLAUDE_PLUGIN_VERSION"); program == "claude" && version != "" && len(args) > 0 && args[0] == "plugin" {
		if err := claudePlugin(ctx, agents.ByName(agents.NameClaudeCode), version, args); err != nil {
			fail(err)
		}
		return
	}
	fail(unexpected(program, args))
}

// fail reports err on stderr and exits 1, as a CLI does when a command fails.
func fail(err error) {
	fmt.Fprintln(os.Stderr, err)
	os.Exit(1)
}

// unexpected is the error for a command the stand-in does not take.
func unexpected(program string, args []string) error {
	return fmt.Errorf("fakeagent: %s does not take %q", program, args)
}

// logArgv appends one invocation to the log: the program on a line of its own, then each argument on a line of its own,
// indented. The arguments are not quoted, so a path or JSON in an argument reads as it was written.
func logArgv(ctx context.Context, argv []string) error {
	f, err := os.OpenFile(env.Get(ctx, "FAKE_AGENT_LOG"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	var b strings.Builder
	b.WriteString(argv[0] + "\n")
	for _, arg := range argv[1:] {
		b.WriteString("\t" + arg + "\n")
	}
	_, err = f.WriteString(b.String())
	return errors.Join(err, f.Close())
}

// claudePlugin handles the plugin commands that `aitools install` runs: `plugin --help`, `plugin marketplace list`,
// `plugin marketplace add <source>`, `plugin marketplace update <name>` and `plugin install <id>@<marketplace> --scope
// user`. The install records version in Claude Code's installed_plugins.json, as Claude Code does with the version its
// marketplace resolves. Without $FAKE_CLAUDE_PLUGIN_VERSION every plugin command fails, which the tests of a failed
// plugin install rely on.
// Only the databricks plugin and its marketplace are accepted.
func claudePlugin(ctx context.Context, agent *agents.Agent, version string, args []string) error {
	spec := agent.Plugin
	switch {
	case len(args) == 2 && args[1] == "--help":
		fmt.Println("Usage: claude plugin [options] [command]")
		return nil
	case len(args) == 3 && args[1] == "marketplace" && args[2] == "list":
		// Claude Code lists the official marketplace that it registers by itself.
		fmt.Println(spec.Marketplace)
		return nil
	case len(args) == 4 && args[1] == "marketplace" && args[2] == "add" && args[3] == spec.Source,
		len(args) == 4 && args[1] == "marketplace" && args[2] == "update" && args[3] == spec.Marketplace:
		return nil
	case len(args) == 5 && args[1] == "install" && args[2] == spec.ID+"@"+spec.Marketplace && args[3] == "--scope" && args[4] == "user":
		return recordClaudePlugin(ctx, agent, args[2], version)
	}
	return unexpected("claude", args)
}

// recordClaudePlugin writes a user-scope record of plugin (<id>@<marketplace>) at version to
// <config dir>/plugins/installed_plugins.json, replacing an earlier user-scope record of the same plugin.
func recordClaudePlugin(ctx context.Context, agent *agents.Agent, plugin, version string) error {
	configDir, err := agent.ConfigDir(ctx)
	if err != nil {
		return err
	}
	path := filepath.Join(configDir, "plugins", "installed_plugins.json")
	manifest := map[string]any{"version": 2, "plugins": map[string]any{}}
	data, err := os.ReadFile(path)
	switch {
	case err == nil:
		if err := json.Unmarshal(data, &manifest); err != nil {
			return err
		}
	case !errors.Is(err, os.ErrNotExist):
		return err
	}
	plugins, ok := manifest["plugins"].(map[string]any)
	if !ok {
		return fmt.Errorf("fakeagent: %s has no plugins object", path)
	}
	records := []any{map[string]any{"scope": "user", "version": version}}
	if old, ok := plugins[plugin].([]any); ok {
		for _, r := range old {
			if rec, ok := r.(map[string]any); !ok || rec["scope"] != "user" {
				records = append(records, r)
			}
		}
	}
	plugins[plugin] = records
	out, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, append(out, '\n'), 0o644)
}
