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
	defaultGateTimeout        = time.Second
	defaultInstallTimeout     = 60 * time.Second
	defaultInstallNoticeDelay = 2 * time.Second

	autoInstallNoticeCommands = "Turn off: databricks aitools auto-install disable. Remove: databricks aitools uninstall"
)

var skipOutcomes = map[reason]protos.AitoolsAutoInstallOutcome{
	reasonSkippedCI:     protos.AitoolsAutoInstallOutcomeSkippedCI,
	reasonSkippedOptOut: protos.AitoolsAutoInstallOutcomeSkippedOptOut,
}

// AutoUpdater keeps the Databricks AI tools of the global installation up to
// date after a CLI command succeeds, and repairs an installation that failed
// or stopped partway. It never installs for a user who did not consent, and it
// runs no agent CLI. It is agnostic of Cobra and OS signals: callers filter
// exempt commands before calling Run and stop an in-flight Run by canceling
// ctx. Only main.go makes one.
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
	// GateTimeout bounds the gate lookup, InstallTimeout the repair or the
	// update, and InstallNoticeDelay is how long the repair or the update
	// runs before it prints what it does. Zero is the default.
	GateTimeout, InstallTimeout, InstallNoticeDelay time.Duration
	// Deps are the operations of the repair and the update; a nil operation
	// is the real one.
	Deps Deps
}

// autoUpdater is an AutoUpdater with its defaults resolved.
type autoUpdater struct {
	now                func() time.Time
	gateOn             func(ctx context.Context, version string) (bool, error)
	rootInUserHome     func(context.Context) bool
	newID              func() string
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
	return r
}

// Run keeps the global installation up to date when a run is due, in three
// phases: the gate decides whether a run starts, the check finds what the
// installation needs, and the update repairs a broken installation or updates
// an installed one. It never writes to stdout. Canceling ctx stops the run; a
// run canceled before a step counts no attempt and no gate failure, and what
// a run completed is saved with context.WithoutCancel(ctx).
func (u AutoUpdater) Run(ctx context.Context) error {
	return u.resolve().run(ctx)
}

func (u *autoUpdater) run(ctx context.Context) (err error) {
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
	// The event reports the latest release that the run's own lookup
	// resolved (see releasesAfter).
	ctx = skills.WithLatestReleaseMemo(ctx)
	plan, due, err := r.check(ctx)
	if !due {
		return err
	}
	return r.update(ctx, plan)
}

func (u *autoUpdater) collectInputs(ctx context.Context, skippedCommand bool) inputs {
	return inputs{
		Environment:    ReadEnvironment(ctx, u.rootInUserHome),
		SkippedCommand: skippedCommand,
		Now:            u.now(),
	}
}

// gate is the first phase of a run. A run starts when the environment allows
// it, the user consented, a run is due, no other process runs one, the remote
// gate is on, and the machine is out of the holdout. gate returns the run,
// which holds the run lock, or nil when no run starts.
func (u *autoUpdater) gate(ctx context.Context) (*autoRun, error) {
	if ctx.Err() != nil {
		return nil, errInterrupted
	}
	if globalInstallRan(ctx) {
		log.Debugf(ctx, "auto-install: skipped: the command ran a global install")
		return nil, nil
	}
	in := u.collectInputs(ctx, false)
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
	if decision.Action == actionNeedsGate {
		// A machine with no agent to install for needs no gate lookup.
		plan, err := PlanGlobal(quietContext(ctx), u.deps, in.State, false)
		if err == nil && plan.Skip == protos.AitoolsAutoInstallOutcomeSkippedNoAgents {
			log.Debugf(ctx, "auto-install: skipped: %s", plan.SkipWhy)
			return nil, nil
		}
	}
	if ctx.Err() != nil {
		return nil, errInterrupted
	}
	unlock, ok := consent.TryLock(ctx)
	if !ok {
		log.Debugf(ctx, "auto-install: skipped: another CLI process is running it")
		return nil, nil
	}
	r, err := u.gateLocked(ctx, in)
	if r == nil {
		unlock()
		return nil, err
	}
	r.unlock = unlock
	return r, nil
}

