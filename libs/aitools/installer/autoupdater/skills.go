package autoupdater

import (
	"context"
	"io"
	"log/slog"
	"maps"

	"github.com/databricks/cli/libs/aitools/agents"
	"github.com/databricks/cli/libs/aitools/installer"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/log/handler"
	"github.com/databricks/cli/libs/skills"
	"github.com/databricks/cli/libs/telemetry/protos"
)

// updateGlobalSkills updates the global file-based skills installation directly
// through installer.UpdateSkills, keeping user-modified skills, refusing
// downgrades, and running no agent CLI so the run fits installTimeout.
func (u *Updater) updateGlobalSkills(ctx context.Context, globalDir string, before *installer.InstallState) (installResult, error) {
	ctx = skills.WithLatestReleaseMemo(ctx)
	if before == nil || len(before.Skills) > 0 {
		installed := agents.DetectInstalled(ctx)
		fileAgents, manifestPlugins := installer.ExcludePluginAgents(ctx, installer.ScopeGlobal, installed, before)
		fileAgents, keptPlugins, err := installer.ExcludeUnrecordedPluginAgents(ctx, installer.ScopeGlobal, fileAgents, before, u.pluginProbe)
		if err != nil {
			return installResult{}, err
		}
		if before == nil || len(manifestPlugins)+len(keptPlugins) == 0 || len(fileAgents) > 0 {
			opts := installer.UpdateOptions{
				Scope:        installer.ScopeGlobal,
				KeepModified: true,
				NoDowngrade:  true,
			}
			if _, err := u.updateSkills(ctx, &installer.GitHubManifestSource{}, fileAgents, opts); err != nil {
				return installResult{}, err
			}
		}
	}
	after, err := installer.LoadState(globalDir)
	if err != nil {
		return installResult{}, err
	}
	result := installResult{outcome: protos.AitoolsAutoInstallOutcomeUpToDate, updated: true}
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
func changedAgents(ctx context.Context, before, after *installer.InstallState) []string {
	if maps.Equal(before.Skills, after.Skills) {
		return nil
	}
	var names []string
	for _, a := range agents.Registry {
		if _, isPlugin := after.Plugins[a.Name]; isPlugin {
			continue
		}
		if installer.AgentHasSkills(ctx, a, installer.ScopeGlobal) {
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
