package aitools

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"os"
	"os/signal"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/databricks/cli/libs/agent"
	"github.com/databricks/cli/libs/aitools/agents"
	"github.com/databricks/cli/libs/aitools/autoinstall"
	"github.com/databricks/cli/libs/aitools/installer"
	"github.com/databricks/cli/libs/aitools/installer/consent"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/dbr"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/log/handler"
	"github.com/databricks/cli/libs/process"
	"github.com/databricks/cli/libs/skills"
	"github.com/databricks/cli/libs/telemetry"
	"github.com/databricks/cli/libs/telemetry/protos"
	"github.com/databricks/cli/libs/versioncheck"
	"github.com/databricks/databricks-sdk-go/useragent"
	"github.com/spf13/cobra"
	"golang.org/x/mod/semver"
)

// installTimeout bounds the install or update that follows a command the user
// ran for something else, which runs no agent CLI (see
// installer.Updater.SkillsOnly). One that runs out of time counts as a failed attempt and is
// retried on a later run, which skips the skills this one recorded. It is the
// same for every caller (a terminal, a script, a coding agent's tool call), so
// that a slow link gets the tools where nobody watches, and it bounds how long
// a stalled source holds a finished command open. The install after a yes at
// login has no such bound: the user asked for it and watches it. A later run
// that finishes that install has the bound. Tests shorten it.
var installTimeout = 60 * time.Second

// installNoticeDelay is how long the install or update after a command runs
// before it says so on stderr: a fast one stays as quiet as the command. Tests
// shorten it.
var installNoticeDelay = 2 * time.Second

// gateTimeout bounds the gate lookup, one compatibility manifest fetch. Every
// machine pays it at most once a day (or on a new version) while the gate is
// off, and a machine that cannot reach the manifest waits this long after its
// command finished, so it is kept short. A failed lookup waits CheckInterval
// before trying again (see AutoInstall). Tests raise it.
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

// autoInstallNoticeCommands is the end of the notice: how to turn auto-install
// off and how to remove what it installed.
const autoInstallNoticeCommands = "Turn off: databricks aitools auto-install disable. Remove: databricks aitools uninstall"

// AutoInstall installs Databricks AI tools for the coding agents on this
// machine, or updates an existing installation, at most once a day or on the
// first run of a new CLI version, once the user agreed to it (see
// consent.Status). It asks
// nothing. The root command runs it after a command succeeded. It never fails
// the command and never writes to stdout. On stderr it prints one line on what
// it did; why it skipped or failed goes only to the debug log.
//
// Every run stays within installTimeout and runs no agent CLI, also a run
// that finishes the install after a yes at login (see AskAtLogin) when it did
// not finish: it leaves the agents that install was to give a plugin for a
// later `databricks aitools install` (see planTools).
//
// It returns the signal that stopped it, if one did: Ctrl+C, a request to
// terminate or the terminal closing during the gate lookup or during the
// install. It records what it must first: the install records the skills it
// finished. It also returns the signal that ended the question of the command
// or the install after a yes there (see AskAtLogin), and then does nothing else.
// The root command then ends the CLI by the signal, so that the shell stops the
// script, loop or command list that ran the command, as it would have without
// auto-install. After a yes at login it does nothing either: the login made
// that install.
func AutoInstall(cmd *cobra.Command) os.Signal {
	ctx := cmd.Context()
	if skills.AgentFeaturesDisabled(ctx) {
		return nil
	}
	if sig := loginAnswerOf(ctx).Signal; sig != nil {
		return sig
	}
	if loginAnswerOf(ctx).agreed() {
		log.Debugf(ctx, "auto-install: skipped: the login installed after a yes")
		return nil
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
	return autoInstallOnce(ctx, skipsAutoInstall(cmd))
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
		// A "no" earlier in this execution counts even if storing it failed.
		EnvOptOut: consent.EnvOptedOut(ctx) || consent.Declined(ctx),
		Now:       now(),
	}
}

