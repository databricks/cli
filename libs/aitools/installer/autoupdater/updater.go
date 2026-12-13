// Package autoupdater installs and updates Databricks AI tools after a CLI
// command succeeds. Run checks the environment, the stored consent, the daily
// schedule, the remote gate and the holdout, then updates the skills of the
// global installation, finishes a first install that did not finish, or makes
// the first install. Only main.go wires it; a depguard rule keeps other
// packages from importing it.
package autoupdater

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"time"

	"github.com/databricks/cli/libs/agent"
	"github.com/databricks/cli/libs/aitools/agents"
	"github.com/databricks/cli/libs/aitools/installer"
	"github.com/databricks/cli/libs/aitools/installer/consent"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/dbr"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/skills"
	"github.com/databricks/cli/libs/telemetry"
	"github.com/databricks/cli/libs/telemetry/protos"
	"github.com/databricks/databricks-sdk-go/useragent"
)

const (
	defaultGateTimeout        = time.Second
	defaultInstallTimeout     = 60 * time.Second
	defaultInstallNoticeDelay = 2 * time.Second

	notInstalledAfterYes      = "  Databricks AI tools were not installed. To install them, run: databricks aitools install"
	autoInstallNoticeCommands = "Turn off: databricks aitools auto-install disable. Remove: databricks aitools uninstall"
)

var errInterrupted = errors.New("interrupted")

var skipOutcomes = map[reason]protos.AitoolsAutoInstallOutcome{
	reasonSkippedCI:     protos.AitoolsAutoInstallOutcomeSkippedCI,
	reasonSkippedOptOut: protos.AitoolsAutoInstallOutcomeSkippedOptOut,
}

// Options configures an Updater. Any zero field receives its production
// default once in New.
type Options struct {
	Now                func() time.Time
	GateOn             func(ctx context.Context, version string) (bool, error)
	RootInUserHome     func(context.Context) bool
	NewID              func() string
	GateTimeout        time.Duration
	InstallTimeout     time.Duration
	InstallNoticeDelay time.Duration
	AgentCLIsStoppable *bool
	UpdateSkills       func(ctx context.Context, src installer.ManifestSource, installed []*agents.Agent, opts installer.UpdateOptions) (*installer.UpdateResult, error)
	PluginProbe        installer.PluginProbe
}

// Updater owns the Databricks AI tools automatic update state machine. It is
// agnostic of Cobra and OS signals: callers filter exempt commands before
// calling Run and stop an in-flight Run by canceling ctx.
type Updater struct {
	onboarding         Onboarding
	now                func() time.Time
	gateOn             func(ctx context.Context, version string) (bool, error)
	rootInUserHome     func(context.Context) bool
	newID              func() string
	gateTimeout        time.Duration
	installTimeout     time.Duration
	installNoticeDelay time.Duration
	agentCLIsStoppable bool
	updateSkills       func(ctx context.Context, src installer.ManifestSource, installed []*agents.Agent, opts installer.UpdateOptions) (*installer.UpdateResult, error)
	pluginProbe        installer.PluginProbe
}

// New returns an Updater with defaults resolved once.
func New(onboarding Onboarding, opts Options) *Updater {
	u := &Updater{
		onboarding:         onboarding,
		now:                opts.Now,
		gateOn:             opts.GateOn,
		rootInUserHome:     opts.RootInUserHome,
		newID:              opts.NewID,
		gateTimeout:        opts.GateTimeout,
		installTimeout:     opts.InstallTimeout,
		installNoticeDelay: opts.InstallNoticeDelay,
		agentCLIsStoppable: runtime.GOOS != "windows",
		updateSkills:       opts.UpdateSkills,
		pluginProbe:        opts.PluginProbe,
	}
	if u.now == nil {
		u.now = time.Now
	}
	if u.gateOn == nil {
		u.gateOn = GateOn
	}
	if u.rootInUserHome == nil {
		u.rootInUserHome = RootInUserHome
	}
	if u.newID == nil {
		u.newID = NewID
	}
	if u.gateTimeout == 0 {
		u.gateTimeout = defaultGateTimeout
	}
	if u.installTimeout == 0 {
		u.installTimeout = defaultInstallTimeout
	}
	if u.installNoticeDelay == 0 {
		u.installNoticeDelay = defaultInstallNoticeDelay
	}
	if opts.AgentCLIsStoppable != nil {
		u.agentCLIsStoppable = *opts.AgentCLIsStoppable
	}
	if u.updateSkills == nil {
		u.updateSkills = installer.UpdateSkills
	}
	return u
}

