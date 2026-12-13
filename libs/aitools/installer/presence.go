package installer

import (
	"context"
	"os"
	"slices"

	"github.com/databricks/cli/libs/aitools/agents"
	"github.com/databricks/cli/libs/log"
)

// PluginProbe supplies optional test seams for ExcludeUnrecordedPluginAgents.
// Nil fields fall back to PluginAlreadyInstalled and HasManagedRawSkillsForAgent.
type PluginProbe struct {
	PluginInstalled     func(context.Context, *agents.Agent, string) bool
	HasManagedRawSkills func(context.Context, *agents.Agent, string) (bool, error)
}

// PluginAlreadyInstalled reports whether the agent already has the databricks
// plugin serving scope: its own plugin manifest (see ManifestPluginInstalls)
// or config (Codex, Copilot; see ConfigPluginMarketplaces), falling back to
// the CLI's install state when those records cannot be read or for a project
// install by an agent without a manifest reader.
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

// ConfigPluginMarketplaces returns the marketplaces of the databricks plugins
// the agent's own config records (Codex, Copilot; see
// agents.Agent.DatabricksPluginConfigured) that serve scope. Those agents
// install plugins for the user only, so their plugin serves a global install.
func ConfigPluginMarketplaces(ctx context.Context, a *agents.Agent, scope string) ([]string, error) {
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
// plugin that serves scope: its plugin manifest or, for Codex and Copilot, its
// config. Unlike PluginAlreadyInstalled, the CLI's install state does not count.
func AgentRecordsPlugin(ctx context.Context, a *agents.Agent, scope string) bool {
	if active, err := manifestPluginActive(ctx, a, scope); err == nil && active {
		return true
	}
	marketplaces, _ := ConfigPluginMarketplaces(ctx, a, scope)
	return len(marketplaces) > 0
}

func manifestPluginActive(ctx context.Context, a *agents.Agent, scope string) (bool, error) {
	installs, err := ManifestPluginInstalls(ctx, a, scope)
	return len(installs) > 0, err
}

// ManifestPluginInstalls returns the databricks plugin records in the agent's
// own manifest that cover scope.
func ManifestPluginInstalls(ctx context.Context, a *agents.Agent, scope string) ([]agents.PluginInstall, error) {
	if scope != ScopeProject {
		return a.DatabricksPluginInstallsIn(ctx, "")
	}
	cwd, err := os.Getwd()
	if err != nil {
		return nil, err
	}
	return a.DatabricksProjectPluginInstallsIn(ctx, cwd)
}

// ExcludePluginAgents splits off agents that have the plugin in scope, so the
// file-skills reconcile never drops duplicate skill files onto a plugin agent.
func ExcludePluginAgents(ctx context.Context, scope string, installed []*agents.Agent, state *InstallState) (fileAgents, manifestPlugins []*agents.Agent) {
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

// ExcludeUnrecordedPluginAgents splits off agents that have the plugin in scope
// and no managed raw skill files of ours, so updates write no skill files next
// to a plugin.
func ExcludeUnrecordedPluginAgents(ctx context.Context, scope string, fileAgents []*agents.Agent, state *InstallState, probe PluginProbe) (rest, kept []*agents.Agent, err error) {
	pluginInstalled := probe.PluginInstalled
	if pluginInstalled == nil {
		pluginInstalled = PluginAlreadyInstalled
	}
	hasRawSkillsFn := probe.HasManagedRawSkills
	if hasRawSkillsFn == nil {
		hasRawSkillsFn = HasManagedRawSkillsForAgent
	}
	rest = make([]*agents.Agent, 0, len(fileAgents))
	for _, a := range fileAgents {
		skillsOnly := state != nil && slices.Contains(state.SkillsOnlyAgents, a.Name)
		if a.Plugin != nil && !skillsOnly && pluginInstalled(ctx, a, scope) {
			hasRawSkills, err := hasRawSkillsFn(ctx, a, scope)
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
// own skills directory for scope (or linked into the global skills store from
// a legacy skills directory).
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
