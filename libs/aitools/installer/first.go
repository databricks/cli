package installer

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"sync/atomic"

	"github.com/databricks/cli/libs/aitools/agents"
	"github.com/databricks/cli/libs/aitools/installer/consent"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/telemetry/protos"
)

// A first install of the global tools can stop partway. It records that in
// consent.State (Installing, PluginAgents, InstallStateDigest), so the
// auto-updater can tell such an install from one that anything else wrote, and
// finish it. Installer.Run records every global install on a machine without a
// global installation this way.

// GlobalPlan is what a run does with the global installation: update it, or
// make its first install, or finish one that stopped partway.
type GlobalPlan struct {
	Dir string
	// Installed is the installation to update; nil for a first install.
	Installed *InstallState
	// Plan is the first install, or what is left of one that stopped
	// partway. It is empty when Installed or Skip is set.
	Plan []AgentPlanItem
	// Skip is the outcome of a run that has nothing to install, and SkipWhy
	// says why.
	Skip    protos.AitoolsAutoInstallOutcome
	SkipWhy string
}

// PlanGlobal plans what a run does with the global installation. A first
// install gives the detected agents their tools: the plugin when plugins is
// set and the agent's CLI is on PATH, skill files otherwise. A run that
// finishes a first install leaves out the agents it gave their tools, and,
// without plugins, those it planned a plugin for. prior is the stored state.
func PlanGlobal(ctx context.Context, deps Deps, prior consent.State, plugins bool) (GlobalPlan, error) {
	global, err := findGlobalTools(ctx, prior)
	if err != nil {
		return GlobalPlan{}, err
	}
	p := GlobalPlan{Dir: global.Dir}
	if global.Installed != nil {
		p.Installed = global.Installed
		return p, nil
	}
	if global.Untracked {
		p.Skip, p.SkipWhy = protos.AitoolsAutoInstallOutcomeKept, "skills without install state are on disk"
		return p, nil
	}
	plan := BuildPlan(ctx, deps, agents.DetectInstalled(ctx), ScopeGlobal, !plugins, false)
	if len(plan) == 0 {
		p.Skip, p.SkipWhy = protos.AitoolsAutoInstallOutcomeSkippedNoAgents, "no supported coding agent has a config directory"
		return p, nil
	}
	switch {
	case global.Unfinished && plugins:
		plan = slices.DeleteFunc(plan, func(it AgentPlanItem) bool {
			return it.Delivery == DeliveryPlugin && deps.PluginInstalled(ctx, it.Agent, ScopeGlobal)
		})
	case global.Unfinished:
		plan = slices.DeleteFunc(plan, func(it AgentPlanItem) bool {
			return slices.Contains(prior.PluginAgents, it.Agent.Name)
		})
	}
	if global.Unfinished && len(plan) == 0 {
		p.Skip, p.SkipWhy = protos.AitoolsAutoInstallOutcomeUpToDate, "every agent got its tools before the install stopped, or is left for its plugin"
		return p, nil
	}
	if !plugins && !slices.ContainsFunc(plan, func(it AgentPlanItem) bool { return it.Delivery == DeliverySkills }) {
		p.Skip, p.SkipWhy = protos.AitoolsAutoInstallOutcomeUpToDate, "every agent already has the databricks plugin"
		return p, nil
	}
	p.Plan = plan
	return p, nil
}

// NewAgents returns the agents that the first install of p gives their
// tools: skill files, or a plugin installed with the agent's CLI.
func (p GlobalPlan) NewAgents() []*agents.Agent {
	var out []*agents.Agent
	for _, it := range p.Plan {
		if it.Delivery == DeliverySkills || (it.Delivery == DeliveryPlugin && !it.CliMissing) {
			out = append(out, it.Agent)
		}
	}
	return out
}

// FirstInstaller returns the Installer of the first install of p. It prints
// nothing and keeps the skills that the user placed or edited. The caller
// sets Occasion.
func (p GlobalPlan) FirstInstaller(deps Deps) Installer {
	return Installer{
		Plan: p.Plan,
		Options: InstallOptions{
			Scope:                ScopeGlobal,
			KeepHandPlacedSkills: true,
			KeepModified:         true,
		},
		Rerun:   InstallInvocation{Scope: ScopeGlobal},
		Trigger: protos.AitoolsInstallTriggerAutoFirstRun,
		Quiet:   true,
		Source:  &GitHubManifestSource{},
		Deps:    deps,
	}
}

// firstInstall is the record of a global install on a machine without a
// global installation, or one that finishes a first install.
type firstInstall struct {
	dir string
	// wasInstalling is set when an earlier first install had not finished.
	wasInstalling bool
}

// startFirstInstall records the global install of plan as in progress when
// the machine has no global installation, with the agents it gives their
// plugin. It returns nil when the machine has one, or when the state cannot
// be read or written: the install then runs unrecorded.
func startFirstInstall(ctx context.Context, plan []AgentPlanItem) *firstInstall {
	prior, err := consent.Load(ctx)
	if err != nil {
		log.Debugf(ctx, "auto-install: not recording the install: %v", err)
		return nil
	}
	global, err := findGlobalTools(ctx, prior)
	if err != nil {
		log.Debugf(ctx, "auto-install: not recording the install: %v", err)
		return nil
	}
	if global.Installed != nil {
		return nil
	}
	// A later run that finishes the install leaves these agents to their
	// plugin.
	var pluginAgents []string
	if global.Unfinished {
		pluginAgents = slices.Clone(prior.PluginAgents)
	}
	for _, it := range plan {
		if it.Delivery == DeliveryPlugin && !slices.Contains(pluginAgents, it.Agent.Name) {
			pluginAgents = append(pluginAgents, it.Agent.Name)
		}
	}
	if err := markInstalling(ctx, pluginAgents); err != nil {
		log.Debugf(ctx, "auto-install: not recording the install: could not save the state: %v", err)
		return nil
	}
	return &firstInstall{dir: global.Dir, wasInstalling: prior.Installing}
}

