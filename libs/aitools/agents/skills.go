package agents

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/databricks/cli/libs/env"
)

const (
	// databricksSkillPrefix is the prefix used by Databricks skills (e.g., "databricks", "databricks-apps").
	databricksSkillPrefix = "databricks"

	// CanonicalSkillsDir is the shared location for skills when multiple agents are detected.
	CanonicalSkillsDir = ".databricks/aitools/skills"

	// LegacySkillsDir is the old canonical location, checked for backward compatibility.
	LegacySkillsDir = ".databricks/agent-skills"
)

// HasDatabricksToolingInstalled reports whether every detected agent already
// has Databricks tooling, so `apps init` has nothing to recommend. Skills in
// the shared canonical (or legacy) dir cover every agent. Otherwise each
// detected agent needs the databricks plugin. For an agent with a plugin
// manifest reader (Claude Code) that is its own plugin manifest, installed for
// every project or for the working directory (see pluginInstall.appliesTo): a
// plugin installed for another project does not load for the app being
// created. For Codex and Copilot it is the plugin their own config records
// (see Agent.DatabricksPluginConfigured), installed for the user and so for
// every project. The CLI install state is machine-wide, not tied to the
// agent's home, so it counts only when that config cannot be read (see
// Agent.DatabricksTooling).
// installedPlugins is a parameter because this package cannot import the
// installer; callers pass installer.InstalledPluginAgents. It is called only
// once a detected agent has no plugin manifest reader, no plugin in its
// config and a config that cannot be read. It also reports true when no agent
// is detected.
func HasDatabricksToolingInstalled(ctx context.Context, installedPlugins func(context.Context) []string) bool {
	installed := DetectInstalled(ctx)
	if len(installed) == 0 || hasSharedSkills(ctx) {
		return true
	}
	cwd := ""
	if wd, err := os.Getwd(); err == nil {
		cwd = resolvePath(wd)
	}
	recorded := sync.OnceValue(func() []string { return installedPlugins(ctx) })
	for _, a := range installed {
		if a.pluginInstalls == nil {
			configured, err := a.DatabricksPluginConfigured(ctx)
			if configured || (err != nil && slices.Contains(recorded(), a.Name)) {
				continue
			}
			return false
		}
		// An unreadable manifest counts as no plugin, as before.
		if active, _ := a.DatabricksPluginActiveIn(ctx, cwd); !active {
			return false
		}
	}
	return true
}

// hasSharedSkills reports whether Databricks skills are in the canonical
// skills dir or the legacy one.
func hasSharedSkills(ctx context.Context) bool {
	homeDir, err := env.UserHomeDir(ctx)
	if err != nil {
		return false
	}
	return HasDatabricksSkillsIn(filepath.Join(homeDir, CanonicalSkillsDir)) ||
		HasDatabricksSkillsIn(filepath.Join(homeDir, LegacySkillsDir))
}

// HasDatabricksSkillsIn checks if dir contains a subdirectory starting with "databricks".
// The CLI installs skills into an agent's skills dir as symlinks to the canonical
// store, and os.ReadDir reports symlinks via Lstat (so IsDir is false for them), so
// entries are resolved with os.Stat to follow the link to its target.
func HasDatabricksSkillsIn(dir string) bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, e := range entries {
		if !strings.HasPrefix(e.Name(), databricksSkillPrefix) {
			continue
		}
		info, err := os.Stat(filepath.Join(dir, e.Name()))
		if err == nil && info.IsDir() {
			return true
		}
	}
	return false
}
