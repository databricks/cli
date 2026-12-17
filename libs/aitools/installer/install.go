package installer

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/databricks/cli/libs/aitools/agents"
	"github.com/databricks/cli/libs/aitools/installer/consent"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/telemetry/protos"
)

// errInterrupted is why an install or a run stopped when its context was
// canceled, by Ctrl+C or a timeout.
var errInterrupted = errors.New("interrupted")

// Installer installs Databricks AI tools for coding agents. Every install goes
// through it: `databricks aitools install`, the install after a "yes" at
// `auth login` or `apps init`, and the repair of the auto-updater.
//
// A global install stores the user's consent to keep the tools up to date when
// it starts, also when it then fails (an earlier opt-out stays), holds the run
// lock, and, on a machine without a global installation, records the install as
// in progress until every planned agent got its tools, so that the auto-updater
// finishes an install that failed or stopped partway.
type Installer struct {
	// Caller is what asks for the install; it must be set. It decides the
	// consent event and the install event that the install logs.
	Caller Caller
	// Plan is what the install does for each agent; see BuildPlan and
	// PlanGlobal.
	Plan []AgentPlanItem
	// Options are the options of the skills install. Options.Scope must be
	// ScopeGlobal or ScopeProject.
	Options InstallOptions
	// Rerun is the command that the recovery steps repeat.
	Rerun InstallInvocation
	// Quiet prints nothing; the caller reports the outcomes.
	Quiet bool
	// Source is where the skills come from; nil is the GitHub releases.
	Source ManifestSource
	// Deps are the operations that act on the machine; a nil operation is
	// the real one.
	Deps Deps
}

// Result is what an install did.
type Result struct {
	// Outcomes holds one entry per agent of the plan, and one per skills agent
	// whose plugin could not be installed.
	Outcomes []AgentOutcome
	// Unfinished is set when a global install on a machine without a global
	// installation did not finish: the auto-updater finishes it.
	Unfinished bool
}

// Run installs the tools of the plan. A global install records in the
// execution of ctx that it ran (see WithInstallRecord), stores the consent of
// its Caller before it installs anything, and fails at once with ErrRunLocked
// while another process holds the run lock. A failure of an agent that the
// user named, or a run that set up no agent, is an *AgentErrors.
func (i Installer) Run(ctx context.Context) (Result, error) {
	occasion, ok := i.Caller.consentOccasion()
	if !ok {
		return Result{}, fmt.Errorf("install: unknown caller %d", i.Caller)
	}
	switch i.Options.Scope {
	case ScopeProject:
		return i.install(ctx)
	case ScopeGlobal:
	default:
		return Result{}, fmt.Errorf("install scope %q is neither %s nor %s", i.Options.Scope, ScopeGlobal, ScopeProject)
	}
	recordGlobalInstall(ctx)
	// For `aitools install`, a plan with nothing to install (empty or only
	// skips) does not consent to installing later. A user who explicitly
	// answered "yes" to a question always stores the consent.
	if i.Caller != CallerInstallCommand || planHasInstalls(i.Plan) {
		storeConsent(ctx, occasion)
	}
	unlock, err := LockRun(ctx)
	if err != nil {
		if i.Caller == CallerInstallCommand {
			i.logEvent(ctx, nil, err)
		}
		return Result{}, err
	}
	defer unlock()
	return i.install(ctx)
}

// planHasInstalls reports whether plan includes at least one agent that will
// receive a plugin or skill files (not solely DeliverySkip items).
func planHasInstalls(plan []AgentPlanItem) bool {
	return slices.ContainsFunc(plan, func(it AgentPlanItem) bool {
		return it.Delivery != DeliverySkip
	})
}

// ErrRunLocked is the error of a command that would install, update or remove
// the global tools while another process holds the run lock.
var ErrRunLocked = errors.New("another Databricks AI tools installation or update is already running; run this command again when it finishes")

// LockRun takes the run lock for a command that installs, updates or removes
// the global tools, so that concurrent automatic or explicit commands never
// mutate the same files at once. It fails at once, rather than waiting, with
// ErrRunLocked while another process holds the lock.
func LockRun(ctx context.Context) (unlock func(), err error) {
	unlock, err = consent.Lock(ctx)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrRunLocked, err)
	}
	return unlock, nil
}

