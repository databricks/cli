package installer

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/databricks/cli/libs/agent"
	"github.com/databricks/cli/libs/aitools/installer/consent"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/skills"
	"github.com/databricks/cli/libs/telemetry"
	"github.com/databricks/cli/libs/telemetry/protos"
	"github.com/databricks/databricks-sdk-go/useragent"
	"golang.org/x/mod/semver"
)

const (
	// defaultGateTimeout bounds the gate lookup, one compatibility manifest
	// fetch. Every machine pays it at most once a day (or on a new version)
	// while the gate is off, and a machine that cannot reach the manifest
	// waits this long after its command finished, so it is kept short. A
	// failed lookup waits checkInterval before trying again.
	defaultGateTimeout = time.Second

	// defaultInstallTimeout bounds the install or update that follows a
	// command the user ran for something else, which runs an agent CLI only to
	// update a recorded plugin (see updatePlugins). One that runs out of time
	// counts as a failed attempt and is retried on a later run, which skips the
	// skills and plugins this one recorded.
	// It is the same for every caller (a terminal, a script, a coding agent's
	// tool call), so that a slow link gets the tools where nobody watches, and
	// it bounds how long a stalled source holds a finished command open. The
	// install after a yes at login has no such bound: the user asked for it
	// and watches it. A later run that finishes that install has the bound.
	defaultInstallTimeout = 60 * time.Second

	// defaultInstallNoticeDelay is how long the install or update after a
	// command runs before it says so on stderr: a fast one stays as quiet as
	// the command.
	defaultInstallNoticeDelay = 2 * time.Second

	// autoInstallNoticeCommands is the end of the notice: how to turn
	// auto-install off and how to remove what it installed.
	autoInstallNoticeCommands = "Turn off: databricks aitools auto-install disable. Remove: databricks aitools uninstall"
)

// skipOutcomes are the reported outcomes of the skips that settle a version.
var skipOutcomes = map[reason]protos.AitoolsAutoInstallOutcome{
	reasonSkippedCI:     protos.AitoolsAutoInstallOutcomeSkippedCI,
	reasonSkippedOptOut: protos.AitoolsAutoInstallOutcomeSkippedOptOut,
}

// AutoUpdater installs Databricks AI tools for the coding agents on this
// machine, or updates an existing installation, at most once a day or on the
// first run of a new CLI version, once the user agreed to it (see
// consent.Status). It asks nothing, never fails the command and never writes
// to stdout. On stderr it prints one line on what it did; why it skipped or
// failed goes only to the debug log. It is agnostic of Cobra and OS signals:
// callers filter exempt commands before calling Run and stop an in-flight Run
// by canceling ctx. Only main.go makes one.
//
// Every run stays within the install timeout. It runs an agent CLI only to
// update a plugin that the installation records (see updatePlugins), and only
// where agent CLIs can be stopped (see AgentCLIsStoppable). A run that
// finishes the install after a yes at login when it did not finish runs no
// agent CLI: it leaves the agents that install was to give a plugin for a
// later `databricks aitools install` (see PlanGlobal).
//
// The zero AutoUpdater is the production one: each zero field gets its
// production default when Run starts. Tests set the fields they replace.
type AutoUpdater struct {
	// Now is the clock; nil is time.Now.
	Now func() time.Time
	// GateOn looks up the remote gate; nil is the package's GateOn.
	GateOn func(ctx context.Context, version string) (bool, error)
	// RootInUserHome reports whether the CLI runs as root in a user's home;
	// nil is the package's RootInUserHome.
	RootInUserHome func(context.Context) bool
	// NewID draws the ID of a machine that has none; nil is the package's
	// NewID.
	NewID func() string
	// AgentCLIsStoppable reports whether the update may run agent CLIs to
	// update plugins; nil reports the package's AgentCLIsStoppable.
	AgentCLIsStoppable func() bool
	// GateTimeout bounds the gate lookup, InstallTimeout the install or the
	// update, and InstallNoticeDelay is how long the install or the update
	// runs before it prints what it does. Zero is the default.
	GateTimeout, InstallTimeout, InstallNoticeDelay time.Duration
	// Deps are the operations of the install and the update; a nil operation
	// is the real one.
	Deps Deps
}

