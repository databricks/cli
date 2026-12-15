package installer

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"

	"github.com/databricks/cli/libs/aitools/agents"
	"github.com/databricks/cli/libs/aitools/installer/consent"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/telemetry/protos"
)

// GlobalPlan is what a run does with the global installation: update the
// existing installation, install for the agents in Plan, or leave the tools
// alone.
type GlobalPlan struct {
	Dir string
	// Installed is the installation to update; nil for a first install.
	Installed *InstallState
	// Plan is the first install, or what is left of one that stopped
	// partway. It is empty when Installed or Skip is set.
	Plan []AgentPlanItem
	// Skip, when set, is the outcome of a plan that changes nothing, and
	// SkipWhy says why.
	Skip    protos.AitoolsAutoInstallOutcome
	SkipWhy string
	// SkillsRelease is the skills release that the global install state
	// planning read records (see RecordedSkillsRelease), also for a first
	// install that stopped partway; "" when there is none.
	SkillsRelease string
	// SpecificSkills narrows a first install that is finishing a `--skills=...`
	// install to the skills that install requested.
	SpecificSkills []string
}

// PlanGlobal plans a first install for the agents whose config directory
// exists, or the update of an existing global installation.
//
// With plugins, the first install is what `databricks aitools install
// --scope=global` runs without prompts: an agent that has a plugin gets it
// through its own CLI. That is the install after a yes at login, which has no
// time limit; the login plans it with plugins only where stopping an agent CLI
// stops its descendants too. Without plugins it is what `databricks aitools
// install --scope=global --skills-only` runs, except that it does not record
// the choice of skill files over the plugin: an agent that has the plugin
// keeps it and gets no skill files next to it, and every other agent gets
// skill files. A later `databricks aitools install` or `databricks aitools
// update` still moves the agent to the plugin and removes the skill files.
//
// An existing global installation is updated as `databricks aitools update
// --scope=global` does instead, which keeps its downgrade guard, also keeps an
// installed release newer than a pinned one, keeps the skills whose files the
// user modified at their version, does not migrate skills to plugins (see
// Updater.SkillsOnly) and updates only the recorded plugins of a marketplace
// this CLI owns, where agent CLIs can be stopped (see updatePlugins). A first
// global install that did not finish (see Installer) is planned again as a
// first install, even when it saved install state, as long as nothing else
// rewrote that state since (see consent.State.InstallStateDigest): update
// reinstalls only the skills whose version changed, so it would never give the
// skills to an agent that did not get them. A later run finishes it without
// plugins, as the auto-updater makes every first install. The agents that the
// install planned to give their plugin are left out (see
// consent.State.PluginAgents): they keep that choice, and get no skill files
// in place of the plugin. Planning reads only local state; prior is the
// auto-install state.
func PlanGlobal(ctx context.Context, deps Deps, prior consent.State, plugins bool) (GlobalPlan, error) {
	deps = deps.withDefaults()
	global, err := findGlobalTools(ctx, prior)
	if err != nil {
		return GlobalPlan{}, err
	}
	p := GlobalPlan{Dir: global.Dir, SkillsRelease: global.SkillsRelease}
	if global.Installed != nil {
		p.Installed = global.Installed
		return p, nil
	}
	// Skills without install state have no checksums to tell the user's edits
	// from ours, and an install would replace them.
	if global.Untracked {
		p.Skip, p.SkipWhy = protos.AitoolsAutoInstallOutcomeKept, "skills without install state are on disk"
		return p, nil
	}
	targetAgents := agents.DetectInstalled(ctx)
	if global.Unfinished && len(prior.InstallAgents) > 0 {
		targetAgents = make([]*agents.Agent, 0, len(prior.InstallAgents))
		for _, name := range prior.InstallAgents {
			if a := agents.ByName(name); a != nil {
				targetAgents = append(targetAgents, a)
			}
		}
	}
	plan := BuildPlan(ctx, deps, targetAgents, ScopeGlobal, !plugins, false)
	if len(plan) == 0 {
		p.Skip, p.SkipWhy = protos.AitoolsAutoInstallOutcomeSkippedNoAgents, "no supported coding agent has a config directory"
		return p, nil
	}
	switch {
	case global.Unfinished && plugins:
		// An agent that got its plugin before the install stopped has its
		// tools: installing the plugin again would rerun its CLI and announce
		// the agent on every version until the install finishes.
		plan = slices.DeleteFunc(plan, func(it AgentPlanItem) bool {
			return it.Delivery == DeliveryPlugin && deps.PluginInstalled(ctx, it.Agent, ScopeGlobal)
		})
	case global.Unfinished:
		// The agents an unfinished global first install planned to give their
		// plugin are left for a later `databricks aitools install`: this run
		// runs no agent CLI, and skill files would replace the plugin they were
		// to get. Other agents in the plan get skill files, as from any install
		// without plugins.
		plan = slices.DeleteFunc(plan, func(it AgentPlanItem) bool {
			return slices.Contains(prior.PluginAgents, it.Agent.Name)
		})
	}
	if global.Unfinished && len(plan) == 0 {
		p.Skip, p.SkipWhy = protos.AitoolsAutoInstallOutcomeUpToDate, "every agent got its tools before the install stopped, or is left for its plugin"
		return p, nil
	}
	// Without plugins an agent that has the plugin is skipped, so a plan with
	// no skills agent changes nothing.
	if !plugins && !slices.ContainsFunc(plan, func(it AgentPlanItem) bool { return it.Delivery == DeliverySkills }) {
		p.Skip, p.SkipWhy = protos.AitoolsAutoInstallOutcomeUpToDate, "every agent already has the databricks plugin"
		return p, nil
	}
	p.Plan = plan
	if global.Unfinished && len(prior.InstallSkills) > 0 {
		p.SpecificSkills = slices.Clone(prior.InstallSkills)
	}
	return p, nil
}

