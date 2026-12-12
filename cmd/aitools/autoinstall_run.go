package aitools

import (
	"context"
	"errors"
	"os"
	"os/signal"
	"strings"
	"time"

	"github.com/databricks/cli/libs/agent"
	"github.com/databricks/cli/libs/aitools/agents"
	"github.com/databricks/cli/libs/aitools/autoinstall"
	"github.com/databricks/cli/libs/aitools/installer"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/dbr"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/process"
	"github.com/databricks/cli/libs/skills"
	"github.com/databricks/cli/libs/telemetry"
	"github.com/databricks/cli/libs/telemetry/protos"
	"github.com/databricks/cli/libs/versioncheck"
	"github.com/databricks/databricks-sdk-go/useragent"
	"github.com/spf13/cobra"
)

// gateTimeout bounds the gate lookup, one compatibility manifest fetch. Every
// machine pays it at most once a day (or on a new version) while the gate is
// off, and a machine that cannot reach the manifest waits this long after its
// command finished, so it is kept short. A failed lookup waits CheckInterval
// before trying again (see autoInstall). Tests raise it.
var gateTimeout = time.Second

// gateOn is autoinstall.GateOn; tests replace it.
var gateOn = autoinstall.GateOn

// now is time.Now; tests replace it.
var now = time.Now

// rootInUserHome is autoinstall.RootInUserHome; tests replace it.
var rootInUserHome = autoinstall.RootInUserHome

// notifyInterrupt catches sigs: it returns a context that is canceled when
// the CLI receives one of them, and a function that stops catching them and
// returns the signal received, or nil. Tests replace it.
var notifyInterrupt = func(ctx context.Context, sigs ...os.Signal) (context.Context, func() os.Signal) {
	ctx, cancel := context.WithCancel(ctx)
	ch := make(chan os.Signal, 1)
	signal.Notify(ch, sigs...)
	var got os.Signal
	done := make(chan struct{})
	go func() {
		defer close(done)
		select {
		case got = <-ch:
			cancel()
		case <-ctx.Done():
		}
	}()
	return ctx, func() os.Signal {
		signal.Stop(ch)
		cancel()
		<-done
		if got != nil {
			return got
		}
		// One that arrived after ctx ended.
		select {
		case sig := <-ch:
			return sig
		default:
			return nil
		}
	}
}

// errInterrupted is why a run stopped when it caught a signal.
var errInterrupted = errors.New("interrupted")

// notInstalledAfterYes is printed when the run after a yes at login installed
// nothing.
const notInstalledAfterYes = "  Databricks AI tools were not installed. To install them, run: databricks aitools install"

// skipOutcomes are the reported outcomes of the skips that CheckState settles.
var skipOutcomes = map[autoinstall.Reason]protos.AitoolsAutoInstallOutcome{
	autoinstall.ReasonSkippedCI:     protos.AitoolsAutoInstallOutcomeSkippedCI,
	autoinstall.ReasonSkippedOptOut: protos.AitoolsAutoInstallOutcomeSkippedOptOut,
}

// AutoInstall installs Databricks AI tools for the coding agents on this
// machine, or updates an existing installation, at most once a day or on the
// first run of a new CLI version, once the user agreed to it (see
// autoinstall.Consent). It asks
// nothing. The root command runs it after a command succeeded. It never fails
// the command and never writes to stdout. On stderr it prints one line on what
// it did; why it skipped or failed goes only to the debug log.
//
// After a yes at login (see AskAtLogin) the run installs as `databricks
// aitools install --scope=global` does: with the plugins and without a time
// limit. It shows a progress line on stderr while it runs, then one line per
// agent on what it got (see reportAfterYes). A run that installs nothing then
// says so on stderr. Every other run stays within installTimeout and runs no
// agent CLI, also a later run that finishes that install when it did not
// finish: it leaves the agents that install was to give a plugin for a later
// `databricks aitools install` (see planTools). On Windows no run installs
// the plugins (see agentCLIsStoppable).
//
// It returns the signal that stopped it, if one did: Ctrl+C, a request to
// terminate or the terminal closing during the gate lookup or during the
// install. It records what it must first: the install records the skills it
// finished. It also returns the Ctrl+C that ended the question of the command
// (see AskAtLogin), and then does nothing else. The root command then ends the CLI by the
// signal, so that the shell stops the script, loop or command list that ran
// the command, as it would have without auto-install.
func AutoInstall(cmd *cobra.Command) os.Signal {
	ctx := cmd.Context()
	if skills.AgentFeaturesDisabled(ctx) {
		return nil
	}
	if sig := loginAnswerOf(ctx).sig; sig != nil {
		return sig
	}
	// A run that does not notice agents (DATABRICKS_NOT_AN_AGENT) installs nothing and asks nothing, so an eval
	// baseline keeps its machine as it is.
	if agent.NotAnAgent(ctx) {
		return nil
	}
	defer func() {
		if r := recover(); r != nil {
			log.Debugf(ctx, "auto-install: panic: %v", r)
		}
	}()
	return autoInstall(ctx, skipsAutoInstall(cmd))
}