// install runs the plan. A global install must hold the run lock.
func (i Installer) install(ctx context.Context) (Result, error) {
	i.Deps = i.Deps.withDefaults()
	if i.Source == nil {
		i.Source = &GitHubManifestSource{}
	}
	opts := i.Options
	var beforePlugins func()
	var first *firstInstall
	if opts.Scope == ScopeGlobal {
		first = startFirstInstall(ctx, i.Plan, i.Options, i.Rerun)
	}
	if first != nil {
		// The installer saves the install state after each skill, so the
		// digest of that state is saved after each save too: an install killed
		// partway through, by Ctrl+C in `databricks aitools install` say,
		// leaves install state that a later run still finishes as a first
		// install, instead of updating it. An update of a pinned release would
		// find the release up to date and never install the skills not
		// reached.
		//
		// On Unix a signal caught while an agent CLI runs ends the CLI before
		// executePlan returns (see process.BackgroundInGroup), so the digest
		// of the install state the skills wrote is saved before the first
		// agent CLI runs too. The CLI then also ends before it reports the
		// install: that event is lost. The install is recorded in progress
		// already, and the run that finishes it reports its own outcome.
		saveDigest := func() { saveInstallStateDigest(ctx, first.dir) }
		opts.AfterSave = saveDigest
		beforePlugins = saveDigest
	}
	outcomes, err := executePlan(ctx, i.Deps, i.Source, i.Plan, opts, i.Rerun, i.Quiet, beforePlugins)
	if err == nil && errors.Is(ctx.Err(), context.Canceled) {
		// Ctrl+C stopped the install. It reports a plugin install the signal
		// stopped as that agent's failure, and the agents that got their tools
		// before it as installed. The install did not finish all the same. The
		// timeout of the auto-updater is no signal: its run takes the outcome
		// the install returned.
		err = WithErrorCategory(errInterrupted, protos.AitoolsErrorCategoryCommandInterrupted)
	}
	res := Result{Outcomes: outcomes}
	if first != nil {
		res.Unfinished = first.finish(ctx, err, outcomes)
	}
	i.logEvent(ctx, outcomes, err)
	return res, err
}

// logEvent logs the install event of a run that ended with err.
func (i Installer) logEvent(ctx context.Context, outcomes []AgentOutcome, err error) {
	trigger, logged := i.Caller.installEvent()
	if !logged {
		return
	}
	opts := installOpts{Scope: i.Options.Scope, Experimental: i.Options.IncludeExperimental, Trigger: trigger}
	logInstallEvent(ctx, i.Plan, opts, ErrorCategory(TopLevelFailure(err)), outcomes)
}

// storeConsent records a global install as the user's consent to installing
// the tools and keeping them up to date, also when the install then fails,
// unless the user answered before: an earlier opt-out stays. Auto-install keeps
// only the global scope up to date.
func storeConsent(ctx context.Context, occasion protos.AitoolsConsentOccasion) {
	previous, err := consent.GiveIfUnknown(ctx)
	if err != nil {
		log.Debugf(ctx, "Could not save the consent to install Databricks AI tools automatically: %v", err)
		// Questions log the user's answer even when storing it failed
		// (see libs/telemetry/protos/README.md).
		if occasion == protos.AitoolsConsentOccasionAuthLoginQuestion || occasion == protos.AitoolsConsentOccasionAppsInitQuestion {
			consent.Log(ctx, occasion, consent.Given, consent.Unknown)
		}
		return
	}
	consent.Log(ctx, occasion, consent.Given, previous)
}

// anyInstalled reports whether at least one agent was set up: installed, or
// left with the databricks plugin it already had.
func anyInstalled(outcomes []AgentOutcome) bool {
	return slices.ContainsFunc(outcomes, func(o AgentOutcome) bool {
		return o.Status == OutcomeInstalled || o.Status == OutcomeKept
	})
}

// ErrNoAgentsSelected is returned when the picker is confirmed with nothing
// checked. The funnel reports it as CANCELLED: the user chose to act on nothing.
var ErrNoAgentsSelected = errors.New("at least one agent must be selected")