// gateLocked runs the checks of gate that need the run lock, on the state
// read again under it.
func (u *autoUpdater) gateLocked(ctx context.Context, in inputs) (*autoRun, error) {
	var err error
	in.State, err = consent.Load(ctx)
	if err != nil {
		log.Debugf(ctx, "auto-install: skipped: %v", err)
		return nil, err
	}
	in.Now = u.now()
	id := in.State.ID
	if id == "" {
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
		log.Debugf(ctx, "auto-install: skipped: %s", decision.Reason)
		return nil, nil
	case actionSettle:
		r.settle(ctx, skipOutcomes[decision.Reason])
		return nil, nil
	case actionNeedsGate:
	}
	if ctx.Err() != nil {
		return nil, errInterrupted
	}
	on, err := u.lookupGate(ctx, in.Version)
	if err != nil {
		log.Debugf(ctx, "auto-install: could not resolve the gate, waiting before retrying: %v", err)
		if recErr := recordGateFailure(context.WithoutCancel(ctx), in.Version, id, in.Now); recErr != nil {
			log.Debugf(ctx, "auto-install: could not save the state: %v", recErr)
		}
		return nil, err
	}
	switch checkRollout(on, inHoldout) {
	case rolloutGateOff:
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

func (u *autoUpdater) lookupGate(ctx context.Context, version string) (bool, error) {
	gateCtx, cancel := context.WithTimeout(ctx, u.gateTimeout)
	on, err := u.gateOn(gateCtx, version)
	cancel()
	if err == nil && ctx.Err() != nil {
		err = errInterrupted
	}
	return on, err
}

// autoRun is a run that passed the gate. It holds the run lock until unlock.
type autoRun struct {
	updater     *autoUpdater
	version     string
	id          string
	arm         protos.AitoolsHoldoutArm
	interactive bool
	now         time.Time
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

// autoResult is what the update phase of a run did.
type autoResult struct {
	outcome    protos.AitoolsAutoInstallOutcome
	updated    bool
	agents     []string
	unfinished bool
	// noticeShown is set when the run printed installingNotice, which the
	// run then ends with the outcome.
	noticeShown bool
}

// check is the second phase of a run: it finds what the global installation
// needs, and records the run as an attempt. due is false when the
// installation needs nothing, which settles the run, or when the check
// failed.
func (r *autoRun) check(ctx context.Context) (plan GlobalPlan, due bool, err error) {
	r.attempt = nextAttempt(r.prior, r.version, r.now)
	plan, planErr := PlanGlobal(quietContext(ctx), r.updater.deps, r.prior, false)
	if ctx.Err() != nil {
		return GlobalPlan{}, false, errInterrupted
	}
	if planErr == nil {
		r.fromRelease = releaseForTelemetry(plan.SkillsRelease)
	}
	started, err := startAttempt(ctx, r.version, r.attempt, r.id, r.now)
	if err != nil {
		log.Debugf(ctx, "auto-install: skipped: could not save the state: %v", err)
		return GlobalPlan{}, false, err
	}
	if !started {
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

// update is the third phase of a run: it repairs the broken global
// installation of plan (nothing installed, or a first install that stopped
// partway), or updates the installed one, and settles the run.
func (r *autoRun) update(ctx context.Context, plan GlobalPlan) error {
	result, err := r.updater.repairOrUpdate(ctx, quietContext(ctx), plan)
	if err != nil {
		err = r.fail(ctx, err)
		if result.noticeShown {
			cmdio.LogString(ctx, closingNotice(plan, true))
		}
		return err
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
	return nil
}

// fail reports the attempt of r as failed with err.
func (r *autoRun) fail(ctx context.Context, err error) error {
	outcome := protos.AitoolsAutoInstallOutcomeFailed
	if r.attempt >= maxAttempts {
		outcome = protos.AitoolsAutoInstallOutcomeRetriesExhausted
	}
	log.Debugf(ctx, "auto-install: attempt %d of %d failed: %v", r.attempt, maxAttempts, err)
	r.report(ctx, outcome, ErrorCategory(err))
	return err
}

// repairOrUpdate repairs the broken global installation of plan, or updates
// the installed one, within the install timeout, and prints a notice on ctx
// when that takes long. qctx is ctx with the output discarded.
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
		log.Debugf(ctx, "auto-install: kept the installed tools: %v", err)
		outcome := protos.AitoolsAutoInstallOutcomeKept
		if len(names) > 0 {
			outcome = protos.AitoolsAutoInstallOutcomeInstalled
		}
		return autoResult{outcome: outcome, agents: names, unfinished: res.Unfinished}, nil
	}
	if err != nil && TopLevelFailure(err) == nil {
		err = WithErrorCategory(err, FirstFailureCategory(res.Outcomes))
	}
	return autoResult{outcome: protos.AitoolsAutoInstallOutcomeInstalled, agents: names, unfinished: res.Unfinished}, err
}

// installingNotice is the line printed when the update phase takes long.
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

func (r *autoRun) settle(ctx context.Context, outcome protos.AitoolsAutoInstallOutcome) {
	log.Debugf(ctx, "auto-install: %s", strings.ToLower(string(outcome)))
	if err := settleState(context.WithoutCancel(ctx), r.version, r.id, r.now); err != nil {
		log.Debugf(ctx, "auto-install: could not save the state: %v", err)
	}
	r.report(ctx, outcome, protos.AitoolsErrorCategoryUnspecified)
}

func (r *autoRun) settleUnfinished(ctx context.Context, outcome protos.AitoolsAutoInstallOutcome) {
	log.Debugf(ctx, "auto-install: %s, the first install is unfinished", strings.ToLower(string(outcome)))
	if err := recordUnfinished(context.WithoutCancel(ctx), r.version, r.id, r.now); err != nil {
		log.Debugf(ctx, "auto-install: could not save the state: %v", err)
	}
	r.report(ctx, outcome, protos.AitoolsErrorCategoryUnspecified)
}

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

// releasesAfter returns the releases that the event of a run that did not
// fail reports after it: the skills release that the install state in dir
// records for INSTALLED and UP_TO_DATE, and the skills repo's latest release
// when the run looked it up and resolved it. It makes no request of its own:
// the latest release is the one the run's lookup left in the memo of ctx, so
// a plan that changes nothing, a pin and a failed lookup report none.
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

func printInstallNotice(ctx context.Context, result autoResult) {
	verb := "Installed"
	if result.updated {
		verb = "Updated"
	}
	cmdio.LogString(ctx, fmt.Sprintf("%s Databricks AI tools for %s. %s", verb, strings.Join(result.agents, ", "), autoInstallNoticeCommands))
}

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
