package installer

import (
	"context"
	"os"

	"github.com/databricks/cli/libs/aitools/agents"
)

// ManifestPluginVersion returns the version that the agent's own plugin
// manifest records for the install rec names in scope (same marketplace and
// native scope, see manifestPluginInstalls and installer.RecordedMarketplace),
// and whether the manifest has that install. For the project scope, the
// install must be recorded for the project in the current directory, where the
// project state lives: in a nested project, the enclosing project's install
// applies too, but it is not the one rec names. The agent loads this version: the marketplace decides it,
// not the skills release the CLI recorded. Only for agents with a manifest
// reader (see agents.Agent.HasPluginManifestReader).
func ManifestPluginVersion(ctx context.Context, a *agents.Agent, scope string, rec PluginRecord) (version string, found bool, err error) {
	installs, err := ManifestPluginInstalls(ctx, a, scope)
	if err != nil {
		return "", false, err
	}
	// The project state is in the current directory (see
	// installer.ProjectSkillsDir), so that is the project rec names.
	cwd, err := os.Getwd()
	if err != nil {
		return "", false, err
	}
	marketplace := RecordedMarketplace(a, rec)
	for _, install := range installs {
		if install.Marketplace != marketplace || install.Scope != rec.Scope {
			continue
		}
		if scope != ScopeProject || install.IsForProject(cwd) {
			return install.Version, true, nil
		}
	}
	return "", false, nil
}

// NotInAgentText is shown for a plugin the CLI's state records but the agent's
// own manifest no longer has (e.g. removed with the agent's own CLI).
func NotInAgentText(a *agents.Agent) string {
	return "not installed in " + a.DisplayName
}

// AgentDisplayName returns the agent's display name, falling back to its
// registry name when it isn't a known agent.
func AgentDisplayName(name string) string {
	if agent := agents.ByName(name); agent != nil {
		return agent.DisplayName
	}
	return name
}