// autoInstallOnce is one run of AutoInstall.
func autoInstallOnce(ctx context.Context, skippedCommand bool) os.Signal {
	in := autoInstallInputs(ctx, skippedCommand)
	version := in.Version
	// What never auto-installs skips before the state is read, and without a
	// log line: these are most runs. Root in a user's home is rare, and a user
	// who always runs the CLI under sudo needs a way to see why nothing
	// installs, so it logs.
	if reason := autoinstall.Decide(in); slices.Contains(stateFreeSkips, reason) {
		if reason == autoinstall.ReasonRootInUserHome {
			log.Debugf(ctx, "auto-install: skipped: %s", reason)
		}
		return nil
	}
	var err error
	in.State, err = consent.Load(ctx)
	if err != nil {
		log.Debugf(ctx, "auto-install: skipped: %v", err)
		return nil
	}
	consentExistingInstall(ctx, &in)
	reason := autoinstall.Decide(in)
	if !reason.Due() {
		log.Debugf(ctx, "auto-install: skipped: %s", reason)
		return nil
	}
	// A machine with no coding agent skips before the lock and the gate
	// lookup: the gate changes nothing for it, and such machines (containers,
	// job pods) often have no route to the manifest and a home directory that
	// keeps no state, so they would wait for the lookup on every run. The
	// version is not settled, so an agent set up later is still found.
	if reason == autoinstall.ReasonGateOff {
		tools, err := planTools(quietContext(ctx), installDeps(), in.State, false)
		if err == nil && tools.skip == protos.AitoolsAutoInstallOutcomeSkippedNoAgents {
			log.Debugf(ctx, "auto-install: skipped: %s", tools.skipWhy)
			return nil
		}
	}

	unlock, ok := consent.TryLock(ctx)
	if !ok {
		log.Debugf(ctx, "auto-install: skipped: another CLI process is running it")
		return nil
	}
	defer unlock()
	// Another process may have finished a run since the state was read.
	in.State, err = consent.Load(ctx)
	if err != nil {
		log.Debugf(ctx, "auto-install: skipped: %v", err)
		return nil
	}
	// Planning before the lock took time; the run is decided from here.
	in.Now = now()
	id := in.State.ID
	if id == "" {
		// Saved before it decides anything, so the bucket the run decides
		// with is the stored one.
		id, err = consent.EnsureID(ctx, autoinstall.NewID())
		if err != nil {
			log.Debugf(ctx, "auto-install: skipped: could not save the state: %v", err)
			return nil
		}
	}
	in.Bucket = autoinstall.Bucket(id)

	// The gate costs a manifest lookup, so it is resolved only when it is
	// what decides the run.
	reason = autoinstall.Decide(in)
	if reason == autoinstall.ReasonGateOff {
		// Ctrl+C, a request to terminate or the terminal closing ends the
		// lookup. The version is recorded as for a failed lookup, and the
		// signal is returned for the CLI to end by.
		sigCtx, stop := notifyInterrupt(ctx, process.InterruptSignals()...)
		gateCtx, cancel := context.WithTimeout(sigCtx, gateTimeout)
		in.GateOn, err = gateOn(gateCtx, version)
		cancel()
		sig := stop()
		if err == nil && sig != nil {
			// An interrupted lookup can still answer, from a manifest cached
			// earlier. The user asked the CLI to stop, so the run ends here
			// like one whose lookup failed.
			err = errInterrupted
		}
		if err != nil {
			// The gate is unknown. A machine that cannot reach the manifest
			// (no route to GitHub) would wait for the lookup after every
			// command, so no other attempt runs until CheckInterval passes (or
			// a newer CLI runs).
			// The feature may be off, so nothing is reported.
			log.Debugf(ctx, "auto-install: could not resolve the gate, waiting before retrying: %v", err)
			if err := autoinstall.RecordGateFailure(ctx, version, id, in.Now); err != nil {
				log.Debugf(ctx, "auto-install: could not save the state: %v", err)
			}
			return sig
		}
		reason = autoinstall.Decide(in)
	}
	run := autoInstallRun{
		version:     version,
		id:          id,
		arm:         holdoutArm(in.Bucket),
		interactive: cmdio.HasTerminal(ctx) && useragent.AgentProvider() == "",
		now:         in.Now,
	}
	if !reason.Due() {
		// Another process settled the version or recorded a failed attempt
		// while this one waited.
		log.Debugf(ctx, "auto-install: skipped: %s", reason)
		return nil
	}
	if reason == autoinstall.ReasonGateOff {
		// The feature is not launched, so the skip is not reported.
		log.Debugf(ctx, "auto-install: skipped: %s", reason)
		if err := autoinstall.Record(ctx, version, 0, id, in.Now); err != nil {
			log.Debugf(ctx, "auto-install: could not save the state: %v", err)
		}
		return nil
	}
	if outcome, ok := skipOutcomes[reason]; ok {
		run.settle(ctx, outcome)
		return nil
	}
	return run.attempt(ctx, in.State)
}