// NewAgents returns the agents a first install of p gives tools to: skills,
// or a plugin whose CLI is on PATH. An agent that keeps the plugin it has gets
// nothing. It is empty unless p is a first install.
func (p GlobalPlan) NewAgents() []*agents.Agent {
	var out []*agents.Agent
	for _, it := range p.Plan {
		if it.Delivery == DeliverySkills || (it.Delivery == DeliveryPlugin && !it.CliMissing) {
			out = append(out, it.Agent)
		}
	}
	return out
}

// FirstInstaller returns the Installer of the first install of p for caller:
// the install after a yes at login, or the repair of the auto-updater. It
// prints nothing and keeps the skills that the user placed or edited.
func (p GlobalPlan) FirstInstaller(caller Caller, deps Deps) Installer {
	return Installer{
		Caller: caller,
		Plan:   p.Plan,
		// A skill in an agent's own directory, named after a skill the
		// install gives that agent, that is neither a link to nor a copy of
		// the skill in the global directory was put there by the user or
		// another tool, and the install would move it to a temporary
		// directory. The unfinished-install marker does not make it ours: the
		// user may have added it after the install stopped. A run that
		// finishes an install that did not finish keeps the skills it wrote
		// whose files the user modified since, and gives them as they are to
		// an agent that did not get them.
		Options: InstallOptions{
			Scope:                ScopeGlobal,
			SpecificSkills:       p.SpecificSkills,
			KeepHandPlacedSkills: true,
			KeepModified:         true,
		},
		Rerun: InstallInvocation{Scope: ScopeGlobal},
		// The install is always quiet: after a command the user ran for
		// something else it stays out of that command's output, and after a
		// yes at login the login prints one line per agent in place of the
		// installer's output.
		Quiet: true,
		Deps:  deps,
	}
}

// firstInstall is the record of a first install of the global tools in
// consent.State (Installing, PluginAgents, InstallAgents, InstallSkills,
// InstallStateDigest). Skills that an unfinished install leaves have no install
// state, like the ones the user put there, and install state it saved looks
// like any other: the record tells a later run of the auto-updater that they
// are the install's own, so that the run finishes the install instead of
// leaving the skills alone or updating them. Every global install (via
// Installer.Run or AutoUpdater's repair) on a machine without a global
// installation records itself this way.
type firstInstall struct {
	dir string
	// wasInstalling is set when an earlier first install had not finished.
	wasInstalling bool
}

// startFirstInstall records the global install of plan as in progress when
// the machine has no global installation, with the agents it gives their
// plugin and, when the install narrowed its agents or skills, the planned
// agents and skills. It returns nil when the plan has nothing to install, when
// the machine already has a global installation, or when the state cannot be
// read or written: the install then runs unrecorded.
func startFirstInstall(ctx context.Context, plan []AgentPlanItem, opts InstallOptions, rerun InstallInvocation) *firstInstall {
	if !planHasInstalls(plan) {
		return nil
	}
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
	// plugin: it runs no agent CLI, and skill files would replace the plugin
	// they were to get. The agents that an unfinished install left for their
	// plugin stay left.
	var pluginAgents []string
	if global.Unfinished {
		pluginAgents = slices.Clone(prior.PluginAgents)
	}
	for _, it := range plan {
		if it.Delivery == DeliveryPlugin && !slices.Contains(pluginAgents, it.Agent.Name) {
			pluginAgents = append(pluginAgents, it.Agent.Name)
		}
	}
	// Preserve a narrowed agent or skill selection so the finishing run never
	// widens a partial install to agents or skills the user did not ask for.
	var installAgents []string
	if global.Unfinished {
		installAgents = slices.Clone(prior.InstallAgents)
	}
	narrowedAgents := rerun.Agents != "" || slices.ContainsFunc(plan, func(it AgentPlanItem) bool { return it.Explicit })
	if narrowedAgents {
		for _, it := range plan {
			if it.Delivery != DeliverySkip && !slices.Contains(installAgents, it.Agent.Name) {
				installAgents = append(installAgents, it.Agent.Name)
			}
		}
	}
	var installSkills []string
	if global.Unfinished {
		installSkills = slices.Clone(prior.InstallSkills)
	}
	for _, name := range opts.SpecificSkills {
		if !slices.Contains(installSkills, name) {
			installSkills = append(installSkills, name)
		}
	}
	if err := markInstalling(ctx, pluginAgents, installAgents, installSkills); err != nil {
		log.Debugf(ctx, "auto-install: not recording the install: could not save the state: %v", err)
		return nil
	}
	return &firstInstall{dir: global.Dir, wasInstalling: prior.Installing}
}