// skipsAutoInstall reports whether cmd never triggers auto-install: the
// commands the new-release notice skips (`version` is how a user checks what
// was just installed; help and shell completion output is read by machines or
// shown on every keystroke), the credential helpers that other tools call for
// a token, and the aitools commands, which manage the tools explicitly.
//
// Runs without a terminal and runs with JSON output are not skipped, unlike
// for the notice: coding agents run the CLI that way, and they are what the
// tools are for. Auto-install writes nothing to stdout.
func skipsAutoInstall(cmd *cobra.Command) bool {
	if versioncheck.IsExemptCommand(cmd) || agents.IsCredentialHelperCommand(cmd) {
		return true
	}
	for c := cmd; c != nil; c = c.Parent() {
		if c.Name() == "aitools" {
			return true
		}
	}
	return false
}

// autoInstallInputs returns the decision inputs that need neither the state
// nor the gate.
func autoInstallInputs(ctx context.Context, skippedCommand bool) autoinstall.Inputs {
	return autoinstall.Inputs{
		SkippedCommand: skippedCommand,
		OnRuntime:      dbr.RunsOnRuntime(ctx),
		CacheDisabled:  autoinstall.CacheDisabled(ctx),
		Version:        autoinstall.Version(ctx),
		RootInUserHome: rootInUserHome(ctx),
		CI:             agents.InCI(ctx),
		// A "no" earlier in this process counts even if storing it failed.
		EnvOptOut: autoinstall.EnvOptedOut(ctx) || autoinstall.Declined(),
		AgreedNow: loginAnswerOf(ctx).agreed(),
		Now:       now(),
	}
}

func autoInstall(ctx context.Context, skippedCommand bool) os.Signal {
	agreed := loginAnswerOf(ctx).agreed()
	if agreed {
		// Sets what follows the answer apart from the question.
		cmdio.LogString(ctx, "")
	}
	sig, installed := autoInstallOnce(ctx, skippedCommand)
	// After a yes at login the user waits for the answer to take effect, so
	// a run that installs nothing says so, whatever stopped it, unless a
	// signal did.
	if sig == nil && !installed && agreed {
		cmdio.LogString(ctx, notInstalledAfterYes)
	}
	return sig
}

