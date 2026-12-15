package installer

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/databricks/cli/libs/agent"
	"github.com/databricks/cli/libs/aitools/installer/consent"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/process"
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
	// command the user ran for something else, which runs no agent CLI (see
	// Updater.SkillsOnly). One that runs out of time counts as a failed attempt
	// and is retried on a later run, which skips the skills this one recorded.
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

// errInterrupted is why a run stopped when it caught a signal.
var errInterrupted = errors.New("interrupted")

// AutoUpdater installs Databricks AI tools for the coding agents on this
// machine, or updates an existing installation, at most once a day or on the
// first run of a new CLI version, once the user agreed to it (see
// consent.Status). It asks nothing, never fails the command and never writes
// to stdout. On stderr it prints one line on what it did; why it skipped or
// failed goes only to the debug log. It is agnostic of Cobra: callers filter
// exempt commands before calling Run. Only main.go makes one.
//
// Every run stays within the install timeout and runs no agent CLI, also a
// run that finishes the install after a yes at login when it did not finish:
// it leaves the agents that install was to give a plugin for a later
// `databricks aitools install` (see PlanGlobal).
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
	// NotifyInterrupt catches the signals that stop the gate lookup and the
	// install or update; nil is process.NotifyInterrupt.
	NotifyInterrupt func(ctx context.Context, sigs ...os.Signal) (context.Context, func() os.Signal)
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
	notifyInterrupt    func(ctx context.Context, sigs ...os.Signal) (context.Context, func() os.Signal)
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
		notifyInterrupt:    u.NotifyInterrupt,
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
	if r.notifyInterrupt == nil {
		r.notifyInterrupt = process.NotifyInterrupt
	}
	return r
}

// Run installs or updates the tools when a run is due, in three phases: the
// gate decides whether a run starts, the check finds what the installation
// needs, and the update installs or updates it.
//
// It returns the signal that stopped it, if one did: Ctrl+C, a request to
// terminate or the terminal closing during the gate lookup or during the
// install or update. It records what it must first (the install records the
// skills it finished). The caller then ends the CLI by the signal, so that the
// shell stops the script, loop or command list that ran the command, as it
// would have without auto-install.
func (u AutoUpdater) Run(ctx context.Context) os.Signal {
	return u.resolve().run(ctx)
}