// attempt installs or updates the tools and reports the outcome. prior is the
// state the run was decided on. It returns the signal that stopped the
// install, if one did.
func (r autoInstallRun) attempt(ctx context.Context, prior consent.State) os.Signal {
	attempt := autoinstall.NextAttempt(prior, r.version, r.now)
	// The event reports the latest release that the install's own lookup
	// resolved (see releasesAfter).
	ctx = skills.WithLatestReleaseMemo(ctx)
	qctx := quietContext(ctx)
	tools, err := planTools(qctx, installDeps(), prior, false)
	if err == nil {
		r.fromRelease = releaseForTelemetry(tools.fromRelease)
	}
	// Count the attempt before making it: an attempt that never finishes (the
	// process is killed) still counts, and a state that cannot be saved stops
	// auto-install instead of retrying it on every run.
	started, recErr := autoinstall.StartAttempt(ctx, r.version, attempt, r.id, r.now)
	if recErr != nil {
		log.Debugf(ctx, "auto-install: skipped: could not save the state: %v", recErr)
		return nil
	}
	if !started {
		// The user opted out after this run read the state.
		r.settle(ctx, protos.AitoolsAutoInstallOutcomeSkippedOptOut)
		return nil
	}
	if err == nil && tools.fresh() {
		// Skills an unfinished install leaves have no install state; the
		// marker tells a later run that they are its own.
		err = autoinstall.MarkInstalling(ctx, tools.pluginAgents)
	}
	var result installResult
	var sig os.Signal
	if err == nil {
		result, sig, err = installAfterCommand(ctx, qctx, tools)
		if tools.fresh() && (err != nil || result.unfinished) {
			saveInstallStateDigest(ctx, tools.globalDir)
		}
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
		result, err = installResult{outcome: protos.AitoolsAutoInstallOutcomeKept, unfinished: unfinished, noticeShown: result.noticeShown}, nil
	}
	switch {
	case err != nil:
		outcome := protos.AitoolsAutoInstallOutcomeFailed
		if attempt >= autoinstall.MaxAttempts {
			outcome = protos.AitoolsAutoInstallOutcomeRetriesExhausted
		}
		log.Debugf(ctx, "auto-install: attempt %d of %d failed: %v", attempt, autoinstall.MaxAttempts, err)
		r.report(ctx, outcome, installer.ErrorCategory(err))
		if result.noticeShown {
			cmdio.LogString(ctx, tools.closingNotice(true))
		}
		return sig
	default:
		r.toRelease, r.latestRelease = releasesAfter(qctx, tools, result.outcome)
		if result.unfinished {
			r.settleUnfinished(ctx, result.outcome)
		} else {
			r.settle(ctx, result.outcome)
		}
		if result.outcome == protos.AitoolsAutoInstallOutcomeInstalled && len(result.agents) > 0 {
			verb := "Installed"
			if result.updated {
				verb = "Updated"
			}
			cmdio.LogString(ctx, fmt.Sprintf("%s Databricks AI tools for %s. %s", verb, strings.Join(result.agents, ", "), autoInstallNoticeCommands))
			return sig
		}
		if result.noticeShown {
			cmdio.LogString(ctx, tools.closingNotice(false))
		}
		return sig
	}
}

// releasesAfter returns the releases that the event of an attempt that did
// not fail reports after it: the skills release that the global install state
// records for INSTALLED and UP_TO_DATE, and the skills repo's latest release
// when the install looked it up and resolved it. It makes no request of its
// own: the latest release is the one the install's lookup left in the memo of
// ctx, so a plan that changes nothing, a pin and a failed lookup report none.
func releasesAfter(ctx context.Context, tools toolsPlan, outcome protos.AitoolsAutoInstallOutcome) (toRelease, latestRelease string) {
	if outcome == protos.AitoolsAutoInstallOutcomeInstalled || outcome == protos.AitoolsAutoInstallOutcomeUpToDate {
		state, err := installer.LoadState(tools.globalDir)
		if err != nil {
			log.Debugf(ctx, "auto-install: could not read the install state: %v", err)
		} else {
			toRelease = releaseForTelemetry(installer.RecordedSkillsRelease(state))
		}
	}
	return toRelease, releaseForTelemetry(skills.LatestReleaseLookedUp(ctx))
}