// autoInstallOnce is one run of autoInstall. It also reports whether the run
// installed or updated the tools.
func autoInstallOnce(ctx context.Context, skippedCommand bool) (os.Signal, bool) {
	in := autoInstallInputs(ctx, skippedCommand)
	version := in.Version
	// What never auto-installs skips before the state is read, and without a
	// log line: these are most runs. Root in a user's home is rare, and a user
	// who always runs the CLI under sudo needs a way to see why nothing
	// installs, so it logs.
	if reason := autoinstall.CheckEnvironment(in); reason != "" {
		if reason == autoinstall.ReasonRootInUserHome {
			log.Debugf(ctx, "auto-install: skipped: %s", reason)
		}
		return nil, false
	}
	var err error
	in.State, err = autoinstall.Load(ctx)
	if err != nil {
		log.Debugf(ctx, "auto-install: skipped: %v", err)
		return nil, false
	}
	consentExistingInstall(ctx, &in)
	decision := autoinstall.CheckState(in)
	if decision.Action == autoinstall.ActionSkip {
		log.Debugf(ctx, "auto-install: skipped: %s", decision.Reason)
		return nil, false
	}
	// A machine with no coding agent skips before the lock and the gate
	// lookup: the gate changes nothing for it, and such machines (containers,
	// job pods) often have no route to the manifest and a home directory that
	// keeps no state, so they would wait for the lookup on every run. The
	// version is not settled, so an agent set up later is still found.
	if decision.Action == autoinstall.ActionNeedsGate {
		tools, err := planTools(quietContext(ctx), in.State, in.AgreedNow)
		if err == nil && tools.skip == protos.AitoolsAutoInstallOutcomeSkippedNoAgents {
			log.Debugf(ctx, "auto-install: skipped: %s", tools.skipWhy)
			return nil, false
		}
	}

	unlock, ok := autoinstall.TryLock(ctx)
	if !ok {
		log.Debugf(ctx, "auto-install: skipped: another CLI process is running it")
		return nil, false
	}
	defer unlock()
	// Another process may have finished a run since the state was read.
	in.State, err = autoinstall.Load(ctx)
	if err != nil {
		log.Debugf(ctx, "auto-install: skipped: %v", err)
		return nil, false
	}
	// Planning before the lock took time; the run is decided from here.
	in.Now = now()
	id := in.State.ID
	if id == "" {
		// Saved before it decides anything, so the bucket the run decides
		// with is the stored one.
		id, err = autoinstall.SaveID(ctx, autoinstall.NewID())
		if err != nil {
			log.Debugf(ctx, "auto-install: skipped: could not save the state: %v", err)
			return nil, false
		}
	}
	bucket := autoinstall.Bucket(id)

	run := autoInstallRun{
		version:     version,
		id:          id,
		arm:         holdoutArm(bucket),
		interactive: cmdio.HasTerminal(ctx) && useragent.AgentProvider() == "",
		afterYes:    in.AgreedNow,
		now:         in.Now,
	}

	decision = autoinstall.CheckState(in)
	if decision.Action == autoinstall.ActionSkip {
		// Another process settled the version or recorded a failed attempt
		// while this one waited.
		log.Debugf(ctx, "auto-install: skipped: %s", decision.Reason)
		return nil, false
	}
	if decision.Action == autoinstall.ActionSettle {
		run.settle(ctx, skipOutcomes[decision.Reason])
		return nil, false
	}

	// The gate costs a manifest lookup, so it is resolved only when it is
	// what decides the run.
	on, sig, err := lookupGate(ctx, version)
	if err != nil {
		// The gate is unknown. A machine that cannot reach the manifest
		// (no route to GitHub) would wait for the lookup after every
		// command, so no other attempt runs until CheckInterval passes (or
		// a newer CLI runs, or the user says yes at login).
		// The feature may be off, so nothing is reported.
		log.Debugf(ctx, "auto-install: could not resolve the gate, waiting before retrying: %v", err)
		if err := autoinstall.RecordGateFailure(ctx, version, id, in.Now); err != nil {
			log.Debugf(ctx, "auto-install: could not save the state: %v", err)
		}
		return sig, false
	}
	switch autoinstall.CheckRollout(on, bucket) {
	case autoinstall.RolloutGateOff:
		// The feature is not launched, so the skip is not reported.
		log.Debugf(ctx, "auto-install: skipped: %s", autoinstall.ReasonGateOff)
		if err := autoinstall.Settle(ctx, version, id, in.Now); err != nil {
			log.Debugf(ctx, "auto-install: could not save the state: %v", err)
		}
		return nil, false
	case autoinstall.RolloutHoldout:
		run.settle(ctx, protos.AitoolsAutoInstallOutcomeSkippedHoldout)
		return nil, false
	default:
		return run.attempt(ctx, in.State)
	}
}

// lookupGate resolves the remote auto-install gate within gateTimeout while
// honoring interrupt signals. Ctrl+C, a request to terminate or the terminal
// closing ends the lookup, even when a cached manifest already answered.
func lookupGate(ctx context.Context, version string) (on bool, sig os.Signal, err error) {
	sigCtx, stop := notifyInterrupt(ctx, process.InterruptSignals()...)
	gateCtx, cancel := context.WithTimeout(sigCtx, gateTimeout)
	on, err = gateOn(gateCtx, version)
	cancel()
	sig = stop()
	if err == nil && sig != nil {
		// An interrupted lookup can still answer, from a manifest cached
		// earlier. The user asked the CLI to stop, so the run ends here
		// like one whose lookup failed.
		err = errInterrupted
	}
	return on, sig, err
}

// autoInstallRun is what the outcome of one auto-install run is reported with.
type autoInstallRun struct {
	version string
	id      string
	arm     protos.AitoolsHoldoutArm
	// interactive is set when a person may be at the terminal: there is one,
	// and no coding agent is detected.
	interactive bool
	// afterYes is set when the user agreed at the question at login in this
	// process and waits for the install.
	afterYes bool
	// now is the time the run was decided at.
	now time.Time
}

