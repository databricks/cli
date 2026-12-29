package installer

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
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
	// PluginAgents names the agents that the install after a yes at login
	// gives their plugin, or that a later run finishing it leaves for their
	// plugin (see consent.State.PluginAgents).
	PluginAgents []string
	// Skip, when set, is the outcome of a plan that changes nothing, and
	// SkipWhy says why.
	Skip    protos.AitoolsAutoInstallOutcome
	SkipWhy string
	// SkillsRelease is the skills release that the global install state
	// planning read records (see RecordedSkillsRelease), also for a first
	// install that stopped partway; "" when there is none.
	SkillsRelease string
	// wasInstalling is set when the state planning read records a first
	// install that had not finished (see consent.State.Installing).
	wasInstalling bool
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
// user modified at their version, does not migrate skills to plugins and does
// not update the recorded plugins (see Updater.SkillsOnly). A first install
// of auto-install that did not finish is planned again as a first install,
// even when it saved install state, as long as nothing else rewrote that state
// since (see consent.State.InstallStateDigest): update reinstalls only the
// skills whose version changed, so it would never give the skills to an agent
// that did not get them. A later run finishes it without plugins, as every run
// does. When it was the install after a yes, the agents that install planned
// to give their plugin are left out (see consent.State.PluginAgents): they
// keep that choice, and get no skill files in place of the plugin. Planning
// reads only local state; prior is the auto-install state.
func PlanGlobal(ctx context.Context, deps Deps, prior consent.State, plugins bool) (GlobalPlan, error) {
	deps = deps.withDefaults()
	global, err := findGlobalTools(ctx, prior)
	if err != nil {
		return GlobalPlan{}, err
	}
	p := GlobalPlan{Dir: global.Dir, SkillsRelease: global.SkillsRelease, wasInstalling: prior.Installing}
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
	plan := BuildPlan(ctx, deps, agents.DetectInstalled(ctx), ScopeGlobal, !plugins, false)
	if len(plan) == 0 {
		p.Skip, p.SkipWhy = protos.AitoolsAutoInstallOutcomeSkippedNoAgents, "no supported coding agent has a config directory"
		return p, nil
	}
	var pluginAgents []string
	switch {
	case global.Unfinished && plugins:
		// An agent that got its plugin before the install stopped has its
		// tools: installing the plugin again would rerun its CLI and announce
		// the agent on every version until the install finishes.
		plan = slices.DeleteFunc(plan, func(it AgentPlanItem) bool {
			return it.Delivery == DeliveryPlugin && deps.PluginInstalled(ctx, it.Agent, ScopeGlobal)
		})
	case global.Unfinished:
		// The agents the install after a yes planned to give their plugin
		// are left for a later `databricks aitools install`: this run runs no
		// agent CLI, and skill files would replace the plugin they were to
		// get. An agent set up since gets skill files, as from any install
		// without plugins.
		pluginAgents = prior.PluginAgents
		plan = slices.DeleteFunc(plan, func(it AgentPlanItem) bool {
			return slices.Contains(pluginAgents, it.Agent.Name)
		})
	}
	if global.Unfinished && len(plan) == 0 {
		p.Skip, p.SkipWhy = protos.AitoolsAutoInstallOutcomeUpToDate, "every agent got its tools before the install stopped, or is left for its plugin"
		return p, nil
	}
	if plugins {
		for _, it := range plan {
			if it.Delivery == DeliveryPlugin {
				pluginAgents = append(pluginAgents, it.Agent.Name)
			}
		}
	}
	// Without plugins an agent that has the plugin is skipped, so a plan with
	// no skills agent changes nothing.
	if !plugins && !slices.ContainsFunc(plan, func(it AgentPlanItem) bool { return it.Delivery == DeliverySkills }) {
		p.Skip, p.SkipWhy = protos.AitoolsAutoInstallOutcomeUpToDate, "every agent already has the databricks plugin"
		return p, nil
	}
	p.Plan, p.PluginAgents = plan, pluginAgents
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
// prints nothing, keeps the skills that the user placed or edited, and
// records the install in progress until every planned agent got its tools
// (see firstInstall).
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
		first: &firstInstall{dir: p.Dir, pluginAgents: p.PluginAgents, wasInstalling: p.wasInstalling},
	}
}

// firstInstall is the record of a first install of the global tools in
// consent.State (Installing, PluginAgents, InstallStateDigest). Skills that an
// unfinished install leaves have no install state, like the ones the user put
// there, and install state it saved looks like any other: the record tells a
// later run of the auto-updater that they are the install's own, so that the
// run finishes the install instead of leaving the skills alone or updating
// them.
type firstInstall struct {
	dir string
	// pluginAgents are the agents that the install gives their plugin, or
	// that it leaves for their plugin (see GlobalPlan.PluginAgents).
	pluginAgents []string
	// wasInstalling is set when an earlier first install had not finished.
	wasInstalling bool
}

// start records the install in progress before it installs anything. An
// install that cannot record itself installs nothing.
func (f *firstInstall) start(ctx context.Context) error {
	if err := markInstalling(ctx, f.pluginAgents); err != nil {
		return fmt.Errorf("record the install in progress: %w", err)
	}
	return nil
}

// finish records whether the install that ended with err and outcomes is
// done. One that did not finish stays in progress, with the digest of the
// install state it saved, so that a later run finishes it: one that failed,
// one that a refusal stopped after it or an earlier install left something
// behind, and one whose skills were refused while some agent got its tools.
// A refusal before anything was written leaves nothing to finish, and the
// marker would make a later run take skills without install state in the
// global directory for its own. A finished install is no longer in progress.
// It settles no version: the auto-updater does that for its own runs.
//
// It reports whether the install is left unfinished, and returns err, except
// for a refusal of the skills after some agent got its tools, which is no
// error: executePlan installs the skills before the plugins, and the skills
// refusal does not stop the plugin installs, so the agents that got a plugin
// are installed and the install is unfinished for the skills agents.
func (f *firstInstall) finish(ctx context.Context, err error, outcomes []AgentOutcome) (unfinished bool, _ error) {
	_, refused := errors.AsType[*RefusedError](err)
	if refused && slices.ContainsFunc(outcomes, func(o AgentOutcome) bool { return o.Status == OutcomeInstalled }) {
		log.Debugf(ctx, "auto-install: kept the skills: %v", err)
		saveInstallStateDigest(context.WithoutCancel(ctx), f.dir)
		return true, nil
	}
	if err != nil && (!refused || f.wasInstalling || installStateSaved(f.dir)) {
		saveInstallStateDigest(context.WithoutCancel(ctx), f.dir)
		return true, err
	}
	if clearErr := clearInstalling(context.WithoutCancel(ctx)); clearErr != nil {
		log.Debugf(ctx, "auto-install: could not save the state: %v", clearErr)
	}
	return false, err
}

// markInstalling sets consent.State.Installing before a first install starts,
// and consent.State.PluginAgents to pluginAgents: the agents that the install
// after a yes at login gives their plugin, or that a run finishing it leaves
// for it.
func markInstalling(ctx context.Context, pluginAgents []string) error {
	return consent.UpdateState(ctx, func(s *consent.State) {
		s.Installing = true
		s.PluginAgents = pluginAgents
	})
}

// clearInstalling clears consent.State.Installing, consent.State.PluginAgents
// and consent.State.InstallStateDigest once a first install finished, without
// settling a version.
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
// install.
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
		err = consent.UpdateState(ctx, func(s *consent.State) {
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