// releaseForTelemetry returns ref as <major>.<minor>.<patch>, the form of
// the release fields of the auto-install event, or "" when ref is no
// release of that form: a branch or commit that DATABRICKS_SKILLS_REF
// names, a prerelease, or a version with build metadata.
func releaseForTelemetry(ref string) string {
	v := "v" + strings.TrimPrefix(ref, "v")
	if !semver.IsValid(v) || semver.Canonical(v) != v || semver.Prerelease(v) != "" {
		return ""
	}
	return strings.TrimPrefix(v, "v")
}

// installAfterCommand carries out tools for a run that follows a command the
// user ran for something else, within installTimeout. Once it has run for
// installNoticeDelay it says on stderr (through ctx) what it does. qctx is the
// quiet context the install runs in.
//
// Ctrl+C, a request to terminate or the terminal closing stops the install:
// the installer records the skills it finished, and the attempt fails with the
// interrupted category, so a later run retries it after the usual wait, and
// the signal is returned for the CLI to end by (see AutoInstall).
func installAfterCommand(ctx, qctx context.Context, tools toolsPlan) (installResult, os.Signal, error) {
	sigCtx, stop := notifyInterrupt(qctx, process.InterruptSignals()...)
	runCtx, cancel := context.WithTimeout(sigCtx, installTimeout)
	defer cancel()
	stopNotice := noticeAfter(ctx, installNoticeDelay, tools.installingNotice())
	result, err := tools.install(runCtx)
	result.noticeShown = stopNotice()
	if sig := stop(); sig != nil {
		log.Debugf(ctx, "auto-install: stopped by %v", sig)
		return installResult{}, sig, withCategory(errInterrupted, protos.AitoolsErrorCategoryCommandInterrupted)
	}
	return result, nil, err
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

// installingNotice is the line installAfterCommand prints when the install
// takes a while, and the progress line of the install after a yes at login.
func (t toolsPlan) installingNotice() string {
	if t.existing != nil {
		return "Updating Databricks AI tools for your coding agents..."
	}
	return "Installing Databricks AI tools for " + joinWithAnd(t.newAgents()) + "..."
}

// closingNotice is the line that ends installingNotice for a run that showed
// it and gave no agent new tools, so that no progress line is left open:
// failed reports whether the attempt failed.
func (t toolsPlan) closingNotice(failed bool) string {
	switch {
	case t.existing == nil:
		return "Databricks AI tools were not installed; a later command tries again."
	case failed:
		return "Databricks AI tools were not updated; a later command tries again."
	default:
		return "Databricks AI tools are up to date."
	}
}

// installStateSaved reports whether the global directory has install state.
// State that cannot be read counts as saved: something wrote it.
func installStateSaved(globalDir string) bool {
	existing, err := installer.LoadState(globalDir)
	return err != nil || existing != nil
}

// consentExistingInstall stores the consent of a machine whose user never
// answered but has a global installation that the CLI made (see
// existingInstallConsents). in is a run past stateFreeSkips. in.State gets the
// stored consent.
func consentExistingInstall(ctx context.Context, in *autoinstall.Inputs) {
	if !existingInstallConsents(ctx, *in) {
		return
	}
	previous, err := consent.GiveIfUnknown(ctx)
	if err != nil {
		log.Debugf(ctx, "auto-install: could not save the state: %v", err)
		return
	}
	consent.Log(ctx, protos.AitoolsConsentOccasionExistingInstall, consent.Given, previous)
	// An opt-out stored since the state was read stays, and the run settles
	// the version for it.
	if previous == consent.OptedOut {
		in.State.OptedOut = true
	} else {
		in.State.Consented = true
	}
}

// existingInstallConsents reports whether the run in counts a global
// installation that the CLI made (one with install state) as the consent of a
// user who never answered: the user installed the tools, so auto-install keeps
// them up to date. Skills without install state may be the user's own copies,
// and a project installation belongs to the project, so neither counts. A run
// in CI or with auto-install turned off in the environment does not count it.
// It only reads.
func existingInstallConsents(ctx context.Context, in autoinstall.Inputs) bool {
	if in.CI || in.EnvOptOut || in.State.Consent() != consent.Unknown {
		return false
	}
	globalDir, err := installer.GlobalSkillsDir(ctx)
	if err != nil {
		log.Debugf(ctx, "auto-install: could not look for an installation: %v", err)
		return false
	}
	existing, err := installer.LoadState(globalDir)
	if err != nil {
		log.Debugf(ctx, "auto-install: could not look for an installation: %v", err)
		return false
	}
	return existing != nil
}

// saveInstallStateDigest records the digest of the install state that a first
// install saved, before it runs an agent CLI or when it did not finish, so
// that a later run can tell it from install state that anything else wrote.
// Without the digest, a later run updates that state instead of finishing the
// install.
func saveInstallStateDigest(ctx context.Context, globalDir string) {
	existing, err := installer.LoadState(globalDir)
	if err == nil && existing == nil {
		return
	}
	var digest string
	if err == nil {
		digest, err = installStateDigest(existing)
	}
	if err == nil {
		err = autoinstall.SaveInstallStateDigest(ctx, digest)
	}
	if err != nil {
		log.Debugf(ctx, "auto-install: could not save the state: %v", err)
	}
}

// stateFreeSkips are the reasons Decide finds without the state.
var stateFreeSkips = []autoinstall.Reason{
	autoinstall.ReasonSkippedCommand,
	autoinstall.ReasonOnRuntime,
	autoinstall.ReasonCacheDisabled,
	autoinstall.ReasonDevelopmentBuild,
	autoinstall.ReasonRootInUserHome,
}

// skipOutcomes are the reported outcomes of the skips that settle a version.
var skipOutcomes = map[autoinstall.Reason]protos.AitoolsAutoInstallOutcome{
	autoinstall.ReasonSkippedCI:      protos.AitoolsAutoInstallOutcomeSkippedCI,
	autoinstall.ReasonSkippedOptOut:  protos.AitoolsAutoInstallOutcomeSkippedOptOut,
	autoinstall.ReasonSkippedHoldout: protos.AitoolsAutoInstallOutcomeSkippedHoldout,
}

// autoInstallRun is what the outcome of one auto-install run is reported with.
type autoInstallRun struct {
	version string
	id      string
	arm     protos.AitoolsHoldoutArm
	// interactive is set when a person may be at the terminal: there is one,
	// and no coding agent is detected.
	interactive bool
	// now is the time the run was decided at.
	now time.Time
	// fromRelease, toRelease and latestRelease are the skills releases the
	// event reports (see protos.AitoolsAutoInstallEvent), set by attempt.
	fromRelease, toRelease, latestRelease string
}

// settle records the version as done and reports outcome.
func (r autoInstallRun) settle(ctx context.Context, outcome protos.AitoolsAutoInstallOutcome) {
	log.Debugf(ctx, "auto-install: %s", strings.ToLower(string(outcome)))
	if err := autoinstall.Record(ctx, r.version, 0, r.id, r.now); err != nil {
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
			FromRelease:   r.fromRelease,
			ToRelease:     r.toRelease,
			LatestRelease: r.latestRelease,
		},
	})
}