// Delivery is how the databricks tools are delivered to one agent.
type Delivery int

const (
	// DeliveryPlugin installs the databricks plugin through the agent's own CLI.
	DeliveryPlugin Delivery = iota
	// DeliverySkills copies raw skill files (agents with no headless plugin
	// install: OpenCode, Antigravity, Cursor; or any agent under --skills-only).
	DeliverySkills
	// DeliverySkip does nothing for the agent and explains why.
	DeliverySkip
)

// String returns the delivery name used in `list --output json`, so the install
// plan and the list output name the same thing the same way.
func (d Delivery) String() string {
	switch d {
	case DeliveryPlugin:
		return "plugin"
	case DeliverySkills:
		return "skills"
	case DeliverySkip:
		return "skip"
	default:
		return "unknown"
	}
}

// AgentPlanItem is the resolved plan for one agent: what we'll do and why.
type AgentPlanItem struct {
	Agent             *agents.Agent
	Delivery          Delivery
	Scope             string                      // agent-native plugin scope (DeliveryPlugin only)
	Reason            string                      // why the agent is skipped (DeliverySkip only)
	SkipErrorCategory protos.AitoolsErrorCategory // error category for the skip (DeliverySkip only)
	Explicit          bool                        // named via --agents (blocking it is an error)
	// CliMissing marks a detected plugin agent whose CLI is not on PATH, so the
	// plugin cannot be installed: it gets skill files instead (DeliverySkills),
	// or keeps the plugin it already has (DeliveryPlugin, nothing is installed).
	CliMissing bool
	// ProjectPlugin marks a skills fallback in a directory where the agent
	// already loads a databricks plugin that does not cover the install scope:
	// a project or local plugin for a global install, or a personal (user or
	// local) plugin for a project install. That directory sees both.
	ProjectPlugin bool
	// PluginRemoval is set for a plugin agent skipped under --skills-only
	// because it already has the databricks plugin (DeliverySkip only): the
	// step that removes the plugin, so the agent can get skill files instead.
	// Unless the agent was named via --agents, it counts as set up: it keeps
	// the plugin it has.
	PluginRemoval string
}

// BuildPlan resolves the per-agent delivery and scope. Plugin-first: an agent
// with a headless plugin install gets the plugin; --skills-only gives skills
// to every agent except one that already has the plugin, which is skipped;
// agents with no plugin always get skills.
func BuildPlan(ctx context.Context, deps Deps, targetAgents []*agents.Agent, scope string, skillsOnly, explicit bool) []AgentPlanItem {
	deps = deps.withDefaults()
	plan := make([]AgentPlanItem, 0, len(targetAgents))
	for _, a := range targetAgents {
		plan = append(plan, PlanItemFor(ctx, deps, a, scope, skillsOnly, explicit))
	}
	return plan
}

