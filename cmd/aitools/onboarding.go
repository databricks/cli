package aitools

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/databricks/cli/libs/aitools/agents"
	"github.com/databricks/cli/libs/aitools/installer"
	"github.com/databricks/cli/libs/aitools/installer/autoupdater"
	"github.com/databricks/cli/libs/aitools/installer/consent"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/telemetry/protos"
)

// NewOnboarding returns the cmd/aitools implementation of autoupdater.Onboarding,
// the first-install planning of a repair.
func NewOnboarding() autoupdater.Onboarding {
	return onboarding{}
}

type onboarding struct{}

func (onboarding) PlanFirstInstall(ctx context.Context, globalDir string, prior consent.State, unfinished, plugins bool) (autoupdater.FirstInstallPlan, error) {
	plan := installer.BuildPlan(ctx, installDeps(), agents.DetectInstalled(ctx), installer.ScopeGlobal, !plugins, false)
	if len(plan) == 0 {
		return autoupdater.FirstInstallPlan{
			Skip:    protos.AitoolsAutoInstallOutcomeSkippedNoAgents,
			SkipWhy: "no supported coding agent has a config directory",
		}, nil
	}
	var pluginAgents []string
	switch {
	case unfinished && plugins:
		plan = slices.DeleteFunc(plan, func(it installer.AgentPlanItem) bool {
			return it.Delivery == installer.DeliveryPlugin && pluginAlreadyInstalledFn(ctx, it.Agent, installer.ScopeGlobal)
		})
	case unfinished:
		pluginAgents = prior.PluginAgents
		plan = slices.DeleteFunc(plan, func(it installer.AgentPlanItem) bool {
			return slices.Contains(pluginAgents, it.Agent.Name)
		})
	}
	if unfinished && len(plan) == 0 {
		return autoupdater.FirstInstallPlan{
			Skip:    protos.AitoolsAutoInstallOutcomeUpToDate,
			SkipWhy: "every agent got its tools before the install stopped, or is left for its plugin",
		}, nil
	}
	if plugins {
		for _, it := range plan {
			if it.Delivery == installer.DeliveryPlugin {
				pluginAgents = append(pluginAgents, it.Agent.Name)
			}
		}
	}
	if !plugins && !slices.ContainsFunc(plan, func(it installer.AgentPlanItem) bool { return it.Delivery == installer.DeliverySkills }) {
		return autoupdater.FirstInstallPlan{
			Skip:    protos.AitoolsAutoInstallOutcomeUpToDate,
			SkipWhy: "every agent already has the databricks plugin",
		}, nil
	}
	return autoupdater.FirstInstallPlan{
		Run: &firstInstallRun{
			globalDir:    globalDir,
			plan:         plan,
			pluginAgents: pluginAgents,
		},
	}, nil
}

type firstInstallRun struct {
	globalDir    string
	plan         []installer.AgentPlanItem
	pluginAgents []string
	outcomes     []installer.AgentOutcome
}

func (f *firstInstallRun) newItems() []installer.AgentPlanItem {
	var items []installer.AgentPlanItem
	for _, it := range f.plan {
		if it.Delivery == installer.DeliverySkills || (it.Delivery == installer.DeliveryPlugin && !it.CliMissing) {
			items = append(items, it)
		}
	}
	return items
}

func (f *firstInstallRun) Agents() []*agents.Agent {
	items := f.newItems()
	out := make([]*agents.Agent, 0, len(items))
	for _, it := range items {
		out = append(out, it.Agent)
	}
	return out
}

func (f *firstInstallRun) PluginAgents() []string {
	return f.pluginAgents
}

func (f *firstInstallRun) Install(ctx context.Context, saveDigest func()) ([]string, bool, error) {
	opts := installer.InstallOptions{
		Scope:                installer.ScopeGlobal,
		KeepHandPlacedSkills: true,
		KeepModified:         true,
		AfterSave:            saveDigest,
	}
	outcomes, err := installer.ExecutePlan(ctx, installDeps(), &installer.GitHubManifestSource{}, f.plan, opts, installer.InstallInvocation{Scope: installer.ScopeGlobal}, true, saveDigest)
	f.outcomes = outcomes
	topErr := topLevelFailure(err)
	installer.LogInstallEvent(ctx, f.plan, installer.InstallOpts{Scope: opts.Scope, Trigger: protos.AitoolsInstallTriggerAutoFirstRun}, installer.ClassifyInstallError(topErr), outcomes)
	if err != nil && topErr == nil {
		err = withCategory(err, firstFailureCategory(outcomes))
	}
	var names []string
	for _, o := range outcomes {
		if o.Status == installer.OutcomeInstalled {
			names = append(names, o.Agent.DisplayName)
		}
	}
	if _, refused := errors.AsType[*installer.RefusedError](err); refused && len(names) > 0 {
		log.Debugf(ctx, "auto-install: kept the skills: %v", err)
		return names, true, nil
	}
	return names, false, err
}

func (f *firstInstallRun) ReportAfterYes(ctx context.Context, installErr error) (reported, anyInstalled bool) {
	if len(f.outcomes) == 0 {
		return false, false
	}
	return true, reportAfterYes(ctx, f.globalDir, f.newItems(), f.outcomes, topLevelFailure(installErr) == nil)
}

func reportAfterYes(ctx context.Context, globalDir string, items []installer.AgentPlanItem, outcomes []installer.AgentOutcome, finished bool) bool {
	state, err := installer.LoadState(globalDir)
	if err != nil {
		log.Debugf(ctx, "auto-install: could not read the install state: %v", err)
		finished = false
	}
	type row struct {
		name, detail string
		ok           bool
	}
	var rows []row
	width := 0
	installed, failed := false, false
	for _, it := range items {
		r := row{name: it.Agent.DisplayName, detail: "not installed"}
		for _, o := range outcomes {
			if o.Agent != it.Agent || o.Delivery != it.Delivery {
				continue
			}
			r.ok = o.Status == installer.OutcomeInstalled
			if r.ok {
				r.detail = installedDetail(state, it)
			} else {
				log.Debugf(ctx, "auto-install: %s: %s: %s", it.Agent.Name, o.Status, o.Message)
			}
		}
		installed = installed || r.ok
		failed = failed || !r.ok
		width = max(width, len(r.name))
		rows = append(rows, r)
	}
	for _, r := range rows {
		mark := cmdio.Green(ctx, "✓")
		if !r.ok {
			mark = cmdio.Red(ctx, "✗")
		}
		cmdio.LogString(ctx, fmt.Sprintf("  %s %-*s  %s", mark, width, r.name, r.detail))
	}
	switch {
	case installed && (failed || !finished):
		cmdio.LogString(ctx, "  To finish the install, run: databricks aitools install")
	case installed:
		cmdio.LogString(ctx, "  Remove anytime: databricks aitools uninstall")
	}
	return installed
}

func installedDetail(state *installer.InstallState, it installer.AgentPlanItem) string {
	if it.Delivery == installer.DeliveryPlugin {
		version := ""
		if state != nil {
			version = state.Plugins[it.Agent.Name].Version
		}
		return "databricks plugin " + installer.VersionToken(version)
	}
	n := 0
	if state != nil {
		n = len(state.Skills)
	}
	return fmt.Sprintf("%d %s", n, plural(n, "skill"))
}