func holdoutArm(bucket int) protos.AitoolsHoldoutArm {
	if autoinstall.InHoldout(bucket) {
		return protos.AitoolsHoldoutArmHoldout
	}
	return protos.AitoolsHoldoutArmTreatment
}

// installResult is what one auto-install attempt did.
type installResult struct {
	// outcome is the reported outcome of an attempt that did not fail.
	outcome protos.AitoolsAutoInstallOutcome
	// updated is set when an existing installation was updated.
	updated bool
	// agents names the agents that got new or updated tools.
	agents []string
	// outcomes is what each agent of a first install got.
	outcomes []installer.AgentOutcome
	// unfinished is set when a first install was refused the skills after
	// it left something behind: an agent did not get its tools.
	unfinished bool
	// noticeShown is set when the run printed installingNotice, which the
	// attempt then ends with the outcome.
	noticeShown bool
}

// toolsPlan is what an auto-install attempt does: update the existing global
// installation, install for the agents in plan, or leave the tools alone.
type toolsPlan struct {
	globalDir string
	existing  *installer.InstallState
	plan      []installer.AgentPlanItem
	// pluginAgents names the agents that the install after a yes at login
	// gives their plugin, or that a later run finishing it leaves for their
	// plugin (see consent.State.PluginAgents).
	pluginAgents []string
	// skip, when set, is the outcome of a plan that changes nothing, and
	// skipWhy says why.
	skip    protos.AitoolsAutoInstallOutcome
	skipWhy string
	// fromRelease is the skills release that the global install state
	// planning read records (see installer.RecordedSkillsRelease).
	fromRelease string
}

