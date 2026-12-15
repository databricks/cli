package aitools

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/databricks/cli/libs/agent"
	"github.com/databricks/cli/libs/aitools/autoinstall"
	"github.com/databricks/cli/libs/aitools/installer"
	"github.com/databricks/cli/libs/aitools/installer/consent"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/process"
	"github.com/databricks/cli/libs/skills"
	"github.com/databricks/cli/libs/telemetry/protos"
	"github.com/databricks/databricks-sdk-go/useragent"
	"github.com/spf13/cobra"
)

// notInstalledAfterYes tells the user that waited for the install after a
// "yes" that nothing was installed. It is indented as the card is.
const notInstalledAfterYes = "  Databricks AI tools were not installed. To install them, run: databricks aitools install"

// AskAtLogin asks the user of `databricks auth login`, after the login saved
// the profile, whether to install Databricks AI tools for the coding agents
// on this machine and keep them up to date (see autoinstall.AskAtLogin), and
// installs them after a "yes": the plugin for agents whose CLI can install
// it (when agentCLIsStoppable holds), skill files for the others. "Yes" stores the consent. "No" stores the
// opt-out. Any other end leaves the consent unknown; the question is never
// asked again either way. It never fails the login and never writes to
// stdout.
//
// The answer is recorded in the context of cmd for AutoInstall, which the root
// command runs after the login. After Ctrl+C at the question or during the
// install it returns the signal without installing, so the root command ends
// the CLI by it. After a "yes" it does nothing: the login made the install.
//
// profile is the profile that the login saved. A login whose question was
// shown uploads its telemetry with it (see startLoginUpload): `auth login`
// resolves no auth of its own, so its events would otherwise be dropped. A
// login that asked nothing sends nothing it did not send before.
func AskAtLogin(cmd *cobra.Command, profile string) {
	ctx := cmd.Context()
	var a loginAnswer
	// Recorded also after a panic in the install, so that AutoInstall makes no
	// install of its own after a "yes".
	defer func() {
		if a.Asked {
			cmd.SetContext(context.WithValue(ctx, loginAnswerKey{}, a))
		}
	}()
	defer func() {
		if r := recover(); r != nil {
			log.Debugf(ctx, "auto-install: panic at the question: %v", r)
		}
	}()
	offer, prior, ok := loginOffer(ctx, skipsAutoInstall(cmd))
	if !ok {
		return
	}
	a = askConsent(ctx, offer.newAgents(), profile)
	if a.Signal == nil && a.agreed() {
		a.Signal = installAfterYes(ctx, offer, prior)
	}
}

// loginOffer returns the first install that the question of AskAtLogin
// offers, the state it was planned on, and whether the question applies: the
// user can see and answer it (stdin, stdout and stderr are terminals), no
// coding agent runs the CLI, the run is eligible (see autoinstall.Eligible),
// the user never answered and was never asked, a first install would give
// tools to at least one coding agent, and both gateOn and asksMachine allow
// asking for this version and machine. If gateOn fails, it asks nothing and
// records nothing.
func loginOffer(ctx context.Context, skippedCommand bool) (toolsPlan, consent.State, bool) {
	// Most logins stop here, before anything is read. The agent features
	// switch turns the question off like any other nudge.
	// A login with stdout redirected or piped is not watched at a terminal:
	// nothing is asked, so nothing is recorded either.
	if skills.AgentFeaturesDisabled(ctx) || !cmdio.IsPagerSupported(ctx) || useragent.AgentProvider() != "" {
		return toolsPlan{}, consent.State{}, false
	}
	// A run that does not notice agents (DATABRICKS_NOT_AN_AGENT) installs nothing (see AutoInstall), so an eval
	// baseline keeps its machine as it is.
	if agent.NotAnAgent(ctx) {
		return toolsPlan{}, consent.State{}, false
	}
	in := autoInstallInputs(ctx, skippedCommand)
	if !autoinstall.Eligible(in) {
		return toolsPlan{}, consent.State{}, false
	}
	state, err := consent.Load(ctx)
	if err != nil {
		log.Debugf(ctx, "auto-install: not asking: %v", err)
		return toolsPlan{}, consent.State{}, false
	}
	if state.Consent() != consent.Unknown || state.ConsentAsked {
		return toolsPlan{}, consent.State{}, false
	}
	// The install after a yes is the one with the plugins. It installs what
	// the question offered.
	tools, err := planTools(quietContext(ctx), installDeps(), state, true)
	if err != nil {
		log.Debugf(ctx, "auto-install: not asking: %v", err)
		return toolsPlan{}, consent.State{}, false
	}
	if len(tools.newAgents()) == 0 {
		log.Debugf(ctx, "auto-install: not asking: a first install would give no coding agent the tools")
		return toolsPlan{}, consent.State{}, false
	}
	// A stored ID decides the holdout without the gate lookup.
	if state.ID != "" && !asksMachine(state.ID) {
		log.Debugf(ctx, "auto-install: not asking: the machine is in the holdout")
		return toolsPlan{}, consent.State{}, false
	}
	gateCtx, cancel := context.WithTimeout(ctx, gateTimeout)
	on, err := gateOn(gateCtx, in.Version)
	cancel()
	if err != nil {
		log.Debugf(ctx, "auto-install: not asking: could not resolve the gate: %v", err)
		return toolsPlan{}, consent.State{}, false
	}
	if !on {
		log.Debugf(ctx, "auto-install: not asking: %s", autoinstall.ReasonGateOff)
		return toolsPlan{}, consent.State{}, false
	}
	if state.ID == "" {
		// The holdout is the bucket of the machine's ID. It is stored, so that
		// every later login and run use the same bucket.
		id, err := consent.EnsureID(ctx, newID())
		if err != nil {
			log.Debugf(ctx, "auto-install: not asking: could not save the state: %v", err)
			return toolsPlan{}, consent.State{}, false
		}
		if !asksMachine(id) {
			log.Debugf(ctx, "auto-install: not asking: the machine is in the holdout")
			return toolsPlan{}, consent.State{}, false
		}
	}
	return tools, state, true
}