// PlanItemFor resolves the delivery and scope for a single agent in the given
// install scope. It is shared by BuildPlan and the interactive picker so the
// picker and the plan agree on what an agent will (or won't) do.
func PlanItemFor(ctx context.Context, deps Deps, a *agents.Agent, scope string, skillsOnly, explicit bool) AgentPlanItem {
	deps = deps.withDefaults()
	item := AgentPlanItem{Agent: a, Explicit: explicit}
	switch {
	case skillsOnly && a.Plugin != nil && deps.PluginInstalled(ctx, a, scope):
		// Skill files next to the plugin would show every skill twice, as for
		// an agent whose CLI is missing below. Removing the plugin also removes
		// its hooks and settings, so that is left to the user.
		item.Delivery = DeliverySkip
		item.Reason = "already has the databricks plugin; skill files next to it would show every skill twice"
		item.SkipErrorCategory = protos.AitoolsErrorCategoryUncategorized
		item.PluginRemoval = pluginRemovalStep(ctx, a, scope)
	case skillsOnly || a.Plugin == nil:
		// Raw-skills delivery (no-plugin agents, or --skills-only). Only some agents
		// support project-scoped skills, so skip the rest up front instead of
		// offering an option that fails at install time.
		if scope == ScopeProject && !a.SupportsProjectSkills {
			item.Delivery = DeliverySkip
			item.Reason = "does not support project-scoped skills"
			item.SkipErrorCategory = protos.AitoolsErrorCategoryUnsupportedScope
		} else {
			item.Delivery = DeliverySkills
		}
	default:
		nativeScope, ok, reason := mapAgentScope(a, scope)
		switch {
		case !ok:
			item.Delivery = DeliverySkip
			item.Reason = reason
			item.SkipErrorCategory = protos.AitoolsErrorCategoryUnsupportedScope
		case !explicit && !a.HasBinary(ctx) && a.Detected(ctx):
			// A desktop or IDE-only install has the config dir but no CLI to
			// install the plugin with, so it gets the skill files it can use
			// today. If it already has the plugin, skill files next to it would
			// show every skill twice, so the plugin is kept. A named agent keeps
			// failing with the commands to run: --agents never changes delivery.
			item.CliMissing = true
			item.Delivery = DeliverySkills
			switch {
			case deps.PluginInstalled(ctx, a, scope):
				item.Delivery = DeliveryPlugin
				item.Scope = nativeScope
			default:
				// The skill files still serve every other project (global
				// scope) or the project's teammates (project scope), but a
				// plugin that does not cover this scope and applies here shows
				// every skill twice in this directory.
				item.ProjectPlugin = projectPluginActive(ctx, a)
			}
		default:
			item.Delivery = DeliveryPlugin
			item.Scope = nativeScope
		}
	}
	return item
}

// projectPluginActive reports whether the agent's own manifest has a databricks
// plugin record that applies in the current directory. Called after a global
// install found no machine-wide plugin, so a match is a project or local one:
// unlike manifestPluginActive for a project install, a local plugin counts,
// since its user sees both. An unreadable manifest or working directory
// reports false.
func projectPluginActive(ctx context.Context, a *agents.Agent) bool {
	cwd, err := os.Getwd()
	if err != nil {
		return false
	}
	active, err := a.DatabricksPluginActiveIn(ctx, cwd)
	return err == nil && active
}

// AgentOutcome is one agent's result after executePlan: how the databricks
// tools were delivered (or attempted), and, when the agent did not succeed, the
// failure category and a human-readable message for --output json. The category
// is what telemetry records; the message is local-only and never sent.
type AgentOutcome struct {
	Agent         *agents.Agent
	Delivery      Delivery
	Status        OutcomeStatus
	ErrorCategory protos.AitoolsErrorCategory // Unspecified when status == OutcomeInstalled
	Message       string                      // set when skipped or failed
	Recovery      string                      // next step for the user, when skipped or failed
}

type OutcomeStatus string

const (
	OutcomeInstalled OutcomeStatus = "installed"
	OutcomeSkipped   OutcomeStatus = "skipped"
	OutcomeFailed    OutcomeStatus = "failed"
	// OutcomeKept is an agent that already has the plugin and keeps it, because
	// its CLI is missing or --skills-only would put skill files next to it: it
	// is set up, though nothing was installed.
	OutcomeKept OutcomeStatus = "kept"
)

// ErrNoAgentSetUp is returned when no agent was set up: none was detected, or
// every agent in the plan was skipped or failed. The reason and recovery step
// are printed above it, so the message only has to make the exit code non-zero.
var ErrNoAgentSetUp = errors.New("nothing was installed; follow the steps above")

// errAgentsPartlySetUp is returned instead of ErrNoAgentSetUp when an agent
// that failed still got some of the skills, so the message does not claim that
// nothing was installed.
var errAgentsPartlySetUp = errors.New("some skills were not installed; follow the steps above")

// AgentErrors wraps failures that are already reported in the per-agent
// outcomes: those of agents named via --agents, and ErrNoAgentSetUp when no
// detected agent was set up. Wrapping lets the JSON and telemetry
// layers tell a per-agent failure apart from a top-level failure that has no
// per-agent entry, so each is surfaced exactly once.
type AgentErrors struct{ Err error }

func (e *AgentErrors) Error() string { return e.Err.Error() }

