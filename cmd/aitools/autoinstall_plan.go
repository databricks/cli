package aitools

import (
	"context"
	"runtime"
	"slices"

	"github.com/databricks/cli/libs/aitools/agents"
	"github.com/databricks/cli/libs/aitools/autoinstall"
	"github.com/databricks/cli/libs/aitools/installer"
	"github.com/databricks/cli/libs/telemetry/protos"
)

// agentCLIsStoppable reports whether stopping an agent CLI stops its
// descendants too. On Windows it stops only the CLI (see
// process.WithProcessGroup): a descendant left running when the timeout of
// an agent command or a signal stopped the CLI could still be installing
// after the run released the lock. So auto-install there runs no agent CLI,
// even after a yes at login: its first install is the one without plugins.
var agentCLIsStoppable = runtime.GOOS != "windows"

// toolsPlan is what an auto-install attempt does: update the existing global
// installation, install for the agents in plan, or leave the tools alone.
type toolsPlan struct {
	globalDir string
	existing  *installer.InstallState
	plan      []agentPlanItem
	// pluginAgents names the agents that the install after a yes at login
	// gives their plugin, or that a later run finishing it leaves for their
	// plugin (see autoinstall.State.PluginAgents).
	pluginAgents []string
	// skip, when set, is the outcome of a plan that changes nothing, and
	// skipWhy says why.
	skip    protos.AitoolsAutoInstallOutcome
	skipWhy string
}

// fresh reports whether the plan is a first install.
func (t toolsPlan) fresh() bool {
	return t.skip == "" && t.existing == nil && len(t.plan) > 0
}

// installingNotice is the line installAfterCommand prints when the install
// takes a while, and the progress line of the install after a yes at login.
func (t toolsPlan) installingNotice() string {
	if t.existing != nil {
		return "Updating Databricks AI tools for your coding agents..."
	}
	return "Installing Databricks AI tools for " + joinWithAnd(t.newAgents()) + "..."
}

// newAgents names the agents a fresh install gives tools to: skills, or a
// plugin whose CLI is on PATH. An agent that keeps the plugin it has gets
// nothing. It is empty unless the plan is a first install (see fresh).
func (t toolsPlan) newAgents() []string {
	var names []string
	for _, it := range t.newItems() {
		names = append(names, it.agent.DisplayName)
	}
	return names
}

// newItems is the plan of the agents newAgents names, in the same order.
func (t toolsPlan) newItems() []agentPlanItem {
	if !t.fresh() {
		return nil
	}
	var items []agentPlanItem
	for _, it := range t.plan {
		if it.delivery == deliverySkills || (it.delivery == deliveryPlugin && !it.cliMissing) {
			items = append(items, it)
		}
	}
	return items
}

// planTools plans a first install for the agents whose config directory
// exists, or the update of an existing global installation.
//
// With plugins, the first install is what `databricks aitools install
// --scope=global` runs without prompts: an agent that has a plugin gets it
// through its own CLI. That is the install after a yes at login, which has no
// time limit, except on Windows (see agentCLIsStoppable). Without plugins it
// is what `databricks aitools install --scope=global --skills-only` runs,
// except that it does not record the choice of skill files over the plugin:
// an agent that has the plugin keeps it and gets no skill files next to it,
// and every other agent gets skill files. A later `databricks aitools
// install` or `databricks aitools update` still moves the agent to the plugin
// and removes the skill files.
//
// An existing global installation is updated as `databricks aitools update
// --scope=global` does instead, which keeps its downgrade guard, also keeps an
// installed release newer than a pinned one, keeps the skills whose files the
// user modified at their version, does not migrate skills to plugins and does
// not update the recorded plugins (see updateTools).
// A first install of auto-install that did not finish is planned again as a
// first install, even when it saved install state, as long as nothing else
// rewrote that state since (see autoinstall.State.InstallStateDigest): update
// reinstalls only the skills whose version changed, so it would never give the
// skills to an agent that did not get them. A later run finishes it without
// plugins, as every run but the one after a yes does. When it was the install after a yes, the
// agents that install planned to give their plugin are left out (see
// autoinstall.State.PluginAgents): they keep that choice, and get no skill
// files in place of the plugin. Planning reads only local state; prior is the
// auto-install state.
func planTools(ctx context.Context, prior autoinstall.State, plugins bool) (toolsPlan, error) {
	globalDir, err := installer.GlobalSkillsDir(ctx)
	if err != nil {
		return toolsPlan{}, err
	}
	existing, err := installer.LoadState(globalDir)
	if err != nil {
		return toolsPlan{}, err
	}
	// What an unfinished first install of auto-install left is its own: skills
	// without install state, or install state nothing else rewrote since.
	unfinished, err := isUnfinishedFirstInstall(prior, existing)
	if err != nil {
		return toolsPlan{}, err
	}
	if !agentCLIsStoppable {
		plugins = false
	}
	if existing != nil && !unfinished {
		return toolsPlan{globalDir: globalDir, existing: existing}, nil
	}
	// Skills without install state have no checksums to tell the user's edits
	// from ours, and an install would replace them.
	if !unfinished && installer.HasUntrackedSkills(ctx, installer.ScopeGlobal) {
		return toolsPlan{skip: protos.AitoolsAutoInstallOutcomeKept, skipWhy: "skills without install state are on disk"}, nil
	}
	plan := buildPlan(ctx, agents.DetectInstalled(ctx), installer.ScopeGlobal, !plugins, false)
	if len(plan) == 0 {
		return toolsPlan{skip: protos.AitoolsAutoInstallOutcomeSkippedNoAgents, skipWhy: "no supported coding agent has a config directory"}, nil
	}
	var pluginAgents []string
	switch {
	case unfinished && plugins:
		// An agent that got its plugin before the install stopped has its
		// tools: installing the plugin again would rerun its CLI and announce
		// the agent on every version until the install finishes.
		plan = slices.DeleteFunc(plan, func(it agentPlanItem) bool {
			return it.delivery == deliveryPlugin && pluginAlreadyInstalledFn(ctx, it.agent, installer.ScopeGlobal)
		})
	case unfinished:
		// The agents the install after a yes planned to give their plugin
		// are left for a later `databricks aitools install`: this run runs no
		// agent CLI, and skill files would replace the plugin they were to
		// get. An agent set up since gets skill files, as from any install
		// without plugins.
		pluginAgents = prior.PluginAgents
		plan = slices.DeleteFunc(plan, func(it agentPlanItem) bool {
			return slices.Contains(pluginAgents, it.agent.Name)
		})
	}
	if unfinished && len(plan) == 0 {
		return toolsPlan{skip: protos.AitoolsAutoInstallOutcomeUpToDate, skipWhy: "every agent got its tools before the install stopped, or is left for its plugin"}, nil
	}
	if plugins {
		for _, it := range plan {
			if it.delivery == deliveryPlugin {
				pluginAgents = append(pluginAgents, it.agent.Name)
			}
		}
	}
	// Without plugins an agent that has the plugin is skipped, so a plan with
	// no skills agent changes nothing.
	if !plugins && !slices.ContainsFunc(plan, func(it agentPlanItem) bool { return it.delivery == deliverySkills }) {
		return toolsPlan{skip: protos.AitoolsAutoInstallOutcomeUpToDate, skipWhy: "every agent already has the databricks plugin"}, nil
	}
	return toolsPlan{globalDir: globalDir, plan: plan, pluginAgents: pluginAgents}, nil
}