// fresh reports whether the plan is a first install.
func (t toolsPlan) fresh() bool {
	return t.skip == "" && t.existing == nil && len(t.plan) > 0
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
// not update the recorded plugins (see installer.Updater.SkillsOnly).
// A first install of auto-install that did not finish is planned again as a
// first install, even when it saved install state, as long as nothing else
// rewrote that state since (see consent.State.InstallStateDigest): update
// reinstalls only the skills whose version changed, so it would never give the
// skills to an agent that did not get them. A later run finishes it without
// plugins, as every run does. When it was the install after a yes, the
// agents that install planned to give their plugin are left out (see
// consent.State.PluginAgents): they keep that choice, and get no skill
// files in place of the plugin. Planning reads only local state; prior is the
// auto-install state.
func planTools(ctx context.Context, deps installer.Deps, prior consent.State, plugins bool) (toolsPlan, error) {
	globalDir, err := installer.GlobalSkillsDir(ctx)
	if err != nil {
		return toolsPlan{}, err
	}
	existing, err := installer.LoadState(globalDir)
	if err != nil {
		return toolsPlan{}, err
	}
	fromRelease := installer.RecordedSkillsRelease(existing)
	// What an unfinished first install of auto-install left is its own: skills
	// without install state, or install state nothing else rewrote since.
	unfinished := prior.Installing
	if unfinished && existing != nil {
		digest, err := installStateDigest(existing)
		if err != nil {
			return toolsPlan{}, err
		}
		unfinished = digest == prior.InstallStateDigest
	}
	if !agentCLIsStoppable {
		plugins = false
	}
	if existing != nil && !unfinished {
		return toolsPlan{globalDir: globalDir, existing: existing, fromRelease: fromRelease}, nil
	}
	// Skills without install state have no checksums to tell the user's edits
	// from ours, and an install would replace them.
	if !unfinished && installer.HasUntrackedSkills(ctx, installer.ScopeGlobal) {
		return toolsPlan{globalDir: globalDir, skip: protos.AitoolsAutoInstallOutcomeKept, skipWhy: "skills without install state are on disk", fromRelease: fromRelease}, nil
	}
	plan := installer.BuildPlan(ctx, deps, agents.DetectInstalled(ctx), installer.ScopeGlobal, !plugins, false)
	if len(plan) == 0 {
		return toolsPlan{globalDir: globalDir, skip: protos.AitoolsAutoInstallOutcomeSkippedNoAgents, skipWhy: "no supported coding agent has a config directory", fromRelease: fromRelease}, nil
	}
	var pluginAgents []string
	switch {
	case unfinished && plugins:
		// An agent that got its plugin before the install stopped has its
		// tools: installing the plugin again would rerun its CLI and announce
		// the agent on every version until the install finishes.
		plan = slices.DeleteFunc(plan, func(it installer.AgentPlanItem) bool {
			return it.Delivery == installer.DeliveryPlugin && deps.PluginInstalled(ctx, it.Agent, installer.ScopeGlobal)
		})
	case unfinished:
		// The agents the install after a yes planned to give their plugin
		// are left for a later `databricks aitools install`: this run runs no
		// agent CLI, and skill files would replace the plugin they were to
		// get. An agent set up since gets skill files, as from any install
		// without plugins.
		pluginAgents = prior.PluginAgents
		plan = slices.DeleteFunc(plan, func(it installer.AgentPlanItem) bool {
			return slices.Contains(pluginAgents, it.Agent.Name)
		})
	}
	if unfinished && len(plan) == 0 {
		return toolsPlan{globalDir: globalDir, skip: protos.AitoolsAutoInstallOutcomeUpToDate, skipWhy: "every agent got its tools before the install stopped, or is left for its plugin", fromRelease: fromRelease}, nil
	}
	if plugins {
		for _, it := range plan {
			if it.Delivery == installer.DeliveryPlugin {
				pluginAgents = append(pluginAgents, it.Agent.Name)
			}
		}
	}
	// Without plugins an agent that has the plugin is skipped, so a plan with
	// no skills agent changes nothing.
	if !plugins && !slices.ContainsFunc(plan, func(it installer.AgentPlanItem) bool { return it.Delivery == installer.DeliverySkills }) {
		return toolsPlan{globalDir: globalDir, skip: protos.AitoolsAutoInstallOutcomeUpToDate, skipWhy: "every agent already has the databricks plugin", fromRelease: fromRelease}, nil
	}
	return toolsPlan{globalDir: globalDir, plan: plan, pluginAgents: pluginAgents, fromRelease: fromRelease}, nil
}

// installStateDigest returns a digest of the install state without its MCP
// section, which the mcp commands write.
func installStateDigest(s *installer.InstallState) (string, error) {
	c := *s
	c.MCP = nil
	data, err := json.Marshal(&c)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), nil
}