// autoUpdater is an AutoUpdater with its defaults resolved.
type autoUpdater struct {
	now                func() time.Time
	gateOn             func(ctx context.Context, version string) (bool, error)
	rootInUserHome     func(context.Context) bool
	newID              func() string
	agentCLIsStoppable bool
	gateTimeout        time.Duration
	installTimeout     time.Duration
	installNoticeDelay time.Duration
	deps               Deps
}

// resolve returns u with each zero field replaced by its production default.
func (u AutoUpdater) resolve() *autoUpdater {
	r := &autoUpdater{
		now:                u.Now,
		gateOn:             u.GateOn,
		rootInUserHome:     u.RootInUserHome,
		newID:              u.NewID,
		agentCLIsStoppable: AgentCLIsStoppable,
		gateTimeout:        cmp.Or(u.GateTimeout, defaultGateTimeout),
		installTimeout:     cmp.Or(u.InstallTimeout, defaultInstallTimeout),
		installNoticeDelay: cmp.Or(u.InstallNoticeDelay, defaultInstallNoticeDelay),
		deps:               u.Deps.withDefaults(),
	}
	if r.now == nil {
		r.now = time.Now
	}
	if r.gateOn == nil {
		r.gateOn = GateOn
	}
	if r.rootInUserHome == nil {
		r.rootInUserHome = RootInUserHome
	}
	if r.newID == nil {
		r.newID = NewID
	}
	if u.AgentCLIsStoppable != nil {
		r.agentCLIsStoppable = u.AgentCLIsStoppable()
	}
	return r
}

// Run installs or updates the tools when a run is due, in three phases: the
// gate decides whether a run starts, the check finds what the installation
// needs, and the update installs or updates it.
//
// Canceling ctx stops the run: a run canceled before it takes the run lock,
// looks the remote gate up or counts the attempt does none of them, and what
// a run completed is saved with context.WithoutCancel(ctx). The agent CLIs it
// runs would outlive this process if a signal ended it: neither Ctrl+C nor the
// terminal closing reaches them (see process.BackgroundInSession). So the
// caller must cancel ctx on Ctrl+C, a request to terminate or the terminal
// closing: a running agent CLI then stops with its descendants, and Run
// returns. The caller then ends the CLI by the signal, so that the shell stops
// the script, loop or command list that ran the command, as it would have
// without auto-install.
//
// Run returns nil when nothing failed, an interruption error when ctx was
// canceled, or the error (or recovered panic) that stopped the run. Non-signal
// failures are also recorded to the debug log and telemetry, so production
// callers such as main.go may ignore the returned error.
func (u AutoUpdater) Run(ctx context.Context) error {
	return u.resolve().run(ctx)
}

func (u *autoUpdater) run(ctx context.Context) (err error) {
	// A run that does not notice agents (DATABRICKS_NOT_AN_AGENT) installs
	// nothing and asks nothing, so an eval baseline keeps its machine as it is.
	if skills.AgentFeaturesDisabled(ctx) || agent.NotAnAgent(ctx) {
		return nil
	}
	defer func() {
		if r := recover(); r != nil {
			log.Debugf(ctx, "auto-install: panic: %v", r)
			err = fmt.Errorf("auto-install: panic: %v", r)
		}
	}()
	r, err := u.gate(ctx)
	if r == nil {
		return err
	}
	defer r.unlock()
	// The event reports the latest release that the install's own lookup
	// resolved (see releasesAfter).
	ctx = skills.WithLatestReleaseMemo(ctx)
	plan, due, err := r.check(ctx)
	if !due {
		return err
	}
	return r.update(ctx, plan)
}

func (u *autoUpdater) collectInputs(ctx context.Context) inputs {
	return inputs{
		Environment: ReadEnvironment(ctx, u.rootInUserHome),
		Now:         u.now(),
	}
}

