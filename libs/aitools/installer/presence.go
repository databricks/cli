package installer

import (
	"context"
	"os"
	"slices"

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

// excludePluginAgents splits off agents that have the plugin in this scope, so
// the file-skills reconcile never drops duplicate skill files onto a plugin
// agent. That is an agent the CLI recorded a plugin install for, or one whose
// own records show a plugin serving the scope (see AgentRecordsPlugin) while its
// CLI is missing: install keeps such a plugin, without recording it. With
// the CLI on PATH, raw skills next to the plugin are the user's choice (an
// install --skills-only from before it skipped an agent with the plugin, or
// one run before the plugin was added), so they are refreshed as before.
// manifestPlugins lists the agents excluded for their own records.
func excludePluginAgents(ctx context.Context, scope string, installed []*agents.Agent, state *InstallState) (fileAgents, manifestPlugins []*agents.Agent) {
	fileAgents = make([]*agents.Agent, 0, len(installed))
	for _, a := range installed {
		if state != nil {
			if _, isPlugin := state.Plugins[a.Name]; isPlugin {
				continue
			}
		}
		if !a.HasBinary(ctx) && AgentRecordsPlugin(ctx, a, scope) {
			manifestPlugins = append(manifestPlugins, a)
			continue
		}
		fileAgents = append(fileAgents, a)
	}
	return fileAgents, manifestPlugins
}

// excludeUnrecordedPluginAgents splits off the agents that have the plugin in
// this scope (see PluginAlreadyInstalled) and no skill files of ours, so that
// an update writes no skill files next to a plugin. An agent with skill files
// of ours keeps them up to date, and so does an agent the user put on raw
// skills (install --skills-only), even when an edited skill means none of its
// skill files count as ours. kept lists the agents split off.
func excludeUnrecordedPluginAgents(ctx context.Context, deps Deps, scope string, fileAgents []*agents.Agent, state *InstallState) (rest, kept []*agents.Agent, err error) {
	deps = deps.withDefaults()
	rest = make([]*agents.Agent, 0, len(fileAgents))
	for _, a := range fileAgents {
		skillsOnly := state != nil && slices.Contains(state.SkillsOnlyAgents, a.Name)
		if a.Plugin != nil && !skillsOnly && deps.PluginInstalled(ctx, a, scope) {
			hasRawSkills, err := deps.HasManagedRawSkills(ctx, a, scope)
			if err != nil {
				return nil, nil, err
			}
			if !hasRawSkills {
				kept = append(kept, a)
				continue
			}
		}
		rest = append(rest, a)
	}
	return rest, kept, nil
}

// AgentHasSkills reports whether databricks skills are present in the agent's
// own skills directory for the given CLI scope. It is the on-disk install
// signal for skills installs, which have no plugin record to consult. In the
// global scope it also counts links into the CLI's skills in a legacy skills
// directory (see agents.Agent.LegacySkillsDirs) that point at something that
// exists; a databricks skill another tool put there, a stale copy or a
// dangling link does not count.
func AgentHasSkills(ctx context.Context, a *agents.Agent, scope string) bool {
	if scope == ScopeProject {
		if !a.SupportsProjectSkills {
			return false
		}
		cwd, err := os.Getwd()
		if err != nil {
			return false
		}
		return agents.HasDatabricksSkillsIn(a.ProjectSkillsDir(cwd))
	}
	if dir, err := a.SkillsDir(ctx); err == nil && agents.HasDatabricksSkillsIn(dir) {
		return true
	}
	baseDir, err := GlobalSkillsDir(ctx)
	if err != nil {
		return false
	}
	for _, dir := range a.LegacySkillsDirs(ctx) {
		if HasLinkedSkillsIn(dir, baseDir) {
			return true
		}
	}
	return false
}