// asksMachine reports whether the question is asked on the machine with the
// ID id. A machine in the holdout never auto-installs, so it is not asked.
func asksMachine(id string) bool {
	return !autoinstall.InHoldout(autoinstall.Bucket(id))
}

// installAfterYes makes the first install that the question offered, for the
// user who just said yes, as `databricks aitools install --scope=global` does:
// with the plugins and without a time limit, except on Windows (see
// agentCLIsStoppable). A progress line shows while it runs, then one line per
// agent on what it got (see reportAfterYes); an install that installs nothing
// says so. It is no run of auto-install: it counts no attempt, settles no
// version and reports no auto-install event, and a later run finishes it when
// it did not finish. prior is the state the offer was planned on.
//
// Ctrl+C, a request to terminate or the terminal closing stops the install,
// and the returned signal ends the CLI once the root command uploaded the
// telemetry.
func installAfterYes(ctx context.Context, offer toolsPlan, prior consent.State) os.Signal {
	// One lookup of the latest release serves the install.
	ctx = skills.WithLatestReleaseMemo(ctx)
	// Sets what follows the answer apart from the question.
	cmdio.LogString(ctx, "")
	sigCtx, stop := notifyInterrupt(ctx, process.InterruptSignals()...)
	// Stops catching signals even after a panic; stopping again does nothing.
	defer stop()
	installed := installForLogin(sigCtx, ctx, offer, prior)
	sig := stop()
	// The user waits for the answer to take effect, so an install that
	// installs nothing says so, whatever stopped it, unless a signal did.
	if sig == nil && !installed {
		cmdio.LogString(ctx, notInstalledAfterYes)
	}
	return sig
}

// installForLogin makes the first install of offer while holding the
// auto-install lock; when another CLI process holds it, nothing is installed.
// The install is recorded in progress while it runs. It reports whether an
// agent got its tools. sigCtx is canceled by Ctrl+C; the spinner and the
// per-agent table print on ctx.
func installForLogin(sigCtx, ctx context.Context, offer toolsPlan, prior consent.State) bool {
	unlock, ok := consent.TryLock(ctx)
	if !ok {
		log.Debugf(ctx, "auto-install: not installed: another CLI process is running auto-install")
		return false
	}
	defer unlock()
	// Skills an unfinished install leaves have no install state; the marker
	// tells a later run that they are its own.
	if err := autoinstall.MarkInstalling(ctx, offer.pluginAgents); err != nil {
		log.Debugf(ctx, "auto-install: not installed: could not save the state: %v", err)
		return false
	}
	sp := cmdio.NewSpinner(ctx)
	defer sp.Close()
	// The spinner hides the cursor until it is closed. A signal that arrives
	// while an agent CLI runs is raised again once the CLI stops (see
	// process.BackgroundInGroup), which ends this process before the install
	// returns, so the spinner is closed as soon as the signal arrives. Close
	// may be called more than once.
	stopClose := context.AfterFunc(sigCtx, sp.Close)
	defer stopClose()
	sp.Update(offer.installingNotice())
	result, err := offer.install(quietContext(sigCtx))
	sp.Close()
	stopClose()
	if err == nil && sigCtx.Err() != nil {
		// The install reports a plugin install the signal stopped as that
		// agent's failure, and the agents that got their tools before it as
		// installed. The install did not finish all the same.
		err = withCategory(errInterrupted, protos.AitoolsErrorCategoryCommandInterrupted)
	}
	finishLoginInstall(ctx, offer, prior, result, err)
	if sigCtx.Err() != nil || len(result.outcomes) == 0 {
		log.Debugf(ctx, "auto-install: not installed: %v", err)
		return false
	}
	// A failure that is no agent's own, such as the plugins not being
	// recorded, leaves the install unfinished even when every agent got its
	// tools.
	return reportAfterYes(ctx, offer, result.outcomes, installer.TopLevelFailure(err) == nil)
}

