package installer

import (
	"cmp"
	"context"
	"slices"

	"github.com/databricks/cli/libs/aitools/agents"
	"github.com/databricks/cli/libs/telemetry"
	"github.com/databricks/cli/libs/telemetry/protos"
)

// installOpts is the subset of install options telemetry records, kept narrow
// so every field that leaves the machine is visible here.
type installOpts struct {
	Scope        string
	Experimental bool
	Trigger      protos.AitoolsInstallTrigger
}

// logInstallEvent buffers an install event; cmd/root uploads it at exit.
// errCategory is the top-level command outcome (Unspecified on success or when
// the failure is reported per agent), and outcomes carries the per-agent results
// so a skipped-with-warning failure is still recorded even when the command
// exits 0.
func logInstallEvent(ctx context.Context, plan []AgentPlanItem, opts installOpts, errCategory protos.AitoolsErrorCategory, outcomes []AgentOutcome) {
	telemetry.Log(ctx, protos.DatabricksCliLog{
		AitoolsInstallEvent: &protos.AitoolsInstallEvent{
			Agents:        AgentsField(plan),
			Scope:         ScopeType(opts.Scope),
			Experimental:  opts.Experimental,
			ErrorCategory: errCategory,
			AgentResults:  AgentResultsField(outcomes),
			Trigger:       opts.Trigger,
		},
	})
}

// AgentResultsField returns the per-agent failure/skip categories, one entry per
// non-successful agent, sorted by agent enum for stable output. Successful
// agents produce no entry.
func AgentResultsField(outcomes []AgentOutcome) []protos.AitoolsAgentResult {
	var out []protos.AitoolsAgentResult
	for _, o := range outcomes {
		// Successful agents produce no entry; only failed/skipped outcomes carry a
		// category. Keying on status (rather than errorCategory == "") avoids a trap
		// where a future Unspecified category on a success would emit a bogus entry.
		if o.Status == OutcomeInstalled {
			continue
		}
		out = append(out, protos.AitoolsAgentResult{
			Agent:         agents.AgentType(o.Agent.Name),
			ErrorCategory: o.ErrorCategory,
		})
	}
	slices.SortFunc(out, func(a, b protos.AitoolsAgentResult) int {
		return cmp.Compare(a.Agent, b.Agent)
	})
	return out
}

// AgentsField returns the deduped agent enums from the plan, sorted so the
// same set of agents always produces the same array on the analytics side.
func AgentsField(plan []AgentPlanItem) []protos.AitoolsAgentType {
	targets := make([]*agents.Agent, 0, len(plan))
	for _, it := range plan {
		targets = append(targets, it.Agent)
	}
	return AgentTypes(targets)
}

// AgentTypes returns the deduped, sorted agent enums of targets.
func AgentTypes(targets []*agents.Agent) []protos.AitoolsAgentType {
	if len(targets) == 0 {
		return nil
	}
	out := make([]protos.AitoolsAgentType, 0, len(targets))
	seen := make(map[protos.AitoolsAgentType]struct{}, len(targets))
	for _, a := range targets {
		if a == nil {
			continue
		}
		t := agents.AgentType(a.Name)
		if _, ok := seen[t]; ok {
			continue
		}
		seen[t] = struct{}{}
		out = append(out, t)
	}
	slices.Sort(out)
	return out
}

// ScopeType maps a resolved install scope to its telemetry enum.
func ScopeType(scope string) protos.AitoolsInstallScope {
	switch scope {
	case ScopeGlobal:
		return protos.AitoolsInstallScopeGlobal
	case ScopeProject:
		return protos.AitoolsInstallScopeProject
	default:
		return protos.AitoolsInstallScopeUnspecified
	}
}