// gate is the first phase of a run. A run starts when no global install ran in
// this execution (see WithInstallRecord), the environment allows it, the user
// consented, a run is due, no other process runs one, the remote gate is on,
// and the machine is out of the holdout. gate returns the run, which holds the
// run lock, or nil when no run starts.
func (u *autoUpdater) gate(ctx context.Context) (*autoRun, error) {
	if ctx.Err() != nil {
		return nil, errInterrupted
	}
	if globalInstallRan(ctx) {
		log.Debugf(ctx, "auto-install: skipped: the command ran a global install")
		return nil, nil
	}
	in := u.collectInputs(ctx)
	// What never auto-installs skips before the state is read, and without a
	// log line: these are most runs. Root in a user's home is rare, and a user
	// who always runs the CLI under sudo needs a way to see why nothing
	// installs, so it logs.
	if r := checkEnvironment(in); r != "" {
		if r == reasonRootInUserHome {
			log.Debugf(ctx, "auto-install: skipped: %s", r)
		}
		return nil, nil
	}
	var err error
	in.State, err = consent.Load(ctx)
	if err != nil {
		log.Debugf(ctx, "auto-install: skipped: %v", err)
		return nil, err
	}
	consentExistingInstall(ctx, &in)
	decision := checkState(in)
	if decision.Action == actionSkip {
		log.Debugf(ctx, "auto-install: skipped: %s", decision.Reason)
		return nil, nil
	}
	// A machine with no coding agent skips before the lock and the gate
	// lookup: the gate changes nothing for it, and such machines (containers,
	// job pods) often have no route to the manifest and a home directory that
	// keeps no state, so they would wait for the lookup on every run. The
	// version is not settled, so an agent set up later is still found.
	if decision.Action == actionNeedsGate {
		plan, err := PlanGlobal(quietContext(ctx), u.deps, in.State, false)
		if err == nil && plan.Skip == protos.AitoolsAutoInstallOutcomeSkippedNoAgents {
			log.Debugf(ctx, "auto-install: skipped: %s", plan.SkipWhy)
			return nil, nil
		}
	}
	// Ctrl+C during the checks stops the run before it takes the lock.
	if ctx.Err() != nil {
		return nil, errInterrupted
	}
	unlock, ok := consent.TryLock(ctx)
	if !ok {
		log.Debugf(ctx, "auto-install: skipped: another CLI process is running it")
		return nil, nil
	}
	handedOff := false
	defer func() {
		if !handedOff {
			unlock()
		}
	}()
	r, err := u.gateLocked(ctx, in)
	if r == nil {
		return nil, err
	}
	r.unlock = unlock
	handedOff = true
	return r, nil
}

// gateLocked runs the checks of gate that need the run lock, on the state
// read again under it: another process may have finished a run since the
// state was read.
func (u *autoUpdater) gateLocked(ctx context.Context, in inputs) (*autoRun, error) {
	var err error
	in.State, err = consent.Load(ctx)
	if err != nil {
		log.Debugf(ctx, "auto-install: skipped: %v", err)
		return nil, err
	}
	// Planning before the lock took time; the run is decided from here.
	in.Now = u.now()
	id := in.State.ID
	if id == "" {
		// Saved before it decides anything, so the bucket the run decides
		// with is the stored one.
		id, err = consent.EnsureID(ctx, u.newID())
		if err != nil {
			log.Debugf(ctx, "auto-install: skipped: could not save the state: %v", err)
			return nil, err
		}
	}
	inHoldout := InHoldout(id)
	r := &autoRun{
		updater:     u,
		version:     in.Version,
		id:          id,
		arm:         holdoutArm(inHoldout),
		interactive: cmdio.HasTerminal(ctx) && useragent.AgentProvider() == "",
		now:         in.Now,
		prior:       in.State,
	}
	decision := checkState(in)
	switch decision.Action {
	case actionSkip:
		// Another process settled the version or recorded a failed attempt
		// while this one waited.
		log.Debugf(ctx, "auto-install: skipped: %s", decision.Reason)
		return nil, nil
	case actionSettle:
		r.settle(ctx, skipOutcomes[decision.Reason])
		return nil, nil
	case actionNeedsGate:
	}
	// The gate costs a manifest lookup, so it is resolved only when it is
	// what decides the run. Ctrl+C before the lookup stops the run without it,
	// and records no gate failure.
	if ctx.Err() != nil {
		return nil, errInterrupted
	}
	on, err := u.lookupGate(ctx, in.Version)
	if err != nil {
		// The gate is unknown. A machine that cannot reach the manifest (no
		// route to GitHub) would wait for the lookup after every command, so
		// no other attempt runs until checkInterval passes (or a newer CLI
		// runs). The feature may be off, so nothing is reported.
		log.Debugf(ctx, "auto-install: could not resolve the gate, waiting before retrying: %v", err)
		if recErr := recordGateFailure(context.WithoutCancel(ctx), in.Version, id, in.Now); recErr != nil {
			log.Debugf(ctx, "auto-install: could not save the state: %v", recErr)
		}
		return nil, err
	}
	switch checkRollout(on, inHoldout) {
	case rolloutGateOff:
		// The feature is not launched, so the skip is not reported.
		log.Debugf(ctx, "auto-install: skipped: %s", reasonGateOff)
		if recErr := settleState(context.WithoutCancel(ctx), in.Version, id, in.Now); recErr != nil {
			log.Debugf(ctx, "auto-install: could not save the state: %v", recErr)
		}
		return nil, nil
	case rolloutHoldout:
		r.settle(ctx, protos.AitoolsAutoInstallOutcomeSkippedHoldout)
		return nil, nil
	case rolloutRun:
	}
	return r, nil
}

