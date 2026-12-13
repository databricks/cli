package autoupdater

import (
	"context"
	"slices"

	"github.com/databricks/cli/libs/aitools/agents"
	"github.com/databricks/cli/libs/aitools/installer"
	"github.com/databricks/cli/libs/aitools/installer/consent"
	"github.com/databricks/cli/libs/skills"
)

// InstallsFor reports whether a post-command Run after this invocation may
// install or update Databricks AI tools for agentName. It reads only local
// state and skips the remote gate lookup.
func (u *Updater) InstallsFor(ctx context.Context, exempt bool, agentName string) bool {
	if skills.AgentFeaturesDisabled(ctx) {
		return false
	}
	in := u.collectInputs(ctx, exempt)
	if checkEnvironment(in) != "" {
		return false
	}
	var err error
	in.State, err = consent.Load(ctx)
	if err != nil {
		return false
	}
	if existingInstallConsents(ctx, in) {
		in.State.Consented = true
	}
	if checkState(in).Action != actionNeedsGate {
		return false
	}
	if in.State.ID != "" && installer.InHoldout(in.State.ID) {
		return false
	}
	tools, err := u.planTools(quietContext(ctx), in.State, false)
	if err != nil {
		return false
	}
	if tools.existing != nil {
		return slices.ContainsFunc(agents.DetectInstalled(ctx), func(a *agents.Agent) bool {
			return a.Name == agentName
		})
	}
	if tools.first == nil {
		return false
	}
	return slices.ContainsFunc(tools.first.Agents(), func(a *agents.Agent) bool {
		return a.Name == agentName
	})
}
