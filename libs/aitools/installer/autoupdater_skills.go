package installer

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"maps"

	"github.com/databricks/cli/libs/aitools/agents"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/log/handler"
	"github.com/databricks/cli/libs/telemetry/protos"
)

// updateGlobal updates the skill files of the installed global tools of plan,
// keeping user-modified skills and refusing downgrades: a refused update keeps
// the installed tools. It runs no agent CLI, so the run fits the install
// timeout. The caller holds the run lock.
func (u *AutoUpdater) updateGlobal(ctx context.Context, plan GlobalPlan) (autoResult, error) {
	_, err := Updater{
		Scopes:       []string{ScopeGlobal},
		SkillsOnly:   true,
		KeepModified: true,
		NoDowngrade:  true,
		Source:       &GitHubManifestSource{},
		Deps:         u.deps,
	}.update(ctx, true)
	if _, refused := errors.AsType[*RefusedError](err); refused {
		log.Debugf(ctx, "auto-install: kept the installed tools: %v", err)
		return autoResult{outcome: protos.AitoolsAutoInstallOutcomeKept}, nil
	}
	if err != nil {
		return autoResult{}, err
	}
	after, err := LoadState(plan.Dir)
	if err != nil {
		return autoResult{}, err
	}
	result := autoResult{outcome: protos.AitoolsAutoInstallOutcomeUpToDate, updated: true}
	if after != nil {
		result.agents = changedAgents(ctx, plan.Installed, after)
	}
	if len(result.agents) > 0 {
		result.outcome = protos.AitoolsAutoInstallOutcomeInstalled
	}
	return result, nil
}

// changedAgents names the agents an update changed: those with global file
// skills when a skill version changed. Agents recorded with a plugin are
// omitted because automatic updates never run agent CLIs.
func changedAgents(ctx context.Context, before, after *InstallState) []string {
	if maps.Equal(before.Skills, after.Skills) {
		return nil
	}
	var names []string
	for _, a := range agents.Registry {
		if _, isPlugin := after.Plugins[a.Name]; isPlugin {
			continue
		}
		if AgentHasSkills(ctx, a, ScopeGlobal) {
			names = append(names, a.DisplayName)
		}
	}
	return names
}

// quietContext discards what the installer prints and logs its warnings at
// debug level, so automatic updates show only their notice and failures appear
// only in the debug log.
func quietContext(ctx context.Context) context.Context {
	ctx = cmdio.InContext(ctx, cmdio.NewIO(ctx, flags.OutputText, nil, io.Discard, io.Discard, "", ""))
	return log.NewContext(ctx, slog.New(handler.DebugOnlyHandler{Handler: log.GetLogger(ctx).Handler()}))
}
