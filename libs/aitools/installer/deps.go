package installer

import (
	"context"

	"github.com/databricks/cli/libs/aitools/agents"
)

// Deps are the operations of an install or update that act on the machine:
// they write skill files and install state, run the agents' own CLIs, read the
// agents' plugin records, and fetch releases. Functions in this package treat
// a nil operation as the real one, so the zero Deps acts on the machine; tests
// set only the operations they replace. Callers outside this package that
// invoke Deps fields directly must populate them.
type Deps struct {
	InstallSkills       func(ctx context.Context, src ManifestSource, targetAgents []*agents.Agent, opts InstallOptions) error
	InstallPlugin       func(ctx context.Context, agent *agents.Agent, nativeScope, ref string) (PluginRecord, error)
	RecordPlugins       func(ctx context.Context, cliScope string, records map[string]PluginRecord, ref string) error
	CleanupLegacy       func(ctx context.Context, agent *agents.Agent, scope string) error
	PluginInstalled     func(ctx context.Context, a *agents.Agent, scope string) bool
	HasManagedRawSkills func(ctx context.Context, agent *agents.Agent, scope string) (bool, error)
	UpdateSkills        func(ctx context.Context, src ManifestSource, targetAgents []*agents.Agent, opts UpdateOptions) (*UpdateResult, error)
	UpdatePlugins       func(ctx context.Context, scope, ref string) ([]PluginUpdate, error)
	// UpdatePlugin updates one agent's plugin for the auto-updater. Its agent
	// CLIs catch no signal: the caller stops them by canceling ctx.
	UpdatePlugin   func(ctx context.Context, agent *agents.Agent, rec PluginRecord) (refreshErr, err error)
	ResolveRelease func(ctx context.Context, scopes ...string) (Release, error)
}

// withDefaults returns d with each nil operation replaced by the real one.
// Every function that takes Deps calls it where it starts, so no caller can
// leave an operation nil.
func (d Deps) withDefaults() Deps {
	if d.InstallSkills == nil {
		d.InstallSkills = InstallSkillsForAgents
	}
	if d.InstallPlugin == nil {
		d.InstallPlugin = InstallPluginForAgent
	}
	if d.RecordPlugins == nil {
		d.RecordPlugins = RecordPluginInstalls
	}
	if d.CleanupLegacy == nil {
		d.CleanupLegacy = RemoveLegacyRawSkills
	}
	if d.PluginInstalled == nil {
		d.PluginInstalled = PluginAlreadyInstalled
	}
	if d.HasManagedRawSkills == nil {
		d.HasManagedRawSkills = HasManagedRawSkillsForAgent
	}
	if d.UpdateSkills == nil {
		d.UpdateSkills = UpdateSkills
	}
	if d.UpdatePlugins == nil {
		d.UpdatePlugins = UpdateInstalledPlugins
	}
	if d.UpdatePlugin == nil {
		d.UpdatePlugin = autoUpdatePlugin
	}
	if d.ResolveRelease == nil {
		d.ResolveRelease = ResolveInstalledRelease
	}
	return d
}