// Run evaluates eligibility, consent, daily cooldown, lock, remote gate, and
// holdout, and updates (or repairs/installs) global AI tools when due. It
// never writes to stdout. Canceling ctx stops the run cleanly without counting
// an attempt or gate failure if canceled before starting that step, and
// persists completed progress using context.WithoutCancel(ctx).
func (u *Updater) Run(ctx context.Context) (err error) {
	if skills.AgentFeaturesDisabled(ctx) || agent.NotAnAgent(ctx) {
		return nil
	}
	defer func() {
		if r := recover(); r != nil {
			log.Debugf(ctx, "auto-install: panic: %v", r)
			err = fmt.Errorf("auto-install: panic: %v", r)
		}
	}()
	return u.run(ctx)
}

func (u *Updater) collectInputs(ctx context.Context, skippedCommand bool) inputs {
	return inputs{
		SkippedCommand: skippedCommand,
		OnRuntime:      dbr.RunsOnRuntime(ctx),
		CacheDisabled:  cacheDisabled(ctx),
		Version:        cliVersion(ctx),
		RootInUserHome: u.rootInUserHome(ctx),
		CI:             agents.InCI(ctx),
		EnvOptOut:      consent.EnvOptedOut(ctx) || consent.Declined(),
		AgreedNow:      loginAnswerOf(ctx).agreed(),
		Now:            u.now(),
	}
}

func (u *Updater) run(ctx context.Context) error {
	agreed := loginAnswerOf(ctx).agreed()
	if agreed {
		cmdio.LogString(ctx, "")
	}
	installed, err := u.runOnce(ctx)
	if ctx.Err() == nil && !installed && agreed {
		cmdio.LogString(ctx, notInstalledAfterYes)
	}
	return err
}