// lookupGate looks the gate up for version. Canceling ctx ends the lookup,
// which then fails.
func (u *autoUpdater) lookupGate(ctx context.Context, version string) (bool, error) {
	gateCtx, cancel := context.WithTimeout(ctx, u.gateTimeout)
	on, err := u.gateOn(gateCtx, version)
	cancel()
	if err == nil && ctx.Err() != nil {
		// An interrupted lookup can still answer, from a manifest cached
		// earlier. The user asked the CLI to stop, so the run ends here like
		// one whose lookup failed.
		err = errInterrupted
	}
	return on, err
}

// autoRun is a run that passed the gate, and what its outcome is reported
// with. It holds the run lock until unlock.
type autoRun struct {
	updater *autoUpdater
	version string
	id      string
	arm     protos.AitoolsHoldoutArm
	// interactive is set when a person may be at the terminal: there is one,
	// and no coding agent is detected.
	interactive bool
	// now is the time the run was decided at.
	now time.Time
	// prior is the state read under the run lock.
	prior  consent.State
	unlock func()
	// attempt is the number of the attempt that check records.
	attempt int
	// fromRelease, toRelease and latestRelease are the skills releases the
	// event reports (see protos.AitoolsAutoInstallEvent), set by check and
	// update.
	fromRelease, toRelease, latestRelease string
}

// autoResult is what one auto-install attempt did.
type autoResult struct {
	// outcome is the reported outcome of an attempt that did not fail.
	outcome protos.AitoolsAutoInstallOutcome
	// updated is set when an existing installation was updated.
	updated bool
	// agents names the agents that got new or updated tools.
	agents []string
	// unfinished is set when a first install was refused the skills after
	// it left something behind: an agent did not get its tools.
	unfinished bool
	// pluginErr holds the failed plugin updates of an update (see
	// updatePlugins). It fails the attempt, and what the run changed is still
	// reported.
	pluginErr error
	// noticeShown is set when the run printed installingNotice, which the
	// attempt then ends with the outcome.
	noticeShown bool
}

// check is the second phase of a run: it finds what the global installation
// needs, and records the run as an attempt. due is false when the
// installation needs nothing or the user opted out since gate read the state
// (both settle the run), or when the check failed or ctx was canceled.
func (r *autoRun) check(ctx context.Context) (plan GlobalPlan, due bool, err error) {
	r.attempt = nextAttempt(r.prior, r.version, r.now)
	plan, planErr := PlanGlobal(quietContext(ctx), r.updater.deps, r.prior, false)
	// Ctrl+C before the attempt is counted stops the run without counting it.
	if ctx.Err() != nil {
		return GlobalPlan{}, false, errInterrupted
	}
	if planErr == nil {
		r.fromRelease = releaseForTelemetry(plan.SkillsRelease)
	}
	// Count the attempt before making it: an attempt that never finishes (the
	// process is killed) still counts, and a state that cannot be saved stops
	// auto-install instead of retrying it on every run.
	started, err := startAttempt(ctx, r.version, r.attempt, r.id, r.now)
	if err != nil {
		log.Debugf(ctx, "auto-install: skipped: could not save the state: %v", err)
		return GlobalPlan{}, false, err
	}
	if !started {
		// The user opted out after this run read the state.
		r.settle(ctx, protos.AitoolsAutoInstallOutcomeSkippedOptOut)
		return GlobalPlan{}, false, nil
	}
	if planErr != nil {
		return GlobalPlan{}, false, r.fail(ctx, planErr)
	}
	if plan.Skip != "" {
		log.Debugf(ctx, "auto-install: nothing to do: %s", plan.SkipWhy)
		r.toRelease, r.latestRelease = releasesAfter(ctx, plan.Dir, plan.Skip)
		r.settle(ctx, plan.Skip)
		return GlobalPlan{}, false, nil
	}
	return plan, true, nil
}