func (e *AgentErrors) Unwrap() error { return e.Err }

// cliMissingOutcome is the plugin outcome of an agent whose CLI is not on PATH:
// failed when it got skill files instead, kept when it already has the plugin.
func cliMissingOutcome(it AgentPlanItem, status OutcomeStatus) AgentOutcome {
	return AgentOutcome{
		Agent:         it.Agent,
		Delivery:      DeliveryPlugin,
		Status:        status,
		ErrorCategory: protos.AitoolsErrorCategoryCLINotOnPath,
		Message:       cliMissingReason(it),
	}
}

// skillsBatchRerun reports the invocation that retries the skills batch when
// it included an agent whose CLI is missing and the run named its agents (the
// picker selection). Re-running with that agent named would try its plugin,
// since --agents never changes delivery, so it re-runs the skills agents with
// --skills-only instead. ok is false when rerun already retries the batch.
func skillsBatchRerun(rerun InstallInvocation, skillsAgents []*agents.Agent, fallbackItems []AgentPlanItem) (InstallInvocation, bool) {
	if rerun.Agents == "" || len(fallbackItems) == 0 {
		return rerun, false
	}
	rerun.Agents = JoinAgentNames(skillsAgents)
	rerun.SkillsOnly = true
	return rerun, true
}

// skillsBatchError attaches the skillsBatchRerun recovery step to a failed
// skills batch. When there is no such step, the error is returned as is, and
// the caller attaches the step for the whole run.
func skillsBatchError(ctx context.Context, rerun InstallInvocation, skillsAgents []*agents.Agent, fallbackItems []AgentPlanItem, err error) error {
	batchRerun, ok := skillsBatchRerun(rerun, skillsAgents, fallbackItems)
	if !ok {
		return err
	}
	return WithRecovery(ctx, batchRerun, err)
}

// forgetStalePluginRecords drops the CLI's plugin records of plugin agents
// that were just given skill files, whether or not every file could be
// written: those whose CLI is missing, and those under --skills-only. They
// have no plugin (see PluginAlreadyInstalled and PlanItemFor), so a record
// left by a removal with the agent's own CLI is stale, and list and update
// would keep treating them as plugin agents and never refresh their skill
// files. The record is machine-wide, so with several Codex or Copilot homes it
// can also be the plugin of another home, whose own config still shows it; that
// plugin is then no longer known to list, update and uninstall. A later update
// in that home can add skill files next to its plugin because the skills-only
// choice is also machine-wide. The skills are already
// installed, so a failure here is only a warning.
func forgetStalePluginRecords(ctx context.Context, scope string, items []AgentPlanItem) {
	if len(items) == 0 {
		return
	}
	names := make([]string, len(items))
	for i, it := range items {
		names[i] = it.Agent.Name
	}
	if err := ForgetPluginInstalls(ctx, scope, names); err != nil {
		log.Warnf(ctx, "Could not drop stale plugin records for %s: %v", strings.Join(names, ", "), err)
	}
}

