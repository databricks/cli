package installer

import (
	"context"
	"io"
	"log/slog"
	"maps"

	"github.com/databricks/cli/libs/aitools/agents"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/log/handler"
	"github.com/databricks/cli/libs/skills"
	"github.com/databricks/cli/libs/telemetry/protos"
)

// updateGlobalSkills updates the global file-based skills installation directly
// through UpdateSkills, keeping user-modified skills, refusing
// downgrades, and running no agent CLI so the run fits installTimeout.
func (u *AutoUpdater) updateGlobalSkills(ctx context.Context, globalDir string, before *InstallState) (autoResult, error) {
	ctx = skills.WithLatestReleaseMemo(ctx)
	if before == nil || len(before.Skills) > 0 {
		installed := agents.DetectInstalled(ctx)
		fileAgents, manifestPlugins := ExcludePluginAgents(ctx, ScopeGlobal, installed, before)
		fileAgents, keptPlugins, err := ExcludeUnrecordedPluginAgents(ctx, ScopeGlobal, fileAgents, before, u.deps.pluginProbe())
		if err != nil {
			return autoResult{}, err
		}
		if before == nil || len(manifestPlugins)+len(keptPlugins) == 0 || len(fileAgents) > 0 {
			opts := UpdateOptions{
				Scope:        ScopeGlobal,
				KeepModified: true,
				NoDowngrade:  true,
			}
			if _, err := u.deps.UpdateSkills(ctx, &GitHubManifestSource{}, fileAgents, opts); err != nil {
				return autoResult{}, err
			}
		}
	}
	after, err := LoadState(globalDir)
	if err != nil {
		return autoResult{}, err
	}
	result := autoResult{outcome: protos.AitoolsAutoInstallOutcomeUpToDate, updated: true}
	if after != nil {
		result.agents = changedAgents(ctx, before, after)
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
