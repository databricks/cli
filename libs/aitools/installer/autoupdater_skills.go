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

// updateGlobalSkills updates the skill files of the installed global tools of
// plan as `databricks aitools update --scope=global` does, keeping
// user-modified skills and refusing downgrades: a refused update keeps the
// installed tools. It runs no agent CLI, so it fits the install timeout (see
// updateGlobal). The caller holds the run lock.
func (u *autoUpdater) updateGlobalSkills(ctx context.Context, plan GlobalPlan) (autoResult, error) {
	_, err := Updater{
		Scopes:       []string{ScopeGlobal},
		SkillsOnly:   true,
		KeepModified: true,
		NoDowngrade:  true,
		Deps:         u.deps,
	}.update(ctx, true)
	// A refusal of the raw skills changed nothing: it is reported as kept.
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

// changedAgents names the agents whose skill files an update changed: those
// with skills when a skill version changed. An agent recorded with a plugin is
// not named: it gets no skill files, and updatePlugins names the ones whose
// plugin it updated. The release is not compared: it advances even when every
// outdated skill was kept.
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
// debug level, so auto-install shows only its notice and its failures appear
// only in the debug log.
func quietContext(ctx context.Context) context.Context {
	ctx = cmdio.InContext(ctx, cmdio.NewIO(ctx, flags.OutputText, nil, io.Discard, io.Discard, "", ""))
	return log.NewContext(ctx, slog.New(handler.DebugOnlyHandler{Handler: log.GetLogger(ctx).Handler()}))
}