// attempt installs or updates the tools and reports the outcome. prior is the
// state the run was decided on. It returns the signal that stopped the
// install, if one did, and whether it installed or updated the
// tools for some agent.
func (r autoInstallRun) attempt(ctx context.Context, prior autoinstall.State) (os.Signal, bool) {
	attempt := autoinstall.NextAttempt(prior, r.version, r.now)
	qctx := quietContext(ctx)
	tools, err := planTools(qctx, prior, r.afterYes)
	// Count the attempt before making it: an attempt that never finishes (the
	// process is killed) still counts, and a state that cannot be saved stops
	// auto-install instead of retrying it on every run.
	started, recErr := autoinstall.StartAttempt(ctx, r.version, attempt, r.id, r.now)
	if recErr != nil {
		log.Debugf(ctx, "auto-install: skipped: could not save the state: %v", recErr)
		return nil, false
	}
	if !started {
		// The user opted out after this run read the state.
		r.settle(ctx, protos.AitoolsAutoInstallOutcomeSkippedOptOut)
		return nil, false
	}
	if err == nil && tools.fresh() {
		// Skills an unfinished install leaves have no install state; the
		// marker tells a later run that they are its own.
		err = autoinstall.MarkInstalling(ctx, tools.pluginAgents)
	}
	var result installResult
	var sig os.Signal
	if err == nil {
		if r.afterYes {
			result, sig, err = installAfterLogin(ctx, qctx, tools)
		} else {
			result, sig, err = installAfterCommand(ctx, qctx, tools)
		}
		if tools.fresh() && (err != nil || result.unfinished) {
			saveInstallStateDigest(ctx, tools.globalDir)
		}
	}
	// A yes is asked only before a first install (see askAtLogin). When
	// another process installed since, this run updates that installation
	// and reports it as after any other command. A failure that is no
	// agent's own, such as the plugins not being recorded, leaves the
	// install unfinished even when every agent got its tools.
	reported := r.afterYes && tools.fresh() && sig == nil && len(result.outcomes) > 0
	anyInstalled := false
	if reported {
		anyInstalled = reportAfterYes(ctx, tools, result.outcomes, topLevelFailure(err) == nil)
	}
	if _, refused := errors.AsType[*installer.RefusedError](err); refused {
		// The installed skills are newer than the release this CLI would
		// install (the downgrade guard), or a skills agent's directory has an
		// entry named after a skill to install that the user or another tool
		// put there. Retrying immediately changes nothing: a later run (after
		// CheckInterval or on a newer CLI) tries again, and installs once a
		// newer release is out or the user has moved that entry out of the
		// agent's skills directory.
		//
		// The first install stays unfinished only when this attempt or an
		// earlier one left something behind: a refusal before anything was
		// written leaves nothing for a later run to finish, and the marker
		// would make it take skills without install state in the global
		// directory for its own.
		log.Debugf(ctx, "auto-install: kept the installed tools: %v", err)
		unfinished := tools.fresh() && (prior.Installing || installStateSaved(tools.globalDir))
		result, err = installResult{outcome: protos.AitoolsAutoInstallOutcomeKept, unfinished: unfinished}, nil
	}
	if err != nil {
		outcome := protos.AitoolsAutoInstallOutcomeFailed
		if attempt >= autoinstall.MaxAttempts {
			outcome = protos.AitoolsAutoInstallOutcomeRetriesExhausted
		}
		log.Debugf(ctx, "auto-install: attempt %d of %d failed: %v", attempt, autoinstall.MaxAttempts, err)
		r.report(ctx, outcome, classifyInstallError(err))
		return sig, anyInstalled
	}
	if result.unfinished {
		r.settleUnfinished(ctx, result.outcome)
	} else {
		r.settle(ctx, result.outcome)
	}
	if reported {
		return sig, anyInstalled
	}
	if result.outcome == protos.AitoolsAutoInstallOutcomeInstalled && len(result.agents) > 0 {
		printInstallNotice(ctx, result)
		return sig, true
	}
	return sig, false
}

// settle records the cycle as done and reports outcome.
func (r autoInstallRun) settle(ctx context.Context, outcome protos.AitoolsAutoInstallOutcome) {
	log.Debugf(ctx, "auto-install: %s", strings.ToLower(string(outcome)))
	if err := autoinstall.Settle(ctx, r.version, r.id, r.now); err != nil {
		log.Debugf(ctx, "auto-install: could not save the state: %v", err)
	}
	r.report(ctx, outcome, protos.AitoolsErrorCategoryUnspecified)
}

// settleUnfinished settles the cycle as settle does, but keeps the first
// install unfinished: it was refused the skills, so a later run finishes
// it as a first install instead of updating what it recorded.
func (r autoInstallRun) settleUnfinished(ctx context.Context, outcome protos.AitoolsAutoInstallOutcome) {
	log.Debugf(ctx, "auto-install: %s, the first install is unfinished", strings.ToLower(string(outcome)))
	if err := autoinstall.RecordUnfinished(ctx, r.version, r.id, r.now); err != nil {
		log.Debugf(ctx, "auto-install: could not save the state: %v", err)
	}
	r.report(ctx, outcome, protos.AitoolsErrorCategoryUnspecified)
}

// report buffers the auto-install event; cmd/root uploads it at exit when the
// command resolved auth.
func (r autoInstallRun) report(ctx context.Context, outcome protos.AitoolsAutoInstallOutcome, category protos.AitoolsErrorCategory) {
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

func holdoutArm(bucket int) protos.AitoolsHoldoutArm {
	if autoinstall.InHoldout(bucket) {
		return protos.AitoolsHoldoutArmHoldout
	}
	return protos.AitoolsHoldoutArmTreatment
}