// newAgents names the agents a fresh install gives tools to: skills, or a
// plugin whose CLI is on PATH. An agent that keeps the plugin it has gets
// nothing. It is empty unless the plan is a first install (see fresh).
func (t toolsPlan) newAgents() []string {
	var names []string
	for _, it := range t.newItems() {
		names = append(names, it.Agent.DisplayName)
	}
	return names
}

// newItems is the plan of the agents newAgents names, in the same order.
func (t toolsPlan) newItems() []installer.AgentPlanItem {
	if !t.fresh() {
		return nil
	}
	var items []installer.AgentPlanItem
	for _, it := range t.plan {
		if it.Delivery == installer.DeliverySkills || (it.Delivery == installer.DeliveryPlugin && !it.CliMissing) {
			items = append(items, it)
		}
	}
	return items
}

// agentCLIsStoppable reports whether stopping an agent CLI stops its
// descendants too. On Windows it stops only the CLI (see
// process.WithProcessGroup): a descendant left running when the timeout of
// an agent command or a signal stopped the CLI could still be installing
// after the run released the lock. So auto-install there runs no agent CLI,
// even after a yes at login: its first install is the one without plugins.
var agentCLIsStoppable = runtime.GOOS != "windows"

// install carries out the plan.
func (t toolsPlan) install(ctx context.Context) (installResult, error) {
	if t.skip != "" {
		log.Debugf(ctx, "auto-install: nothing to do: %s", t.skipWhy)
		return installResult{outcome: t.skip}, nil
	}
	if t.existing != nil {
		return updateTools(ctx, t.globalDir, t.existing)
	}
	// A skill in an agent's own directory, named after a skill the install
	// gives that agent, that is neither a link to nor a copy of the skill in
	// the global directory was put there by the user or another tool, and the
	// install would move it to a temporary directory. The unfinished-install
	// marker does not make it ours: the user may have added it after the
	// install stopped. A run that finishes an install that did not finish
	// keeps the skills it wrote whose files the user modified since, and
	// gives them as they are to an agent that did not get them.
	//
	// The installer saves the install state after each skill, so the digest of
	// that state is saved after each save too: a run killed partway through
	// leaves install state that a later run still finishes as a first install,
	// instead of updating it. An update of a pinned release would find the
	// release up to date and never install the skills not reached.
	opts := installer.InstallOptions{
		Scope:                installer.ScopeGlobal,
		KeepHandPlacedSkills: true,
		KeepModified:         true,
		AfterSave:            func() { saveInstallStateDigest(ctx, t.globalDir) },
	}
	// On Unix a signal caught while an agent CLI runs ends the CLI before
	// executePlan returns (see process.BackgroundInGroup), so the caller never
	// saves the digest of the install state the skills wrote. It is saved
	// before the first agent CLI runs instead. Only the install after a yes at
	// login runs agent CLIs (see planTools). The CLI then also ends before it
	// reports the install: that event is lost. The install is recorded in
	// progress already (see installForLogin), and the run that finishes it
	// reports its own outcome.
	beforePlugins := func() { saveInstallStateDigest(ctx, t.globalDir) }
	// The install is always quiet: after a command the user ran for something
	// else it stays out of that command's output, and after a yes at login
	// reportAfterYes prints one line per agent in place of the installer's
	// output.
	outcomes, err := installer.ExecutePlan(ctx, installDeps(), &installer.GitHubManifestSource{}, t.plan, opts, installer.InstallInvocation{Scope: installer.ScopeGlobal}, true, beforePlugins)
	topErr := installer.TopLevelFailure(err)
	installer.LogInstallEvent(ctx, t.plan, installer.InstallOpts{Scope: opts.Scope, Trigger: protos.AitoolsInstallTriggerAutoFirstRun}, installer.ErrorCategory(topErr), outcomes)
	if err != nil && topErr == nil {
		// Reported per agent: take the category from the outcomes, as install does.
		err = withCategory(err, installer.FirstFailureCategory(outcomes))
	}
	var names []string
	for _, o := range outcomes {
		if o.Status == installer.OutcomeInstalled {
			names = append(names, o.Agent.DisplayName)
		}
	}
	// executePlan installs the skills before the plugins, and the skills
	// refusal does not stop the plugin installs: it is returned after them.
	// So a refusal still reports the agents that got a plugin, and leaves the
	// install unfinished for the skills agents. Without any such agent the
	// caller reports it as kept.
	if _, refused := errors.AsType[*installer.RefusedError](err); refused && len(names) > 0 {
		log.Debugf(ctx, "auto-install: kept the skills: %v", err)
		return installResult{outcome: protos.AitoolsAutoInstallOutcomeInstalled, agents: names, outcomes: outcomes, unfinished: true}, nil
	}
	return installResult{outcome: protos.AitoolsAutoInstallOutcomeInstalled, agents: names, outcomes: outcomes}, err
}