func (u *autoUpdater) run(ctx context.Context) (sig os.Signal) {
	// A run that does not notice agents (DATABRICKS_NOT_AN_AGENT) installs
	// nothing and asks nothing, so an eval baseline keeps its machine as it is.
	if skills.AgentFeaturesDisabled(ctx) || agent.NotAnAgent(ctx) {
		return nil
	}
	defer func() {
		if r := recover(); r != nil {
			log.Debugf(ctx, "auto-install: panic: %v", r)
			sig = nil
		}
	}()
	r, sig := u.gate(ctx)
	if r == nil {
		return sig
	}
	defer r.unlock()
	// The event reports the latest release that the install's own lookup
	// resolved (see releasesAfter).
	ctx = skills.WithLatestReleaseMemo(ctx)
	plan, due := r.check(ctx)
	if !due {
		return nil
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
// run lock, or nil when no run starts, with the signal that stopped the gate
// lookup, if one did.
func (u *autoUpdater) gate(ctx context.Context) (*autoRun, os.Signal) {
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
		return nil, nil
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
	r, sig := u.gateLocked(ctx, in)
	if r == nil {
		return nil, sig
	}
	r.unlock = unlock
	handedOff = true
	return r, nil
}

// gateLocked runs the checks of gate that need the run lock, on the state
// read again under it: another process may have finished a run since the
// state was read.
func (u *autoUpdater) gateLocked(ctx context.Context, in inputs) (*autoRun, os.Signal) {
	var err error
	in.State, err = consent.Load(ctx)
	if err != nil {
		log.Debugf(ctx, "auto-install: skipped: %v", err)
		return nil, nil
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
			return nil, nil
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
	// what decides the run.
	on, sig, err := u.lookupGate(ctx, in.Version)
	if err != nil {
		// The gate is unknown. A machine that cannot reach the manifest (no
		// route to GitHub) would wait for the lookup after every command, so
		// no other attempt runs until checkInterval passes (or a newer CLI
		// runs). The feature may be off, so nothing is reported.
		log.Debugf(ctx, "auto-install: could not resolve the gate, waiting before retrying: %v", err)
		if recErr := recordGateFailure(ctx, in.Version, id, in.Now); recErr != nil {
			log.Debugf(ctx, "auto-install: could not save the state: %v", recErr)
		}
		return nil, sig
	}
	switch checkRollout(on, inHoldout) {
	case rolloutGateOff:
		// The feature is not launched, so the skip is not reported.
		log.Debugf(ctx, "auto-install: skipped: %s", reasonGateOff)
		if recErr := settleState(ctx, in.Version, id, in.Now); recErr != nil {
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

// lookupGate looks the gate up for version. Ctrl+C, a request to terminate or
// the terminal closing ends the lookup, which then fails, and the signal is
// returned for the CLI to end by.
func (u *autoUpdater) lookupGate(ctx context.Context, version string) (bool, os.Signal, error) {
	sigCtx, stop := u.notifyInterrupt(ctx, process.InterruptSignals()...)
	gateCtx, cancel := context.WithTimeout(sigCtx, u.gateTimeout)
	on, err := u.gateOn(gateCtx, version)
	cancel()
	sig := stop()
	if err == nil && sig != nil {
		// An interrupted lookup can still answer, from a manifest cached
		// earlier. The user asked the CLI to stop, so the run ends here like
		// one whose lookup failed.
		err = errInterrupted
	}
	return on, sig, err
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
	// noticeShown is set when the run printed installingNotice, which the
	// attempt then ends with the outcome.
	noticeShown bool
}

// check is the second phase of a run: it finds what the global installation
// needs, and records the run as an attempt. due is false when the
// installation needs nothing or the user opted out since gate read the state
// (both settle the run), or when the check failed.
func (r *autoRun) check(ctx context.Context) (plan GlobalPlan, due bool) {
	r.attempt = nextAttempt(r.prior, r.version, r.now)
	plan, planErr := PlanGlobal(quietContext(ctx), r.updater.deps, r.prior, false)
	if planErr == nil {
		r.fromRelease = releaseForTelemetry(plan.SkillsRelease)
	}
	// Count the attempt before making it: an attempt that never finishes (the
	// process is killed) still counts, and a state that cannot be saved stops
	// auto-install instead of retrying it on every run.
	started, err := startAttempt(ctx, r.version, r.attempt, r.id, r.now)
	if err != nil {
		log.Debugf(ctx, "auto-install: skipped: could not save the state: %v", err)
		return GlobalPlan{}, false
	}
	if !started {
		// The user opted out after this run read the state.
		r.settle(ctx, protos.AitoolsAutoInstallOutcomeSkippedOptOut)
		return GlobalPlan{}, false
	}
	if planErr != nil {
		r.fail(ctx, planErr)
		return GlobalPlan{}, false
	}
	if plan.Skip != "" {
		log.Debugf(ctx, "auto-install: nothing to do: %s", plan.SkipWhy)
		r.toRelease, r.latestRelease = releasesAfter(ctx, plan.Dir, plan.Skip)
		r.settle(ctx, plan.Skip)
		return GlobalPlan{}, false
	}
	return plan, true
}

// update is the third phase of a run: it makes the first install of plan (or
// finishes one that stopped partway), or updates the installed tools, and
// settles the run on completion or records a failed attempt on failure. It
// returns the signal that stopped the install or the update, if one did.
func (r *autoRun) update(ctx context.Context, plan GlobalPlan) os.Signal {
	fresh := plan.Installed == nil
	if fresh {
		// Skills an unfinished install leaves have no install state; the
		// marker tells a later run that they are its own.
		if err := MarkInstalling(ctx, plan.PluginAgents); err != nil {
			r.fail(ctx, err)
			return nil
		}
	}
	result, sig, err := r.updater.repairOrUpdate(ctx, quietContext(ctx), plan, r.prior)
	if fresh && (err != nil || result.unfinished) {
		SaveInstallStateDigest(ctx, plan.Dir)
	}
	if err != nil {
		r.fail(ctx, err)
		if result.noticeShown {
			cmdio.LogString(ctx, closingNotice(plan, true))
		}
		return sig
	}
	r.toRelease, r.latestRelease = releasesAfter(ctx, plan.Dir, result.outcome)
	if result.unfinished {
		r.settleUnfinished(ctx, result.outcome)
	} else {
		r.settle(ctx, result.outcome)
	}
	switch {
	case result.outcome == protos.AitoolsAutoInstallOutcomeInstalled && len(result.agents) > 0:
		printInstallNotice(ctx, result)
	case result.noticeShown:
		cmdio.LogString(ctx, closingNotice(plan, false))
	}
	return sig
}

// fail reports the attempt of r as failed with err.
func (r *autoRun) fail(ctx context.Context, err error) {
	outcome := protos.AitoolsAutoInstallOutcomeFailed
	if r.attempt >= maxAttempts {
		outcome = protos.AitoolsAutoInstallOutcomeRetriesExhausted
	}
	log.Debugf(ctx, "auto-install: attempt %d of %d failed: %v", r.attempt, maxAttempts, err)
	r.report(ctx, outcome, ErrorCategory(err))
}

// repairOrUpdate carries out plan for a run that follows a command the user
// ran for something else, within the install timeout: it makes the first
// install of plan, or updates the installed tools. Once it has run for the
// install notice delay it says on stderr (through ctx) what it does. qctx is
// the quiet context the install runs in; prior is the state the run was
// decided on.
//
// Ctrl+C, a request to terminate or the terminal closing stops the install:
// the installer records the skills it finished, and the attempt fails with the
// interrupted category, so a later run retries it after the usual wait, and
// the signal is returned for the CLI to end by (see AutoUpdater.Run).
func (u *autoUpdater) repairOrUpdate(ctx, qctx context.Context, plan GlobalPlan, prior consent.State) (autoResult, os.Signal, error) {
	sigCtx, stop := u.notifyInterrupt(qctx, process.InterruptSignals()...)
	runCtx, cancel := context.WithTimeout(sigCtx, u.installTimeout)
	defer cancel()
	stopNotice := noticeAfter(ctx, u.installNoticeDelay, installingNotice(plan))
	var result autoResult
	var err error
	if plan.Installed != nil {
		result, err = u.updateGlobal(runCtx, plan)
	} else {
		result, err = u.repair(runCtx, plan, prior)
	}
	result.noticeShown = stopNotice()
	if sig := stop(); sig != nil {
		log.Debugf(ctx, "auto-install: stopped by %v", sig)
		return autoResult{}, sig, WithErrorCategory(errInterrupted, protos.AitoolsErrorCategoryCommandInterrupted)
	}
	return result, nil, err
}

// repair makes the first install of plan, or finishes one that stopped
// partway, under the run lock of the auto-updater. prior is the state the
// run was decided on.
func (u *autoUpdater) repair(ctx context.Context, plan GlobalPlan, prior consent.State) (autoResult, error) {
	res, err := plan.InstallFirst(ctx, u.deps)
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
		// earlier one left something behind: a refusal before anything was
		// written leaves nothing for a later run to finish, and the marker
		// would make it take skills without install state in the global
		// directory for its own.
		log.Debugf(ctx, "auto-install: kept the installed tools: %v", err)
		unfinished := prior.Installing || InstallStateSaved(plan.Dir)
		return autoResult{outcome: protos.AitoolsAutoInstallOutcomeKept, unfinished: unfinished}, nil
	}
	var names []string
	for _, o := range res.Outcomes {
		if o.Status == OutcomeInstalled {
			names = append(names, o.Agent.DisplayName)
		}
	}
	return autoResult{outcome: protos.AitoolsAutoInstallOutcomeInstalled, agents: names, unfinished: res.Unfinished}, err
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
	if err := settleState(ctx, r.version, r.id, r.now); err != nil {
		log.Debugf(ctx, "auto-install: could not save the state: %v", err)
	}
	r.report(ctx, outcome, protos.AitoolsErrorCategoryUnspecified)
}

// settleUnfinished settles the cycle as settle does, but keeps the first
// install unfinished: it was refused the skills, so a later run finishes
// it as a first install instead of updating what it recorded.
func (r *autoRun) settleUnfinished(ctx context.Context, outcome protos.AitoolsAutoInstallOutcome) {
	log.Debugf(ctx, "auto-install: %s, the first install is unfinished", strings.ToLower(string(outcome)))
	if err := recordUnfinished(ctx, r.version, r.id, r.now); err != nil {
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
