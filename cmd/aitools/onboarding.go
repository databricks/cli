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

// NewOnboarding returns the cmd/aitools implementation of autoupdater.Onboarding
// used for first-run installations and the login consent question.
func NewOnboarding() autoupdater.Onboarding {
	return onboarding{}
}

type onboarding struct{}

func (onboarding) AskConsent(ctx context.Context, names []string, profile string) autoupdater.LoginAnswer {
	a := askConsent(ctx, names, profile)
	return autoupdater.LoginAnswer{
		Asked:    a.Asked,
		Answer:   a.Answer,
		Previous: a.Previous,
		Stored:   a.Stored,
		Signal:   a.Signal,
	}
}

func (onboarding) PlanFirstInstall(ctx context.Context, globalDir string, prior consent.State, unfinished, plugins bool) (autoupdater.FirstInstallPlan, error) {
	plan := buildPlan(ctx, agents.DetectInstalled(ctx), installer.ScopeGlobal, !plugins, false)
	if len(plan) == 0 {
		return autoupdater.FirstInstallPlan{
			Skip:    protos.AitoolsAutoInstallOutcomeSkippedNoAgents,
			SkipWhy: "no supported coding agent has a config directory",
		}, nil
	}
	var pluginAgents []string
	switch {
	case unfinished && plugins:
		plan = slices.DeleteFunc(plan, func(it agentPlanItem) bool {
			return it.delivery == deliveryPlugin && pluginAlreadyInstalledFn(ctx, it.agent, installer.ScopeGlobal)
		})
	case unfinished:
		pluginAgents = prior.PluginAgents
		plan = slices.DeleteFunc(plan, func(it agentPlanItem) bool {
			return slices.Contains(pluginAgents, it.agent.Name)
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
			if it.delivery == deliveryPlugin {
				pluginAgents = append(pluginAgents, it.agent.Name)
			}
		}
	}
	if !plugins && !slices.ContainsFunc(plan, func(it agentPlanItem) bool { return it.delivery == deliverySkills }) {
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
	plan         []agentPlanItem
	pluginAgents []string
	outcomes     []agentOutcome
}

func (f *firstInstallRun) newItems() []agentPlanItem {
	var items []agentPlanItem
	for _, it := range f.plan {
		if it.delivery == deliverySkills || (it.delivery == deliveryPlugin && !it.cliMissing) {
			items = append(items, it)
		}
	}
	return items
}

func (f *firstInstallRun) Agents() []*agents.Agent {
	items := f.newItems()
	out := make([]*agents.Agent, 0, len(items))
	for _, it := range items {
		out = append(out, it.agent)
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
	outcomes, err := executePlan(ctx, &installer.GitHubManifestSource{}, f.plan, opts, installInvocation{scope: installer.ScopeGlobal}, true, saveDigest)
	f.outcomes = outcomes
	topErr := topLevelFailure(err)
	logInstallEvent(ctx, f.plan, installOpts{Scope: opts.Scope, Trigger: protos.AitoolsInstallTriggerAutoFirstRun}, classifyInstallError(topErr), outcomes)
	if err != nil && topErr == nil {
		err = withCategory(err, firstFailureCategory(outcomes))
	}
	var names []string
	for _, o := range outcomes {
		if o.status == outcomeInstalled {
			names = append(names, o.agent.DisplayName)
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

func reportAfterYes(ctx context.Context, globalDir string, items []agentPlanItem, outcomes []agentOutcome, finished bool) bool {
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
		r := row{name: it.agent.DisplayName, detail: "not installed"}
		for _, o := range outcomes {
			if o.agent != it.agent || o.delivery != it.delivery {
				continue
			}
			r.ok = o.status == outcomeInstalled
			if r.ok {
				r.detail = installedDetail(state, it)
			} else {
				log.Debugf(ctx, "auto-install: %s: %s: %s", it.agent.Name, o.status, o.message)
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

func installedDetail(state *installer.InstallState, it agentPlanItem) string {
	if it.delivery == deliveryPlugin {
		version := ""
		if state != nil {
			version = state.Plugins[it.agent.Name].Version
		}
		return "databricks plugin " + versionToken(version)
	}
	n := 0
	if state != nil {
		n = len(state.Skills)
	}
	return fmt.Sprintf("%d %s", n, plural(n, "skill"))
}