// finishLoginInstall records whether the install of offer that ended with
// result and err is done. One that did not finish stays in progress, with the
// digest of the install state it saved, so that a later run finishes it: one
// that failed, one that a refusal stopped after it or an earlier install left
// something behind, and one whose skills were refused while some agent got its
// tools. A refusal before anything was written leaves nothing to finish, and
// the marker would make a later run take skills without install state in the
// global directory for its own. A finished install is no longer in progress.
// The install settles no version: it is no run of auto-install.
func finishLoginInstall(ctx context.Context, offer toolsPlan, prior consent.State, result installResult, err error) {
	_, refused := errors.AsType[*installer.RefusedError](err)
	if result.unfinished || (err != nil && (!refused || prior.Installing || installStateSaved(offer.globalDir))) {
		saveInstallStateDigest(ctx, offer.globalDir)
		return
	}
	if err := autoinstall.ClearInstalling(context.WithoutCancel(ctx)); err != nil {
		log.Debugf(ctx, "auto-install: could not save the state: %v", err)
	}
}

// reportAfterYes prints what each agent the install after a yes at login was
// for got, in the order the question named them, and then the next step.
// outcomes are those of that install; finished is unset when it failed with
// an error that is no agent's own, after which the next step is to finish the
// install even when every agent got its tools. Why an agent got nothing goes
// to the debug log: the reasons can span lines of an agent CLI's output, and
// the `databricks aitools install` of the next step shows them. It reports
// whether some agent got its tools; when none did, the caller says so.
func reportAfterYes(ctx context.Context, tools toolsPlan, outcomes []installer.AgentOutcome, finished bool) bool {
	// The install state has the plugin version and the skills installed.
	state, err := installer.LoadState(tools.globalDir)
	if err != nil {
		// Without the install state the install cannot be updated or
		// removed, so it is not finished.
		log.Debugf(ctx, "auto-install: could not read the install state: %v", err)
		finished = false
	}
	type row struct {
		name, detail string
		ok           bool
	}
	var rows []row
	width := 0
	installed, failed := false, false
	for _, it := range tools.newItems() {
		r := row{name: it.Agent.DisplayName, detail: "not installed"}
		for _, o := range outcomes {
			if o.Agent != it.Agent || o.Delivery != it.Delivery {
				continue
			}
			r.ok = o.Status == installer.OutcomeInstalled
			if r.ok {
				r.detail = installedDetail(state, it)
			} else {
				log.Debugf(ctx, "auto-install: %s: %s: %s", it.Agent.Name, o.Status, o.Message)
			}
		}
		installed = installed || r.ok
		failed = failed || !r.ok
		width = max(width, len(r.name))
		rows = append(rows, r)
	}
	for _, r := range rows {
		mark := cmdio.Green(ctx, "✓")
		if !r.ok {
			mark = cmdio.Red(ctx, "✗")
		}
		cmdio.LogString(ctx, fmt.Sprintf("  %s %-*s  %s", mark, width, r.name, r.detail))
	}
	switch {
	case installed && (failed || !finished):
		cmdio.LogString(ctx, "  To finish the install, run: databricks aitools install")
	case installed:
		cmdio.LogString(ctx, "  Remove anytime: databricks aitools uninstall")
	}
	return installed
}

// installedDetail says what it installed for an agent: the plugin and its
// version, or the number of skills. state is the install state after the
// install, nil when there is none.
func installedDetail(state *installer.InstallState, it installer.AgentPlanItem) string {
	if it.Delivery == installer.DeliveryPlugin {
		version := ""
		if state != nil {
			version = state.Plugins[it.Agent.Name].Version
		}
		return "databricks plugin " + installer.VersionToken(version)
	}
	n := 0
	if state != nil {
		n = len(state.Skills)
	}
	return fmt.Sprintf("%d %s", n, plural(n, "skill"))
}
