package installer

import (
	"github.com/databricks/cli/libs/aitools/agents"
)

// Agent-native plugin scopes. These are distinct from installer.ScopeGlobal /
// installer.ScopeProject, which name the on-disk skills directories; these name
// the scope token an agent's plugin CLI understands.
const (
	AgentScopeUser    = "user"
	AgentScopeProject = "project"
)

// MapAgentScope maps the CLI scope (global/project) to an agent's own plugin
// scope. CLI global maps to the agent's user scope. CLI project maps to the
// agent's project scope only when its plugin supports it (Claude today); other
// agents are skipped with a reason rather than silently falling back to user
// scope (the Copilot and Codex plugins are user-scope only).
func MapAgentScope(a *agents.Agent, cliScope string) (scope string, ok bool, reason string) {
	if cliScope == ScopeProject {
		if a.SupportsProjectPlugin {
			return AgentScopeProject, true, ""
		}
		return "", false, "the plugin is user-only; project-scoped plugins are not supported"
	}
	return AgentScopeUser, true, ""
}