// update is the third phase of a run: it makes the first install of plan (or
// finishes one that stopped partway), or updates the installed tools, and
// settles the run on completion or records a failed attempt on failure.
func (r *autoRun) update(ctx context.Context, plan GlobalPlan) error {
	result, err := r.updater.repairOrUpdate(ctx, quietContext(ctx), plan)
	if err != nil {
		err = r.fail(ctx, err)
		if result.noticeShown {
			cmdio.LogString(ctx, closingNotice(plan, true))
		}
		return err
	}
	if result.pluginErr != nil {
		// The skill files and plugins it updated stay updated; the retry
		// updates the plugins that are still out of date. A failed attempt
		// reports no release after it.
		err = r.fail(ctx, result.pluginErr)
	} else {
		r.toRelease, r.latestRelease = releasesAfter(ctx, plan.Dir, result.outcome)
		if result.unfinished {
			r.settleUnfinished(ctx, result.outcome)
		} else {
			r.settle(ctx, result.outcome)
		}
	}
	switch {
	case result.outcome == protos.AitoolsAutoInstallOutcomeInstalled && len(result.agents) > 0:
		printInstallNotice(ctx, result)
	case result.noticeShown:
		cmdio.LogString(ctx, closingNotice(plan, err != nil))
	}
	return err
}

// fail reports the attempt of r as failed with err, and returns err.
func (r *autoRun) fail(ctx context.Context, err error) error {
	outcome := protos.AitoolsAutoInstallOutcomeFailed
	if r.attempt >= maxAttempts {
		outcome = protos.AitoolsAutoInstallOutcomeRetriesExhausted
	}
	log.Debugf(ctx, "auto-install: attempt %d of %d failed: %v", r.attempt, maxAttempts, err)
	r.report(ctx, outcome, ErrorCategory(err))
	return err
}

// repairOrUpdate carries out plan for a run that follows a command the user
// ran for something else, within the install timeout: it makes the first
// install of plan, or updates the installed tools. Once it has run for the
// install notice delay it says on stderr (through ctx) what it does. qctx is
// the quiet context the install runs in.
//
// Canceling ctx, as Ctrl+C does, stops the install: the installer records
// the skills it finished, and the attempt fails with the interrupted category,
// so a later run retries it after the usual wait.
func (u *autoUpdater) repairOrUpdate(ctx, qctx context.Context, plan GlobalPlan) (autoResult, error) {
	runCtx, cancel := context.WithTimeout(qctx, u.installTimeout)
	defer cancel()
	stopNotice := noticeAfter(ctx, u.installNoticeDelay, installingNotice(plan))
	var result autoResult
	var err error
	if plan.Installed != nil {
		result, err = u.updateGlobal(runCtx, plan)
	} else {
		result, err = u.repair(runCtx, plan)
	}
	shown := stopNotice()
	if ctx.Err() != nil {
		// The signal ends the CLI, so the line is left as it is.
		log.Debugf(ctx, "auto-install: stopped: %v", ctx.Err())
		return autoResult{}, WithErrorCategory(errInterrupted, protos.AitoolsErrorCategoryCommandInterrupted)
	}
	result.noticeShown = shown
	return result, err
}