// finish records whether the install that ended with err and outcomes is
// done, or left for the auto-updater to finish, and reports whether it is
// left.
func (f *firstInstall) finish(ctx context.Context, err error, outcomes []AgentOutcome) (unfinished bool) {
	_, refused := errors.AsType[*RefusedError](err)
	if err != nil && (!refused || f.wasInstalling || AnyInstalled(outcomes) || installStateSaved(f.dir)) {
		saveInstallStateDigest(ctx, f.dir)
		return true
	}
	// Done, or refused before it installed or saved anything: nothing is left
	// to finish.
	if err := clearInstalling(context.WithoutCancel(ctx)); err != nil {
		log.Debugf(ctx, "auto-install: could not save the state: %v", err)
	}
	return false
}

// firstInstallStarted is set once a first install starts in this process.
var firstInstallStarted atomic.Bool

// markInstalling records that a first install of the global tools starts,
// with the agents it gives their plugin, before it installs anything.
func markInstalling(ctx context.Context, pluginAgents []string) error {
	firstInstallStarted.Store(true)
	return consent.UpdateState(ctx, func(s *consent.State) {
		s.Installing = true
		s.PluginAgents = pluginAgents
	})
}

// FirstInstallStarted reports whether a first install of the global tools
// started in this process, whether it finished or not. The auto-updater does
// nothing after one: the install is as fresh as it gets, and one that failed
// was just reported.
func FirstInstallStarted() bool {
	return firstInstallStarted.Load()
}

// ResetFirstInstallStarted forgets a first install of this process. Tests that
// install use it to clean up.
func ResetFirstInstallStarted() {
	firstInstallStarted.Store(false)
}

// clearInstalling records that the first install finished for every agent it
// planned.
func clearInstalling(ctx context.Context) error {
	return consent.UpdateState(ctx, func(s *consent.State) {
		s.Installing = false
		s.PluginAgents = nil
		s.InstallStateDigest = ""
	})
}

// globalTools is what the global installation holds, as a first install sees
// it.
type globalTools struct {
	Dir string
	// Installed is the install state to update. It is nil when a first install
	// is to be made or finished.
	Installed *InstallState
	// Unfinished is set when a first install stopped partway and nothing
	// rewrote its install state since.
	Unfinished bool
	// Untracked is set when skills without install state are on disk that no
	// unfinished first install left: the user put them there.
	Untracked bool
}

// findGlobalTools reads the global installation. prior is the stored state,
// whose markers tell an unfinished first install apart.
func findGlobalTools(ctx context.Context, prior consent.State) (globalTools, error) {
	dir, err := GlobalSkillsDir(ctx)
	if err != nil {
		return globalTools{}, err
	}
	existing, err := LoadState(dir)
	if err != nil {
		return globalTools{}, err
	}
	unfinished, err := unfinishedFirstInstall(prior, existing)
	if err != nil {
		return globalTools{}, err
	}
	t := globalTools{Dir: dir, Unfinished: unfinished}
	if existing != nil && !unfinished {
		t.Installed = existing
		return t, nil
	}
	t.Untracked = !unfinished && HasUntrackedSkills(ctx, ScopeGlobal)
	return t, nil
}

// unfinishedFirstInstall reports whether prior represents an interrupted first install
// whose partial global state has not been rewritten by another command.
func unfinishedFirstInstall(prior consent.State, existing *InstallState) (bool, error) {
	if !prior.Installing {
		return false, nil
	}
	if existing == nil {
		return true, nil
	}
	digest, err := InstallStateDigest(existing)
	if err != nil {
		return false, err
	}
	return digest == prior.InstallStateDigest, nil
}

// installStateSaved reports whether the global directory has install state.
// State that cannot be read counts as saved: something wrote it.
func installStateSaved(globalDir string) bool {
	existing, err := LoadState(globalDir)
	return err != nil || existing != nil
}

// saveInstallStateDigest records the digest of the install state that a first
// install saved, before it runs an agent CLI or when it did not finish, so
// that a later run can tell it from install state that anything else wrote.
func saveInstallStateDigest(ctx context.Context, globalDir string) {
	existing, err := LoadState(globalDir)
	if err == nil && existing == nil {
		return
	}
	var digest string
	if err == nil {
		digest, err = InstallStateDigest(existing)
	}
	if err == nil {
		err = consent.UpdateState(context.WithoutCancel(ctx), func(s *consent.State) {
			s.InstallStateDigest = digest
		})
	}
	if err != nil {
		log.Debugf(ctx, "auto-install: could not save the state: %v", err)
	}
}

// InstallStateDigest returns a digest of the install state without its MCP
// section, which the mcp commands write.
func InstallStateDigest(s *InstallState) (string, error) {
	c := *s
	c.MCP = nil
	data, err := json.Marshal(&c)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), nil
}
