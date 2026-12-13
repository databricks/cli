package installer

import (
	"context"

	"github.com/databricks/cli/libs/aitools/agents"
)

// Deps are the operations of an install or update that act on the machine:
// they write skill files, run the agents' own CLIs, read the agents' plugin
// records, and fetch releases. Tests replace them; DefaultDeps returns the
// real ones. Every field must be set.
type Deps struct {
	InstallSkills       func(ctx context.Context, src ManifestSource, targetAgents []*agents.Agent, opts InstallOptions) error
	InstallPlugin       func(ctx context.Context, agent *agents.Agent, nativeScope, ref string) (PluginRecord, error)
	RecordPlugins       func(ctx context.Context, cliScope string, records map[string]PluginRecord, ref string) error
	CleanupLegacy       func(ctx context.Context, agent *agents.Agent, scope string) error
	PluginInstalled     func(ctx context.Context, a *agents.Agent, scope string) bool
	HasManagedRawSkills func(ctx context.Context, agent *agents.Agent, scope string) (bool, error)
	UpdateSkills        func(ctx context.Context, src ManifestSource, targetAgents []*agents.Agent, opts UpdateOptions) (*UpdateResult, error)
	UpdatePlugins       func(ctx context.Context, scope, ref string) ([]PluginUpdate, error)
	ResolveRelease      func(ctx context.Context, scopes ...string) (Release, error)
}

// DefaultDeps returns the operations that act on the machine.
func DefaultDeps() Deps {
	return Deps{
		InstallSkills:       InstallSkillsForAgents,
		InstallPlugin:       InstallPluginForAgent,
		RecordPlugins:       RecordPluginInstalls,
		CleanupLegacy:       RemoveLegacyRawSkills,
		PluginInstalled:     PluginAlreadyInstalled,
		HasManagedRawSkills: HasManagedRawSkillsForAgent,
		UpdateSkills:        UpdateSkills,
		UpdatePlugins:       UpdateInstalledPlugins,
		ResolveRelease:      ResolveInstalledRelease,
	}
}

// pluginProbe returns the plugin checks of d.
func (d Deps) pluginProbe() PluginProbe {
	return PluginProbe{PluginInstalled: d.PluginInstalled, HasManagedRawSkills: d.HasManagedRawSkills}
}