// repair makes the first install of plan, or finishes one that stopped
// partway, under the run lock of the auto-updater.
func (u *autoUpdater) repair(ctx context.Context, plan GlobalPlan) (autoResult, error) {
	res, err := plan.FirstInstaller(callerAutoUpdater, u.deps).install(ctx)
	var names []string
	for _, o := range res.Outcomes {
		if o.Status == OutcomeInstalled {
			names = append(names, o.Agent.DisplayName)
		}
	}
	if _, refused := errors.AsType[*RefusedError](err); refused {
		// The installed skills are newer than the release this CLI would
		// install (the downgrade guard), or a skills agent's directory has an
		// entry named after a skill to install that the user or another tool
		// put there. Retrying immediately changes nothing: a later run (after
		// checkInterval or on a newer CLI) tries again, and installs once a
		// newer release is out or the user has moved that entry out of the
		// agent's skills directory.
		//
		// The first install stays unfinished only when this attempt or an
		// earlier one left something behind (see firstInstall.finish).
		log.Debugf(ctx, "auto-install: kept the installed tools: %v", err)
		outcome := protos.AitoolsAutoInstallOutcomeKept
		if len(names) > 0 {
			outcome = protos.AitoolsAutoInstallOutcomeInstalled
		}
		return autoResult{outcome: outcome, agents: names, unfinished: res.Unfinished}, nil
	}
	if err != nil && TopLevelFailure(err) == nil {
		// Reported per agent: take the category from the outcomes, as install does.
		err = WithErrorCategory(err, FirstFailureCategory(res.Outcomes))
	}
	return autoResult{outcome: protos.AitoolsAutoInstallOutcomeInstalled, agents: names, unfinished: res.Unfinished}, err
}

// updateGlobal updates the installed global tools of plan: the skill files
// first, so that slow plugin updates cannot use up their time, then the
// plugins. A failed skill update is the error, and no plugin is updated; a
// failed plugin update is the pluginErr of the result, so that the changes of
// the run are still reported.
func (u *autoUpdater) updateGlobal(ctx context.Context, plan GlobalPlan) (autoResult, error) {
	// The skill files and the plugins share the run's latest-release lookup
	// (see run).
	result, err := u.updateGlobalSkills(ctx, plan)
	if err != nil {
		return autoResult{}, err
	}
	updated, err := u.updatePlugins(ctx, plan.Dir)
	result.pluginErr = err
	if len(updated) > 0 {
		result.outcome = protos.AitoolsAutoInstallOutcomeInstalled
		result.updated = true
		result.agents = append(result.agents, updated...)
	}
	return result, nil
}

// installingNotice is the line repairOrUpdate prints when the install or the
// update takes a while.
func installingNotice(plan GlobalPlan) string {
	if plan.Installed != nil {
		return "Updating Databricks AI tools for your coding agents..."
	}
	var names []string
	for _, a := range plan.NewAgents() {
		names = append(names, a.DisplayName)
	}
	return "Installing Databricks AI tools for " + joinWithAnd(names) + "..."
}

// closingNotice is the line that ends installingNotice for a run that showed
// it and gave no agent new tools, so that no progress line is left open:
// failed reports whether the attempt failed.
func closingNotice(plan GlobalPlan, failed bool) string {
	switch {
	case plan.Installed == nil:
		return "Databricks AI tools were not installed; a later command tries again."
	case failed:
		return "Databricks AI tools were not updated; a later command tries again."
	default:
		return "Databricks AI tools are up to date."
	}
}

// noticeAfter prints line on stderr once delay has passed, unless the
// returned function is called first. Once that function returns, the line is
// either printed or never will be, and stop reports which.
func noticeAfter(ctx context.Context, delay time.Duration, line string) (stop func() (shown bool)) {
	done := make(chan struct{})
	exited := make(chan struct{})
	shown := false
	go func() {
		defer close(exited)
		t := time.NewTimer(delay)
		defer t.Stop()
		select {
		case <-t.C:
			cmdio.LogString(ctx, line)
			shown = true
		case <-done:
		}
	}()
	return func() bool {
		close(done)
		<-exited
		return shown
	}
}

// settle records the version as done and reports outcome.
func (r *autoRun) settle(ctx context.Context, outcome protos.AitoolsAutoInstallOutcome) {
	log.Debugf(ctx, "auto-install: %s", strings.ToLower(string(outcome)))
	if err := settleState(context.WithoutCancel(ctx), r.version, r.id, r.now); err != nil {
		log.Debugf(ctx, "auto-install: could not save the state: %v", err)
	}
	r.report(ctx, outcome, protos.AitoolsErrorCategoryUnspecified)
}

