package installer

import (
	"context"
	"os"

	"github.com/databricks/cli/libs/aitools/agents"
	"github.com/databricks/cli/libs/log"
)

// PluginAlreadyInstalled reports whether the agent already has the databricks
// plugin for this install scope. The agent's own records decide, as in
// agents.DatabricksTooling: its plugin manifest (Claude Code) or its config
// (Codex, Copilot; see configPluginMarketplaces). They follow the agent's home
// and cover a plugin installed or removed without the CLI. The CLI's install
// state is machine-wide, so it counts only when those records cannot be read,
// and for a project install by an agent without a manifest reader, where it is
// the only record.
func PluginAlreadyInstalled(ctx context.Context, a *agents.Agent, scope string) bool {
	if a.HasPluginManifestReader() {
		active, err := manifestPluginActive(ctx, a, scope)
		if err == nil {
			return active
		}
		log.Debugf(ctx, "Could not read the plugin manifest of %s, using the install state: %v", a.DisplayName, err)
	} else if scope == ScopeGlobal {
		return a.PluginConfiguredOrRecorded(ctx, func() bool {
			return PluginRecorded(ctx, scope, a.Name)
		})
	}
	return PluginRecorded(ctx, scope, a.Name)
}

// configPluginMarketplaces returns the marketplaces of the databricks plugins
// the agent's own config records (Codex, Copilot; see
// agents.Agent.DatabricksPluginConfigured) that serve this install scope. Those
// agents install plugins for the user only, so their plugin serves a global
// install. A project install is shared through the repository, which a
// personal plugin does not cover, as in manifestPluginActive. A config that
// cannot be read has none, and its error is returned.
func configPluginMarketplaces(ctx context.Context, a *agents.Agent, scope string) ([]string, error) {
	if scope != ScopeGlobal {
		return nil, nil
	}
	marketplaces, err := a.DatabricksPluginConfigMarketplaces(ctx)
	if err != nil {
		log.Debugf(ctx, "Could not read the plugin config of %s: %v", a.DisplayName, err)
	}
	return marketplaces, err
}

// AgentRecordsPlugin reports whether the agent's own records show a databricks
// plugin that serves this install scope: its plugin manifest (see
// manifestPluginActive) or, for Codex and Copilot, its config (see
// configPluginMarketplaces). Unlike PluginAlreadyInstalled, the CLI's install
// state does not count, as it outlives a removal with the agent's own CLI.
func AgentRecordsPlugin(ctx context.Context, a *agents.Agent, scope string) bool {
	if active, err := manifestPluginActive(ctx, a, scope); err == nil && active {
		return true
	}
	marketplaces, _ := configPluginMarketplaces(ctx, a, scope)
	return len(marketplaces) > 0
}

// manifestPluginActive reports whether the agent's own plugin manifest has a
// databricks plugin that serves this install scope. A global install serves
// every project, so only a machine-wide plugin covers it. A project install is
// shared through the repository, so only a project-scope plugin of this project
// covers it: a machine-wide or local plugin is personal, and teammates would
// get neither the plugin nor the skill files.
func manifestPluginActive(ctx context.Context, a *agents.Agent, scope string) (bool, error) {
	installs, err := manifestPluginInstalls(ctx, a, scope)
	return len(installs) > 0, err
}

// manifestPluginInstalls returns the databricks plugin records in the agent's
// own manifest that manifestPluginActive counts for this install scope.
func manifestPluginInstalls(ctx context.Context, a *agents.Agent, scope string) ([]agents.PluginInstall, error) {
	if scope != ScopeProject {
		return a.DatabricksPluginInstallsIn(ctx, "")
	}
	cwd, err := os.Getwd()
	if err != nil {
		return nil, err
	}
	return a.DatabricksProjectPluginInstallsIn(ctx, cwd)
}