// executePlan carries out the plan and returns each agent's outcome. Skills
// installs, including those of agents whose CLI is missing, go through the
// existing skills path as one group. An agent whose plugin or skill files
// could not be installed is a warning, unless the agent was explicitly named
// via --agents, which is an error. A run that sets up no agent at all is an
// error too, so callers never mistake it for success. The per-agent recovery
// steps repeat rerun for the agent at hand. beforePlugins, when set, runs once
// before the first agent CLI does.
func executePlan(ctx context.Context, deps Deps, src ManifestSource, plan []AgentPlanItem, opts InstallOptions, rerun InstallInvocation, quiet bool, beforePlugins func()) ([]AgentOutcome, error) {
	deps = deps.withDefaults()
	var skillsAgents []*agents.Agent
	var skillsItems, fallbackItems, staleRecordItems, keptItems, pluginItems, skipItems []AgentPlanItem
	skillsExplicit := false
	// partlySetUp is set when a skills agent that failed got some skills.
	partlySetUp := false
	for _, it := range plan {
		switch it.Delivery {
		case DeliverySkills:
			skillsAgents = append(skillsAgents, it.Agent)
			skillsItems = append(skillsItems, it)
			skillsExplicit = skillsExplicit || it.Explicit
			if it.CliMissing {
				fallbackItems = append(fallbackItems, it)
			}
			if it.Agent.Plugin != nil {
				staleRecordItems = append(staleRecordItems, it)
			}
		case DeliveryPlugin:
			if it.CliMissing {
				keptItems = append(keptItems, it)
			} else {
				pluginItems = append(pluginItems, it)
			}
		case DeliverySkip:
			skipItems = append(skipItems, it)
		}
	}

	var outcomes []AgentOutcome
	var explicitErrs []error

	// The plugin could not be installed for these agents. Keep that in the
	// outcomes so telemetry still sees it; the skills outcome records the
	// fallback.
	for _, it := range fallbackItems {
		if !quiet {
			cmdio.LogString(ctx, cmdio.Yellow(ctx, skillsFallbackText(rerun, it)))
			if it.ProjectPlugin {
				cmdio.LogString(ctx, cmdio.Yellow(ctx, projectPluginWarning(opts.Scope, it)))
			}
		}
		outcomes = append(outcomes, cliMissingOutcome(it, OutcomeFailed))
	}

	for _, it := range keptItems {
		if !quiet {
			cmdio.LogString(ctx, cmdio.Yellow(ctx, pluginKeptText(rerun, it)))
		}
		// Raw skills an earlier run gave this agent would show every skill
		// twice next to the plugin, so remove them as a plugin install does.
		// This runs before the skills batch: a newer release there replaces the
		// recorded checksums, and older copies would then look user-modified
		// and stay. Only the agent's own records are proof enough: the CLI's
		// record outlives a removal with the agent's own CLI, so removing the
		// skills then would leave the agent with neither.
		if AgentRecordsPlugin(ctx, it.Agent, opts.Scope) {
			if err := deps.CleanupLegacy(ctx, it.Agent, opts.Scope); err != nil {
				log.Debugf(ctx, "Legacy skill cleanup for %s failed: %v", it.Agent.DisplayName, err)
			}
		}
		outcomes = append(outcomes, cliMissingOutcome(it, OutcomeKept))
	}

	// A skills install runs as a group; its failure is the command's top-level
	// error. Plugin agents don't depend on it, so they are still attempted.
	var skillsErr error
	if len(skillsAgents) > 0 {
		if !quiet {
			PrintInstallingFor(ctx, skillsAgents)
		}
		skillsErr = deps.InstallSkills(ctx, src, skillsAgents, opts)
		failed := map[*agents.Agent]AgentSkillsFailure{}
		if agentsErr, ok := errors.AsType[*AgentSkillsError](skillsErr); ok {
			// The skills were installed and recorded; only these agents did not
			// get them, so each is reported like a failed plugin agent.
			for _, f := range agentsErr.Failures {
				failed[f.Agent] = f
			}
			skillsErr = nil
		}
		if skillsErr == nil {
			for _, it := range skillsItems {
				f, ok := failed[it.Agent]
				if !ok {
					outcomes = append(outcomes, AgentOutcome{Agent: it.Agent, Delivery: DeliverySkills, Status: OutcomeInstalled})
					continue
				}
				reason := f.Reason()
				recovery := InstallRecovery(ctx, skillsAgentRerun(rerun, it), f.Err)
				if !quiet {
					cmdio.LogString(ctx, cmdio.Yellow(ctx, f.Notice()))
					cmdio.LogString(ctx, "  "+recovery)
				}
				outcomes = append(outcomes, AgentOutcome{
					Agent:         it.Agent,
					Delivery:      DeliverySkills,
					Status:        OutcomeFailed,
					ErrorCategory: ErrorCategory(f.Err),
					Message:       reason,
					Recovery:      recovery,
				})
				if it.Explicit {
					explicitErrs = append(explicitErrs, &DisplayError{Msg: it.Agent.DisplayName + ": " + reason, Err: f.Err})
				}
				partlySetUp = partlySetUp || f.Partial()
			}
			// A failed agent has no plugin either, and keeping its record would
			// keep update from refreshing the skill files it did get.
			forgetStalePluginRecords(ctx, opts.Scope, staleRecordItems)
		}
	}

	pluginCount := 0
	pluginsRecorded := false
	if len(pluginItems) > 0 {
		// Plugins install from the agent's marketplace, so the skills ref only
		// labels the recorded version. Record it as unknown when unresolved.
		ref := ""
		if rel, err := deps.ResolveRelease(ctx, opts.Scope); err != nil {
			log.Debugf(ctx, "Recording plugin version as unknown: %v", err)
		} else if rel.LookupErr != nil {
			log.Debugf(ctx, "Recording plugin version as unknown: %v", rel.LookupErr)
		} else {
			ref = rel.Ref
		}
		records := map[string]PluginRecord{}
		var failed []string
		if beforePlugins != nil {
			beforePlugins()
		}
		for _, it := range pluginItems {
			if !quiet {
				cmdio.LogString(ctx, fmt.Sprintf("Installing databricks plugin for %s...", it.Agent.DisplayName))
			}
			rec, err := deps.InstallPlugin(ctx, it.Agent, it.Scope, ref)
			if err != nil {
				reason, recovery := pluginFailureText(ctx, deps, rerun, it, err)
				if !quiet {
					cmdio.LogString(ctx, cmdio.Yellow(ctx, fmt.Sprintf("Skipped %s: %s", it.Agent.DisplayName, reason)))
					cmdio.LogString(ctx, "  "+recovery)
				}
				outcomes = append(outcomes, AgentOutcome{
					Agent:         it.Agent,
					Delivery:      DeliveryPlugin,
					Status:        OutcomeFailed,
					ErrorCategory: ErrorCategory(err),
					Message:       err.Error(),
					Recovery:      recovery,
				})
				if it.Explicit {
					explicitErrs = append(explicitErrs, &DisplayError{Msg: it.Agent.DisplayName + ": " + reason, Err: err})
				}
				failed = append(failed, it.Agent.Name)
				continue
			}
			records[it.Agent.Name] = rec
			pluginCount++
			outcomes = append(outcomes, AgentOutcome{Agent: it.Agent, Delivery: DeliveryPlugin, Status: OutcomeInstalled})
			// Remove any raw skills we previously dropped on this agent so the
			// plugin and leftover files don't surface the same skills twice.
			if err := deps.CleanupLegacy(ctx, it.Agent, opts.Scope); err != nil {
				log.Debugf(ctx, "Legacy skill cleanup for %s failed: %v", it.Agent.DisplayName, err)
			}
			if !quiet {
				cmdio.LogString(ctx, fmt.Sprintf("  %s  databricks plugin %s", it.Agent.DisplayName, VersionToken(rec.Version)))
			}
		}
		// Asking for the plugin ends an earlier --skills-only choice even when
		// the install fails, so update tries the plugin again. A successful
		// install ends it when the plugin is recorded.
		if len(failed) > 0 {
			if err := ForgetSkillsOnlyChoice(ctx, opts.Scope, failed); err != nil {
				log.Warnf(ctx, "Could not drop the --skills-only choice for %s: %v", strings.Join(failed, ", "), err)
			}
		}
		if len(records) > 0 && skillsErr != nil && hasUntrackedSkills(ctx, opts.Scope) {
			// Skills with no state file are on disk (an install that predates
			// state tracking, or an interrupted first install). A state file
			// holding only these plugins would hide those skills from update and
			// from the install's legacy checks, so leave recording to the next
			// install whose skills step succeeds.
			log.Debugf(ctx, "Not recording plugin installs: skills without install state are on disk")
		} else if len(records) > 0 {
			// After a skills failure the skills on disk stay at the old release,
			// so record the plugins without advancing state.Release.
			releaseRef := ref
			if skillsErr != nil {
				releaseRef = ""
			}
			if err := deps.RecordPlugins(ctx, opts.Scope, records, releaseRef); err != nil {
				// No skill to install is no failure of its own; report only the
				// record failure.
				if errors.Is(skillsErr, ErrNoSkillsResolved) {
					return outcomes, err
				}
				return outcomes, errors.Join(skillsBatchError(ctx, rerun, skillsAgents, fallbackItems, skillsErr), err)
			}
			pluginsRecorded = true
		}
	}

	for _, it := range skipItems {
		recovery := skipRecovery(rerun, it)
		if it.PluginRemoval != "" && !opts.SkillsOnly {
			// The caller did not ask for --skills-only (e.g. `apps init`), so
			// keep the working plugin without telling the user how to remove it.
			recovery = ""
		}
		if !quiet {
			cmdio.LogString(ctx, cmdio.Yellow(ctx, "Skipped "+it.Agent.DisplayName+": "+it.Reason))
			if recovery != "" {
				cmdio.LogString(ctx, "  "+recovery)
			}
		}
		outcome := AgentOutcome{
			Agent:         it.Agent,
			Delivery:      DeliverySkip,
			Status:        OutcomeSkipped,
			ErrorCategory: it.SkipErrorCategory,
			Message:       it.Reason,
			Recovery:      recovery,
		}
		// A detected agent that keeps the plugin it has is set up, as one
		// whose CLI is missing; a named one fails below.
		if it.PluginRemoval != "" && !it.Explicit {
			outcome.Delivery = DeliveryPlugin
			outcome.Status = OutcomeKept
		}
		outcomes = append(outcomes, outcome)
		if it.Explicit {
			explicitErrs = append(explicitErrs, fmt.Errorf("%s: %s", it.Agent.DisplayName, it.Reason))
		}
	}

	if pluginCount > 0 && !quiet {
		noun := "agent"
		if pluginCount != 1 {
			noun = "agents"
		}
		cmdio.LogString(ctx, fmt.Sprintf("Installed the plugin for %d %s.", pluginCount, noun))
	}

	// A release with no skill this CLI can install skips the skills agents when
	// the plan had plugin agents, installed or kept, so the plugin outcomes
	// decide the run. A --skills-only run with nothing else attempted keeps the
	// error. So does a run whose installed plugins were not recorded (skills
	// without install state are on disk): update and uninstall could not
	// manage them.
	if errors.Is(skillsErr, ErrNoSkillsResolved) && (len(pluginItems) > 0 || len(keptItems) > 0) && (pluginCount == 0 || pluginsRecorded) {
		batchRerun, _ := skillsBatchRerun(rerun, skillsAgents, fallbackItems)
		recovery := InstallRecovery(ctx, batchRerun, skillsErr)
		names := make([]string, len(skillsAgents))
		for i, a := range skillsAgents {
			names[i] = a.DisplayName
			outcomes = append(outcomes, AgentOutcome{Agent: a, Delivery: DeliverySkills, Status: OutcomeSkipped, ErrorCategory: ErrorCategory(skillsErr), Message: skillsErr.Error(), Recovery: recovery})
		}
		if !quiet {
			cmdio.LogString(ctx, cmdio.Yellow(ctx, "Skipped "+strings.Join(names, ", ")+": "+skillsErr.Error()))
			cmdio.LogString(ctx, "  "+recovery)
		}
		if skillsExplicit {
			explicitErrs = append(explicitErrs, &DisplayError{Msg: strings.Join(names, ", ") + ": " + skillsErr.Error(), Err: skillsErr})
		}
		skillsErr = nil
	}

	// The skills error has no per-agent entry, so it stays the top-level error;
	// explicit per-agent failures are already in their outcomes.
	if skillsErr != nil {
		return outcomes, skillsBatchError(ctx, rerun, skillsAgents, fallbackItems, skillsErr)
	}
	if len(explicitErrs) > 0 {
		return outcomes, &AgentErrors{Err: errors.Join(explicitErrs...)}
	}
	if !anyInstalled(outcomes) {
		if partlySetUp {
			return outcomes, &AgentErrors{Err: errAgentsPartlySetUp}
		}
		return outcomes, &AgentErrors{Err: ErrNoAgentSetUp}
	}
	return outcomes, nil
}

// JoinAgentNames is the --agents value that names targetAgents.
func JoinAgentNames(targetAgents []*agents.Agent) string {
	names := make([]string, len(targetAgents))
	for i, a := range targetAgents {
		names[i] = a.Name
	}
	return strings.Join(names, ",")
}