// settleUnfinished settles the cycle as settle does, but keeps the first
// install unfinished: it was refused the skills, so a later run finishes
// it as a first install instead of updating what it recorded.
func (r *autoRun) settleUnfinished(ctx context.Context, outcome protos.AitoolsAutoInstallOutcome) {
	log.Debugf(ctx, "auto-install: %s, the first install is unfinished", strings.ToLower(string(outcome)))
	if err := recordUnfinished(context.WithoutCancel(ctx), r.version, r.id, r.now); err != nil {
		log.Debugf(ctx, "auto-install: could not save the state: %v", err)
	}
	r.report(ctx, outcome, protos.AitoolsErrorCategoryUnspecified)
}

// report buffers the auto-install event; cmd/root uploads it at exit when the
// command resolved auth.
func (r *autoRun) report(ctx context.Context, outcome protos.AitoolsAutoInstallOutcome, category protos.AitoolsErrorCategory) {
	if category == protos.AitoolsErrorCategoryUnspecified {
		category = ""
	}
	telemetry.Log(ctx, protos.DatabricksCliLog{
		AitoolsAutoInstallEvent: &protos.AitoolsAutoInstallEvent{
			Outcome:       outcome,
			HoldoutArm:    r.arm,
			Interactive:   r.interactive,
			ErrorCategory: category,
			FromRelease:   r.fromRelease,
			ToRelease:     r.toRelease,
			LatestRelease: r.latestRelease,
		},
	})
}

// releasesAfter returns the releases that the event of an attempt that did
// not fail reports after it: the skills release that the global install state
// in dir records for INSTALLED and UP_TO_DATE, and the skills repo's latest release
// when the install looked it up and resolved it. It makes no request of its
// own: the latest release is the one the install's lookup left in the memo of
// ctx, so a plan that changes nothing, a pin and a failed lookup report none.
func releasesAfter(ctx context.Context, dir string, outcome protos.AitoolsAutoInstallOutcome) (toRelease, latestRelease string) {
	if outcome == protos.AitoolsAutoInstallOutcomeInstalled || outcome == protos.AitoolsAutoInstallOutcomeUpToDate {
		state, err := LoadState(dir)
		if err != nil {
			log.Debugf(ctx, "auto-install: could not read the install state: %v", err)
		} else {
			toRelease = releaseForTelemetry(RecordedSkillsRelease(state))
		}
	}
	return toRelease, releaseForTelemetry(skills.LatestReleaseLookedUp(ctx))
}

// releaseForTelemetry returns ref as <major>.<minor>.<patch>, the form of the
// release fields of the auto-install event, or "" when ref is no release of
// that form: a branch or commit that DATABRICKS_SKILLS_REF names, a
// prerelease, or a version with build metadata.
func releaseForTelemetry(ref string) string {
	v := "v" + strings.TrimPrefix(ref, "v")
	if !semver.IsValid(v) || semver.Canonical(v) != v || semver.Prerelease(v) != "" {
		return ""
	}
	return strings.TrimPrefix(v, "v")
}

func holdoutArm(inHoldout bool) protos.AitoolsHoldoutArm {
	if inHoldout {
		return protos.AitoolsHoldoutArmHoldout
	}
	return protos.AitoolsHoldoutArmTreatment
}

// printInstallNotice prints the one line that says which agents got new or
// updated tools, and how to turn auto-install off or remove them.
func printInstallNotice(ctx context.Context, result autoResult) {
	verb := "Installed"
	if result.updated {
		verb = "Updated"
	}
	cmdio.LogString(ctx, fmt.Sprintf("%s Databricks AI tools for %s. %s", verb, strings.Join(result.agents, ", "), autoInstallNoticeCommands))
}

// joinWithAnd joins names as a sentence lists them: "a", "a and b",
// "a, b, and c". A first install has at least one new agent.
func joinWithAnd(names []string) string {
	switch len(names) {
	case 0:
		return ""
	case 1:
		return names[0]
	case 2:
		return names[0] + " and " + names[1]
	}
	last := len(names) - 1
	return strings.Join(names[:last], ", ") + ", and " + names[last]
}