func (u *Updater) runOnce(ctx context.Context) (bool, error) {
	if ctx.Err() != nil {
		return false, errInterrupted
	}
	in := u.collectInputs(ctx, false)
	version := in.Version
	if r := checkEnvironment(in); r != "" {
		if r == reasonRootInUserHome {
			log.Debugf(ctx, "auto-install: skipped: %s", r)
		}
		return false, nil
	}
	var err error
	in.State, err = consent.Load(ctx)
	if err != nil {
		log.Debugf(ctx, "auto-install: skipped: %v", err)
		return false, err
	}
	consentExistingInstall(ctx, &in)
	decision := checkState(in)
	if decision.Action == actionSkip {
		log.Debugf(ctx, "auto-install: skipped: %s", decision.Reason)
		return false, nil
	}
	if decision.Action == actionNeedsGate {
		tools, err := u.planTools(quietContext(ctx), in.State, in.AgreedNow)
		if err == nil && tools.skip == protos.AitoolsAutoInstallOutcomeSkippedNoAgents {
			log.Debugf(ctx, "auto-install: skipped: %s", tools.skipWhy)
			return false, nil
		}
	}
	if ctx.Err() != nil {
		return false, errInterrupted
	}

	unlock, ok := consent.TryLock(ctx)
	if !ok {
		log.Debugf(ctx, "auto-install: skipped: another CLI process is running it")
		return false, nil
	}
	defer unlock()

	in.State, err = consent.Load(ctx)
	if err != nil {
		log.Debugf(ctx, "auto-install: skipped: %v", err)
		return false, err
	}
	in.Now = u.now()
	id := in.State.ID
	if id == "" {
		id, err = saveID(ctx, u.newID())
		if err != nil {
			log.Debugf(ctx, "auto-install: skipped: could not save the state: %v", err)
			return false, err
		}
	}
	bucket := holdoutBucket(id)

	run := updateRun{
		updater:     u,
		version:     version,
		id:          id,
		arm:         holdoutArm(bucket),
		interactive: cmdio.HasTerminal(ctx) && useragent.AgentProvider() == "",
		afterYes:    in.AgreedNow,
		now:         in.Now,
	}

	decision = checkState(in)
	if decision.Action == actionSkip {
		log.Debugf(ctx, "auto-install: skipped: %s", decision.Reason)
		return false, nil
	}
	if decision.Action == actionSettle {
		run.settle(ctx, skipOutcomes[decision.Reason])
		return false, nil
	}
	if ctx.Err() != nil {
		return false, errInterrupted
	}

	on, err := u.lookupGate(ctx, version)
	if err != nil {
		log.Debugf(ctx, "auto-install: could not resolve the gate, waiting before retrying: %v", err)
		if recErr := recordGateFailure(context.WithoutCancel(ctx), version, id, in.Now); recErr != nil {
			log.Debugf(ctx, "auto-install: could not save the state: %v", recErr)
		}
		return false, err
	}
	switch checkRollout(on, bucket) {
	case rolloutGateOff:
		log.Debugf(ctx, "auto-install: skipped: %s", reasonGateOff)
		if recErr := settleState(context.WithoutCancel(ctx), version, id, in.Now); recErr != nil {
			log.Debugf(ctx, "auto-install: could not save the state: %v", recErr)
		}
		return false, nil
	case rolloutHoldout:
		run.settle(ctx, protos.AitoolsAutoInstallOutcomeSkippedHoldout)
		return false, nil
	default:
		return run.attempt(ctx, in.State)
	}
}

func (u *Updater) lookupGate(ctx context.Context, version string) (bool, error) {
	gateCtx, cancel := context.WithTimeout(ctx, u.gateTimeout)
	on, err := u.gateOn(gateCtx, version)
	cancel()
	if err == nil && ctx.Err() != nil {
		err = errInterrupted
	}
	return on, err
}

type updateRun struct {
	updater     *Updater
	version     string
	id          string
	arm         protos.AitoolsHoldoutArm
	interactive bool
	afterYes    bool
	now         time.Time
}

type installResult struct {
	outcome    protos.AitoolsAutoInstallOutcome
	updated    bool
	agents     []string
	unfinished bool
}

type toolsPlan struct {
	globalDir string
	existing  *installer.InstallState
	first     FirstInstall
	skip      protos.AitoolsAutoInstallOutcome
	skipWhy   string
}

func (t toolsPlan) fresh() bool {
	return t.skip == "" && t.existing == nil && t.first != nil
}

func (t toolsPlan) newAgentDisplayNames() []string {
	if !t.fresh() {
		return nil
	}
	list := t.first.Agents()
	names := make([]string, 0, len(list))
	for _, a := range list {
		names = append(names, a.DisplayName)
	}
	return names
}

func (t toolsPlan) installingNotice() string {
	if t.existing != nil {
		return "Updating Databricks AI tools for your coding agents..."
	}
	return "Installing Databricks AI tools for " + joinWithAnd(t.newAgentDisplayNames()) + "..."
}

