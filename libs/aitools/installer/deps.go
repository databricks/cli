package installer

import (
	"context"

	"github.com/databricks/cli/libs/aitools/agents"
)

// Deps are the operations of an install or update that act on the machine:
// they write skill files and install state, run the agents' own CLIs, read the
// agents' plugin records, and fetch releases. Every operation must be set, to
// the real one or to the one a test replaces it with.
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