// updateTools updates the skill files of the global installation as
// `databricks aitools update --scope=global` does, keeping user-modified
// skills and refusing downgrades. It runs no agent CLI, so the recorded
// plugins are not updated: the run has to fit installTimeout, and one plugin
// update alone can take longer. The login question says so, and points to
// `databricks aitools update` (see consentCard). The auto-install event
// reports the run.
func updateTools(ctx context.Context, globalDir string, before *installer.InstallState) (installResult, error) {
	// A refusal of the raw skills changed nothing: the caller reports it as
	// kept.
	_, err := installer.Updater{
		Scopes:       []string{installer.ScopeGlobal},
		SkillsOnly:   true,
		KeepModified: true,
		NoDowngrade:  true,
		Deps:         installDeps(),
	}.Run(ctx)
	if err != nil {
		return installResult{}, err
	}
	after, err := installer.LoadState(globalDir)
	if err != nil {
		return installResult{}, err
	}
	result := installResult{outcome: protos.AitoolsAutoInstallOutcomeUpToDate, updated: true}
	if after != nil {
		result.agents = changedAgents(ctx, before, after)
	}
	if len(result.agents) > 0 {
		result.outcome = protos.AitoolsAutoInstallOutcomeInstalled
	}
	return result, nil
}

// changedAgents names the agents an update changed: those with skills when a
// skill version changed. An agent with a plugin is not named: auto-install
// updates no plugin (see installer.Updater.SkillsOnly). The release is not compared: it advances even when every outdated skill was
// kept.
func changedAgents(ctx context.Context, before, after *installer.InstallState) []string {
	if maps.Equal(before.Skills, after.Skills) {
		return nil
	}
	var names []string
	for _, e := range buildAgentEntries(ctx, map[string]*installer.InstallState{installer.ScopeGlobal: after}) {
		if info, ok := e.Installed[installer.ScopeGlobal]; ok && info.Delivery == installer.DeliverySkills.String() {
			names = append(names, e.DisplayName)
		}
	}
	return names
}

// quietContext discards what the installer prints and logs its warnings at
// debug level, so auto-install shows only its notice and its failures appear
// only in the debug log.
func quietContext(ctx context.Context) context.Context {
	ctx = cmdio.InContext(ctx, cmdio.NewIO(ctx, flags.OutputText, nil, io.Discard, io.Discard, "", ""))
	return log.NewContext(ctx, slog.New(handler.DebugOnlyHandler{Handler: log.GetLogger(ctx).Handler()}))
}