func (u *Updater) planTools(ctx context.Context, prior consent.State, plugins bool) (toolsPlan, error) {
	globalDir, err := installer.GlobalSkillsDir(ctx)
	if err != nil {
		return toolsPlan{}, err
	}
	existing, err := installer.LoadState(globalDir)
	if err != nil {
		return toolsPlan{}, err
	}
	unfinished, err := isUnfinishedFirstInstall(prior, existing)
	if err != nil {
		return toolsPlan{}, err
	}
	if !u.agentCLIsStoppable {
		plugins = false
	}
	if existing != nil && !unfinished {
		return toolsPlan{globalDir: globalDir, existing: existing}, nil
	}
	if !unfinished && installer.HasUntrackedSkills(ctx, installer.ScopeGlobal) {
		return toolsPlan{skip: protos.AitoolsAutoInstallOutcomeKept, skipWhy: "skills without install state are on disk"}, nil
	}
	if u.onboarding == nil {
		return toolsPlan{skip: protos.AitoolsAutoInstallOutcomeSkippedNoAgents, skipWhy: "no first-install planner configured"}, nil
	}
	plan, err := u.onboarding.PlanFirstInstall(ctx, globalDir, prior, unfinished, plugins)
	if err != nil {
		return toolsPlan{}, err
	}
	if plan.Run == nil {
		return toolsPlan{skip: plan.Skip, skipWhy: plan.SkipWhy}, nil
	}
	return toolsPlan{globalDir: globalDir, first: plan.Run}, nil
}

func (u *Updater) executeTools(ctx context.Context, t toolsPlan) (installResult, error) {
	if t.skip != "" {
		log.Debugf(ctx, "auto-install: nothing to do: %s", t.skipWhy)
		return installResult{outcome: t.skip}, nil
	}
	if t.existing != nil {
		return u.updateGlobalSkills(ctx, t.globalDir, t.existing)
	}
	saveDigest := func() { saveInstallStateDigest(ctx, t.globalDir) }
	names, unfinished, err := t.first.Install(ctx, saveDigest)
	return installResult{
		outcome:    protos.AitoolsAutoInstallOutcomeInstalled,
		agents:     names,
		unfinished: unfinished,
	}, err
}

func (r updateRun) attempt(ctx context.Context, prior consent.State) (bool, error) {
	attempt := nextAttempt(prior, r.version, r.now)
	qctx := quietContext(ctx)
	tools, err := r.updater.planTools(qctx, prior, r.afterYes)
	if ctx.Err() != nil {
		return false, errInterrupted
	}
	started, recErr := startAttempt(ctx, r.version, attempt, r.id, r.now)
	if recErr != nil {
		log.Debugf(ctx, "auto-install: skipped: could not save the state: %v", recErr)
		return false, recErr
	}
	if !started {
		r.settle(ctx, protos.AitoolsAutoInstallOutcomeSkippedOptOut)
		return false, nil
	}
	if err == nil && tools.fresh() {
		err = markInstalling(ctx, tools.first.PluginAgents())
	}
	var result installResult
	if err == nil {
		if r.afterYes {
			result, err = r.updater.installAfterLogin(ctx, qctx, tools)
		} else {
			result, err = r.updater.installAfterCommand(ctx, qctx, tools)
		}
		if tools.fresh() && (err != nil || result.unfinished) {
			saveInstallStateDigest(ctx, tools.globalDir)
		}
	}
	reported, anyInstalled := false, false
	if r.afterYes && tools.fresh() && ctx.Err() == nil {
		reported, anyInstalled = tools.first.ReportAfterYes(ctx, err)
	}
	if _, refused := errors.AsType[*installer.RefusedError](err); refused {
		log.Debugf(ctx, "auto-install: kept the installed tools: %v", err)
		unfinished := tools.fresh() && (prior.Installing || installStateSaved(tools.globalDir))
		result, err = installResult{outcome: protos.AitoolsAutoInstallOutcomeKept, unfinished: unfinished}, nil
	}
	if err != nil {
		outcome := protos.AitoolsAutoInstallOutcomeFailed
		if attempt >= MaxAttempts {
			outcome = protos.AitoolsAutoInstallOutcomeRetriesExhausted
		}
		log.Debugf(ctx, "auto-install: attempt %d of %d failed: %v", attempt, MaxAttempts, err)
		r.report(ctx, outcome, installer.ErrorCategory(err))
		return anyInstalled, err
	}
	if result.unfinished {
		r.settleUnfinished(ctx, result.outcome)
	} else {
		r.settle(ctx, result.outcome)
	}
	if reported {
		return anyInstalled, nil
	}
	if result.outcome == protos.AitoolsAutoInstallOutcomeInstalled && len(result.agents) > 0 {
		printInstallNotice(ctx, result)
		return true, nil
	}
	return false, nil
}