// finish records whether the install that ended with err and outcomes is
// done, or left for the auto-updater to finish, and reports whether it is
// left. One that did not finish stays in progress, with the digest of the
// install state it saved, so that a later run finishes it: one that failed
// (other than ErrNoSkillsResolved, which can install nothing), and one that a
// refusal stopped after some agent actually got installed, or after it or an
// earlier install left something behind. A refusal before anything was
// installed or written (including an agent that only kept a plugin it already
// had) leaves nothing to finish, and the marker would make a later run take
// skills without install state in the global directory for its own. A finished
// install is no longer in progress. It settles no version: the auto-updater
// does that for its own runs.
func (f *firstInstall) finish(ctx context.Context, err error, outcomes []AgentOutcome) (unfinished bool) {
	_, refused := errors.AsType[*RefusedError](err)
	noSkills := errors.Is(err, ErrNoSkillsResolved)
	if err != nil && !noSkills && (!refused || f.wasInstalling || anyNewlyInstalled(outcomes) || installStateSaved(f.dir)) {
		saveInstallStateDigest(context.WithoutCancel(ctx), f.dir)
		return true
	}
	// Done, no resolvable skills, or refused before it installed or saved
	// anything: nothing is left to finish.
	if err := clearInstalling(context.WithoutCancel(ctx)); err != nil {
		log.Debugf(ctx, "auto-install: could not save the state: %v", err)
	}
	return false
}

// anyNewlyInstalled reports whether at least one agent received newly
// installed tools in this run (OutcomeInstalled only, not OutcomeKept).
func anyNewlyInstalled(outcomes []AgentOutcome) bool {
	return slices.ContainsFunc(outcomes, func(o AgentOutcome) bool {
		return o.Status == OutcomeInstalled
	})
}

// markInstalling sets consent.State.Installing before a global first install
// starts, along with the agents left to their plugin and any narrowed agent or
// skill list from the planned install.
func markInstalling(ctx context.Context, pluginAgents, installAgents, installSkills []string) error {
	return consent.UpdateState(ctx, func(s *consent.State) {
		s.Installing = true
		s.PluginAgents = pluginAgents
		s.InstallAgents = installAgents
		s.InstallSkills = installSkills
	})
}

// clearInstalling clears consent.State.Installing, PluginAgents,
// InstallAgents, InstallSkills, and InstallStateDigest once a first install
// finished, without settling a version.
func clearInstalling(ctx context.Context) error {
	return consent.UpdateState(ctx, func(s *consent.State) {
		s.Installing = false
		s.PluginAgents = nil
		s.InstallAgents = nil
		s.InstallSkills = nil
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
	// SkillsRelease is the skills release that the install state records (see
	// RecordedSkillsRelease), also for a first install that stopped partway.
	SkillsRelease string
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
	// What an unfinished first install of auto-install left is its own: skills
	// without install state, or install state nothing else rewrote since.
	unfinished, err := unfinishedFirstInstall(prior, existing)
	if err != nil {
		return globalTools{}, err
	}
	t := globalTools{Dir: dir, Unfinished: unfinished, SkillsRelease: RecordedSkillsRelease(existing)}
	if existing != nil && !unfinished {
		t.Installed = existing
		return t, nil
	}
	t.Untracked = !unfinished && hasUntrackedSkills(ctx, ScopeGlobal)
	return t, nil
}

// unfinishedFirstInstall reports whether prior represents an interrupted first
// install whose partial global state has not been rewritten by another command.
func unfinishedFirstInstall(prior consent.State, existing *InstallState) (bool, error) {
	if !prior.Installing {
		return false, nil
	}
	if existing == nil {
		return true, nil
	}
	digest, err := installStateDigest(existing)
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
// Without the digest, a later run updates that state instead of finishing the
// install. It saves the digest also after Ctrl+C canceled ctx.
func saveInstallStateDigest(ctx context.Context, globalDir string) {
	existing, err := LoadState(globalDir)
	if err == nil && existing == nil {
		return
	}
	var digest string
	if err == nil {
		digest, err = installStateDigest(existing)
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

// installStateDigest returns a digest of the install state without its MCP
// section, which the mcp commands write.
func installStateDigest(s *InstallState) (string, error) {
	c := *s
	c.MCP = nil
	data, err := json.Marshal(&c)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), nil
}