func (u *Updater) installAfterLogin(ctx, qctx context.Context, tools toolsPlan) (installResult, error) {
	sp := cmdio.NewSpinner(ctx)
	stopClose := context.AfterFunc(ctx, sp.Close)
	defer stopClose()
	defer sp.Close()
	sp.Update(tools.installingNotice())
	result, err := u.executeTools(qctx, tools)
	sp.Close()
	if ctx.Err() != nil && err == nil {
		err = installer.WithErrorCategory(errInterrupted, protos.AitoolsErrorCategoryCommandInterrupted)
	}
	return result, err
}

func (u *Updater) installAfterCommand(ctx, qctx context.Context, tools toolsPlan) (installResult, error) {
	runCtx, cancel := context.WithTimeout(qctx, u.installTimeout)
	defer cancel()
	stopNotice := noticeAfter(ctx, u.installNoticeDelay, tools.installingNotice())
	result, err := u.executeTools(runCtx, tools)
	stopNotice()
	if ctx.Err() != nil {
		log.Debugf(ctx, "auto-install: stopped: %v", ctx.Err())
		return installResult{}, installer.WithErrorCategory(errInterrupted, protos.AitoolsErrorCategoryCommandInterrupted)
	}
	return result, err
}

func noticeAfter(ctx context.Context, delay time.Duration, line string) (stop func()) {
	done := make(chan struct{})
	exited := make(chan struct{})
	go func() {
		defer close(exited)
		t := time.NewTimer(delay)
		defer t.Stop()
		select {
		case <-t.C:
			cmdio.LogString(ctx, line)
		case <-done:
		}
	}()
	return func() {
		close(done)
		<-exited
	}
}

func (r updateRun) settle(ctx context.Context, outcome protos.AitoolsAutoInstallOutcome) {
	log.Debugf(ctx, "auto-install: %s", strings.ToLower(string(outcome)))
	if err := settleState(context.WithoutCancel(ctx), r.version, r.id, r.now); err != nil {
		log.Debugf(ctx, "auto-install: could not save the state: %v", err)
	}
	r.report(ctx, outcome, protos.AitoolsErrorCategoryUnspecified)
}

func (r updateRun) settleUnfinished(ctx context.Context, outcome protos.AitoolsAutoInstallOutcome) {
	log.Debugf(ctx, "auto-install: %s, the first install is unfinished", strings.ToLower(string(outcome)))
	if err := recordUnfinished(context.WithoutCancel(ctx), r.version, r.id, r.now); err != nil {
		log.Debugf(ctx, "auto-install: could not save the state: %v", err)
	}
	r.report(ctx, outcome, protos.AitoolsErrorCategoryUnspecified)
}

func (r updateRun) report(ctx context.Context, outcome protos.AitoolsAutoInstallOutcome, category protos.AitoolsErrorCategory) {
	if category == protos.AitoolsErrorCategoryUnspecified {
		category = ""
	}
	telemetry.Log(ctx, protos.DatabricksCliLog{
		AitoolsAutoInstallEvent: &protos.AitoolsAutoInstallEvent{
			Outcome:       outcome,
			HoldoutArm:    r.arm,
			Interactive:   r.interactive,
			ErrorCategory: category,
		},
	})
}

func holdoutArm(b int) protos.AitoolsHoldoutArm {
	if inHoldout(b) {
		return protos.AitoolsHoldoutArmHoldout
	}
	return protos.AitoolsHoldoutArmTreatment
}

func printInstallNotice(ctx context.Context, result installResult) {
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
